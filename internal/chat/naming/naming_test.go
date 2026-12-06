package naming

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/files"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/preferences"
	"github.com/coollabsio/jean/internal/projects"
)

// --- Fake one-shot backend, registered for every backend but Devin ---

type shotCall struct {
	backend model.Backend
	req     backend.OneShotRequest
	// naming is set when the call went through NamingOneShotter.
	naming *backend.NamingRequest
}

type fakeShots struct {
	mu    sync.Mutex
	reply func(b model.Backend, req backend.OneShotRequest) (string, error)
	calls []shotCall
}

var shots fakeShots

type fakeBackend struct{ b model.Backend }

func (fakeBackend) Run(context.Context, *core.Runtime, *backend.TurnRequest) (*backend.TurnResult, error) {
	return nil, errors.New("fake backend has no turns")
}

func (f fakeBackend) OneShot(_ context.Context, _ *core.Runtime, req backend.OneShotRequest) (string, error) {
	shots.mu.Lock()
	shots.calls = append(shots.calls, shotCall{f.b, req, nil})
	reply := shots.reply
	shots.mu.Unlock()
	return reply(f.b, req)
}

// fakeNamingBackend also has a dedicated naming request, as OpenCode does.
// It records the prompt as req.Prompt.
type fakeNamingBackend struct{ fakeBackend }

func (f fakeNamingBackend) NamingOneShot(_ context.Context, _ *core.Runtime, req backend.NamingRequest, prompt string) (string, error) {
	shot := backend.OneShotRequest{Prompt: prompt}
	shots.mu.Lock()
	shots.calls = append(shots.calls, shotCall{f.b, shot, &req})
	reply := shots.reply
	shots.mu.Unlock()
	return reply(f.b, shot)
}

func init() {
	for _, b := range model.Backends {
		switch b {
		case model.BackendDevin:
		case model.BackendOpencode:
			backend.Register(b, fakeNamingBackend{fakeBackend{b}})
		default:
			backend.Register(b, fakeBackend{b})
		}
	}
}

// replyWith installs the fake's reply and clears the recorded calls.
func replyWith(t *testing.T, fn func(b model.Backend, req backend.OneShotRequest) (string, error)) {
	t.Helper()
	shots.mu.Lock()
	shots.reply, shots.calls = fn, nil
	shots.mu.Unlock()
}

func lastCall(t *testing.T) shotCall {
	t.Helper()
	shots.mu.Lock()
	defer shots.mu.Unlock()
	if len(shots.calls) == 0 {
		t.Fatal("no one-shot call")
	}
	return shots.calls[len(shots.calls)-1]
}

func callCount() int {
	shots.mu.Lock()
	defer shots.mu.Unlock()
	return len(shots.calls)
}

// --- Fixtures ---

type event struct {
	name    string
	payload string
}

