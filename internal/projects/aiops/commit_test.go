package aiops

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/preferences"
	"github.com/coollabsio/jean/internal/projects"
)

func TestValidateCommitMessage(t *testing.T) {
	rejected := map[string]string{
		"chore: inspect commit message guidance":           "meta",
		"chore: update files":                              "generic",
		"chore(commit): inspect commit-message skill":      "meta",
		"chore: inspect staged changes for commit message": "meta",
		"":                                 "empty",
		"Add stuff":                        "Conventional Commits",
		"feat: " + strings.Repeat("x", 67): "72",
		"docs: describe the diff format":   "meta",
		"fix(ui): tweak prompt colors":     "meta",
	}
	for msg, want := range rejected {
		if err := validateCommitMessage(msg); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", msg, err, want)
		}
	}
	for _, msg := range []string{
		"fix(commit): reject generic AI commit subjects",
		"fix(chat): preserve mobile toolbar actions",
		"ci(nightly): drop macOS amd64 build artifacts",
		"build(release): assert package version before publishing",
		"feat!: drop legacy config\n\nBody line",
	} {
		if err := validateCommitMessage(msg); err != nil {
			t.Errorf("%q rejected: %v", msg, err)
		}
	}
}

func TestCommitMessageHelpers(t *testing.T) {
	msg := "feat(chat): add steering\n\nKeep body line.\n\nCo-Authored-By: Claude <noreply@anthropic.com>\nco-authored-by: Bot <bot@example.com>\n"
	if got := stripCoAuthoredByTrailers(msg); got != "feat(chat): add steering\n\nKeep body line." {
		t.Errorf("strip: %q", got)
	}
	if got := stripCoAuthoredByTrailers("fix: keep me"); got != "fix: keep me" {
		t.Errorf("strip plain: %q", got)
	}
	if got := addCommitPromptRule("Intro\n\nRules:\n- Existing\n\nDiff", "New rule"); got != "Intro\n\nRules:\n- New rule\n- Existing\n\nDiff" {
		t.Errorf("rule insert: %q", got)
	}
	if got := addCommitPromptRule("Custom prompt", "New rule"); got != "Custom prompt\n\nAdditional rule:\n- New rule" {
		t.Errorf("rule append: %q", got)
	}
	if pickFallbackCommitMessage("fix: first", "ci(nightly): retry") != "ci(nightly): retry" ||
		pickFallbackCommitMessage("fix: first", "") != "fix: first" ||
		!strings.HasPrefix(pickFallbackCommitMessage("", "   "), "chore:") {
		t.Error("fallback order")
	}
	retry := buildCommitRetryPrompt("Generate.\nDiff:\n+new behavior", "commit message is meta/generic")
	if !strings.Contains(retry, "Previous generated commit message was rejected: commit message is meta/generic") || !strings.HasSuffix(retry, "+new behavior") {
		t.Errorf("retry prompt: %q", retry)
	}
}

func TestResolveCommitMessageModel(t *testing.T) {
	prefs := preferences.Default()
	prefs.SelectedCodexModel = "gpt-5.4"
	if got := resolveCommitMessageModel(model.BackendCodex, "sonnet", prefs); got != "gpt-5.4" {
		t.Errorf("stale claude model: %s", got)
	}
	prefs.SelectedCodexModel = "invalid"
	if got := resolveCommitMessageModel(model.BackendCodex, "sonnet", prefs); got != "gpt-6.3-astra" {
		t.Errorf("invalid preference: %s", got)
	}
	if got := resolveCommitMessageModel(model.BackendCodex, "gpt-5.6-terra", preferences.Default()); got != "gpt-5.6-terra" {
		t.Errorf("explicit codex: %s", got)
	}
	if got := resolveCommitMessageModel(model.BackendClaude, "  ", prefs); got != "sonnet" {
		t.Errorf("blank: %s", got)
	}
}

func TestTruncateStagedDiff(t *testing.T) {
	small := "diff --git a/x b/x\n@@ -1 +1 @@\n-a\n+b\n"
	if truncateStagedDiff(small) != small {
		t.Error("small diff changed")
	}
	file := func(name string, lines int) string {
		var b strings.Builder
		b.WriteString("diff --git a/" + name + " b/" + name + "\nindex 1..2\n--- a/" + name + "\n+++ b/" + name + "\n@@ -1 +1 @@\n")
		for i := 0; i < lines; i++ {
			b.WriteString("+" + strings.Repeat("y", 200) + "\n")
		}
		return b.String()
	}
	raw := file("a", 60) + file("b", 10) + file("c", 40)
	got := truncateStagedDiff(raw)
	if !strings.Contains(got, "+++ b/a\n@@ -1 +1 @@\n") || !strings.Contains(got, "\n[... 11 more lines in this file]") {
		t.Errorf("per-file cut missing:\n%s", got[:200])
	}
	if !strings.HasSuffix(got, "\n[... 1 more files omitted]") || strings.Contains(got, "b/c") {
		t.Errorf("budget cut: %q", got[len(got)-80:])
	}
	if len(got) > diffMaxChars+100 {
		t.Errorf("too long: %d", len(got))
	}
}

