package backend

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/core"
)

// isolateRegistry gives the test an empty backend registry and seams.
func isolateRegistry(t *testing.T) {
	t.Helper()
	registryMu.Lock()
	saved := backends
	backends = map[model.Backend]Backend{}
	registryMu.Unlock()
	seamsMu.Lock()
	savedQueue, savedSender, savedNamer := queue, sender, namer
	queue, sender, namer = nil, nil, nil
	seamsMu.Unlock()
	t.Cleanup(func() {
		registryMu.Lock()
		backends = saved
		registryMu.Unlock()
		seamsMu.Lock()
		queue, sender, namer = savedQueue, savedSender, savedNamer
		seamsMu.Unlock()
	})
}

// turnOnly runs turns and nothing else.
type turnOnly struct{ name string }

func (b turnOnly) Run(context.Context, *core.Runtime, *TurnRequest) (*TurnResult, error) {
	return &TurnResult{Content: b.name}, nil
}

// oneShotBackend also answers one-shots, naming itself in the reply.
type oneShotBackend struct {
	turnOnly
	got *OneShotRequest
}

func (b oneShotBackend) OneShot(_ context.Context, _ *core.Runtime, req OneShotRequest) (string, error) {
	*b.got = req
	return b.name + ":" + req.Prompt, nil
}

func TestLookupReturnsTheRegisteredBackend(t *testing.T) {
	isolateRegistry(t)
	Register(model.BackendPi, turnOnly{"pi"})
	impl, err := Lookup(model.BackendPi)
	if err != nil {
		t.Fatal(err)
	}
	result, err := impl.Run(context.Background(), nil, &TurnRequest{})
	if err != nil || result.Content != "pi" {
		t.Fatalf("Run = %+v, %v", result, err)
	}
}

func TestUnregisteredBackendReportsNotInstalledError(t *testing.T) {
	isolateRegistry(t)
	cases := map[model.Backend]string{
		model.BackendClaude:      "Claude CLI not installed",
		model.BackendCodex:       "Codex CLI not installed",
		model.BackendPi:          "PI CLI not installed",
		model.BackendKimi:        "Kimi Code CLI not installed",
		model.BackendMuse:        "Muse Code CLI not installed",
		model.BackendCommandcode: "Command Code CLI not found. Install it with `npm install -g command-code`.",
	}
	for b, want := range cases {
		_, err := Lookup(b)
		var unavailable *UnavailableError
		if !errors.As(err, &unavailable) || unavailable.Backend != b {
			t.Fatalf("%s: err = %v", b, err)
		}
		if err.Error() != want {
			t.Errorf("%s: %q, want %q", b, err, want)
		}
	}
	for _, b := range model.Backends {
		if _, ok := unavailableMessages[b]; !ok {
			t.Errorf("no not-installed message for %s", b)
		}
	}
}

func TestRegisteringABackendTwicePanics(t *testing.T) {
	isolateRegistry(t)
	Register(model.BackendGrok, turnOnly{"grok"})
	defer func() {
		if recover() == nil {
			t.Fatal("second Register did not panic")
		}
	}()
	Register(model.BackendGrok, turnOnly{"grok again"})
}

func TestCapabilityDistinguishesMissingFromUnsupported(t *testing.T) {
	isolateRegistry(t)
	var got OneShotRequest
	Register(model.BackendCursor, turnOnly{"cursor"})
	Register(model.BackendCodex, oneShotBackend{turnOnly{"codex"}, &got})

	if _, err := Capability[Steerer](model.BackendCursor); !isUnsupported(err) {
		t.Errorf("cursor Steerer err = %v, want UnsupportedError", err)
	}
	if _, err := Capability[Steerer](model.BackendOpencode); !isUnavailable(err) {
		t.Errorf("opencode Steerer err = %v, want UnavailableError", err)
	}
	if shot, err := Capability[OneShotter](model.BackendCodex); err != nil || shot == nil {
		t.Errorf("codex OneShotter = %v, %v", shot, err)
	}
	_, err := Capability[Steerer](model.BackendCursor)
	if err == nil || err.Error() != "cursor backend does not support backend.Steerer" {
		t.Errorf("unsupported message = %v", err)
	}
}

func isUnsupported(err error) bool {
	var e *UnsupportedError
	return errors.As(err, &e)
}

func isUnavailable(err error) bool {
	var e *UnavailableError
	return errors.As(err, &e)
}

