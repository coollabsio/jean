package queue

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/preferences"
	"github.com/coollabsio/jean/internal/projects"
)

// env is a runtime with one worktree "wt" and an event recorder.
type env struct {
	t    *testing.T
	rt   *core.Runtime
	path string

	mu     sync.Mutex
	events []event
}

type event struct {
	name    string
	payload json.RawMessage
}

func newEnv(t *testing.T) *env {
	t.Helper()
	dir := t.TempDir()
	rt, err := core.NewRuntime(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	e := &env{t: t, rt: rt, path: dir}
	unsubscribe := rt.Subscribe(func(name string, payload json.RawMessage) {
		e.mu.Lock()
		e.events = append(e.events, event{name, append(json.RawMessage(nil), payload...)})
		e.mu.Unlock()
		activity.Add(1)
	})
	t.Cleanup(unsubscribe)
	must(t, projects.SaveProjectsData(rt, &projects.ProjectsData{
		Worktrees: []projects.Worktree{{ID: "wt", ProjectID: "project", Name: "base", Path: dir, Branch: "main", CreatedAt: 1}},
	}))
	// Background drains outlive a test that ends early: let them settle
	// before the temp dir goes.
	t.Cleanup(func() { waitIdle(t) })
	return e
}

// waitIdle waits until no drain loop runs.
func waitIdle(t *testing.T) {
	t.Helper()
	eventually(t, "drains to finish", func() bool {
		drains.Lock()
		defer drains.Unlock()
		return len(drains.running) == 0
	})
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// activity counts the events and sends the tests observe. It is the
// progress signal of eventually.
var activity atomic.Int64

// stallTimeout is how long eventually waits without any activity.
const stallTimeout = 5 * time.Second

// eventually waits for cond. It fails when nothing happened for
// stallTimeout, not after a fixed time: every queue change is a synced
// metadata write, so the time a drain takes depends on the disk, and a
// loaded CI disk is slow. A drain that is stuck stops emitting, and that is
// what the timeout detects.
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	seen := activity.Load()
	deadline := time.Now().Add(stallTimeout)
	for !cond() {
		if now := activity.Load(); now != seen {
			seen = now
			deadline = time.Now().Add(stallTimeout)
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// session saves a session's metadata; f adjusts it first.
func (e *env) session(id string, f func(m *model.SessionMetadata)) {
	e.t.Helper()
	m := model.NewSessionMetadata(id, "wt", "Session "+id, 0)
	if f != nil {
		f(&m)
	}
	must(e.t, store.SaveMetadata(e.rt, &m))
}

func (e *env) metadata(id string) *model.SessionMetadata {
	e.t.Helper()
	m, err := store.LoadMetadata(e.rt, id)
	if err != nil || m == nil {
		e.t.Fatalf("load %s: %v", id, err)
	}
	return m
}

// queueIDs lists the ids of the session's queued messages.
func (e *env) queueIDs(sessionID string) []string {
	e.t.Helper()
	var ids []string
	for _, v := range e.metadata(sessionID).QueuedMessages {
		id, _ := queuedID(v)
		ids = append(ids, id)
	}
	return ids
}

func (e *env) named(name string) []json.RawMessage {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []json.RawMessage
	for _, ev := range e.events {
		if ev.name == name {
			out = append(out, ev.payload)
		}
	}
	return out
}

// call dispatches a command as a client.
func (e *env) call(client, name, args string) (json.RawMessage, error) {
	ctx := core.WithClient(context.Background(), core.ClientID(client))
	return core.Dispatch(ctx, e.rt, name, json.RawMessage(args))
}

func (e *env) mustCall(client, name, args string) json.RawMessage {
	e.t.Helper()
	out, err := e.call(client, name, args)
	if err != nil {
		e.t.Fatalf("%s: %v", name, err)
	}
	return out
}

func (e *env) setPrefs(f func(p *preferences.AppPreferences)) {
	e.t.Helper()
	p, err := preferences.Read(e.rt)
	must(e.t, err)
	f(&p)
	must(e.t, preferences.Save(context.Background(), e.rt, p))
}

func msg(t *testing.T, fields string) model.Value {
	t.Helper()
	v, err := model.RawValue([]byte(fields))
	must(t, err)
	return v
}

func args(sessionID string, extra ...string) string {
	parts := append([]string{`"worktreeId":"wt"`, `"worktreePath":"/tmp/wt"`, fmt.Sprintf(`"sessionId":%q`, sessionID)}, extra...)
	return "{" + strings.Join(parts, ",") + "}"
}

// fakeSender replaces send_chat_message.
type fakeSender struct {
	mu       sync.Mutex
	requests []backend.SendRequest
	active   int
	maxSeen  int
	// result decides each send; nil succeeds.
	result func(req backend.SendRequest) error
}

var sender = &fakeSender{}

func (f *fakeSender) send(_ context.Context, _ *core.Runtime, req backend.SendRequest) (model.ChatMessage, error) {
	f.mu.Lock()
	f.active++
	f.maxSeen = max(f.maxSeen, f.active)
	f.requests = append(f.requests, req)
	result := f.result
	f.mu.Unlock()
	activity.Add(1)
	time.Sleep(time.Millisecond)
	var err error
	if result != nil {
		err = result(req)
	}
	f.mu.Lock()
	f.active--
	f.mu.Unlock()
	return model.ChatMessage{}, err
}

// reset installs the fake with a result function.
func (f *fakeSender) reset(t *testing.T, result func(req backend.SendRequest) error) {
	f.mu.Lock()
	f.requests, f.active, f.maxSeen, f.result = nil, 0, 0, result
	f.mu.Unlock()
	backend.SetSender(f.send)
	// Cleanups run last-in first-out, and this one runs before newEnv's: a
	// drain that is still running must keep its sender until it ends.
	t.Cleanup(func() {
		defer backend.SetSender(nil)
		waitIdle(t)
	})
}

func (f *fakeSender) sent() []backend.SendRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]backend.SendRequest(nil), f.requests...)
}

// fakeSteerer is every steerable backend; tests register it once.
type fakeSteerer struct {
	mu     sync.Mutex
	steers []steered
	fail   error
}

type steered struct {
	backend model.Backend
	req     backend.SteerRequest
}

type steerBackend struct {
	b model.Backend
	f *fakeSteerer
}

func (steerBackend) Run(context.Context, *core.Runtime, *backend.TurnRequest) (*backend.TurnResult, error) {
	return nil, fmt.Errorf("not a real backend")
}

func (s steerBackend) Steer(_ context.Context, _ *core.Runtime, req backend.SteerRequest) error {
	s.f.mu.Lock()
	defer s.f.mu.Unlock()
	if s.f.fail != nil {
		return s.f.fail
	}
	s.f.steers = append(s.f.steers, steered{s.b, req})
	return nil
}

var steerer = &fakeSteerer{}

func init() {
	for _, b := range steerableBackends {
		backend.Register(b, steerBackend{b, steerer})
	}
}

func (f *fakeSteerer) reset(fail error) {
	f.mu.Lock()
	f.steers, f.fail = nil, fail
	f.mu.Unlock()
}

func (f *fakeSteerer) got() []steered {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]steered(nil), f.steers...)
}
