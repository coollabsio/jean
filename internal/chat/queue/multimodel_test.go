package queue

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/projects"
)

// Stand-ins for the internal/chat/sessions commands.
var sessionCalls struct {
	sync.Mutex
	log []string
}

func init() {
	record := func(name string) {
		core.Register(name, func(_ context.Context, rt *core.Runtime, raw json.RawMessage) (any, error) {
			sessionCalls.Lock()
			sessionCalls.log = append(sessionCalls.log, name+" "+string(raw))
			sessionCalls.Unlock()
			return nil, nil
		})
	}
	for _, name := range []string{"set_session_backend", "set_session_model", "set_session_provider", "set_session_effort_level", "set_session_thinking_level"} {
		record(name)
	}
	core.Register("get_sessions", func(_ context.Context, rt *core.Runtime, raw json.RawMessage) (any, error) {
		var a struct{ WorktreeID string }
		_ = json.Unmarshal(raw, &a)
		return store.LoadSessions(rt, a.WorktreeID)
	})
	core.Register("create_session", func(_ context.Context, rt *core.Runtime, raw json.RawMessage) (any, error) {
		var a struct{ WorktreeID, Backend string }
		_ = json.Unmarshal(raw, &a)
		session := model.NewSession("Session 1", 0, model.ParseBackend(a.Backend))
		err := store.WithSessionsMut(rt, a.WorktreeID, func(s *model.WorktreeSessions) error {
			s.Sessions = append(s.Sessions, session)
			return nil
		})
		return session, err
	})
}

func TestSendPromptToNewWorktreeQueuesThePromptWithTheTargetSettings(t *testing.T) {
	e := newEnv(t)
	sender.reset(t, nil)
	sessionCalls.Lock()
	sessionCalls.log = nil
	sessionCalls.Unlock()
	worktreePollInterval = 5 * time.Millisecond
	t.Cleanup(func() { worktreePollInterval = 500 * time.Millisecond })

	done := make(chan error, 1)
	target := projects.PromptModelTarget{Backend: "codex", Model: "gpt-5.5", EffortLevel: ptr("high")}
	go func() {
		done <- projects.SendPromptToNewWorktree(context.Background(), e.rt, "wt2", "build it", projects.PromptAttachments{}, target, "yolo", "think")
	}()
	time.Sleep(20 * time.Millisecond)
	dir := t.TempDir()
	must(t, projects.SaveProjectsData(e.rt, &projects.ProjectsData{Worktrees: []projects.Worktree{
		{ID: "wt", ProjectID: "project", Name: "base", Path: e.path, Branch: "main"},
		{ID: "wt2", ProjectID: "project", Name: "w2", Path: dir, Branch: "w2"},
	}}))
	must(t, <-done)
	eventually(t, "the queued prompt to be sent", func() bool { return len(sender.sent()) == 1 })
	waitIdle(t)

	req := sender.sent()[0]
	if req.Message != "build it" || *req.Backend != "codex" || *req.Model != "gpt-5.5" || *req.ExecutionMode != "yolo" ||
		*req.ThinkingLevel != "think" || *req.EffortLevel != "high" || req.AllowedTools != nil || req.WorktreePath != dir || req.WorktreeID != "wt2" {
		t.Fatalf("request = %+v", req)
	}
	sessionCalls.Lock()
	calls := strings.Join(sessionCalls.log, "\n")
	sessionCalls.Unlock()
	for _, want := range []string{`set_session_backend {"backend":"codex"`, `set_session_model {"model":"gpt-5.5"`, `set_session_provider {"provider":null`, `set_session_effort_level {"effortLevel":"high"`} {
		if !strings.Contains(calls, want) {
			t.Fatalf("calls missing %s:\n%s", want, calls)
		}
	}
	sessions, err := store.LoadSessions(e.rt, "wt2")
	must(t, err)
	if len(sessions.Sessions) != 1 || sessions.Sessions[0].SelectedExecutionMode == nil || *sessions.Sessions[0].SelectedExecutionMode != "yolo" {
		t.Fatalf("sessions = %+v", sessions.Sessions)
	}
}

func TestSendPromptToNewWorktreeUsesTheTargetThinkingLevelAndAttachments(t *testing.T) {
	e := newEnv(t)
	sender.reset(t, nil)
	sessionCalls.Lock()
	sessionCalls.log = nil
	sessionCalls.Unlock()
	dir := t.TempDir()
	must(t, projects.SaveProjectsData(e.rt, &projects.ProjectsData{Worktrees: []projects.Worktree{
		{ID: "wt", ProjectID: "project", Name: "base", Path: e.path, Branch: "main"},
		{ID: "wt3", ProjectID: "project", Name: "w3", Path: dir, Branch: "w3"},
	}}))

	target := projects.PromptModelTarget{Backend: "claude", Model: "sonnet", ThinkingLevel: ptr("megathink")}
	attachments := projects.PromptAttachments{Images: []json.RawMessage{json.RawMessage(`{"id":"i1","path":"/tmp/shot.png","filename":"shot.png"}`)}}
	must(t, sendPromptToNewWorktree(context.Background(), e.rt, "wt3", "go", attachments, target, "supervised", "ultrathink"))
	eventually(t, "the queued prompt to be sent", func() bool { return len(sender.sent()) == 1 })
	waitIdle(t)

	req := sender.sent()[0]
	if req.ExecutionMode == nil || *req.ExecutionMode != "supervised" {
		t.Fatal("lost supervised policy")
	}
	if *req.ThinkingLevel != "megathink" {
		t.Fatalf("thinking level = %s", *req.ThinkingLevel)
	}
	// The image is queued with the prompt and turns into a path reference.
	if !strings.Contains(req.Message, "[Image attached: /tmp/shot.png - Use the Read tool to view this image]") {
		t.Fatalf("message = %q", req.Message)
	}
	sessionCalls.Lock()
	calls := strings.Join(sessionCalls.log, "\n")
	sessionCalls.Unlock()
	if !strings.Contains(calls, `"thinkingLevel":"megathink"`) {
		t.Fatalf("calls missing thinking level:\n%s", calls)
	}
}

func TestSendPromptToNewWorktreeTimesOut(t *testing.T) {
	e := newEnv(t)
	worktreeReadyTimeout, worktreePollInterval = 20*time.Millisecond, 5*time.Millisecond
	t.Cleanup(func() { worktreeReadyTimeout, worktreePollInterval = 180*time.Second, 500*time.Millisecond })
	err := sendPromptToNewWorktree(context.Background(), e.rt, "never", "x", projects.PromptAttachments{}, projects.PromptModelTarget{Backend: "claude"}, "build", "off")
	if err == nil || err.Error() != "worktree not ready after 0s: Worktree not found: never" {
		t.Fatalf("err = %v", err)
	}
}
