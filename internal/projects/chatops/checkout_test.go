package chatops

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/projects"
)

// coPRView is a fake `gh pr view` answer for PR number on head into base.
func coPRView(number int, head, base string) string {
	return fmt.Sprintf(`{"number":%d,"title":"Add feature","body":"PR body","state":"OPEN",`+
		`"headRefName":%q,"baseRefName":%q,"url":"https://github.com/acme/app/pull/%d",`+
		`"comments":[{"body":"looks good","author":{"login":"rev"},"createdAt":"2026-01-01T00:00:00Z"}],"reviews":[]}`,
		number, head, base, number)
}

// coFakeGh answers `gh pr view` with view, checks out `gh pr checkout -b
// <branch>` with git (or fails when checkout is "fail") and prints a diff.
func coFakeGh(t *testing.T, h *harness, view, checkout string) string {
	t.Helper()
	if checkout == "" {
		checkout = `git checkout -q -b "$5"`
	}
	return fakeGh(t, h, `case "$1 $2" in
"pr view") cat <<'JSON'
`+view+`
JSON
;;
"pr checkout") `+checkout+` ;;
"pr diff") echo "diff --git a/f b/f" ;;
esac`)
}

func coCheckout(p *cwProject, number int) projects.Worktree {
	p.h.t.Helper()
	return decode[projects.Worktree](p.h.t, p.h.mustCall("checkout_pr", fmt.Sprintf(`{"projectId":"p1","prNumber":%d}`, number)))
}

// newCOGitHubProject is a project whose origin is github.com/acme/app, with
// https disabled for git so nothing reaches the network: fetches fail and
// fall back to local branches.
func newCOGitHubProject(t *testing.T) *cwProject {
	t.Helper()
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "protocol.https.allow")
	t.Setenv("GIT_CONFIG_VALUE_0", "never")
	p := newCWProject(t, false)
	gitT(t, p.repo, "remote", "add", "origin", "https://github.com/acme/app.git")
	return p
}

// newCOPRRefProject is a project cloned from a local origin that has the PR
// head at refs/pull/<number>/head, so fetching the PR by hand works.
func newCOPRRefProject(t *testing.T, number int) *cwProject {
	t.Helper()
	r := newPRRepos(t)
	p := newCWProject(t, false)
	p.repo = r.clone
	data := p.h.load()
	data.Projects[0].Path = r.clone
	p.h.save(data)
	gitT(t, r.clone, "checkout", "-q", "-b", "pr-head")
	commitFile(t, r.clone, "pr.txt", "from the PR\n")
	gitT(t, r.clone, "push", "-q", "origin", fmt.Sprintf("pr-head:refs/pull/%d/head", number))
	gitT(t, r.clone, "checkout", "-q", "main")
	gitT(t, r.clone, "branch", "-q", "-D", "pr-head")
	return p
}

