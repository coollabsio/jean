package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"github.com/coollabsio/jean/internal/core"
)

// WebSocket wire format:
//
//	client → server  {"type":"invoke","id","command","args"}
//	server → client  {"type":"response","id","data"} | {"type":"error","id","error"}
//	                 {"type":"event","event","payload"}
//	                 {"type":"heartbeat","interval_ms","boot_id"}
const (
	pingInterval = 5 * time.Second
	pongTimeout  = 45 * time.Second
)

var (
	nextClientID atomic.Uint64
	bootID       = fmt.Sprintf("%x-%x", time.Now().UnixNano(), os.Getpid())
	resyncJSON   = []byte(`{"type":"event","event":"ws:resync","payload":{}}`)
)

// orderedCommands run one after another per connection, in the order the
// client sent them. Everything else runs concurrently.
var orderedCommands = map[string]bool{
	"terminal_write":                  true,
	"set_active_worktree_for_polling": true,
}

type wsClient struct {
	id core.ClientID
	// byToken: the client signed in with the access token, not a cookie.
	// A token rotation closes it.
	byToken bool
	events  chan []byte
	lagged  atomic.Bool
	cancel  context.CancelFunc
}

// clientMessage is an invoke ({"type":"invoke"} or the legacy untyped form)
// or {"type":"terminal_replay","terminal_id","last_seq"}.
type clientMessage struct {
	Type       string          `json:"type"`
	ID         *string         `json:"id"`
	Command    *string         `json:"command"`
	Args       json.RawMessage `json:"args"`
	TerminalID *string         `json:"terminal_id"`
	LastSeq    *uint64         `json:"last_seq"`
}

// parseError returns the error text for a malformed message.
func (m clientMessage) parseError() string {
	if m.Type == "terminal_replay" {
		if m.TerminalID == nil {
			return "missing field `terminal_id`"
		}
		return "missing field `last_seq`"
	}
	if m.ID == nil {
		return "missing field `id`"
	}
	return "missing field `command`"
}

var (
	disconnectMu    sync.Mutex
	disconnectHooks []func(core.ClientID)
)

// OnClientDisconnect registers fn to run when a WebSocket client goes away,
// after its queued ordered commands ran.
// Commands see their connection through core.ClientFrom(ctx).
func OnClientDisconnect(fn func(core.ClientID)) {
	disconnectMu.Lock()
	disconnectHooks = append(disconnectHooks, fn)
	disconnectMu.Unlock()
}

func runDisconnectHooks(id core.ClientID) {
	disconnectMu.Lock()
	hooks := append([]func(core.ClientID){}, disconnectHooks...)
	disconnectMu.Unlock()
	for _, fn := range hooks {
		fn(id)
	}
}

type invokeResponse struct {
	Type  string          `json:"type"`
	ID    string          `json:"id"`
	Data  json.RawMessage `json:"data,omitempty"`
	Error *string         `json:"error,omitempty"`
}

func responseJSON(id string, data json.RawMessage, err error) []byte {
	resp := invokeResponse{Type: "response", ID: id, Data: data}
	if err != nil {
		msg := err.Error()
		resp = invokeResponse{Type: "error", ID: id, Error: &msg}
	}
	out, _ := json.Marshal(resp)
	return out
}

func heartbeatJSON() []byte {
	out, _ := json.Marshal(map[string]any{
		"type":        "heartbeat",
		"interval_ms": pingInterval.Milliseconds(),
		"boot_id":     bootID,
	})
	return out
}

