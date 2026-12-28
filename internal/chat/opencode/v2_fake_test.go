package opencode

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/opencodeserver"
)

// fakeV2 is an OpenCode 2.x server: the /api endpoints the client uses, with
// {data} / {_tag, message} bodies and the /api/event SSE stream.
type fakeV2 struct {
	t      *testing.T
	server *httptest.Server

	mu       sync.Mutex
	requests []string                    // "METHOD path"
	bodies   map[string][]map[string]any // "METHOD path" -> bodies
	streams  []chan string               // open /api/event streams
	history  []any                       // GET .../message
	inbox    []any                       // GET .../inbox
	perms    []any                       // GET .../permission
	models   []any                       // GET /api/model
	forms    []any                       // GET .../form and /api/form
	jobs     []any                       // GET /api/experimental/job
	idle     bool                        // POST .../wait answers at once
	status   map[string]int              // "METHOD path" -> error status
	onPrompt func(f *fakeV2, session, id string, body map[string]any)
	prompts  int
	nextID   int
	authBad  int
}

const fakeV2Password = "secret"

func newFakeV2(t *testing.T) *fakeV2 {
	t.Helper()
	f := &fakeV2{t: t, bodies: map[string][]map[string]any{}, status: map[string]int{}, idle: true,
		history: []any{}, inbox: []any{}, perms: []any{}, forms: []any{}, jobs: []any{}, models: []any{}}
	// A hung turn fails the test instead of the whole run.
	prevTurn, prevOneShot := v2TurnTimeout, v2OneShotTimeout
	v2TurnTimeout, v2OneShotTimeout = 10*time.Second, 10*time.Second
	t.Cleanup(func() { v2TurnTimeout, v2OneShotTimeout = prevTurn, prevOneShot })
	f.server = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(func() {
		f.mu.Lock()
		for _, s := range f.streams {
			close(s)
		}
		f.streams = nil
		f.mu.Unlock()
		f.server.Close()
	})
	return f
}

func (f *fakeV2) opencodeServer() opencodeserver.Server {
	return opencodeserver.Server{URL: f.server.URL, API: opencodeserver.APIV2, Password: fakeV2Password}
}

// emit sends events to every open stream.
func (f *fakeV2) emit(events ...map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, e := range events {
		data, _ := json.Marshal(e)
		for _, s := range f.streams {
			s <- "data: " + string(data) + "\n\n"
		}
	}
}

func (f *fakeV2) streamCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.streams)
}