func TestCOCheckoutPRWithGh(t *testing.T) {
	p := newCOGitHubProject(t)
	commitFile(t, p.repo, "jean.json", `{"scripts":{"setup":"echo \"on $JEAN_BRANCH\""}}`)
	log := coFakeGh(t, p.h, coPRView(5, "feature-x", "main"), "")
	// An active record holds the PR's name; a legacy archived record of the
	// same PR is dropped first, so the name is -2, not -3.
	// Records whose path is missing are dropped on load.
	dir := t.TempDir()
	data := p.h.load()
	data.Worktrees = append(data.Worktrees,
		projects.Worktree{ID: "active", ProjectID: "p1", Name: "pr-5-feature-x", Path: dir, Branch: "x", Order: 1},
		projects.Worktree{ID: "archived5", ProjectID: "p1", Name: "pr-5-feature-x-2", Path: dir, Branch: "y",
			PRNumber: core.Ptr(uint32(5)), ArchivedAt: core.Ptr(uint64(1))},
		projects.Worktree{ID: "archived6", ProjectID: "p1", Name: "pr-6", Path: dir, Branch: "z",
			PRNumber: core.Ptr(uint32(6)), ArchivedAt: core.Ptr(uint64(1))})
	p.h.save(data)

	pending := coCheckout(p, 5)
	url := "https://github.com/acme/app/pull/5"
	if pending.Name != "pr-5-feature-x-2" || pending.Branch != "feature-x" || deref(pending.PRNumber) != 5 ||
		deref(pending.PRURL) != url || deref(pending.BaseBranch) != "main" ||
		pending.Path != filepath.Join(p.worktreesDir, "pr-5-feature-x-2") {
		t.Fatalf("pending = %+v", pending)
	}
	creating := decode[projects.WorktreeCreatingEvent](t, p.h.waitEvent("worktree:creating"))
	if creating.Branch != "feature-x" || deref(creating.PRNumber) != 5 || !creating.AutoOpenInJean {
		t.Fatalf("creating = %+v", creating)
	}

	created := decode[projects.WorktreeCreatedEvent](t, p.h.waitEvent("worktree:created"))
	wt := created.Worktree
	if !created.AutoOpenInJean || wt.Branch != "feature-x" || deref(wt.PRNumber) != 5 || deref(wt.PRURL) != url ||
		wt.Order != 2 || wt.PRPushRemote != nil {
		t.Fatalf("created = %+v", wt)
	}
	if !deref(wt.SetupSuccess) || deref(wt.SetupOutput) != "on feature-x" {
		t.Fatalf("setup = %v %q", wt.SetupSuccess, deref(wt.SetupOutput))
	}
	if got := gitT(t, wt.Path, "rev-parse", "--abbrev-ref", "HEAD"); got != "feature-x" {
		t.Fatalf("worktree HEAD = %s", got)
	}
	if temps := gitT(t, p.repo, "branch", "--list", "pr-5-temp-*"); temps != "" {
		t.Fatalf("temp branch left behind: %s", temps)
	}
	stored := p.h.load()
	if stored.FindWorktree("archived5") != nil || stored.FindWorktree("archived6") == nil {
		t.Fatal("only the archived records of PR 5 are dropped")
	}
	if got := stored.FindWorktree(pending.ID); got == nil || deref(got.PRURL) != url {
		t.Fatalf("stored = %+v", got)
	}
	calls := strings.Join(ghCalls(t, log), "\n")
	if !strings.Contains(calls, "pr view 5 --json") || !strings.Contains(calls, "pr checkout 5 -b feature-x\n") {
		t.Fatalf("gh calls: %s", calls)
	}
	content, err := os.ReadFile(filepath.Join(p.h.rt.DataDir, "git-context", "acme-app-pr-5.md"))
	if err != nil || !strings.Contains(string(content), "diff --git a/f b/f") || !strings.Contains(string(content), "looks good") {
		t.Fatalf("PR context file: %v %q", err, content)
	}
}

func TestCOCheckoutPRHeadIsBaseFetchesByHand(t *testing.T) {
	p := newCOPRRefProject(t, 7)
	log := coFakeGh(t, p.h, coPRView(7, "main", "main"), `echo "gh pr checkout must not run" >&2; exit 1`)

	pending := coCheckout(p, 7)
	if pending.Name != "pr-7-main" || pending.Branch != "main" {
		t.Fatalf("pending = %+v", pending)
	}
	wt := p.created()
	if wt.Branch != "pr-7-main" {
		t.Fatalf("created branch = %s", wt.Branch)
	}
	if !platform.Exists(filepath.Join(wt.Path, "pr.txt")) {
		t.Fatal("worktree must hold the PR head")
	}
	// origin/main is the base, not the PR: no upstream.
	if out, err := exec.Command("git", "-C", p.repo, "config", "--get", "branch.pr-7-main.merge").Output(); err == nil {
		t.Fatalf("upstream set to %s", out)
	}
	if calls := strings.Join(ghCalls(t, log), "\n"); strings.Contains(calls, "pr checkout") {
		t.Fatalf("gh calls: %s", calls)
	}
}

