package projects

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// pmGitIdentity isolates git from the user's config and gives commits an author.
func pmGitIdentity(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, k := range []string{"GIT_AUTHOR", "GIT_COMMITTER"} {
		t.Setenv(k+"_NAME", "Test")
		t.Setenv(k+"_EMAIL", "test@example.com")
	}
}

func TestInitGitInFolder(t *testing.T) {
	pmGitIdentity(t)
	h := newHarness(t)
	root := t.TempDir()

	withFiles := filepath.Join(root, "new", "app")
	os.MkdirAll(withFiles, 0o755)
	os.WriteFile(filepath.Join(withFiles, "main.go"), []byte("package main\n"), 0o644)
	if got := h.mustCall("init_git_in_folder", argsJSON(t, map[string]string{"path": withFiles})); got != argsJSON(t, withFiles) {
		t.Fatalf("result = %s", got)
	}
	if got := gitT(t, withFiles, "log", "--format=%s", "--name-only"); got != "Initial commit\n\nmain.go" {
		t.Fatalf("log = %q", got)
	}
	if _, err := h.call("init_git_in_folder", argsJSON(t, map[string]string{"path": withFiles})); err == nil || err.Error() != "Directory is already a git repository with commits" {
		t.Fatalf("second init: %v", err)
	}

	// Missing folder: created, and the empty commit fallback runs.
	missing := filepath.Join(root, "missing")
	h.mustCall("init_git_in_folder", argsJSON(t, map[string]string{"path": missing}))
	if got := gitT(t, missing, "log", "--format=%s"); got != "Initial commit" {
		t.Fatalf("empty folder log = %q", got)
	}

	// A repo without commits only gets the initial commit.
	noCommits := filepath.Join(root, "nocommits")
	os.MkdirAll(noCommits, 0o755)
	gitT(t, noCommits, "init")
	os.WriteFile(filepath.Join(noCommits, "a.txt"), []byte("a"), 0o644)
	h.mustCall("init_git_in_folder", argsJSON(t, map[string]string{"path": noCommits}))
	if got := gitT(t, noCommits, "ls-files"); got != "a.txt" {
		t.Fatalf("files = %q", got)
	}

	file := filepath.Join(root, "file")
	os.WriteFile(file, nil, 0o644)
	if _, err := h.call("init_git_in_folder", argsJSON(t, map[string]string{"path": file})); err == nil || err.Error() != "Path is not a directory: "+file {
		t.Fatalf("file: %v", err)
	}
}

func TestInitProject(t *testing.T) {
	pmGitIdentity(t)
	h := newHarness(t)
	path := filepath.Join(t.TempDir(), "fresh")
	h.save(&ProjectsData{Projects: []Project{{ID: "f", Name: "f", IsFolder: true}}})
	h.takeEvents()

	var project Project
	json.Unmarshal([]byte(h.mustCall("init_project", argsJSON(t, map[string]string{"path": path, "parentId": "f"}))), &project)
	if project.Name != "fresh" || project.Path != path || deref(project.ParentID) != "f" || project.DefaultBranch == "" || project.DefaultBranch == "HEAD" {
		t.Fatalf("project = %+v", project)
	}
	if got := gitT(t, path, "log", "--format=%s", "--name-only"); got != "jean's init vibe commit\n\n.gitkeep" {
		t.Fatalf("log = %q", got)
	}
	if events := h.takeEvents(); len(events) != 1 || events[0] != projectsInvalidated {
		t.Fatalf("events = %q", events)
	}
	if h.load().FindProject(project.ID) == nil {
		t.Fatal("project not saved")
	}
	if _, err := h.call("init_project", argsJSON(t, map[string]string{"path": path})); err == nil || err.Error() != "Directory is already a git repository" {
		t.Fatalf("second init: %v", err)
	}
}

func TestCreateBaseSessionReturnsTheStoredBase(t *testing.T) {
	h := newHarness(t)
	seedWorktrees(h, t.TempDir())
	h.takeEvents()
	var base Worktree
	json.Unmarshal([]byte(h.mustCall("create_base_session", `{"projectId":"p"}`)), &base)
	if base.ID != "base" || base.SessionType != SessionBase {
		t.Fatalf("base = %+v", base)
	}
	if events := h.takeEvents(); len(events) != 1 || events[0] != projectsInvalidated {
		t.Fatalf("events = %q", events)
	}
	if _, err := h.call("create_base_session", `{"projectId":"nope"}`); err == nil || err.Error() != "Base session not found for project: nope" {
		t.Fatalf("missing: %v", err)
	}
}