func TestRunOneShotUsesTheBackendOrFallsBackToClaude(t *testing.T) {
	isolateRegistry(t)
	var claudeGot, codexGot OneShotRequest
	Register(model.BackendClaude, oneShotBackend{turnOnly{"claude"}, &claudeGot})
	Register(model.BackendCodex, oneShotBackend{turnOnly{"codex"}, &codexGot})
	Register(model.BackendDevin, turnOnly{"devin"})
	ctx := context.Background()
	rt := newRuntimeWithPrefs(t, "")

	out, err := RunOneShot(ctx, rt, model.BackendCodex, OneShotRequest{Prompt: "p", JSONSchema: "{}"})
	if err != nil || out != "codex:p" || codexGot.JSONSchema != "{}" {
		t.Fatalf("codex one-shot = %q, %v, %+v", out, err, codexGot)
	}
	// Devin has no one-shot path: Claude answers.
	out, err = RunOneShot(ctx, rt, model.BackendDevin, OneShotRequest{Prompt: "q"})
	if err != nil || out != "claude:q" {
		t.Fatalf("devin one-shot = %q, %v", out, err)
	}
	// An unregistered backend is an error, not a silent Claude run.
	if _, err := RunOneShot(ctx, rt, model.BackendKimi, OneShotRequest{}); !isUnavailable(err) {
		t.Fatalf("kimi one-shot err = %v", err)
	}
}

func TestRunOneShotWithoutClaudeReportsClaudeMissing(t *testing.T) {
	isolateRegistry(t)
	Register(model.BackendDevin, turnOnly{"devin"})
	_, err := RunOneShot(context.Background(), newRuntimeWithPrefs(t, ""), model.BackendDevin, OneShotRequest{})
	if err == nil || err.Error() != "Claude CLI not installed" {
		t.Fatalf("err = %v", err)
	}
}

func TestRunOneShotRefusesADisabledBackend(t *testing.T) {
	isolateRegistry(t)
	var claudeGot, codexGot OneShotRequest
	Register(model.BackendClaude, oneShotBackend{turnOnly{"claude"}, &claudeGot})
	Register(model.BackendCodex, oneShotBackend{turnOnly{"codex"}, &codexGot})
	Register(model.BackendDevin, turnOnly{"devin"})
	ctx := context.Background()
	isDisabled := func(err error, want model.Backend) bool {
		var e *DisabledError
		return errors.As(err, &e) && e.Backend == want
	}

	rt := newRuntimeWithPrefs(t, `{"disabled_backends":["codex"]}`)
	if _, err := RunOneShot(ctx, rt, model.BackendCodex, OneShotRequest{Prompt: "p"}); !isDisabled(err, model.BackendCodex) {
		t.Fatalf("disabled codex one-shot err = %v", err)
	}
	if codexGot.Prompt != "" {
		t.Fatalf("disabled codex ran: %+v", codexGot)
	}
	if out, err := RunOneShot(ctx, rt, model.BackendClaude, OneShotRequest{Prompt: "q"}); err != nil || out != "claude:q" {
		t.Fatalf("enabled claude one-shot = %q, %v", out, err)
	}

	// The Claude fallback is refused too when Claude is the disabled one.
	rt = newRuntimeWithPrefs(t, `{"disabled_backends":["claude"]}`)
	if _, err := RunOneShot(ctx, rt, model.BackendDevin, OneShotRequest{}); !isDisabled(err, model.BackendClaude) {
		t.Fatalf("devin fallback to disabled claude err = %v", err)
	}
}

