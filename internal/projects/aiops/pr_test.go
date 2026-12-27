package aiops

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/projects"
)

func TestPRHelpers(t *testing.T) {
	if n, url, err := parsePROutput("https://github.com/acme/app/pull/123\n"); err != nil || n != 123 || url != "https://github.com/acme/app/pull/123" {
		t.Errorf("parse: %d %q %v", n, url, err)
	}
	if _, _, err := parsePROutput("created"); err == nil || err.Error() != "Failed to parse PR number from: created" {
		t.Errorf("parse error: %v", err)
	}
	if selectTargetBranch("", " ", "main") != "main" || selectTargetBranch("", "develop", "main") != "develop" || selectTargetBranch("release", "develop", "main") != "release" {
		t.Error("target branch order")
	}
	diff := "diff --git a/a b/a\n" + strings.Repeat("x", 50) + "\ndiff --git a/b b/b\n" + strings.Repeat("y", 50) + "\ndiff --git a/c b/c\nz"
	got := truncateDiffAtFileBoundaries(diff, 90)
	if !strings.HasPrefix(got, "diff --git a/a b/a\n") || strings.Contains(got, "a/b b/b") || !strings.Contains(got, "a/c b/c\nz") ||
		!strings.HasSuffix(got, "\n\n[1 file(s) omitted — diff was 160 chars total]") {
		t.Errorf("truncate: %q", got)
	}
}

func TestClosesIssue(t *testing.T) {
	for body, want := range map[string]bool{
		"## Summary\n\nfixes #1":   true,
		"Shows days (Closes: #1).": true,
		"Resolved #1":              true,
		"fixes #12":                false,
		"Related to #1":            false,
		"prefixes #1":              false,
		"":                         false,
	} {
		if got := closesIssue(body, 1); got != want {
			t.Errorf("closesIssue(%q) = %v", body, got)
		}
	}
}

func TestPRCreationRegistry(t *testing.T) {
	h := newHarness(t)
	if got := h.mustCall("cancel_create_pr_with_ai_content", map[string]any{"worktreePath": "/nope"}); got != "false" {
		t.Errorf("cancel without run: %s", got)
	}
	c, ctx, err := beginPRCreation(t.Context(), "/wt")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := beginPRCreation(t.Context(), "/wt"); err == nil || err.Error() != "PR creation is already running for this worktree" {
		t.Errorf("second begin: %v", err)
	}
	if got := h.mustCall("cancel_create_pr_with_ai_content", map[string]any{"worktreePath": "/wt"}); got != "true" {
		t.Errorf("cancel: %s", got)
	}
	if err := c.check(); err == nil || err.Error() != "PR creation cancelled" {
		t.Errorf("check: %v", err)
	}
	if ctx.Err() == nil {
		t.Error("cancel did not stop the run context")
	}
	finishPRCreation("/wt", c)
	if c2, _, err := beginPRCreation(t.Context(), "/wt"); err != nil {
		t.Errorf("begin after finish: %v", err)
	} else {
		finishPRCreation("/wt", c2)
	}
}

// prRepo is a repository on branch feature with one commit ahead of
// origin/main and one uncommitted change, stored as worktree wt1.
func prRepo(t *testing.T, h harness) string {
	repo, _ := gitRepoWithOrigin(t)
	git(t, repo, "checkout", "-q", "-b", "feature")
	writeFile(t, filepath.Join(repo, "thing.txt"), "thing\n")
	git(t, repo, "add", "-A")
	git(t, repo, "commit", "-q", "-m", "feat: thing (#5)")
	writeFile(t, filepath.Join(repo, "more.txt"), "more\n")
	data, _ := projects.LoadProjectsData(h.rt)
	linearID := "ENG-1"
	data.AddProject(projects.Project{ID: "p1", Name: "app", Path: repo, DefaultBranch: "main"})
	data.AddWorktree(projects.Worktree{ID: "wt1", ProjectID: "p1", Path: repo, Branch: "feature", LinearIssueIdentifier: &linearID})
	if err := projects.SaveProjectsData(h.rt, data); err != nil {
		t.Fatal(err)
	}
	return repo
}

func prReply(_ model.Backend, req backend.OneShotRequest) (string, error) {
	if req.JSONSchema == commitMessageSchema {
		return `{"message":"feat: add more file"}`, nil
	}
	return `{"title":"feat: thing","body":"## Summary\n- Thing (#5)"}`, nil
}