func TestCOCheckoutPRLocalBranchCollisionTracksHead(t *testing.T) {
	p := newCOPRRefProject(t, 8)
	gitT(t, p.repo, "branch", "feature") // the PR head name is taken locally
	coFakeGh(t, p.h, coPRView(8, "feature", "main"), `exit 1`)

	coCheckout(p, 8)
	wt := p.created()
	if wt.Branch != "pr-8-feature" || !platform.Exists(filepath.Join(wt.Path, "pr.txt")) {
		t.Fatalf("created = %+v", wt)
	}
	if got := gitT(t, p.repo, "config", "--get", "branch.pr-8-feature.merge"); got != "refs/heads/feature" {
		t.Fatalf("upstream merge = %s", got)
	}
	if got := gitT(t, p.repo, "config", "--get", "branch.pr-8-feature.remote"); got != "origin" {
		t.Fatalf("upstream remote = %s", got)
	}
}

func TestCOCheckoutPRCheckoutFailureCleansUp(t *testing.T) {
	p := newCOGitHubProject(t)
	coFakeGh(t, p.h, coPRView(11, "gone", "main"), `echo "no such branch" >&2; exit 1`)

	pending := coCheckout(p, 11)
	if msg := p.createError(); !strings.HasPrefix(msg, "Failed to checkout PR #11: no such branch") {
		t.Fatalf("error = %q", msg)
	}
	if platform.Exists(pending.Path) || p.h.load().FindWorktree(pending.ID) != nil {
		t.Fatal("a failed checkout must leave no directory and no record")
	}
	if temps := gitT(t, p.repo, "branch", "--list", "pr-11-temp-*"); temps != "" {
		t.Fatalf("temp branch left behind: %s", temps)
	}
}

func TestCOCheckoutPRRemovesLeftoverDirectory(t *testing.T) {
	p := newCOGitHubProject(t)
	coFakeGh(t, p.h, coPRView(12, "feat", "main"), "")
	leftover := filepath.Join(p.worktreesDir, "pr-12-feat")
	writeFile(t, filepath.Join(leftover, "stale.txt"), "old\n")

	coCheckout(p, 12)
	wt := p.created()
	if wt.Path != leftover || platform.Exists(filepath.Join(leftover, "stale.txt")) {
		t.Fatalf("leftover directory must be replaced: %+v", wt)
	}
}

func TestCOCheckoutPRRejectsBadArguments(t *testing.T) {
	p := newCOGitHubProject(t)
	fakeGh(t, p.h, `case "$3" in
9) echo "GraphQL: Could not resolve to a PullRequest with the number of 9." >&2; exit 1 ;;
10) cat <<'JSON'
`+coPRView(10, "--upload-pack=touch /tmp/x", "main")+`
JSON
;;
esac`)
	cases := map[string]string{
		`{}`:                                 "Missing field: project_id",
		`{"projectId":"p1"}`:                 "Missing field: pr_number",
		`{"projectId":"nope","prNumber":1}`:  "Project not found: nope",
		`{"projectId":"p1","prNumber":9}`:    "PR #9 not found",
		`{"project_id":"p1","pr_number":10}`: "Invalid PR head branch: --upload-pack=touch /tmp/x (must not start with '-')",
	}
	for args, want := range cases {
		if _, err := p.h.call("checkout_pr", args); err == nil || err.Error() != want {
			t.Errorf("%s: got %v, want %q", args, err, want)
		}
	}
	if _, err := p.h.call("checkout_pr", `{"projectId":"p1","prNumber":-1}`); err == nil {
		t.Error("a negative PR number must be rejected")
	}
	time.Sleep(50 * time.Millisecond)
	for _, e := range p.h.eventsSnapshot() {
		if strings.HasPrefix(e, "worktree:") {
			t.Fatalf("rejected calls must not emit: %s", e)
		}
	}
}
