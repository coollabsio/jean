package opencode

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/opencodeserver"
)

// v1ResetForTest isolates the shared SSE state of a test: it clears it now
// and, at cleanup, drops every subscriber and waits for the listeners to end.
func v1ResetForTest(t *testing.T) {
	t.Helper()
	clear := func() {
		v1sse.mu.Lock()
		v1sse.subscribers = map[string]v1SubscriberEntry{}
		v1sse.parents = map[string]string{}
		v1sse.dirs = map[string]string{}
		v1sse.mu.Unlock()
	}
	clear()
	t.Cleanup(func() {
		clear()
		v1sse.wg.Wait()
		v1sse.mu.Lock()
		v1sse.listeners = map[string]*v1ListenerState{}
		v1sse.mu.Unlock()
	})
}

// v1Request is a request the fake server received.
type v1Request struct {
	Method string
	Path   string
	// RawPath is the path as sent, still escaped.
	RawPath string
	Dir     string
	Body    map[string]any
}

// v1Fake is a fake OpenCode 1.x server. Handlers run per "METHOD /path";
// GET /event streams what the test pushes with send.
type v1Fake struct {
	t        *testing.T
	srv      *httptest.Server
	mu       sync.Mutex
	requests []v1Request
	handlers map[string]http.HandlerFunc
	events   chan string
	// eventStatus, when set, makes GET /event answer with it.
	eventStatus int
}

func newV1Fake(t *testing.T) *v1Fake {
	t.Helper()
	f := &v1Fake{t: t, handlers: map[string]http.HandlerFunc{}, events: make(chan string, 64)}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	v1ResetForTest(t)
	return f
}

func (f *v1Fake) server() opencodeserver.Server {
	return opencodeserver.Server{URL: f.srv.URL, API: opencodeserver.APIV1}
}

// handle sets the handler of "METHOD /path".
func (f *v1Fake) handle(route string, h http.HandlerFunc) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.handlers[route] = h
}

// json answers route with a fixed status and JSON body.
func (f *v1Fake) json(route string, status int, body string) {
	f.handle(route, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		io.WriteString(w, body)
	})
}

// send pushes one SSE event (the data line) to the stream.
func (f *v1Fake) send(data string) { f.events <- "data: " + data + "\n\n" }

// sendRaw writes raw bytes to the stream and flushes them.
func (f *v1Fake) sendRaw(raw string) { f.events <- raw }

func (f *v1Fake) serve(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if data, _ := io.ReadAll(r.Body); len(data) > 0 {
		if err := json.Unmarshal(data, &body); err != nil {
			f.t.Errorf("%s %s: bad JSON body %q", r.Method, r.URL.Path, data)
		}
	}
	route := r.Method + " " + r.URL.Path
	f.mu.Lock()
	if r.URL.Path != "/event" {
		f.requests = append(f.requests, v1Request{Method: r.Method, Path: r.URL.Path, RawPath: r.URL.EscapedPath(), Dir: r.URL.Query().Get("directory"), Body: body})
	}
	h, ok := f.handlers[route]
	eventStatus := f.eventStatus
	f.mu.Unlock()

	if route == "GET /event" && !ok {
		if eventStatus != 0 {
			w.WriteHeader(eventStatus)
			return
		}
		f.stream(w, r)
		return
	}
	if !ok {
		http.Error(w, "no handler for "+route, http.StatusNotFound)
		return
	}
	h(w, r)
}

func (f *v1Fake) stream(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	flusher := w.(http.Flusher)
	io.WriteString(w, "data: {\"type\":\"server.connected\",\"properties\":{}}\n\n")
	flusher.Flush()
	for {
		select {
		case raw := <-f.events:
			io.WriteString(w, raw)
			flusher.Flush()
		case <-r.Context().Done():
			return
		}
	}
}

// recorded returns the requests to path, in order.
func (f *v1Fake) recorded(method, path string) []v1Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []v1Request
	for _, r := range f.requests {
		if r.Method == method && r.Path == path {
			out = append(out, r)
		}
	}
	return out
}

// waitFor polls cond for up to 5s.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// v1TestSubscriber registers a subscriber for an OpenCode session with no
// listener.
func v1TestSubscriber(t *testing.T, opencodeSessionID, workingDir, jeanSessionID string) *v1Subscriber {
	t.Helper()
	rt, _ := newTestRuntime(t)
	return v1TestSubscriberOn(t, rt, opencodeSessionID, workingDir, jeanSessionID)
}
