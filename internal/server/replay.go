package server

import (
	"encoding/json"
	"sync"
	"sync/atomic"
)

// Replay buffers. Every broadcast event carries a process-wide seq. Chat events are kept per
// session for /api/init, terminal events per terminal for terminal_replay.
const (
	sessionBufferCap        = 2000
	terminalBufferMaxEvents = 12000
	terminalBufferMaxBytes  = 3 * 1024 * 1024
	initReplayEventCap      = 200
	// Runs per session in /api/init. Older runs load when the user scrolls
	// up, as in the client (INITIAL_SESSION_RUN_LIMIT).
	initMessageWindow uint32 = 1
)

// eventSeq starts at 1; clients send 0 for "all".
var eventSeq atomic.Uint64

func nextSeq() uint64 { return eventSeq.Add(1) }

var replayableChatEvents = map[string]bool{
	"chat:sending":                         true,
	"chat:chunk":                           true,
	"chat:tool_use":                        true,
	"chat:tool_block":                      true,
	"chat:tool_result":                     true,
	"chat:thinking":                        true,
	"chat:permission_denied":               true,
	"chat:codex_command_approval_request":  true,
	"chat:devin_permission_resolved":       true,
	"chat:codex_permission_request":        true,
	"chat:opencode_permission_request":     true,
	"chat:opencode_permission_replied":     true,
	"chat:codex_user_input_request":        true,
	"chat:codex_mcp_elicitation_request":   true,
	"chat:codex_dynamic_tool_call_request": true,
	"chat:done":                            true,
	"chat:cancelled":                       true,
	"chat:error":                           true,
	"chat:backend_retry":                   true,
}

type bufferedEvent struct {
	seq  uint64
	json []byte
}

type terminalBuffer struct {
	events []bufferedEvent
	bytes  int
}

func (b *terminalBuffer) push(ev bufferedEvent) {
	n := len(ev.json)
	// One event over the budget cannot be kept; drop the buffer rather than
	// grow past it. Live clients still get the event.
	if n > terminalBufferMaxBytes {
		b.events, b.bytes = nil, 0
		return
	}
	drop := 0
	for drop < len(b.events) && (len(b.events)-drop >= terminalBufferMaxEvents || b.bytes+n > terminalBufferMaxBytes) {
		b.bytes -= len(b.events[drop].json)
		drop++
	}
	b.events = append(b.events[drop:], ev)
	b.bytes += n
}

type replayBuffers struct {
	mu        sync.Mutex
	sessions  map[string][]bufferedEvent
	terminals map[string]*terminalBuffer
}

func newReplayBuffers() *replayBuffers {
	return &replayBuffers{sessions: map[string][]bufferedEvent{}, terminals: map[string]*terminalBuffer{}}
}

type replayKeys struct {
	SessionID  *string `json:"session_id"`
	TerminalID *string `json:"terminal_id"`
}

// record buffers one serialized event envelope when its kind is replayable.
func (r *replayBuffers) record(event string, payload json.RawMessage, ev bufferedEvent) {
	chat := replayableChatEvents[event]
	terminal := event == "terminal:output" || event == "terminal:started"
	sessionCleanup := event == "chat:done" || event == "chat:cancelled"
	terminalCleanup := event == "terminal:stopped"
	if !chat && !terminal && !terminalCleanup {
		return
	}
	var keys replayKeys
	if json.Unmarshal(payload, &keys) != nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if sid := keys.SessionID; sid != nil {
		switch {
		case sessionCleanup:
			delete(r.sessions, *sid)
		case chat:
			buf := r.sessions[*sid]
			if len(buf) >= sessionBufferCap {
				buf = buf[1:]
			}
			r.sessions[*sid] = append(buf, ev)
		}
	}
	if tid := keys.TerminalID; tid != nil {
		switch {
		case terminal:
			b := r.terminals[*tid]
			if b == nil {
				b = &terminalBuffer{}
				r.terminals[*tid] = b
			}
			b.push(ev)
		case terminalCleanup:
			delete(r.terminals, *tid)
		}
	}
}

func after(events []bufferedEvent, seq uint64) []bufferedEvent {
	var out []bufferedEvent
	for _, ev := range events {
		if ev.seq > seq {
			out = append(out, ev)
		}
	}
	return out
}

// sessionEvents returns buffered chat events for a session after seq.
func (r *replayBuffers) sessionEvents(sessionID string, seq uint64) []bufferedEvent {
	r.mu.Lock()
	defer r.mu.Unlock()
	return after(r.sessions[sessionID], seq)
}

// terminalEvents returns buffered terminal events after seq.
func (r *replayBuffers) terminalEvents(terminalID string, seq uint64) []bufferedEvent {
	r.mu.Lock()
	defer r.mu.Unlock()
	if b := r.terminals[terminalID]; b != nil {
		return after(b.events, seq)
	}
	return nil
}