func newRuntime(t *testing.T) (*core.Runtime, <-chan event) {
	t.Helper()
	rt, err := core.NewRuntime(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	ch := make(chan event, 64)
	unsubscribe := rt.Subscribe(func(name string, payload json.RawMessage) {
		ch <- event{name, string(payload)}
	})
	t.Cleanup(unsubscribe)
	return rt, ch
}

// waitFor returns the first event named name, failing after 5s.
func waitFor(t *testing.T, ch <-chan event, name string) event {
	t.Helper()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case ev := <-ch:
			if ev.name == name {
				return ev
			}
		case <-timeout:
			t.Fatalf("no %s event", name)
		}
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// addSession creates a session in worktree wt with one completed run whose
// user message is userMessage ("" for no run).
func addSession(t *testing.T, rt *core.Runtime, wt, sessionID, name, userMessage string) {
	t.Helper()
	must(t, store.WithSessionsMut(rt, wt, func(s *model.WorktreeSessions) error {
		session := model.NewSession(name, uint32(len(s.Sessions)), model.BackendClaude)
		session.ID = sessionID
		s.Sessions = append(s.Sessions, session)
		return nil
	}))
	if userMessage == "" {
		return
	}
	w, err := store.StartRun(rt, store.StartRunArgs{
		SessionID: sessionID, WorktreeID: wt, SessionName: name, UserMessageID: "u1", UserMessage: userMessage,
	})
	must(t, err)
	must(t, w.WriteLine(`{"type":"assistant","message":{"content":[{"type":"text","text":"Sure, here is the plan."}]}}`))
	must(t, w.Complete("a1", nil, nil))
	must(t, w.Close())
}

func sessionName(t *testing.T, rt *core.Runtime, wt, sessionID string) string {
	t.Helper()
	sessions, err := store.LoadSessions(rt, wt)
	must(t, err)
	s := sessions.FindSession(sessionID)
	if s == nil {
		t.Fatalf("session %s missing", sessionID)
	}
	return s.Name
}

func sessionOnly(sessionID, worktreeID, message string) backend.NamingRequest {
	return backend.NamingRequest{
		SessionID: sessionID, WorktreeID: worktreeID, WorktreePath: "/repo", FirstMessage: message,
		Model: "sonnet", GenerateSessionName: true,
	}
}

// --- Session naming ---

func TestSessionNamingRenamesSessionAndEmitsEvents(t *testing.T) {
	rt, events := newRuntime(t)
	addSession(t, rt, "wt", "s1", "Session 1", "")
	replyWith(t, func(model.Backend, backend.OneShotRequest) (string, error) {
		return "```json\n{\"session_name\": \"Fix: the login-bug!!\"}\n```", nil
	})

	SpawnNaming(rt, sessionOnly("s1", "wt", "fix the login bug"))

	if ev := waitFor(t, events, "session-naming-started"); ev.payload != `{"session_id":"s1","worktree_id":"wt"}` {
		t.Fatalf("started = %s", ev.payload)
	}
	ev := waitFor(t, events, "session-renamed")
	if want := `{"session_id":"s1","worktree_id":"wt","old_name":"Session 1","new_name":"Fix the loginbug"}`; ev.payload != want {
		t.Fatalf("renamed\n got %s\nwant %s", ev.payload, want)
	}
	if ev := waitFor(t, events, "cache:invalidate"); ev.payload != `{"keys":["sessions"]}` {
		t.Fatalf("invalidate = %s", ev.payload)
	}
	if got := sessionName(t, rt, "wt", "s1"); got != "Fix the loginbug" {
		t.Fatalf("stored name = %q", got)
	}

	call := lastCall(t)
	if call.backend != model.BackendClaude || call.req.Model != "sonnet" || call.req.Claude.MaxTurns != 1 ||
		call.req.Claude.Tools == nil || *call.req.Claude.Tools != "default" || call.req.JSONSchema != "" || call.req.WorkingDir != "" {
		t.Fatalf("claude request = %+v", call.req)
	}
	if want := strings.ReplaceAll(preferences.DefaultSessionNamingPrompt, "{message}", "fix the login bug"); call.req.Prompt != want {
		t.Fatalf("prompt = %q", call.req.Prompt)
	}
}

// The Claude one-shot returns the StructuredOutput input (or the result's
// structured_output) as compact JSON when Claude answered through the tool,
// and the assistant text otherwise. Naming reads both, as Rust's
// extract_text_from_stream_json and the fenced parse after it did.
func TestClaudeNamingReadsStructuredAndPlainTextReplies(t *testing.T) {
	for name, reply := range map[string]string{
		"structured output": `{"session_name":"Fix auto naming","branch_name":"fix-auto-naming"}`,
		"plain text":        "I'll name it.\n```json\n{\"session_name\": \"Fix auto naming\"}\n```",
	} {
		t.Run(name, func(t *testing.T) {
			rt, events := newRuntime(t)
			addSession(t, rt, "wt", "s1", "Session 1", "")
			replyWith(t, func(model.Backend, backend.OneShotRequest) (string, error) { return reply, nil })

			SpawnNaming(rt, sessionOnly("s1", "wt", "fix auto naming"))

			ev := waitFor(t, events, "session-renamed")
			if !strings.Contains(ev.payload, `"new_name":"Fix auto naming"`) {
				t.Fatalf("renamed = %s", ev.payload)
			}
			if call := lastCall(t); call.backend != model.BackendClaude {
				t.Fatalf("backend = %s", call.backend)
			}
		})
	}
}

func TestClaudeNamingMapsModelAndOpensAttachmentDirs(t *testing.T) {
	rt, events := newRuntime(t)
	addSession(t, rt, "wt", "s1", "Session 1", "")
	replyWith(t, func(model.Backend, backend.OneShotRequest) (string, error) {
		return `I looked at the image. {"session_name":"Screenshot review"}`, nil
	})
	req := sessionOnly("s1", "wt", "what is this [Image attached: /x.png - Use the Read tool to view this image]")
	req.Model = "opus"
	profile := "openrouter"
	req.CustomProfileName = &profile

	SpawnNaming(rt, req)
	waitFor(t, events, "session-renamed")

	call := lastCall(t)
	wantDirs := []string{filepath.Join(rt.DataDir, "pasted-images"), filepath.Join(rt.DataDir, "session-context")}
	if call.req.Model != "sonnet" || call.req.Claude.MaxTurns != 3 || call.req.CustomProfileName != "openrouter" ||
		strings.Join(call.req.Claude.AllowedTools, ",") != "Read" || strings.Join(call.req.Claude.AddDirs, ",") != strings.Join(wantDirs, ",") {
		t.Fatalf("claude request = %+v", call.req)
	}
	if !strings.HasPrefix(call.req.Prompt, imageInstructionPrefix+"<task>") {
		t.Fatalf("prompt lacks the image prefix: %q", call.req.Prompt[:80])
	}
}

func TestNamingUsesMagicPromptBackendPlan(t *testing.T) {
	rt, events := newRuntime(t)
	addSession(t, rt, "wt", "s1", "Session 1", "")
	replyWith(t, func(model.Backend, backend.OneShotRequest) (string, error) {
		return `{"session_name":"Codex name","branch_name":"codex-name"}`, nil
	})
	req := sessionOnly("s1", "wt", "hello")
	codex, effort := "codex", "high"
	req.BackendOverride, req.ReasoningEffort = &codex, &effort
	req.Model = "gpt-5.5"

	SpawnNaming(rt, req)
	waitFor(t, events, "session-renamed")

	call := lastCall(t)
	if call.backend != model.BackendCodex || call.req.JSONSchema != namingSchema || call.req.Effort != "high" ||
		call.req.WorkingDir != "/repo" || call.req.Model != "gpt-5.5" {
		t.Fatalf("codex request = %+v", call.req)
	}

	// Pi gets no schema and no effort; Command Code runs in plan mode.
	pi := "pi"
	req.BackendOverride = &pi
	must(t, renameTo(rt, "wt", "s1", "Session 1"))
	SpawnNaming(rt, req)
	waitFor(t, events, "session-renamed")
	if call := lastCall(t); call.backend != model.BackendPi || call.req.JSONSchema != "" || call.req.Effort != "" {
		t.Fatalf("pi request = %+v", call.req)
	}
	cc := "commandcode"
	req.BackendOverride = &cc
	must(t, renameTo(rt, "wt", "s1", "Session 1"))
	SpawnNaming(rt, req)
	waitFor(t, events, "session-renamed")
	if call := lastCall(t); call.backend != model.BackendCommandcode || call.req.ExecutionMode != "plan" {
		t.Fatalf("commandcode request = %+v", call.req)
	}
}

func renameTo(rt *core.Runtime, wt, sessionID, name string) error {
	return store.WithSessionsMut(rt, wt, func(s *model.WorktreeSessions) error {
		s.FindSession(sessionID).Name = name
		return nil
	})
}

func TestManualRenameDuringGenerationSupersedesGeneratedName(t *testing.T) {
	rt, events := newRuntime(t)
	addSession(t, rt, "wt", "s1", "Session 1", "")
	replyWith(t, func(model.Backend, backend.OneShotRequest) (string, error) {
		// The user renames the session while the model works.
		if err := renameTo(rt, "wt", "s1", "My custom title"); err != nil {
			return "", err
		}
		return `{"session_name":"Generated name"}`, nil
	})

	SpawnNaming(rt, sessionOnly("s1", "wt", "hello"))

	ev := waitFor(t, events, "session-naming-failed")
	if want := `{"session_id":"s1","worktree_id":"wt","error":"Session was renamed while generating a name","stage":"superseded"}`; ev.payload != want {
		t.Fatalf("failed\n got %s\nwant %s", ev.payload, want)
	}
	if got := sessionName(t, rt, "wt", "s1"); got != "My custom title" {
		t.Fatalf("name = %q", got)
	}
}

func TestGenerationFailureEmitsNamingFailed(t *testing.T) {
	rt, events := newRuntime(t)
	addSession(t, rt, "wt", "s1", "Session 1", "")
	replyWith(t, func(model.Backend, backend.OneShotRequest) (string, error) {
		return "", errors.New("Claude CLI not installed")
	})

	SpawnNaming(rt, sessionOnly("s1", "wt", "hello"))

	want := `{"session_id":"s1","worktree_id":"wt","error":"Claude CLI not installed","stage":"generation"}`
	if ev := waitFor(t, events, "naming-failed"); ev.payload != want {
		t.Fatalf("naming-failed = %s", ev.payload)
	}
	if ev := waitFor(t, events, "session-naming-failed"); ev.payload != want {
		t.Fatalf("session-naming-failed = %s", ev.payload)
	}
}

func TestMissingSessionNameIsGenerationFailure(t *testing.T) {
	rt, events := newRuntime(t)
	addSession(t, rt, "wt", "s1", "Session 1", "")
	replyWith(t, func(model.Backend, backend.OneShotRequest) (string, error) {
		return `{"branch_name":"only-branch"}`, nil
	})
	SpawnNaming(rt, sessionOnly("s1", "wt", "hello"))
	ev := waitFor(t, events, "session-naming-failed")
	if !strings.Contains(ev.payload, `"error":"Naming response did not include a session name","stage":"generation"`) {
		t.Fatalf("failed = %s", ev.payload)
	}
}

func TestOpenCodeNamingUsesItsDedicatedRequestUnretried(t *testing.T) {
	rt, events := newRuntime(t)
	addSession(t, rt, "wt", "s1", "Session 1", "")
	replyWith(t, func(model.Backend, backend.OneShotRequest) (string, error) {
		return "", errors.New("dial tcp 127.0.0.1:4096: connect: connection refused")
	})
	req := sessionOnly("s1", "wt", "hello")
	oc, effort := "opencode", "high"
	req.BackendOverride, req.ReasoningEffort = &oc, &effort

	SpawnNaming(rt, req)
	waitFor(t, events, "session-naming-failed")
	// The backend owns the OpenCode retry; naming adds none.
	if n := callCount(); n != 1 {
		t.Fatalf("calls = %d, want 1", n)
	}
	call := lastCall(t)
	if call.naming == nil || call.naming.SessionID != "s1" || call.naming.ReasoningEffort != &effort {
		t.Fatalf("naming request = %+v", call.naming)
	}
	if !strings.Contains(call.req.Prompt, "hello") {
		t.Fatalf("prompt = %q", call.req.Prompt)
	}

	replyWith(t, func(model.Backend, backend.OneShotRequest) (string, error) {
		return "```json\n{\"session_name\":\"From OpenCode\"}\n```", nil
	})
	SpawnNaming(rt, req)
	waitFor(t, events, "session-renamed")
	if got := sessionName(t, rt, "wt", "s1"); got != "From OpenCode" {
		t.Fatalf("name = %q", got)
	}
}

// --- Branch naming ---

func gitRepo(t *testing.T, branch string) string {
	t.Helper()
	dir := t.TempDir()
	for _, args := range [][]string{
		{"init", "-q", "-b", branch},
		{"-c", "user.email=t@t", "-c", "user.name=t", "commit", "-q", "--allow-empty", "-m", "init"},
		{"branch", "fix-login"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return dir
}

func TestBranchNamingRenamesBranchWithUniqueSuffixAndWorktree(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	rt, events := newRuntime(t)
	name := projects.GenerateWorkspaceName()
	repo := gitRepo(t, name)
	must(t, projects.SaveProjectsData(rt, &projects.ProjectsData{
		Worktrees: []projects.Worktree{{ID: "wt", ProjectID: "p", Name: name, Path: repo, Branch: name}},
	}))
	replyWith(t, func(model.Backend, backend.OneShotRequest) (string, error) {
		return `{"branch_name":"feat/Fix-Login"}`, nil
	})

	SpawnNaming(rt, backend.NamingRequest{
		SessionID: "s1", WorktreeID: "wt", WorktreePath: repo, FirstMessage: "fix login",
		Model: "sonnet", ExistingBranchNames: []string{"a", "b"}, GenerateBranchName: true,
	})

	ev := waitFor(t, events, "branch-renamed")
	var result BranchNameResult
	must(t, json.Unmarshal([]byte(ev.payload), &result))
	// fix-login exists, so the new branch gets a 4-character suffix.
	if result.OldBranch != name || !strings.HasPrefix(result.NewBranch, "fix-login-") || len(result.NewBranch) != len("fix-login-")+4 {
		t.Fatalf("result = %+v", result)
	}
	if ev := waitFor(t, events, "cache:invalidate"); ev.payload != `{"keys":["projects"]}` {
		t.Fatalf("invalidate = %s", ev.payload)
	}
	current, err := getCurrentBranch(repo)
	must(t, err)
	if current != result.NewBranch {
		t.Fatalf("checked out %q, want %q", current, result.NewBranch)
	}
	data, err := projects.LoadProjectsData(rt)
	must(t, err)
	if wt := data.FindWorktree("wt"); wt.Name != result.NewBranch || wt.Branch != result.NewBranch {
		t.Fatalf("worktree = %s / %s", wt.Name, wt.Branch)
	}
	if p := lastCall(t).req.Prompt; !strings.Contains(p, "<existing_branch_names>\na\nb\n</existing_branch_names>") ||
		!strings.HasPrefix(p, "<task>Generate a short, descriptive git branch name") {
		t.Fatalf("prompt = %q", p)
	}
}

func TestBranchNamingOnDetachedHeadFailsAtGitRename(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	rt, events := newRuntime(t)
	repo := gitRepo(t, "main")
	cmd := exec.Command("git", "checkout", "-q", "--detach")
	cmd.Dir = repo
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	replyWith(t, func(model.Backend, backend.OneShotRequest) (string, error) {
		return `{"branch_name":"new-name"}`, nil
	})
	SpawnNaming(rt, backend.NamingRequest{SessionID: "s1", WorktreeID: "wt", WorktreePath: repo, GenerateBranchName: true})
	ev := waitFor(t, events, "branch-naming-failed")
	if want := `{"session_id":null,"worktree_id":"wt","error":"Cannot rename branch: HEAD is detached","stage":"git_rename"}`; ev.payload != want {
		t.Fatalf("failed = %s", ev.payload)
	}
}

// --- Commands ---

func dispatch(t *testing.T, rt *core.Runtime, name string, args any) (json.RawMessage, error) {
	t.Helper()
	raw, err := json.Marshal(args)
	must(t, err)
	return core.Dispatch(context.Background(), rt, name, raw)
}

func TestRegenerateSessionNameUsesFirstUserMessage(t *testing.T) {
	rt, events := newRuntime(t)
	addSession(t, rt, "wt", "s1", "Session 1", "refactor the parser")
	replyWith(t, func(model.Backend, backend.OneShotRequest) (string, error) {
		return `{"session_name":"Parser refactor"}`, nil
	})

	_, err := dispatch(t, rt, "regenerate_session_name", map[string]any{
		"worktree_id": "wt", "worktreePath": "/repo", "sessionId": "s1", "customPrompt": "Name: {message}",
	})
	must(t, err)
	waitFor(t, events, "session-renamed")
	if got := sessionName(t, rt, "wt", "s1"); got != "Parser refactor" {
		t.Fatalf("name = %q", got)
	}
	if p := lastCall(t).req.Prompt; p != "Name: refactor the parser" {
		t.Fatalf("prompt = %q", p)
	}

	if _, err := dispatch(t, rt, "regenerate_session_name", map[string]any{"worktreeId": "wt", "worktreePath": "/repo"}); err == nil || err.Error() != "Missing field: session_id" {
		t.Fatalf("err = %v", err)
	}
	addSession(t, rt, "wt", "s2", "Session 2", "")
	if _, err := dispatch(t, rt, "regenerate_session_name", map[string]any{"worktreeId": "wt", "worktreePath": "/repo", "sessionId": "s2"}); err == nil ||
		err.Error() != "No user messages in session to generate name from" {
		t.Fatalf("err = %v", err)
	}
}

func TestGenerateContextFromSessionSavesThenUpdatesContextFile(t *testing.T) {
	rt, _ := newRuntime(t)
	addSession(t, rt, "wt", "s1", "Session 1", "build the importer")
	replyWith(t, func(model.Backend, backend.OneShotRequest) (string, error) {
		return `{"summary":"# Importer\nDone.","slug":"build-importer"}`, nil
	})
	args := map[string]any{"worktreePath": "/repo", "worktreeId": "wt", "sourceSessionId": "s1", "projectName": "My App"}

	raw, err := dispatch(t, rt, "generate_context_from_session", args)
	must(t, err)
	var first model.SaveContextResponse
	must(t, json.Unmarshal(raw, &first))
	if !strings.HasPrefix(first.Filename, "my-app-") || !strings.HasSuffix(first.Filename, "-build-importer.md") || first.Updated ||
		first.Size != uint64(len("# Importer\nDone.")) {
		t.Fatalf("first = %+v", first)
	}
	content, err := os.ReadFile(first.Path)
	must(t, err)
	if string(content) != "# Importer\nDone." {
		t.Fatalf("content = %q", content)
	}
	if m := files.LoadSavedContextsMetadata(rt); m.Sessions["s1"] != first.Filename {
		t.Fatalf("metadata = %+v", m)
	}
	call := lastCall(t)
	if call.backend != model.BackendClaude || call.req.Model != "claude-opus-5-5" || call.req.JSONSchema != contextSummarySchema ||
		call.req.Claude.MaxTurns != 2 || call.req.Claude.PermissionMode != "plan" {
		t.Fatalf("request = %+v", call.req)
	}
	if !strings.Contains(call.req.Prompt, "<project>My App</project>") || !strings.Contains(call.req.Prompt, "### User\nbuild the importer\n\n---\n\n### Assistant\nSure, here is the plan.") {
		t.Fatalf("prompt = %q", call.req.Prompt)
	}

	// A second summary of the same session rewrites its file.
	replyWith(t, func(model.Backend, backend.OneShotRequest) (string, error) {
		return "```json\n{\"summary\":\"v2\",\"slug\":\"other\"}\n```", nil
	})
	raw, err = dispatch(t, rt, "generate_context_from_session", map[string]any{
		"worktree_path": "/repo", "worktree_id": "wt", "session_id": "s1", "project_name": "My App",
	})
	must(t, err)
	var second model.SaveContextResponse
	must(t, json.Unmarshal(raw, &second))
	if second.Filename != first.Filename || !second.Updated || second.ID == first.ID {
		t.Fatalf("second = %+v", second)
	}
	if content, _ := os.ReadFile(second.Path); string(content) != "v2" {
		t.Fatalf("content = %q", content)
	}
}

func TestGenerateContextErrors(t *testing.T) {
	rt, _ := newRuntime(t)
	addSession(t, rt, "wt", "empty", "Session 1", "")
	args := map[string]any{"worktreePath": "/repo", "worktreeId": "wt", "projectName": "p"}

	if _, err := dispatch(t, rt, "generate_context_from_session", args); err == nil || err.Error() != "Missing field: session_id" {
		t.Fatalf("err = %v", err)
	}
	if _, err := dispatch(t, rt, "generate_context_from_session", map[string]any{"worktreePath": "/repo", "worktreeId": "wt", "sessionId": "x"}); err == nil ||
		err.Error() != "Missing field: project_name" {
		t.Fatalf("err = %v", err)
	}
	args["sourceSessionId"] = "nope"
	if _, err := dispatch(t, rt, "generate_context_from_session", args); err == nil || err.Error() != "Session not found: nope" {
		t.Fatalf("err = %v", err)
	}
	args["sourceSessionId"] = "empty"
	if _, err := dispatch(t, rt, "generate_context_from_session", args); err == nil || err.Error() != "Session has no messages to summarize" {
		t.Fatalf("err = %v", err)
	}
}

func TestSummarizeBackendPlansAndFallbackSlug(t *testing.T) {
	rt, _ := newRuntime(t)
	addSession(t, rt, "wt", "s1", "Fix Auth Flow", "hello")

	replyWith(t, func(model.Backend, backend.OneShotRequest) (string, error) {
		return `Here: {"summary":"S","slug":"  "}`, nil
	})
	out, err := summarize(context.Background(), rt, summaryRequest{prompt: "p", worktreeID: "wt", magicBackend: "grok", effort: "low", workingDir: "/repo"})
	must(t, err)
	if call := lastCall(t); call.backend != model.BackendGrok || call.req.JSONSchema != contextSummarySchema || call.req.Effort != "low" || call.req.WorkingDir != "/repo" {
		t.Fatalf("grok request = %+v", call.req)
	}
	if got := fallbackSlug("My App", "Fix Auth Flow"); got != "my-app-fix-auth" {
		t.Fatalf("fallback slug = %q", got)
	}
	if out.Summary != "S" {
		t.Fatalf("out = %+v", out)
	}

	// Pi has no summary path in Rust: it runs on Claude.
	_, err = summarize(context.Background(), rt, summaryRequest{prompt: "p", worktreeID: "wt", magicBackend: "pi"})
	must(t, err)
	if call := lastCall(t); call.backend != model.BackendClaude {
		t.Fatalf("pi summary ran on %s", call.backend)
	}

	replyWith(t, func(model.Backend, backend.OneShotRequest) (string, error) { return `{"summary":"S"}`, nil })
	if _, err := summarize(context.Background(), rt, summaryRequest{prompt: "p", worktreeID: "wt", magicBackend: "kimi"}); err == nil ||
		err.Error() != "Failed to parse Kimi summarization response: missing field `slug`" {
		t.Fatalf("err = %v", err)
	}
}

func TestTerminalSessionNamingNamesSessionAndBranchOnce(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	rt, events := newRuntime(t)
	name := projects.GenerateWorkspaceName()
	repo := gitRepo(t, name)
	must(t, projects.SaveProjectsData(rt, &projects.ProjectsData{
		Worktrees: []projects.Worktree{{ID: "wt", ProjectID: "p", Name: name, Path: repo, Branch: name}},
	}))
	addSession(t, rt, "wt", "s1", "Session 1", "")
	replyWith(t, func(model.Backend, backend.OneShotRequest) (string, error) {
		return `{"session_name":"Terminal work","branch_name":"terminal-work"}`, nil
	})

	TriggerTerminalSessionNaming(rt, "s1", "do terminal work")

	waitFor(t, events, "session-renamed")
	waitFor(t, events, "branch-renamed")
	if p := lastCall(t).req.Prompt; !strings.HasPrefix(p, "<task>Generate a session name AND a git branch name") ||
		!strings.Contains(p, "<existing_branch_names>\n"+name+"\n</existing_branch_names>") {
		t.Fatalf("prompt = %q", p)
	}
	sessions, err := store.LoadSessions(rt, "wt")
	must(t, err)
	if !sessions.BranchNamingCompleted || !sessions.FindSession("s1").SessionNamingCompleted {
		t.Fatalf("completion flags not set: %+v", sessions)
	}

	// Both names are done: a second prompt asks for nothing.
	before := callCount()
	TriggerTerminalSessionNaming(rt, "s1", "more work")
	time.Sleep(50 * time.Millisecond)
	if callCount() != before {
		t.Fatal("second prompt started naming again")
	}
}

func TestShouldAutoNameBranch(t *testing.T) {
	generated := projects.GenerateWorkspaceName()
	pr := uint32(4)
	same := generated
	cases := []struct {
		wt   projects.Worktree
		want bool
	}{
		{projects.Worktree{Name: generated, Branch: generated}, true},
		{projects.Worktree{Name: "my-feature", Branch: "my-feature"}, false},
		{projects.Worktree{Name: generated, Branch: generated, SessionType: projects.SessionBase}, false},
		{projects.Worktree{Name: generated, Branch: generated, PRNumber: &pr}, false},
		{projects.Worktree{Name: generated, Branch: generated, BaseBranch: &same}, false},
	}
	for i, c := range cases {
		if got := shouldAutoNameBranch(&c.wt); got != c.want {
			t.Errorf("case %d: got %v", i, got)
		}
	}
}

// --- Pure helpers (ported Rust tests) ---

func TestIsSuperseded(t *testing.T) {
	start := "Session 1"
	if !isSuperseded(&start, "My custom title") || isSuperseded(&start, "Session 1") || isSuperseded(nil, "Session 1") {
		t.Fatal("isSuperseded")
	}
}

func TestParsesCommandCodeNamingOutputWithSurroundingText(t *testing.T) {
	out, err := namingPlans[model.BackendCommandcode].parse("Here is the result:\n{\"session_name\":\"Fix naming dispatch\",\"branch_name\":\"fix-naming-dispatch\"}")
	must(t, err)
	if *out.SessionName != "Fix naming dispatch" || *out.BranchName != "fix-naming-dispatch" {
		t.Fatalf("out = %+v", out)
	}
}

func TestParsesGrokNamingOutput(t *testing.T) {
	for _, text := range []string{
		`{"session_name":"Route Grok naming","branch_name":"route-grok-naming"}`,
		"Sure — here you go:\n{\"session_name\":\"Route Grok naming\",\"branch_name\":\"route-grok-naming\"}\n",
	} {
		out, err := parseGrokNaming(text)
		must(t, err)
		if *out.SessionName != "Route Grok naming" || *out.BranchName != "route-grok-naming" {
			t.Fatalf("out = %+v", out)
		}
	}
	if _, err := parseGrokNaming("null"); err == nil || err.Error() != "No JSON object found in Grok naming response" {
		t.Fatalf("null err = %v", err)
	}
}

func TestNamingSchemaRequiresBothNameFields(t *testing.T) {
	var schema struct{ Required []string }
	must(t, json.Unmarshal([]byte(namingSchema), &schema))
	if strings.Join(schema.Required, ",") != "session_name,branch_name" {
		t.Fatalf("required = %v", schema.Required)
	}
}

func TestParseErrorsKeepRustWording(t *testing.T) {
	if _, err := namingPlans[model.BackendPi].parse("no json here"); err == nil || err.Error() != "No JSON object found in PI naming response" {
		t.Fatalf("pi err = %v", err)
	}
	_, err := parseFencedNaming("naming JSON")("not json")
	if err == nil || !strings.HasPrefix(err.Error(), "Failed to parse naming JSON: ") || !strings.HasSuffix(err.Error(), ", raw: not json") {
		t.Fatalf("claude err = %v", err)
	}
}

func TestStripCodeFenceMatchesRust(t *testing.T) {
	cases := map[string]string{
		"```json\n{\"a\":1}\n```": `{"a":1}`,
		"```\n{\"a\":1}\n```":     `{"a":1}`,
		"  {\"a\":1}  ":           `{"a":1}`,
		// No closing fence: Rust falls back to the whole trimmed text.
		"```json\n{\"a\":1}": "```json\n{\"a\":1}",
	}
	for in, want := range cases {
		if got := stripCodeFence(in); got != want {
			t.Errorf("stripCodeFence(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestExtractJSONObjectTakesFirstBalancedObject(t *testing.T) {
	got, ok := extractJSONObject(`x {"a":{"b":1}} y {"c":2}`)
	if !ok || got != `{"a":{"b":1}}` {
		t.Fatalf("got %q %v", got, ok)
	}
	if _, ok := extractJSONObject(`{"a":1`); ok {
		t.Fatal("unbalanced object extracted")
	}
}

func TestValidateBranchName(t *testing.T) {
	long := strings.Repeat("日", 30) // 90 bytes; byte 50 is mid-character
	got, err := validateBranchName(long)
	must(t, err)
	if got != strings.Repeat("日", 16) {
		t.Fatalf("non-ascii = %q", got)
	}
	if got, _ := validateBranchName(strings.Repeat("a", 80)); got != strings.Repeat("a", 50) {
		t.Fatalf("ascii = %q", got)
	}
	if got, _ := validateBranchName("  Feat/Add Dark_Mode!- "); got != "adddarkmode" {
		t.Fatalf("prefix = %q", got)
	}
	if _, err := validateBranchName("Error: Reached max turns (1)"); err == nil {
		t.Fatal("max turns accepted")
	}
	if _, err := validateBranchName("--"); err == nil || err.Error() != "Generated branch name is empty" {
		t.Fatalf("empty err = %v", err)
	}
}

func TestValidateSessionName(t *testing.T) {
	cases := map[string]string{
		"  Fix: the   login bug! ":                         "Fix the login bug",
		"one two three four five six seven eight":          "one two three four five six",
		"Ünïcödé naming works":                             "Ünïcödé naming works",
		strings.Repeat("abcdefghij", 4) + " klmnopqrstuvw": strings.Repeat("abcdefghij", 4) + " klmnopqrs", // 50 chars
	}
	for in, want := range cases {
		got, err := validateSessionName(in)
		must(t, err)
		if got != want {
			t.Errorf("validateSessionName(%q) = %q, want %q", in, got, want)
		}
	}
	if _, err := validateSessionName("!!!"); err == nil || err.Error() != "Generated session name is empty" {
		t.Fatalf("empty err = %v", err)
	}
	if _, err := validateSessionName("Error: reached max turns"); err == nil {
		t.Fatal("max turns accepted")
	}
}

func TestFormatMessagesForSummaryTruncatesLongMessages(t *testing.T) {
	long := strings.Repeat("é", 3000) // 6000 bytes, 3000 chars: kept whole, still marked
	got := formatMessagesForSummary([]model.ChatMessage{{Role: model.RoleUser, Content: long}})
	if want := "### User\n" + long + "...\n[Message truncated - 6000 chars total]"; got != want {
		t.Fatal("multi-byte message")
	}
	ascii := strings.Repeat("a", 6000)
	got = formatMessagesForSummary([]model.ChatMessage{{Role: model.RoleAssistant, Content: ascii}})
	if want := "### Assistant\n" + ascii[:5000] + "...\n[Message truncated - 6000 chars total]"; got != want {
		t.Fatal("ascii message")
	}
	if formatMessagesForSummary(nil) != "No messages in this conversation." {
		t.Fatal("empty")
	}
}