func TestCommitJobRegistry(t *testing.T) {
	r := &commitJobRegistry{jobs: map[string]*CommitJob{}}
	job, isNew, err := r.tryInsertRunning("job-1", "/tmp/wt")
	if err != nil || !isNew || job.Status != CommitJobRunning {
		t.Fatalf("insert: %+v %v %v", job, isNew, err)
	}
	if same, isNew, _ := r.tryInsertRunning("job-2", "/tmp/wt"); isNew || same.ID != "job-1" {
		t.Errorf("running worktree not reused: %+v", same)
	}
	if same, isNew, _ := r.tryInsertRunning("job-1", "/tmp/wt"); isNew || same.ID != "job-1" {
		t.Errorf("repeated id: %+v", same)
	}
	if _, _, err := r.tryInsertRunning("job-1", "/tmp/other"); err == nil || err.Error() != "Commit job id is already used by another worktree" {
		t.Errorf("id reuse: %v", err)
	}
	done := r.finish("job-1", &CreateCommitResponse{CommitHash: "abc123"}, nil)
	if done.Status != CommitJobCompleted || done.Response.CommitHash != "abc123" || done.Error != nil {
		t.Errorf("completed: %+v", done)
	}
	if _, isNew, _ := r.tryInsertRunning("job-3", "/tmp/wt"); !isNew {
		t.Error("finished job still reserves the worktree")
	}
	failed := r.finish("job-3", nil, errors.New("boom"))
	if b, _ := json.Marshal(failed); !strings.Contains(string(b), `"status":"failed","response":null,"error":"boom"`) || !strings.Contains(string(b), `"worktreePath":"/tmp/wt"`) {
		t.Errorf("failed json: %s", b)
	}
}

// commitRepo is a repository with origin and one uncommitted change.
func commitRepo(t *testing.T) (string, string) {
	repo, bare := gitRepoWithOrigin(t)
	writeFile(t, filepath.Join(repo, "feature.txt"), "new\n")
	return repo, bare
}

func TestCreateCommitWithAIRetriesStripsAndPushes(t *testing.T) {
	h := newHarness(t)
	repo, bare := commitRepo(t)
	h.writePreferences(`{"magic_prompt_backends":{"commit_message_backend":"opencode"},"commit_close_issue":true}`)
	data, _ := projects.LoadProjectsData(h.rt)
	issue := uint32(42)
	data.AddProject(projects.Project{ID: "p1", Name: "app", Path: repo, DefaultBranch: "main"})
	data.AddWorktree(projects.Worktree{ID: "wt1", ProjectID: "p1", Path: repo, Branch: "main", IssueNumber: &issue})
	_ = projects.SaveProjectsData(h.rt, data)

	replies := []string{`{"message":"chore: update files"}`, "Here: {\"message\":\"feat(x): add feature file\\n\\nCo-Authored-By: Bot <b@x>\"}"}
	shots := setOneShot(t, func(model.Backend, backend.OneShotRequest) (string, error) {
		r := replies[0]
		replies = replies[1:]
		return r, nil
	})

	got := h.mustCall("create_commit_with_ai", map[string]any{"worktreePath": repo, "push": true, "reasoningEffort": "low"})
	var resp CreateCommitResponse
	_ = json.Unmarshal([]byte(got), &resp)
	if resp.Message != "feat(x): add feature file" || !resp.Pushed || resp.CommitHash == "" || resp.PushFellBack {
		t.Fatalf("response %s", got)
	}
	if !strings.Contains(got, `"commit_hash":`) || !strings.Contains(got, `"push_permission_denied":false`) {
		t.Errorf("json shape %s", got)
	}
	if log := git(t, repo, "log", "-1", "--format=%B"); strings.TrimSpace(log) != "feat(x): add feature file" {
		t.Errorf("commit message %q", log)
	}
	if head := git(t, bare, "rev-parse", "main"); strings.TrimSpace(head) != resp.CommitHash {
		t.Errorf("not pushed: %s vs %s", head, resp.CommitHash)
	}
	calls := shots()
	if len(calls) != 2 || calls[0].backend != model.BackendOpencode || calls[0].req.JSONSchema != commitMessageSchema || calls[0].req.Effort != "low" {
		t.Fatalf("calls %+v", calls)
	}
	first, second := calls[0].req.Prompt, calls[1].req.Prompt
	if !strings.Contains(first, "Rules:\n- Add a \"Closes #42\" footer line") || !strings.Contains(first, "feature.txt") {
		t.Errorf("prompt:\n%s", first)
	}
	if !strings.HasPrefix(second, "Previous generated commit message was rejected: commit message is too generic") || !strings.HasSuffix(second, first) {
		t.Errorf("retry prompt:\n%s", second)
	}
}

