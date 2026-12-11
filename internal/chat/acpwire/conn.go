package acpwire

import (
	"fmt"
	"io"
	"time"

	"github.com/coollabsio/jean/internal/chat/backend"
)

const (
	RequestTimeout = 60 * time.Second
	// CancelGrace is how long a cancelled prompt may take to acknowledge
	// session/cancel.
	CancelGrace = 5 * time.Second
)

// Conn is one JSON-RPC conversation with an ACP agent on stdio.
type Conn struct {
	// Label names the agent in errors ("Devin", "Kiro").
	Label  string
	Stdin  io.Writer
	Reader *Reader
	Events backend.Events
	// Log is the run log, set once the session is open.
	Log io.Writer
	// SessionID is the agent session once it is known; permission requests
	// for any other session are cancelled and its updates are dropped.
	SessionID string
	// Permission answers a session/request_permission request (the whole
	// JSON-RPC message) of this session with its result object.
	Permission func(request any) (map[string]any, error)
	lastID     int64
}

// Write sends one message; failure prefixes the write error.
func (c *Conn) Write(message map[string]any, failure string) error {
	if _, err := io.WriteString(c.Stdin, Encode(message)+"\n"); err != nil {
		return fmt.Errorf("%s: %v", failure, err)
	}
	return nil
}

// send sends a request with the next id and returns the id.
func (c *Conn) send(method string, params any) (int64, error) {
	c.lastID++
	id := c.lastID
	return id, c.Write(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params},
		fmt.Sprintf("Failed to write %s ACP request", c.Label))
}

// Call sends a request and waits for its response.
func (c *Conn) Call(method string, params any) (any, error) {
	id, err := c.send(method, params)
	if err != nil {
		return nil, err
	}
	return c.readResponse(id)
}

// readResponse waits up to a minute for the response to id, answering the
// agent's own requests meanwhile. Other messages are dropped: session/load
// replays the old conversation, which is already in Jean's history.
func (c *Conn) readResponse(id int64) (any, error) {
	deadline := time.Now().Add(RequestTimeout)
	for {
		value, err := c.Reader.Next(deadline, true)
		if err != nil {
			return nil, err
		}
		if value == nil {
			continue
		}
		if handled, err := c.handleReverseRequest(value); err != nil {
			return nil, err
		} else if handled {
			continue
		}
		if got, ok := AsInt64(Get(value, "id")); ok && got == id {
			if failure, ok := Lookup(value, "error"); ok {
				return nil, fmt.Errorf("%s ACP request failed: %s", c.Label, Encode(failure))
			}
			return value, nil
		}
	}
}

// handleReverseRequest answers a request from the agent. Permission requests
// for another session are cancelled. Jean advertises no client filesystem or
// terminal capabilities, so every other method is rejected.
func (c *Conn) handleReverseRequest(value any) (bool, error) {
	id, hasID := Lookup(value, "id")
	method, isStr := AsString(Get(value, "method"))
	if !hasID || !isStr {
		return false, nil
	}
	if method != "session/request_permission" {
		return true, c.Write(map[string]any{
			"jsonrpc": "2.0", "id": id,
			"error": map[string]any{"code": -32601, "message": "Client method not supported"},
		}, fmt.Sprintf("Cannot reject %s request", c.Label))
	}
	var result map[string]any
	if c.SessionID != "" && !IsString(Pointer(value, "params", "sessionId"), c.SessionID) {
		result = map[string]any{"outcome": map[string]any{"outcome": "cancelled"}}
	} else {
		var err error
		if result, err = c.Permission(value); err != nil {
			return true, err
		}
	}
	return true, c.Write(map[string]any{"jsonrpc": "2.0", "id": id, "result": result},
		fmt.Sprintf("Failed to write %s ACP response", c.Label))
}

// WriteLog appends one JSON line to the run log.
func (c *Conn) WriteLog(value any) error {
	if _, err := io.WriteString(c.Log, Encode(value)+"\n"); err != nil {
		return fmt.Errorf("Cannot persist %s stream: %v", c.Label, err)
	}
	return nil
}

// Prompt sends the prompt to the session and reads the turn until the
// prompt's response, persisting every session/update of the session before
// it is emitted. A cancel sends session/cancel and gives the agent
// CancelGrace to acknowledge. The turn ends with Jean's result line in the
// run log. The prompt response, not any update, ends the turn. A turn has no
// time limit: one tool can stay silent for a long time (#1017). It fails only
// when the agent closes its output (the process stopped).
func (c *Conn) Prompt(prompt []any, resp *Response) error {
	sessionID := c.SessionID
	promptID, err := c.send("session/prompt", map[string]any{"sessionId": sessionID, "prompt": prompt})
	if err != nil {
		return err
	}
	cancelled := c.Reader.Cancelled.Cancelled
	var deadline time.Time // none until a cancel
	cancelSent := false
	for {
		if !cancelSent && cancelled() {
			notification := map[string]any{"jsonrpc": "2.0", "method": "session/cancel", "params": map[string]any{"sessionId": sessionID}}
			if err := c.Write(notification, fmt.Sprintf("Cannot cancel %s turn", c.Label)); err != nil {
				return err
			}
			cancelSent = true
			deadline = time.Now().Add(CancelGrace)
		}
		value, err := c.Reader.Next(deadline, false)
		if err != nil {
			return err
		}
		if value == nil {
			continue
		}
		if handled, err := c.handleReverseRequest(value); err != nil {
			return err
		} else if handled {
			continue
		}
		method, hasMethod := Lookup(value, "method")
		if IsString(method, "session/update") {
			if id, ok := AsString(Pointer(value, "params", "sessionId")); ok && id != sessionID {
				continue
			}
			if err := c.WriteLog(value); err != nil {
				return err
			}
			if item, ok := ParseStreamItem(value); ok {
				newTool := item.Kind == ItemToolStart && resp.Tool(item.ID) == nil
				resp.Apply(item)
				if !cancelled() {
					c.emit(resp, item, newTool)
				}
			}
		}
		if id, ok := AsInt64(Get(value, "id")); !ok || id != promptID || hasMethod {
			continue
		}
		if failure, ok := Lookup(value, "error"); ok {
			return fmt.Errorf("%s prompt failed: %s", c.Label, Encode(failure))
		}
		resp.Usage = UsageFromResult(value)
		resp.Cancelled = cancelled() || IsString(Pointer(value, "result", "stopReason"), "cancelled")
		var usage any
		if resp.Usage != nil {
			usage = resp.Usage
		}
		return c.WriteLog(map[string]any{"type": "result", "session_id": sessionID, "cancelled": resp.Cancelled, "usage": usage})
	}
}

func (c *Conn) emit(resp *Response, item StreamItem, newTool bool) {
	switch item.Kind {
	case ItemText:
		c.Events.Chunk(item.Text, "")
	case ItemThinking:
		c.Events.Thinking(item.Text)
	default:
		tool := resp.Tool(item.ID)
		if tool == nil {
			return
		}
		c.Events.ToolUse(item.ID, tool.Name, tool.Input, "")
		if newTool {
			c.Events.ToolBlock(item.ID)
		}
		if item.Terminal() {
			output := ""
			if tool.Output != nil {
				output = *tool.Output
			}
			isError := tool.IsError != nil && *tool.IsError
			c.Events.ToolResult(item.ID, output, &isError)
		}
	}
}