func TestCreatePRWithAIContent(t *testing.T) {
	h := newHarness(t)
	repo := prRepo(t, h)
	h.writePreferences(`{"magic_prompt_backends":{"pr_content_backend":"cursor"}}`)
	calls := fakeGh(t, h.rt, `case "$1 $2" in
"pr view") if [ "$3" = "5" ]; then echo '{"number":5,"title":"Thing","body":"Closes #9","closingIssuesReferences":[],"commits":[]}'; else echo 'no pull requests found' >&2; exit 1; fi ;;
"pr create") echo 'https://github.com/acme/app/pull/12' ;;
*) exit 1 ;;
esac`)
	shots := setOneShot(t, prReply)

	got := h.mustCall("create_pr_with_ai_content", map[string]any{"worktreePath": repo, "model": "opus", "reasoningEffort": "max"})
	if got != `{"pr_number":12,"pr_url":"https://github.com/acme/app/pull/12","title":"feat: thing","existing":false}` {
		t.Fatalf("got %s", got)
	}
	if subject := git(t, repo, "log", "-1", "--format=%s"); strings.TrimSpace(subject) != "feat: add more file" {
		t.Errorf("auto-commit %q", subject)
	}
	if remote := git(t, repo, "ls-remote", "origin", "feature"); remote == "" {
		t.Error("branch not pushed")
	}
	recorded := shots()
	if len(recorded) != 2 {
		t.Fatalf("one-shots %d", len(recorded))
	}
	pr := recorded[1]
	if pr.backend != model.BackendCursor || pr.req.Model != "opus" || pr.req.Effort != "max" || pr.req.JSONSchema != prContentSchema {
		t.Errorf("pr request %+v on %v", pr.req, pr.backend)
	}
	for _, want := range []string{"<source_branch>feature</source_branch>", "<target_branch>main</target_branch>", "<commit_count>2</commit_count>", "- PR #5: Thing", "+more"} {
		if !strings.Contains(pr.req.Prompt, want) {
			t.Errorf("prompt lacks %q:\n%s", want, pr.req.Prompt)
		}
	}
	lines := readLines(t, calls)
	if !strings.Contains(strings.Join(lines, "\n"), "pr create --base main --title feat: thing --body ## Summary\n") {
		t.Errorf("gh create %q", lines)
	}
	if !strings.Contains(strings.Join(lines, "\n"), "- Thing (#5, closes #9)\n\n---\n\nAddresses ENG-1") {
		t.Errorf("body refs missing: %q", lines)
	}
}

func TestCreateDraftPRSavesTheLink(t *testing.T) {
	h := newHarness(t)
	repo := prRepo(t, h)
	calls := fakeGh(t, h.rt, `case "$1 $2" in
"pr create") echo 'https://github.com/acme/app/pull/12' ;;
*) exit 1 ;;
esac`)
	setOneShot(t, prReply)
	h.mustCall("create_pr_with_ai_content", map[string]any{"worktreePath": repo, "draft": true})
	if lines := strings.Join(readLines(t, calls), "\n"); !strings.Contains(lines, "--draft") {
		t.Errorf("not a draft: %q", lines)
	}
	data, _ := projects.LoadProjectsData(h.rt)
	if wt := data.FindWorktree("wt1"); wt.PRNumber == nil || *wt.PRNumber != 12 || *wt.PRURL != "https://github.com/acme/app/pull/12" {
		t.Errorf("link not saved: %+v", wt)
	}
}

func TestCreatePRLinksExistingPR(t *testing.T) {
	h := newHarness(t)
	repo := prRepo(t, h)
	fakeGh(t, h.rt, `if [ "$1 $2 $3" = "pr view --json" ]; then echo '{"number":7,"url":"https://github.com/acme/app/pull/7","title":"Old"}'; else exit 1; fi`)
	setOneShot(t, prReply)
	got := h.mustCall("create_pr_with_ai_content", map[string]any{"worktreePath": repo})
	if got != `{"pr_number":7,"pr_url":"https://github.com/acme/app/pull/7","title":"Old","existing":true}` {
		t.Fatalf("got %s", got)
	}
	data, _ := projects.LoadProjectsData(h.rt)
	if wt := data.FindWorktree("wt1"); wt.PRNumber == nil || *wt.PRNumber != 7 || *wt.PRURL != "https://github.com/acme/app/pull/7" {
		t.Errorf("link not saved: %+v", wt)
	}
}

func TestCreatePRErrors(t *testing.T) {
	h := newHarness(t)
	repo, _ := gitRepoWithOrigin(t)
	setOneShot(t, prReply)
	if _, err := h.call("create_pr_with_ai_content", map[string]any{"worktreePath": repo}); err == nil || err.Error() != "Worktree not found: "+repo {
		t.Errorf("unknown worktree: %v", err)
	}
	h.addWorktree(repo, repo, "main")
	if _, err := h.call("create_pr_with_ai_content", map[string]any{"worktreePath": repo}); err == nil || err.Error() != "Cannot create PR: current branch 'main' is the same as target branch" {
		t.Errorf("same branch: %v", err)
	}
	// The registry entry is released after each run.
	if _, err := h.call("create_pr_with_ai_content", map[string]any{"worktreePath": repo}); err == nil || strings.Contains(err.Error(), "already running") {
		t.Errorf("registry leak: %v", err)
	}
}

func TestCancelCreatePRStopsBeforeGh(t *testing.T) {
	h := newHarness(t)
	repo := prRepo(t, h)
	git(t, repo, "add", "-A")
	git(t, repo, "commit", "-q", "-m", "feat: add more file")
	calls := fakeGh(t, h.rt, "exit 1")
	started, release := make(chan struct{}), make(chan struct{})
	setOneShot(t, func(model.Backend, backend.OneShotRequest) (string, error) {
		close(started)
		<-release
		return `{"title":"feat: thing","body":"b"}`, nil
	})
	done := make(chan error, 1)
	go func() {
		_, err := h.call("create_pr_with_ai_content", map[string]any{"worktreePath": repo})
		done <- err
	}()
	<-started
	if _, err := h.call("create_pr_with_ai_content", map[string]any{"worktreePath": repo}); err == nil || err.Error() != "PR creation is already running for this worktree" {
		t.Errorf("concurrent run: %v", err)
	}
	if got := h.mustCall("cancel_create_pr_with_ai_content", map[string]any{"worktreePath": repo}); got != "true" {
		t.Errorf("cancel %s", got)
	}
	close(release)
	select {
	case err := <-done:
		if err == nil || err.Error() != "PR creation cancelled" {
			t.Errorf("result: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("create did not return")
	}
	for _, line := range readLines(t, calls) {
		if strings.HasPrefix(line, "pr create") {
			t.Errorf("gh pr create ran after cancel")
		}
	}
}
