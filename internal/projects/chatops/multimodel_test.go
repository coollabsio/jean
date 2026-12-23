package chatops

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/projects"
)

// cwHookCall is one SendPromptToNewWorktree call.
type cwHookCall struct {
	worktreeID, prompt, mode, thinking string
	target                             projects.PromptModelTarget
	attachments                        projects.PromptAttachments
}

// cwInstallPromptHook replaces SendPromptToNewWorktree for the test and
// returns a channel that receives each call.
func cwInstallPromptHook(t *testing.T) <-chan cwHookCall {
	t.Helper()
	calls := make(chan cwHookCall, 16)
	prev := projects.SendPromptToNewWorktree
	projects.SendPromptToNewWorktree = func(_ context.Context, _ *core.Runtime, worktreeID, prompt string, attachments projects.PromptAttachments, target projects.PromptModelTarget, mode, thinking string) error {
		calls <- cwHookCall{worktreeID: worktreeID, prompt: prompt, mode: mode, thinking: thinking, target: target, attachments: attachments}
		return nil
	}
	t.Cleanup(func() { projects.SendPromptToNewWorktree = prev })
	return calls
}

func TestCWStartPromptOnModelsValidation(t *testing.T) {
	p := newCWProject(t, false)
	cwInstallPromptHook(t)
	two := `[{"backend":"claude","model":"opus"},{"backend":"codex","model":"gpt-5.5"}]`
	cases := map[string]string{
		`{"projectId":"p1","targets":` + two + `}`:                 "Missing field: prompt",
		`{"projectId":"p1","prompt":"hi"}`:                         "Missing field: targets",
		`{"prompt":"hi","targets":` + two + `}`:                    "Missing field: project_id",
		`{"projectId":"p1","prompt":"  \n","targets":` + two + `}`: "Prompt is empty",
		`{"projectId":"p1","prompt":"hi","targets":[]}`:            "Pick between 1 and 6 models (got 0)",
		`{"projectId":"p1","prompt":"hi","targets":[{"backend":"claude","model":"opus"},{"backend":"claude","model":"opus"}]}`: "Duplicate model: claude:opus",
		`{"projectId":"p1","prompt":"hi","executionMode":"unknown","targets":` + two + `}`:                                     "Invalid execution mode: unknown",
		`{"projectId":"p1","prompt":"hi","targets":[{"backend":"claude"},{"backend":"codex","model":"x"}]}`:                    "Invalid field 'targets': missing field `model`",
		`{"projectId":"nope","prompt":"hi","targets":` + two + `}`:                                                             "Project not found: nope",
	}
	for args, want := range cases {
		if _, err := p.h.call("start_prompt_on_models", args); err == nil || err.Error() != want {
			t.Errorf("%s: got %v, want %q", args, err, want)
		}
	}
	seven := make([]string, 7)
	for i := range seven {
		seven[i] = `{"backend":"claude","model":"m` + string(rune('0'+i)) + `"}`
	}
	if _, err := p.h.call("start_prompt_on_models", `{"projectId":"p1","prompt":"hi","targets":[`+strings.Join(seven, ",")+`]}`); err == nil ||
		err.Error() != "Pick between 1 and 6 models (got 7)" {
		t.Errorf("seven targets: %v", err)
	}
	for _, w := range p.h.load().Worktrees {
		if w.SessionType != projects.SessionBase {
			t.Fatalf("rejected calls must not create worktrees: %+v", w)
		}
	}
}

func TestCWStartPromptOnModelsCreatesWorktreePerTarget(t *testing.T) {
	p := newCWProject(t, false)
	calls := cwInstallPromptHook(t)

	out := p.h.mustCall("start_prompt_on_models", `{"projectId":"p1","prompt":"Fix the bug","executionMode":"plan","targets":[
		{"backend":"claude","model":"opus","effortLevel":"high"},
		{"backend":"codex","model":"gpt-5.5","provider":"openai"},
		{"backend":"pi","model":"opus"}]}`)
	result := decode[projects.PromptOnModelsResult](t, out)
	if len(result.WorktreeIDs) != 3 {
		t.Fatalf("result = %s", out)
	}

	got := map[string]cwHookCall{}
	for range 3 {
		select {
		case c := <-calls:
			got[c.worktreeID] = c
		case <-time.After(30 * time.Second):
			t.Fatalf("hook calls: %v", got)
		}
	}
	labels := []string{}
	for _, id := range result.WorktreeIDs {
		c, ok := got[id]
		if !ok || c.prompt != "Fix the bug" || c.mode != "plan" || c.thinking != "ultrathink" {
			t.Fatalf("hook call for %s = %+v", id, c)
		}
		labels = append(labels, c.target.Backend+":"+c.target.Model)
	}
	sort.Strings(labels)
	if strings.Join(labels, ",") != "claude:opus,codex:gpt-5.5,pi:opus" {
		t.Fatalf("targets = %v", labels)
	}
	for _, c := range got {
		if c.target.Backend == "claude" && deref(c.target.EffortLevel) != "high" ||
			c.target.Backend == "codex" && deref(c.target.Provider) != "openai" {
			t.Fatalf("target fields lost: %+v", c.target)
		}
	}

	created := cwWaitEvents(p.h, "worktree:created", 3)
	for _, raw := range created {
		if decode[projects.WorktreeCreatedEvent](t, raw).AutoOpenInJean {
			t.Fatal("multi-model worktrees must not auto-open")
		}
	}
	data := p.h.load()
	names := map[string]bool{}
	for _, id := range result.WorktreeIDs {
		w := data.FindWorktree(id)
		if w == nil {
			t.Fatalf("worktree %s missing from projects.json", id)
		}
		names[w.Name] = true
	}
	if len(names) != 3 {
		t.Fatalf("names must be distinct: %v", names)
	}
}