func TestCreateCommitWithAINothingToDo(t *testing.T) {
	h := newHarness(t)
	repo, _ := gitRepoWithOrigin(t)
	setOneShot(t, func(model.Backend, backend.OneShotRequest) (string, error) {
		t.Fatal("unexpected one-shot")
		return "", nil
	})
	if _, err := h.call("create_commit_with_ai", map[string]any{"worktreePath": repo}); err == nil || err.Error() != "No changes to commit" {
		t.Errorf("no changes: %v", err)
	}
	if _, err := h.call("create_commit_with_ai", map[string]any{"worktreePath": repo, "push": true}); err == nil || err.Error() != "Nothing to commit or push" {
		t.Errorf("nothing to push: %v", err)
	}
	if _, err := h.call("create_commit_with_ai", map[string]any{}); err == nil || err.Error() != "Missing field: worktree_path" {
		t.Errorf("missing arg: %v", err)
	}
}

func TestCreateCommitWithAISpecificFilesAndOptionRemote(t *testing.T) {
	h := newHarness(t)
	repo, _ := commitRepo(t)
	writeFile(t, filepath.Join(repo, "other.txt"), "keep unstaged\n")
	setOneShot(t, func(model.Backend, backend.OneShotRequest) (string, error) {
		return `{"message":"feat: add feature file"}`, nil
	})
	got := h.mustCall("create_commit_with_ai", map[string]any{"worktreePath": repo, "specificFiles": []string{"feature.txt"}})
	if !strings.Contains(got, `"pushed":false`) {
		t.Errorf("response %s", got)
	}
	if files := git(t, repo, "show", "--name-only", "--format=", "HEAD"); strings.TrimSpace(files) != "feature.txt" {
		t.Errorf("committed %q", files)
	}
	// A remote that looks like an option is refused before git runs.
	if _, err := h.call("create_commit_with_ai", map[string]any{"worktreePath": repo, "push": true, "remote": "--receive-pack=touch /tmp/x"}); err == nil || !strings.HasPrefix(err.Error(), "Invalid remote name") {
		t.Errorf("option remote: %v", err)
	}
}

