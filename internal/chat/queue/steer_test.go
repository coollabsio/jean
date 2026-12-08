package queue

import (
	"errors"
	"slices"
	"testing"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/preferences"
)

// liveSession has a Running run of b and a send claim, so the drain steers.
func (e *env) liveSession(id string, b model.Backend, queue ...model.Value) {
	e.t.Helper()
	e.session(id, func(m *model.SessionMetadata) { m.QueuedMessages = queue })
	w, err := store.StartRun(e.rt, store.StartRunArgs{SessionID: id, WorktreeID: "wt", SessionName: "S", UserMessageID: "u", UserMessage: "go", Backend: &b})
	must(e.t, err)
	e.t.Cleanup(func() { _ = w.Close() })
	claim, ok := registry.TryAcquireSendClaim(id)
	if !ok {
		e.t.Fatal("no send claim")
	}
	_ = claim
	e.t.Cleanup(func() { registry.ReleaseActiveSend(id) })
}

func enableAutoSteer(e *env) {
	e.setPrefs(func(p *preferences.AppPreferences) {
		p.CodexAutoSteerEnabled, p.OpencodeAutoSteerEnabled, p.ClaudeAutoSteerEnabled = true, true, true
		p.PiAutoSteerEnabled, p.GrokAutoSteerEnabled = true, true
	})
}

func TestDrainSteersPromptsQueuedForTheLiveBackendAndStopsAtTheFirstOther(t *testing.T) {
	e := newEnv(t)
	sender.reset(t, nil)
	steerer.reset(nil)
	enableAutoSteer(e)
	e.liveSession("oc", model.BackendOpencode,
		msg(t, `{"id":"a","message":"  steer one  ","backend":"opencode"}`),
		msg(t, `{"id":"b","message":"two","backend":"opencode","pendingFiles":[{"relativePath":"src/a.ts"}]}`),
		msg(t, `{"id":"c","message":"after the turn","backend":"claude"}`),
		msg(t, `{"id":"d","message":"never jumps the queue","backend":"opencode"}`),
	)

	backend.QueueService().DrainQueue(e.rt, "wt", "/repo", "oc")
	waitIdle(t)

	got := steerer.got()
	if len(got) != 2 || got[0].backend != model.BackendOpencode || got[0].req.Text != "steer one" ||
		got[1].req.Text != "two\n\n[File: src/a.ts - Use the Read tool to view this file]" ||
		got[0].req.WorktreePath != "/repo" || got[0].req.Queued != nil {
		t.Fatalf("steers = %+v", got)
	}
	if ids := e.queueIDs("oc"); !slices.Equal(ids, []string{"c", "d"}) {
		t.Fatalf("queue = %v", ids)
	}
	if len(sender.sent()) != 0 {
		t.Fatal("a live session got a new send")
	}
}

func TestFailedSteerPutsThePromptBack(t *testing.T) {
	e := newEnv(t)
	steerer.reset(errors.New("turn ended"))
	enableAutoSteer(e)
	e.liveSession("gk", model.BackendGrok, msg(t, `{"id":"a","message":"x","backend":"grok"}`))

	backend.QueueService().TriggerQueueSteer(e.rt, model.BackendGrok, "wt", "", "gk")
	eventually(t, "the requeue", func() bool { return len(e.named(eventQueueUpdated)) == 2 })
	if ids := e.queueIDs("gk"); !slices.Equal(ids, []string{"a"}) {
		t.Fatalf("queue = %v", ids)
	}
}

func TestSteerNeedsThePreferenceAndAStartedCodexTurn(t *testing.T) {
	e := newEnv(t)
	steerer.reset(nil)
	e.session("cx", func(m *model.SessionMetadata) {
		m.QueuedMessages = []model.Value{msg(t, `{"id":"a","message":"look","backend":"codex","pendingImages":[{"path":"/i.png"}]}`)}
	})

	steerDrain(e.rt, model.BackendCodex, "wt", "", "cx")
	enableAutoSteer(e)
	steerDrain(e.rt, model.BackendCodex, "wt", "", "cx") // no Codex turn
	registry.RegisterCodexTurn("cx", "thread", "")
	t.Cleanup(func() { registry.UnregisterCodexTurn("cx") })
	steerDrain(e.rt, model.BackendCodex, "wt", "", "cx") // turn not started
	if len(steerer.got()) != 0 {
		t.Fatal("steered too early")
	}

	registry.RegisterCodexTurn("cx", "thread", "turn-1")
	steerDrain(e.rt, model.BackendCodex, "wt", "", "cx")
	got := steerer.got()
	if len(got) != 1 || got[0].req.Text != "look\n\n[Image attached: /i.png - Use the Read tool to view this image]" ||
		string(got[0].req.Queued) != `{"backend":"codex","id":"a","message":"look","pendingImages":[{"path":"/i.png"}]}` {
		t.Fatalf("steers = %+v", got)
	}
}

func TestSteerCommandsCallTheBackend(t *testing.T) {
	e := newEnv(t)
	steerer.reset(nil)
	e.mustCall("native", "steer_claude_turn", `{"worktreeId":"wt","sessionId":"s","message":"hi"}`)
	e.mustCall("ws:1", "steer_opencode_turn", `{"worktreeId":"wt","worktreePath":"/p","sessionId":"s","message":"oc"}`)
	e.mustCall("native", "steer_codex_turn", `{"worktreeId":"wt","sessionId":"s","message":"ignored","queuedMessage":{"message":"q","pendingSkills":[{"path":"/s/SKILL.md"}]}}`)
	got := steerer.got()
	if len(got) != 3 || got[0].backend != model.BackendClaude || got[0].req.Text != "hi" ||
		got[1].req.WorktreePath != "/p" ||
		got[2].req.Text != "q\n\n[Skill: /s/SKILL.md - Read and use this skill to guide your response]" || got[2].req.Queued == nil {
		t.Fatalf("steers = %+v", got)
	}

	steerer.reset(errors.New("No running Pi run for session: s"))
	if _, err := e.call("native", "steer_pi_turn", `{"worktreeId":"wt","sessionId":"s","message":"x"}`); err == nil || err.Error() != "No running Pi run for session: s" {
		t.Fatalf("err = %v", err)
	}
}