func TestCWStartPromptOnModelsDefaultsAndMissingHook(t *testing.T) {
	p := newCWProject(t, false)
	prev := projects.SendPromptToNewWorktree
	projects.SendPromptToNewWorktree = nil
	t.Cleanup(func() { projects.SendPromptToNewWorktree = prev })

	out := p.h.mustCall("start_prompt_on_models", `{"project_id":"p1","prompt":"hi","targets":[
		{"backend":"claude","model":"opus"},{"backend":"codex","model":"gpt-5.5"}]}`)
	var result struct {
		WorktreeIDs []string `json:"worktreeIds"`
	}
	if err := json.Unmarshal([]byte(out), &result); err != nil || len(result.WorktreeIDs) != 2 {
		t.Fatalf("result = %s (%v)", out, err)
	}
	cwWaitEvents(p.h, "worktree:created", 2)

	// The execution mode falls back to the preferences default.
	calls := cwInstallPromptHook(t)
	p.h.mustCall("start_prompt_on_models", `{"projectId":"p1","prompt":"hi","targets":[
		{"backend":"claude","model":"opus"},{"backend":"codex","model":"gpt-5.5"}]}`)
	var mu sync.Mutex
	modes := []string{}
	for range 2 {
		select {
		case c := <-calls:
			mu.Lock()
			modes = append(modes, c.mode)
			mu.Unlock()
		case <-time.After(30 * time.Second):
			t.Fatal("hook not called")
		}
	}
	if modes[0] != "supervised" || modes[1] != "supervised" {
		t.Fatalf("modes = %v, want the preferences default supervised", modes)
	}
	cwWaitEvents(p.h, "worktree:created", 4)
}

func TestCWStartPromptOnModelsOneTargetWithBaseBranch(t *testing.T) {
	p := newCWProject(t, false)
	calls := cwInstallPromptHook(t)
	gitT(t, p.repo, "branch", "develop")

	out := p.h.mustCall("start_prompt_on_models", `{"projectId":"p1","prompt":"hi","baseBranch":"develop","targets":[{"backend":"claude","model":"opus"}],"pendingImages":[{"id":"i1","path":"/img.png"}]}`)
	result := decode[projects.PromptOnModelsResult](t, out)
	if len(result.WorktreeIDs) != 1 {
		t.Fatalf("result = %s", out)
	}
	select {
	case c := <-calls:
		if c.worktreeID != result.WorktreeIDs[0] || c.target.Backend != "claude" {
			t.Fatalf("hook call = %+v", c)
		}
		// Attachments reach the queued prompt unchanged.
		if len(c.attachments.Images) != 1 || !strings.Contains(string(c.attachments.Images[0]), `"/img.png"`) || c.attachments.Files != nil {
			t.Fatalf("attachments = %+v", c.attachments)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("hook not called")
	}
	cwWaitEvents(p.h, "worktree:created", 1)
	w := p.h.load().FindWorktree(result.WorktreeIDs[0])
	if w == nil || deref(w.BaseBranch) != "develop" {
		t.Fatalf("worktree = %+v, want base develop", w)
	}

	// A blank baseBranch means the project default.
	out = p.h.mustCall("start_prompt_on_models", `{"projectId":"p1","prompt":"hi","baseBranch":"  ","targets":[{"backend":"claude","model":"opus"}]}`)
	<-calls
	cwWaitEvents(p.h, "worktree:created", 2)
	if w := p.h.load().FindWorktree(decode[projects.PromptOnModelsResult](t, out).WorktreeIDs[0]); w == nil || deref(w.BaseBranch) != "main" {
		t.Fatalf("blank base worktree = %+v", w)
	}
}