func TestStartCommitJobRunsInBackground(t *testing.T) {
	h := newHarness(t)
	repo, _ := commitRepo(t)
	release := make(chan struct{})
	setOneShot(t, func(model.Backend, backend.OneShotRequest) (string, error) {
		<-release
		return `{"message":"feat: add feature file"}`, nil
	})
	first := h.mustCall("start_commit_job", map[string]any{"jobId": "job-a", "worktreePath": repo, "push": false})
	if !strings.Contains(first, `"id":"job-a"`) || !strings.Contains(first, `"status":"running"`) {
		t.Fatalf("start %s", first)
	}
	// A second start for the same worktree returns the running job.
	if again := h.mustCall("start_commit_job", map[string]any{"jobId": "job-b", "worktreePath": repo}); !strings.Contains(again, `"id":"job-a"`) {
		t.Errorf("second start %s", again)
	}
	close(release)
	deadline := time.Now().Add(10 * time.Second)
	var job string
	for time.Now().Before(deadline) {
		job = h.mustCall("get_commit_job", map[string]any{"jobId": "job-a"})
		if !strings.Contains(job, `"running"`) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !strings.Contains(job, `"status":"completed"`) || !strings.Contains(job, `"message":"feat: add feature file"`) {
		t.Fatalf("job %s", job)
	}
	var updates []string
	for _, e := range h.eventLog() {
		if strings.HasPrefix(e, "commit-job:updated ") {
			updates = append(updates, e)
		}
	}
	if len(updates) != 2 || !strings.Contains(updates[0], `"running"`) || !strings.Contains(updates[1], `"completed"`) {
		t.Errorf("events %q", updates)
	}
	if got := h.mustCall("get_commit_job", map[string]any{"jobId": "nope"}); got != "null" {
		t.Errorf("unknown job %s", got)
	}
}

func TestMergeCommitMessageHook(t *testing.T) {
	h := newHarness(t)
	repo, _ := commitRepo(t)
	git(t, repo, "add", "-A")
	h.writePreferences(`{"magic_prompt_backends":{"commit_message_backend":"grok"},"magic_prompt_efforts":{"commit_message_effort":"high"}}`)
	shots := setOneShot(t, func(model.Backend, backend.OneShotRequest) (string, error) {
		return `{"message":"feat: add feature file"}`, nil
	})
	msg, err := projects.GenerateMergeCommitMessage(h.rt, repo, "wt1")
	if err != nil || msg != "feat: add feature file" {
		t.Fatalf("message %q %v", msg, err)
	}
	c := shots()[0]
	if c.backend != model.BackendGrok || c.req.Effort != "high" || c.req.Model != "sonnet" || !strings.Contains(c.req.Prompt, "+new") {
		t.Errorf("request %+v on %v", c.req, c.backend)
	}
	setOneShot(t, func(model.Backend, backend.OneShotRequest) (string, error) {
		return "", errors.New("Grok CLI not installed")
	})
	if _, err := projects.GenerateMergeCommitMessage(h.rt, repo, "wt1"); err == nil {
		t.Error("expected the failure so the merge falls back")
	}
}

func TestCreateCommitWithAIPushesToLinkedPR(t *testing.T) {
	h := newHarness(t)
	t.Cleanup(resetCrossSlice)
	resetCrossSlice()
	crossMu.Lock()
	gitPushReply = `{"fellBack":true,"permissionDenied":true}`
	crossMu.Unlock()
	repo, bare := commitRepo(t)
	h.addWorktree(repo, repo, "main")
	setOneShot(t, func(model.Backend, backend.OneShotRequest) (string, error) {
		return `{"message":"feat: add feature file"}`, nil
	})

	got := h.mustCall("create_commit_with_ai", map[string]any{"worktreePath": repo, "push": true, "prNumber": 9})
	if !strings.Contains(got, `"pushed":true,"push_fell_back":true,"push_permission_denied":true`) {
		t.Errorf("response %s", got)
	}
	pushes := recordedGitPushes()
	if len(pushes) != 1 || pushes[0]["worktreePath"] != repo || pushes[0]["prNumber"] != float64(9) {
		t.Errorf("git_push calls %v", pushes)
	}
	// The PR-aware push owns the push; no plain `git push` ran.
	if head := git(t, bare, "rev-parse", "main"); strings.TrimSpace(head) == strings.TrimSpace(git(t, repo, "rev-parse", "HEAD")) {
		t.Error("plain push ran")
	}
}

func TestCreateCommitWithAIBaseSessionDropsPRLink(t *testing.T) {
	h := newHarness(t)
	t.Cleanup(resetCrossSlice)
	resetCrossSlice()
	repo, bare := commitRepo(t)
	data, _ := projects.LoadProjectsData(h.rt)
	pr, url := uint32(9), "https://github.com/acme/app/pull/9"
	data.AddProject(projects.Project{ID: "p1", Name: "app", Path: repo, DefaultBranch: "main"})
	data.AddWorktree(projects.Worktree{ID: "base", ProjectID: "p1", Path: repo, Branch: "main", SessionType: projects.SessionBase, PRNumber: &pr, PRURL: &url})
	_ = projects.SaveProjectsData(h.rt, data)
	setOneShot(t, func(model.Backend, backend.OneShotRequest) (string, error) {
		return `{"message":"feat: add feature file"}`, nil
	})

	got := h.mustCall("create_commit_with_ai", map[string]any{"worktreePath": repo, "push": true, "prNumber": 9})
	var resp CreateCommitResponse
	_ = json.Unmarshal([]byte(got), &resp)
	if !resp.Pushed || len(recordedGitPushes()) != 0 {
		t.Fatalf("response %s, git_push calls %v", got, recordedGitPushes())
	}
	if head := git(t, bare, "rev-parse", "main"); strings.TrimSpace(head) != resp.CommitHash {
		t.Errorf("not pushed to origin")
	}
	data, _ = projects.LoadProjectsData(h.rt)
	if wt := data.FindWorktree("base"); wt.PRNumber != nil || wt.PRURL != nil {
		t.Errorf("base PR link kept: %+v", wt)
	}
}
