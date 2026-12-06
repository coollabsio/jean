// Package server manages the shared `codex app-server` process and its
// JSON-RPC 2.0 connection. Rust: chat/codex_server.rs.
//
// The exported functions are the API the rest of the Codex backend uses.
//
// JSON values are decoded trees (see internal/chat/codex/internal/jv):
// map[string]any, []any, string, bool, json.Number, nil. Params passed in may
// be any value that encodes to JSON (trees, structs, nil for null).
package server

import "errors"

// EventKind tells the four ServerEvent variants apart.
type EventKind int

const (
	// Notification is a JSON-RPC notification (method + params, no id).
	Notification EventKind = iota
	// ServerRequest is a JSON-RPC request from the server that needs a
	// response (approvals, auth refresh, user input): ID, Method, Params.
	ServerRequest
	// Reconnected: the detached transport was restored. Snapshot is the
	// thread/resume response, so the consumer can backfill missed events.
	Reconnected
	// ServerDied: the server process died or the connection to a detached
	// server was lost.
	ServerDied
)

// Event is one message routed to a session. Rust: ServerEvent.
type Event struct {
	Kind     EventKind
	ID       uint64 // ServerRequest
	Method   string // Notification, ServerRequest
	Params   any    // Notification, ServerRequest
	Snapshot any    // Reconnected
}

// ErrTimeout is returned by Mailbox.RecvTimeout when no event arrived in time
// (Rust RecvTimeoutError::Timeout).
var ErrTimeout = errors.New("codex event receive timed out")

// ErrClosed is returned once the mailbox is closed and drained (Rust
// RecvTimeoutError::Disconnected / RecvError: every sender dropped).
var ErrClosed = errors.New("codex event channel disconnected")

// SessionContext is registered for a thread while a turn is active. Rust:
// SessionContext (event_tx is the mailbox).
type SessionContext struct {
	SessionID  string
	WorktreeID string
	Events     *Mailbox
}
