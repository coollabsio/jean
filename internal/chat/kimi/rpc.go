package kimi

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/coollabsio/jean/internal/chat/acp"
)

// rpcConn is the ACP JSON-RPC session with `kimi acp`, used both by the
// detached host and by the attached (Windows) path.
type rpcConn struct {
	stdin  io.Writer
	reader *bufio.Reader
	// mode is the Jean execution mode ("" = None) that answers permission
	// requests.
	mode string
	// scope is the approval surface for requests that need a human.
	scope  *acp.Scope
	nextID int64
}

func (c *rpcConn) write(value map[string]any, what string) error {
	line := jsonText(value) + "\n"
	if _, err := io.WriteString(c.stdin, line); err != nil {
		return fmt.Errorf("Failed to write Kimi ACP %s: %v", what, err)
	}
	return nil
}

func (c *rpcConn) sendRequest(id int64, method string, params any) error {
	return c.write(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}, "request")
}

func (c *rpcConn) sendResponse(id any, result any) error {
	return c.write(map[string]any{"jsonrpc": "2.0", "id": id, "result": result}, "response")
}

// readLine is BufRead::read_line: eof is true only when nothing was read.
func (c *rpcConn) readLine() (line string, eof bool, err error) {
	line, err = c.reader.ReadString('\n')
	if errors.Is(err, io.EOF) {
		return line, line == "", nil
	}
	return line, false, err
}

// handleReverseRequest answers session/request_permission from the agent.
// It reports false for any other line. Rust: handle_reverse_request.
func (c *rpcConn) handleReverseRequest(value any) (bool, error) {
	id, hasID := field(value, "id")
	if !hasID {
		return false, nil
	}
	method, ok := get(value, "method").(string)
	if !ok || method != "session/request_permission" {
		return false, nil
	}
	result, err := acp.Decide(c.scope, c.mode, get(value, "params"))
	if err != nil {
		return false, err
	}
	if err := c.sendResponse(id, result); err != nil {
		return false, err
	}
	return true, nil
}

// readResponse reads until the response to id, answering permission
// requests on the way. Rust: read_response.
func (c *rpcConn) readResponse(id int64) (any, error) {
	for {
		line, eof, err := c.readLine()
		if err != nil {
			return nil, fmt.Errorf("Failed to read Kimi ACP response: %v", err)
		}
		if eof {
			return nil, errors.New("Kimi ACP exited before responding")
		}
		value, ok := decodeLine(strings.TrimSpace(line))
		if !ok {
			continue
		}
		handled, err := c.handleReverseRequest(value)
		if err != nil {
			return nil, err
		}
		if handled {
			continue
		}
		if got, ok := asI64(get(value, "id")); ok && got == id {
			if errValue, present := field(value, "error"); present {
				return nil, fmt.Errorf("Kimi ACP request failed: %s", jsonText(errValue))
			}
			return value, nil
		}
	}
}

// call sends one request with the next id and waits for its response.
func (c *rpcConn) call(method string, params any) (any, error) {
	id := c.nextID
	c.nextID++
	if err := c.sendRequest(id, method, params); err != nil {
		return nil, err
	}
	return c.readResponse(id)
}

// openSession runs initialize, authenticate, session/new or session/resume
// and the config options, and returns the Kimi session id. existingSession
// "" starts a new session. Rust: the shared start of
// run_kimi_acp_host_from_args and execute_kimi_child.
func (c *rpcConn) openSession(cwd, existingSession, kimiModelName, effort string) (string, error) {
	initialize, err := c.call("initialize", map[string]any{"protocolVersion": 1, "clientCapabilities": map[string]any{}})
	if err != nil {
		return "", err
	}
	authMethod := "login"
	if methods, ok := get(get(initialize, "result"), "authMethods").([]any); ok && len(methods) > 0 {
		if id, ok := get(methods[0], "id").(string); ok {
			authMethod = id
		}
	}
	if _, err := c.call("authenticate", map[string]any{"methodId": authMethod, "_meta": map[string]any{"headless": true}}); err != nil {
		return "", errors.New("Kimi Code is not authenticated. Run `kimi login`.")
	}
	method, params := "session/new", map[string]any{"cwd": cwd, "mcpServers": []any{}}
	if existingSession != "" {
		method = "session/resume"
		params["sessionId"] = existingSession
	}
	sessionResponse, err := c.call(method, params)
	if err != nil {
		return "", err
	}
	sessionID, ok := get(get(sessionResponse, "result"), "sessionId").(string)
	if !ok {
		sessionID = existingSession
	}
	if sessionID == "" && !ok {
		return "", errors.New("Kimi ACP did not return a session id")
	}
	if err := c.configureSession(sessionID, kimiModelName, effort); err != nil {
		return "", err
	}
	return sessionID, nil
}

// configureSession sets mode, model, and thinking. Rust: configure_session.
func (c *rpcConn) configureSession(sessionID, modelName, effort string) error {
	configure := func(configID, value string) error {
		_, err := c.call("session/set_config_option", map[string]any{"sessionId": sessionID, "configId": configID, "value": value})
		return err
	}
	if err := configure("mode", kimiMode(c.mode)); err != nil {
		return err
	}
	if m := kimiModel(modelName); m != "" {
		if err := configure("model", m); err != nil {
			return err
		}
	}
	if thinking := kimiThinking(effort); thinking != "" {
		if err := configure("thinking", thinking); err != nil {
			return err
		}
	}
	return nil
}