func newRuntimeWithPrefs(t *testing.T, prefs string) *core.Runtime {
	t.Helper()
	rt, err := core.NewRuntime(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	if prefs != "" {
		if err := os.WriteFile(filepath.Join(rt.DataDir, "preferences.json"), []byte(prefs), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return rt
}

func TestResolveMagicPromptBackendPriority(t *testing.T) {
	codexDefault := newRuntimeWithPrefs(t, `{"default_backend":"codex"}`)
	devinDefault := newRuntimeWithPrefs(t, `{"default_backend":"devin"}`)
	kiroDefault := newRuntimeWithPrefs(t, `{"default_backend":"kiro"}`)
	noPrefs := newRuntimeWithPrefs(t, "")
	cases := []struct {
		name  string
		rt    *core.Runtime
		magic string
		want  model.Backend
	}{
		{"per-operation backend wins", codexDefault, "kimi", model.BackendKimi},
		{"per-operation devin is claude", codexDefault, "devin", model.BackendClaude},
		{"per-operation claude", codexDefault, "claude", model.BackendClaude},
		{"empty falls to global default", codexDefault, "", model.BackendCodex},
		{"unknown falls to global default", codexDefault, "gemini", model.BackendCodex},
		{"names are exact", codexDefault, "Kimi", model.BackendCodex},
		{"global devin default is claude", devinDefault, "", model.BackendClaude},
		{"per-operation kiro is claude", codexDefault, "kiro", model.BackendClaude},
		{"global kiro default is claude", kiroDefault, "", model.BackendClaude},
		{"no preferences is claude", noPrefs, "", model.BackendClaude},
	}
	for _, c := range cases {
		if got := ResolveMagicPromptBackend(c.rt, c.magic, nil); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}

type recordingQueue struct {
	steers []string
	drains []string
}

func (q *recordingQueue) TriggerQueueSteer(_ *core.Runtime, b model.Backend, worktreeID, worktreePath, sessionID string) {
	q.steers = append(q.steers, b.String()+"|"+worktreeID+"|"+worktreePath+"|"+sessionID)
}

func (q *recordingQueue) ScheduleWakeup(_ *core.Runtime, _, _, _ string, input json.RawMessage) error {
	return errors.New(string(input))
}

func (q *recordingQueue) DrainQueue(_ *core.Runtime, _, _, sessionID string) {
	q.drains = append(q.drains, sessionID)
}

func (q *recordingQueue) ReportRunEnd(*core.Runtime, string, *string) {}

func TestSeamsWithoutOwnerDegradeAndWithOwnerForward(t *testing.T) {
	isolateRegistry(t)
	ctx := context.Background()

	// Before the owners install them.
	if _, err := Send(ctx, nil, SendRequest{SessionID: "s"}); !errors.Is(err, ErrNoSender) {
		t.Fatalf("Send err = %v", err)
	}
	if err := QueueService().ScheduleWakeup(nil, "s", "w", "t", nil); !errors.Is(err, ErrNoQueue) {
		t.Fatalf("ScheduleWakeup err = %v", err)
	}
	QueueService().TriggerQueueSteer(nil, model.BackendCodex, "w", "", "s")
	QueueService().DrainQueue(nil, "w", "/p", "s")
	QueueService().ReportRunEnd(nil, "s", nil)
	SpawnNaming(nil, NamingRequest{SessionID: "s"})

	q := &recordingQueue{}
	SetQueue(q)
	var named NamingRequest
	SetNamer(func(_ *core.Runtime, req NamingRequest) { named = req })
	SetSender(func(_ context.Context, _ *core.Runtime, req SendRequest) (model.ChatMessage, error) {
		if req.FromQueueDrain {
			return model.ChatMessage{}, &SendError{Message: "busy", UserTurn: model.TurnNotAccepted, Busy: true}
		}
		return model.ChatMessage{ID: "m-" + req.SessionID}, nil
	})

	QueueService().TriggerQueueSteer(nil, model.BackendOpencode, "w", "/p", "s")
	QueueService().DrainQueue(nil, "w", "/p", "s2")
	if len(q.steers) != 1 || q.steers[0] != "opencode|w|/p|s" || len(q.drains) != 1 || q.drains[0] != "s2" {
		t.Fatalf("queue calls = %+v", q)
	}
	if err := QueueService().ScheduleWakeup(nil, "s", "w", "t", json.RawMessage(`{"delaySeconds":60}`)); err == nil || err.Error() != `{"delaySeconds":60}` {
		t.Fatalf("ScheduleWakeup did not reach the queue: %v", err)
	}
	SpawnNaming(nil, NamingRequest{SessionID: "s", GenerateSessionName: true})
	if named.SessionID != "s" || !named.GenerateSessionName {
		t.Fatalf("named = %+v", named)
	}
	msg, err := Send(ctx, nil, SendRequest{SessionID: "s"})
	if err != nil || msg.ID != "m-s" {
		t.Fatalf("Send = %+v, %v", msg, err)
	}
	_, err = Send(ctx, nil, SendRequest{SessionID: "s", FromQueueDrain: true})
	var sendErr *SendError
	if !errors.As(err, &sendErr) || !sendErr.Busy || err.Error() != "busy" {
		t.Fatalf("drain send err = %v", err)
	}
}