func (f *fakeV2) waitStreams(n int) {
	deadline := time.Now().Add(5 * time.Second)
	for f.streamCount() < n {
		if time.Now().After(deadline) {
			f.t.Fatalf("no event stream connected")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (f *fakeV2) got(key string) []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.bodies[key]
}

func (f *fakeV2) saw(key string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, r := range f.requests {
		if r == key {
			return true
		}
	}
	return false
}

func ev(kind string, data map[string]any) map[string]any {
	return map[string]any{"type": kind, "location": map[string]any{"directory": "/repo"}, "data": data}
}

func writeData(w http.ResponseWriter, data any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
}

func (f *fakeV2) handle(w http.ResponseWriter, r *http.Request) {
	user, pass, ok := r.BasicAuth()
	if !ok || user != opencodeserver.Username || pass != fakeV2Password {
		f.mu.Lock()
		f.authBad++
		f.mu.Unlock()
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	key := r.Method + " " + r.URL.EscapedPath()
	var body map[string]any
	if data, _ := io.ReadAll(r.Body); len(data) > 0 {
		_ = json.Unmarshal(data, &body)
	}
	f.mu.Lock()
	f.requests = append(f.requests, key)
	f.bodies[key] = append(f.bodies[key], body)
	status := f.status[key]
	f.mu.Unlock()
	if status != 0 {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]any{"_tag": "SessionNotFoundError", "message": "Session not found"})
		return
	}

	path := r.URL.Path
	switch {
	case path == "/api/event":
		f.serveEvents(w, r)
	case path == "/api/experimental/job":
		writeData(w, f.jobs)
	case path == "/api/model":
		writeData(w, f.models)
	case r.Method == http.MethodPost && path == "/api/session":
		f.mu.Lock()
		f.nextID++
		id := fmt.Sprintf("ses_%d", f.nextID)
		f.mu.Unlock()
		writeData(w, map[string]any{"id": id})
	case r.Method == http.MethodPost && strings.HasSuffix(path, "/prompt"):
		session := strings.TrimSuffix(strings.TrimPrefix(path, "/api/session/"), "/prompt")
		f.mu.Lock()
		f.prompts++
		id := fmt.Sprintf("msg_p%d", f.prompts)
		onPrompt := f.onPrompt
		f.mu.Unlock()
		writeData(w, map[string]any{"id": id})
		if onPrompt != nil {
			go onPrompt(f, session, id, body)
		}
	case r.Method == http.MethodPost && strings.HasSuffix(path, "/interrupt"):
		session := strings.TrimSuffix(strings.TrimPrefix(path, "/api/session/"), "/interrupt")
		w.WriteHeader(http.StatusNoContent)
		events := []map[string]any{ev("session.execution.interrupted", map[string]any{"sessionID": session})}
		if session == "ses_child" {
			// The report of a stopped subagent wakes its parent.
			events = append(events, agentReport("ses_1", "ses_child", "cancelled", "Subagent cancelled")...)
		}
		go f.emit(events...)
	case r.Method == http.MethodGet && strings.HasSuffix(path, "/message"):
		f.mu.Lock()
		history := f.history
		f.mu.Unlock()
		writeData(w, history)
	case r.Method == http.MethodGet && strings.HasSuffix(path, "/inbox"):
		writeData(w, f.inbox)
	case r.Method == http.MethodGet && strings.HasSuffix(path, "/permission"):
		writeData(w, f.perms)
	case r.Method == http.MethodGet && (strings.HasSuffix(path, "/form") || path == "/api/form"):
		writeData(w, f.forms)
	case r.Method == http.MethodPost && strings.HasSuffix(path, "/wait"):
		if !f.idle {
			select {
			case <-r.Context().Done():
			case <-time.After(5 * time.Second):
			}
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (f *fakeV2) serveEvents(w http.ResponseWriter, r *http.Request) {
	stream := make(chan string, 64)
	f.mu.Lock()
	f.streams = append(f.streams, stream)
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		for i, s := range f.streams {
			if s == stream {
				f.streams = append(f.streams[:i], f.streams[i+1:]...)
				break
			}
		}
		f.mu.Unlock()
	}()
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	w.(http.Flusher).Flush()
	for {
		select {
		case <-r.Context().Done():
			return
		case chunk, ok := <-stream:
			if !ok {
				return
			}
			_, _ = io.WriteString(w, chunk)
			w.(http.Flusher).Flush()
		}
	}
}

// scriptTurn answers a prompt with a delivered prompt, the events, and an
// end event.
func scriptTurn(end string, events ...map[string]any) func(*fakeV2, string, string, map[string]any) {
	return func(f *fakeV2, session, id string, _ map[string]any) {
		all := []map[string]any{
			ev("session.execution.started", map[string]any{"sessionID": session}),
			ev("session.inbox.delivered", map[string]any{"sessionID": session, "inboxID": id}),
		}
		for _, e := range events {
			e["data"].(map[string]any)["sessionID"] = session
			all = append(all, e)
		}
		if end != "" {
			all = append(all, ev(end, map[string]any{"sessionID": session, "error": map[string]any{"message": "Insufficient balance"}}))
		}
		f.emit(all...)
	}
}

// agentLaunch is a subagent call that leaves child running in the background.
func agentLaunch(callID, child string) []map[string]any {
	return []map[string]any{
		ev("session.tool.input.started", map[string]any{"id": callID, "name": "subagent"}),
		ev("session.tool.called", map[string]any{"id": callID, "input": map[string]any{"agent": "explore", "description": "Audit", "prompt": "Audit it"}}),
		ev("session.tool.success", map[string]any{"id": callID,
			"content":  []any{map[string]any{"type": "text", "text": "The subagent is working in the background"}},
			"metadata": map[string]any{"sessionID": child, "status": "running"}}),
	}
}

// agentReport is the report of child reaching its parent, which starts a new
// execution (recorded from OpenCode 2.3.2).
func agentReport(parent, child, state, text string) []map[string]any {
	return []map[string]any{
		ev("session.inbox.enqueued", map[string]any{"sessionID": parent, "inboxID": "msg_r_" + child, "item": map[string]any{
			"type": "synthetic", "delivery": "steer", "payload": map[string]any{
				"text":     "<subagent sessionID=\"" + child + "\" state=\"" + state + "\" description=\"Audit\">\n" + text + "\n</subagent>",
				"metadata": map[string]any{"source": "subagent", "childID": child, "state": state},
			}}}),
		ev("session.execution.started", map[string]any{"sessionID": parent}),
		ev("session.inbox.delivered", map[string]any{"sessionID": parent, "inboxID": "msg_r_" + child}),
	}
}
