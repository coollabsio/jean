package terminal

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/core"
)

// events records every event the runtime emits.
type events struct {
	mu   sync.Mutex
	list []recorded
}

type recorded struct {
	name    string
	payload json.RawMessage
}

func newRuntime(t *testing.T) (*core.Runtime, *events) {
	t.Helper()
	rt, err := core.NewRuntime(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	ev := &events{}
	unsubscribe := rt.Subscribe(func(name string, payload json.RawMessage) {
		ev.mu.Lock()
		ev.list = append(ev.list, recorded{name, payload})
		ev.mu.Unlock()
	})
	t.Cleanup(unsubscribe)
	return rt, ev
}

// output is the terminal:output data for id, concatenated.
func (e *events) output(id string) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	var b strings.Builder
	for _, r := range e.list {
		var p outputEvent
		if r.name == "terminal:output" && json.Unmarshal(r.payload, &p) == nil && p.TerminalID == id {
			b.WriteString(p.Data)
		}
	}
	return b.String()
}

func (e *events) find(name, id string) (json.RawMessage, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, r := range e.list {
		var p struct {
			TerminalID string `json:"terminal_id"`
		}
		if r.name == name && json.Unmarshal(r.payload, &p) == nil && p.TerminalID == id {
			return r.payload, true
		}
	}
	return nil, false
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func dispatch(t *testing.T, rt *core.Runtime, name string, args any) (json.RawMessage, error) {
	t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	return core.Dispatch(context.Background(), rt, name, raw)
}

func mustDispatch(t *testing.T, rt *core.Runtime, name string, args any) string {
	t.Helper()
	out, err := dispatch(t, rt, name, args)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return string(out)
}

func (e *events) count(name string) int {
	e.mu.Lock()
	defer e.mu.Unlock()
	n := 0
	for _, r := range e.list {
		if r.name == name {
			n++
		}
	}
	return n
}

func (e *events) names() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []string
	for _, r := range e.list {
		out = append(out, r.name)
	}
	return out
}