// pmRepoWithOrigin is a clone of a bare origin, plus a worktree on "feature"
// stored in Jean.
func pmRepoWithOrigin(t *testing.T, h *harness) (origin, worktree string) {
	root := t.TempDir()
	seed := initRepo(t, filepath.Join(root, "seed"))
	origin = filepath.Join(root, "origin.git")
	gitT(t, root, "clone", "--bare", seed, origin)
	repo := filepath.Join(root, "repo")
	gitT(t, root, "clone", origin, repo)
	gitT(t, repo, "config", "user.email", "test@example.com")
	gitT(t, repo, "config", "user.name", "Test")
	gitT(t, repo, "config", "commit.gpgsign", "false")
	worktree = filepath.Join(root, "feature")
	gitT(t, repo, "worktree", "add", "-b", "feature", worktree)
	h.save(&ProjectsData{
		Projects:  []Project{{ID: "p", Name: "p", Path: repo, DefaultBranch: "main"}},
		Worktrees: []Worktree{{ID: "w", ProjectID: "p", Name: "feature", Path: worktree, Branch: "feature"}},
	})
	return origin, worktree
}

func TestRebaseWorktreeCommitsRebasesAndPushes(t *testing.T) {
	h := newHarness(t)
	origin, worktree := pmRepoWithOrigin(t, h)

	// origin/main moves ahead; the worktree has a pending edit.
	upstream := filepath.Join(t.TempDir(), "upstream")
	gitT(t, filepath.Dir(upstream), "clone", origin, upstream)
	os.WriteFile(filepath.Join(upstream, "NEW"), []byte("x"), 0o644)
	gitT(t, upstream, "add", ".")
	gitT(t, upstream, "-c", "user.email=t@e", "-c", "user.name=T", "commit", "-m", "upstream")
	gitT(t, upstream, "push", "origin", "main")
	os.WriteFile(filepath.Join(worktree, "WORK"), []byte("y"), 0o644)

	if got := h.mustCall("rebase_worktree", `{"worktreeId":"w","commitMessage":"feat: work"}`); got != `"Rebase completed successfully"` {
		t.Fatalf("result = %s", got)
	}
	if got := gitT(t, worktree, "log", "--format=%s", "-3"); got != "feat: work\nupstream\ninit" {
		t.Fatalf("log = %q", got)
	}
	// The branch had no upstream, so the push fell back to `push -u origin HEAD`.
	if got := gitT(t, origin, "log", "--format=%s", "-1", "feature"); got != "feat: work" {
		t.Fatalf("pushed = %q", got)
	}
	if _, err := h.call("rebase_worktree", `{"worktreeId":"nope"}`); err == nil || err.Error() != "Worktree not found: nope" {
		t.Fatalf("missing: %v", err)
	}
}

func TestRebaseWorktreeAbortsOnConflict(t *testing.T) {
	h := newHarness(t)
	origin, worktree := pmRepoWithOrigin(t, h)
	upstream := filepath.Join(t.TempDir(), "upstream")
	gitT(t, filepath.Dir(upstream), "clone", origin, upstream)
	os.WriteFile(filepath.Join(upstream, "README"), []byte("theirs\n"), 0o644)
	gitT(t, upstream, "-c", "user.email=t@e", "-c", "user.name=T", "commit", "-am", "theirs")
	gitT(t, upstream, "push", "origin", "main")
	os.WriteFile(filepath.Join(worktree, "README"), []byte("ours\n"), 0o644)

	_, err := h.call("rebase_worktree", `{"worktreeId":"w"}`)
	if err == nil || !strings.HasPrefix(err.Error(), "Rebase failed (conflicts likely). Rebase has been aborted.\n") {
		t.Fatalf("err = %v", err)
	}
	if got := gitT(t, worktree, "log", "--format=%s", "-1"); got != "WIP: Committing changes before rebase" {
		t.Fatalf("log = %q", got)
	}
	if gitT(t, worktree, "status", "--porcelain") != "" {
		t.Fatal("rebase not aborted")
	}
}

func TestGetPRPrompt(t *testing.T) {
	h := newHarness(t)
	_, worktree := pmRepoWithOrigin(t, h)
	os.WriteFile(filepath.Join(worktree, "a"), []byte("a"), 0o644)
	os.WriteFile(filepath.Join(worktree, "b"), []byte("b"), 0o644)

	var prompt string
	json.Unmarshal([]byte(h.mustCall("get_pr_prompt", argsJSON(t, map[string]string{"worktreePath": worktree}))), &prompt)
	for _, want := range []string{
		"The user likes the state of the code and wants to open a PR.\n\n## Context\n- Worktree ID: w\n- Uncommitted changes: 2\n- Current branch: feature\n- Target branch: origin/main\n- Upstream: none\n",
		"use `git push -u origin feature` if no upstream exists",
		"`gh pr create --base main`",
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("prompt missing %q:\n%s", want, prompt)
		}
	}
	if strings.Contains(prompt, "PR Description Template") {
		t.Fatal("template section without a template")
	}

	os.MkdirAll(filepath.Join(worktree, ".github"), 0o755)
	os.WriteFile(filepath.Join(worktree, ".github", "pull_request_template.md"), []byte("## Summary"), 0o644)
	json.Unmarshal([]byte(h.mustCall("get_pr_prompt", argsJSON(t, map[string]string{"worktreePath": worktree}))), &prompt)
	if !strings.HasSuffix(prompt, "ask the user for help.\n\n## PR Description Template\n\nThis workspace has a PR template, which is provided below. Use it for writing the PR description, filling it in based on the changes made.\n\n```markdown\n## Summary\n```") {
		t.Fatalf("template section:\n%s", prompt)
	}
	if _, err := h.call("get_pr_prompt", `{"worktreePath":"/nope"}`); err == nil || err.Error() != "Worktree not found: /nope" {
		t.Fatalf("missing: %v", err)
	}
}

