package opencode

import (
	"encoding/json"
	"sync"
	"testing"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/opencodeserver"
)

// recordedEvent is one event the runtime emitted.
type recordedEvent struct {
	Name    string
	Payload json.RawMessage
}

// eventLog records every emitted event.
type eventLog struct {
	mu     sync.Mutex
	events []recordedEvent
}

func (l *eventLog) all() []recordedEvent {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]recordedEvent(nil), l.events...)
}

// named returns the payloads of the events called name, in order.
func (l *eventLog) named(name string) []json.RawMessage {
	var out []json.RawMessage
	for _, e := range l.all() {
		if e.Name == name {
			out = append(out, e.Payload)
		}
	}
	return out
}

// newTestRuntime returns a runtime on a temp data dir that records events.
func newTestRuntime(t *testing.T) (*core.Runtime, *eventLog) {
	t.Helper()
	rt, err := core.NewRuntime(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	log := &eventLog{}
	off := rt.Subscribe(func(event string, payload json.RawMessage) {
		log.mu.Lock()
		log.events = append(log.events, recordedEvent{Name: event, Payload: append(json.RawMessage(nil), payload...)})
		log.mu.Unlock()
	})
	t.Cleanup(off)
	return rt, log
}

// useServer makes Acquire and Current return server for the test.
func useServer(t *testing.T, server opencodeserver.Server) {
	t.Helper()
	prev := servers.Load()
	servers.Store(&serverSeam{
		acquire: func(*core.Runtime) (opencodeserver.Server, error) { return server, nil },
		release: func(*core.Runtime) {},
		current: func() (opencodeserver.Server, bool) { return server, true },
	})
	t.Cleanup(func() { servers.Store(prev) })
}