func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	// requireAuth already checked the token, or the cookie and its Origin.
	// permessage-deflate: browsers and the iOS web view ask for it on their
	// own. Session JSON compresses about 4.5x, which counts on a phone link.
	// Context takeover keeps a 32 KB window across messages, so the many
	// small, repetitive events compress too, for about 1.2 MB per connection.
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true,
		CompressionMode:    websocket.CompressionContextTakeover,
	})
	if err != nil {
		return
	}
	conn.SetReadLimit(64 << 20)

	ctx, cancel := context.WithCancel(context.Background())
	c := &wsClient{
		id:     core.ClientID(fmt.Sprintf("ws:%d", nextClientID.Add(1))),
		events: make(chan []byte, clientEventBuffer),
		cancel: cancel,
	}
	method, _ := r.Context().Value(authMethodKey{}).(authMethod)
	c.byToken = method == authToken
	s.hub.add(c)
	orderedDone := make(chan struct{})
	defer func() {
		s.hub.remove(c)
		cancel()
		conn.CloseNow()
		// Let a running ordered command (an active-worktree update) land
		// before the client is removed, or it would re-add the closed client.
		<-orderedDone
		runDisconnectHooks(c.id)
	}()

	responses := make(chan []byte, 256)
	replays := make(chan [][]byte, 16)
	ordered := make(chan clientMessage, 1024)
	var lastInbound atomic.Int64
	lastInbound.Store(time.Now().UnixNano())

	cmdCtx := core.WithClient(ctx, c.id)
	run := func(m clientMessage) {
		data, err := core.Dispatch(cmdCtx, s.rt, *m.Command, m.Args)
		select {
		case responses <- responseJSON(*m.ID, data, err):
		case <-ctx.Done():
		}
	}
	go func() {
		defer close(orderedDone)
		for {
			select {
			case m := <-ordered:
				run(m)
			case <-ctx.Done():
				return
			}
		}
	}()

	// Reader.
	go func() {
		defer cancel()
		for {
			_, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			lastInbound.Store(time.Now().UnixNano())
			var m clientMessage
			err = json.Unmarshal(data, &m)
			if err == nil && m.Type == "terminal_replay" && m.TerminalID != nil && m.LastSeq != nil {
				// Restore terminal output after a full page refresh.
				var batch [][]byte
				for _, ev := range s.hub.replay.terminalEvents(*m.TerminalID, *m.LastSeq) {
					batch = append(batch, ev.json)
				}
				if len(batch) > 0 {
					select {
					case replays <- batch:
					case <-ctx.Done():
						return
					}
				}
				continue
			}
			if err != nil || m.Type == "terminal_replay" || m.ID == nil || m.Command == nil {
				reason := m.parseError()
				if err != nil {
					reason = err.Error()
				}
				msg := "Invalid request: " + reason
				out, _ := json.Marshal(invokeResponse{Type: "error", ID: "unknown", Error: &msg})
				select {
				case responses <- out:
				case <-ctx.Done():
					return
				}
				continue
			}
			if orderedCommands[*m.Command] {
				select {
				case ordered <- m:
				case <-ctx.Done():
					return
				}
			} else {
				go run(m)
			}
		}
	}()

	// Writer: the only goroutine that writes to conn.
	write := func(msg []byte) error {
		wctx, wcancel := context.WithTimeout(ctx, 10*time.Second)
		defer wcancel()
		return conn.Write(wctx, websocket.MessageText, msg)
	}
	if write(heartbeatJSON()) != nil {
		return
	}
	ticker := time.NewTicker(pingInterval)
	defer ticker.Stop()
	for {
		if c.lagged.Swap(false) {
			log.Printf("WS client %s lagged; requesting resync", c.id)
			if write(resyncJSON) != nil {
				return
			}
		}
		select {
		case <-ctx.Done():
			conn.Close(websocket.StatusNormalClosure, "")
			return
		case msg := <-responses:
			if write(msg) != nil {
				return
			}
		case batch := <-replays:
			for _, msg := range batch {
				if write(msg) != nil {
					return
				}
			}
		case msg := <-c.events:
			if write(msg) != nil {
				return
			}
		case <-ticker.C:
			if time.Since(time.Unix(0, lastInbound.Load())) > pongTimeout {
				log.Printf("WS client %s idle > %v, dropping connection", c.id, pongTimeout)
				return
			}
			go func() {
				pctx, pcancel := context.WithTimeout(ctx, pongTimeout)
				defer pcancel()
				if conn.Ping(pctx) == nil {
					lastInbound.Store(time.Now().UnixNano())
				}
			}()
			if write(heartbeatJSON()) != nil {
				return
			}
		}
	}
}