func TestGetReviewPrompt(t *testing.T) {
	h := newHarness(t)
	_, worktree := pmRepoWithOrigin(t, h)
	args := argsJSON(t, map[string]string{"worktreePath": worktree})

	if _, err := h.call("get_review_prompt", args); err == nil || err.Error() != "No changes to review. The branch is identical to the target branch and there are no uncommitted changes." {
		t.Fatalf("no changes: %v", err)
	}

	os.WriteFile(filepath.Join(worktree, "README"), []byte("changed\n"), 0o644)
	gitT(t, worktree, "commit", "-am", "edit readme")
	os.WriteFile(filepath.Join(worktree, "README"), []byte("dirty\n"), 0o644)
	os.WriteFile(filepath.Join(worktree, "new.txt"), []byte("hello\n"), 0o644)
	os.WriteFile(filepath.Join(worktree, "bin"), []byte{0xff, 0xfe}, 0o644)

	var resp ReviewPromptResponse
	json.Unmarshal([]byte(h.mustCall("get_review_prompt", args)), &resp)
	p := resp.Prompt
	if !strings.HasPrefix(p, "# Code Review: feature\n\nTarget branch: origin/main\n\n## Code Review Instructions") {
		t.Fatalf("head:\n%s", p[:200])
	}
	for _, want := range []string{
		"- Add null check: if (value != null) { doSomething(value) }",
		"---\n\n## Uncommitted Changes\n\n### Modified Files\n\n```diff\ndiff --git a/README b/README",
		"\n### New Untracked Files\n\n```\n\n--- New file: bin (binary or unreadable)\n\n--- New file: new.txt\nhello\n\n\n```\n",
		"## Commit History\n\n",
		" edit readme\n## Full Diff\n\n```diff\ndiff --git a/README b/README",
	} {
		if !strings.Contains(p, want) {
			t.Fatalf("prompt missing %q:\n%s", want, p)
		}
	}
}

func TestRebaseWorktreeStopsOnUnseenRemoteCommits(t *testing.T) {
	h := newHarness(t)
	origin, worktree := pmRepoWithOrigin(t, h)
	commit := func(dir, name string) {
		t.Helper()
		os.WriteFile(filepath.Join(dir, name), []byte(name), 0o644)
		gitT(t, dir, "add", ".")
		gitT(t, dir, "-c", "user.email=t@e", "-c", "user.name=T", "commit", "-m", name)
	}
	commit(worktree, "mine")
	gitT(t, worktree, "push", "-u", "origin", "feature")
	other := filepath.Join(t.TempDir(), "other")
	gitT(t, filepath.Dir(other), "clone", "-b", "feature", origin, other)
	commit(other, "theirs")
	gitT(t, other, "push", "origin", "feature")
	gitT(t, worktree, "fetch", "origin") // as a background fetch does
	os.WriteFile(filepath.Join(worktree, "PENDING"), []byte("p"), 0o644)

	_, err := h.call("rebase_worktree", `{"worktreeId":"w"}`)
	if err == nil || !strings.Contains(err.Error(), "git pull --no-rebase origin feature") {
		t.Fatalf("err = %v", err)
	}
	if got := gitT(t, origin, "log", "--format=%s", "-1", "feature"); got != "theirs" {
		t.Fatalf("remote tip = %q", got)
	}
	if got := gitT(t, worktree, "log", "--format=%s", "-1"); got != "mine" {
		t.Fatalf("the stop changed the worktree: %q", got)
	}

	gitT(t, worktree, "-c", "user.email=t@e", "-c", "user.name=T", "pull", "--no-rebase", "origin", "feature")
	h.mustCall("rebase_worktree", `{"worktreeId":"w"}`)
	if gitT(t, origin, "rev-parse", "feature") != gitT(t, worktree, "rev-parse", "HEAD") {
		t.Fatal("rebased branch was not pushed")
	}
}
