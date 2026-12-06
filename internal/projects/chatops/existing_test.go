package chatops

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/projects"
)

// exNoOpenPRs is a fake gh with no open PR for any branch.
const exNoOpenPRs = `case "$1 $2" in "pr list") echo '[]' ;; esac`

// exCreate calls create_worktree_from_existing_branch for project p1.
func exCreate(p *cwProject, args map[string]any) projects.Worktree {
	p.h.t.Helper()
	args["projectId"] = "p1"
	raw, err := json.Marshal(args)
	if err != nil {
		p.h.t.Fatal(err)
	}
	return decode[projects.Worktree](p.h.t, p.h.mustCall("create_worktree_from_existing_branch", string(raw)))
}

func TestEXCreateFromLocalBranch(t *testing.T) {
	p := newCWProject(t, false)
	log := fakeGh(t, p.h, exNoOpenPRs)
	gitT(t, p.repo, "branch", "feature/login")

	pending := exCreate(p, map[string]any{"branchName": "feature/login"})
	if pending.Name != "feature/login" || pending.Branch != "feature/login" ||
		deref(pending.BaseBranch) != "feature/login" || pending.BaseRemote != nil ||
		pending.Path != filepath.Join(p.worktreesDir, "feature_login") || pending.Order != 0 {
		t.Fatalf("pending = %+v", pending)
	}
	creating := decode[projects.WorktreeCreatingEvent](t, p.h.waitEvent("worktree:creating"))
	if creating.ID != pending.ID || creating.Branch != "feature/login" || !creating.AutoOpenInJean || creating.Origin != nil {
		t.Fatalf("creating = %+v", creating)
	}

	wt := p.created()
	if wt.ID != pending.ID || wt.Order != 1 || wt.PRNumber != nil || wt.SetupScript != nil {
		t.Fatalf("created = %+v", wt)
	}
	if got := gitT(t, wt.Path, "rev-parse", "--abbrev-ref", "HEAD"); got != "feature/login" {
		t.Fatalf("worktree HEAD = %s", got)
	}
	if got := p.stored(pending.ID); got.Branch != "feature/login" || got.Order != 1 {
		t.Fatalf("stored = %+v", got)
	}
	if calls := strings.Join(ghCalls(t, log), "\n"); !strings.Contains(calls, "pr list --state open --head feature/login") {
		t.Fatalf("gh calls: %s", calls)
	}
}

func TestEXCreateFromOriginBranch(t *testing.T) {
	r := newPRRepos(t)
	p := newCWProject(t, false)
	data := p.h.load()
	data.Projects[0].Path = r.clone
	p.h.save(data)
	fakeGh(t, p.h, exNoOpenPRs)
	// origin/next exists, a local next does not.
	gitT(t, r.clone, "checkout", "-q", "-b", "next")
	commitFile(t, r.clone, "next.txt", "next\n")
	gitT(t, r.clone, "push", "-q", "origin", "next")
	gitT(t, r.clone, "checkout", "-q", "main")
	gitT(t, r.clone, "branch", "-q", "-D", "next")

	pending := exCreate(p, map[string]any{"branchName": "origin/next"})
	if pending.Name != "next" || deref(pending.BaseBranch) != "next" || deref(pending.BaseRemote) != "origin" {
		t.Fatalf("pending = %+v", pending)
	}
	wt := p.created()
	if got := gitT(t, wt.Path, "rev-parse", "--abbrev-ref", "HEAD"); got != "next" {
		t.Fatalf("worktree HEAD = %s", got)
	}
	if got := gitT(t, wt.Path, "rev-parse", "--abbrev-ref", "next@{upstream}"); got != "origin/next" {
		t.Fatalf("upstream = %s", got)
	}
	if got := p.stored(pending.ID); deref(got.BaseRemote) != "origin" || got.Branch != "next" {
		t.Fatalf("stored = %+v", got)
	}
}

func TestEXCreateFromForkRemoteBranch(t *testing.T) {
	p := newCWProject(t, false)
	fakeGh(t, p.h, exNoOpenPRs)
	fork := initRepo(t, filepath.Join(t.TempDir(), "fork"))
	gitT(t, fork, "checkout", "-q", "-b", "feature")
	commitFile(t, fork, "fork.txt", "fork only\n")
	gitT(t, p.repo, "remote", "add", "fork", fork)
	gitT(t, p.repo, "fetch", "-q", "fork")

	pending := exCreate(p, map[string]any{"branchName": "fork/feature"})
	if pending.Name != "fork/feature" || pending.Path != filepath.Join(p.worktreesDir, "fork_feature") ||
		deref(pending.BaseBranch) != "feature" || deref(pending.BaseRemote) != "fork" {
		t.Fatalf("pending = %+v", pending)
	}
	wt := p.created()
	if gitT(t, wt.Path, "rev-parse", "HEAD") != gitT(t, fork, "rev-parse", "feature") {
		t.Fatal("worktree must be at fork/feature")
	}
	if got := gitT(t, wt.Path, "symbolic-ref", "HEAD"); got != "refs/heads/fork/feature" {
		t.Fatalf("worktree HEAD = %s", got)
	}
	if got := p.stored(pending.ID); deref(got.BaseBranch) != "feature" || deref(got.BaseRemote) != "fork" {
		t.Fatalf("stored base = %v %v", deref(got.BaseBranch), deref(got.BaseRemote))
	}
}

func TestEXCreateRunsSetupScriptBeforeSaving(t *testing.T) {
	p := newCWProject(t, false)
	fakeGh(t, p.h, exNoOpenPRs)
	commitFile(t, p.repo, "jean.json", `{"scripts":{"setup":"echo \"branch=$JEAN_BRANCH\""}}`)
	gitT(t, p.repo, "branch", "feature")

	pending := exCreate(p, map[string]any{"branchName": "feature"})
	wt := p.created()
	if !deref(wt.SetupSuccess) || deref(wt.SetupOutput) != "branch=feature" || wt.SetupScript == nil {
		t.Fatalf("setup on created worktree = %v %q %v", wt.SetupSuccess, deref(wt.SetupOutput), wt.SetupScript)
	}
	if got := p.stored(pending.ID); deref(got.SetupOutput) != "branch=feature" {
		t.Fatalf("stored setup output = %q", deref(got.SetupOutput))
	}
	for _, e := range p.h.eventsSnapshot() {
		if strings.HasPrefix(e, "worktree:setup_complete") {
			t.Fatalf("Rust emits no setup_complete here: %s", e)
		}
	}
}

func TestEXCreateBranchCheckedOutElsewhere(t *testing.T) {
	p := newCWProject(t, false)
	fakeGh(t, p.h, exNoOpenPRs)

	pending := exCreate(p, map[string]any{"branchName": "main"}) // checked out in the project
	msg := p.createError()
	if !strings.HasPrefix(msg, "Failed to create worktree:") || !strings.Contains(msg, "already") {
		t.Fatalf("error = %q", msg)
	}
	if platform.Exists(pending.Path) || p.h.load().FindWorktree(pending.ID) != nil {
		t.Fatal("a failed checkout must leave no directory and no record")
	}
}

func TestEXCreatePathExists(t *testing.T) {
	p := newCWProject(t, false)
	fakeGh(t, p.h, exNoOpenPRs)
	gitT(t, p.repo, "branch", "taken")
	if err := os.MkdirAll(filepath.Join(p.worktreesDir, "taken"), 0o755); err != nil {
		t.Fatal(err)
	}

	pending := exCreate(p, map[string]any{"branchName": "taken"})
	exists := decode[projects.WorktreePathExistsEvent](t, p.h.waitEvent("worktree:path_exists"))
	if exists.ID != pending.ID || exists.Path != pending.Path || !strings.HasPrefix(exists.SuggestedName, "taken-") {
		t.Fatalf("path_exists = %+v", exists)
	}
	if msg := p.createError(); msg != "Directory already exists: "+pending.Path {
		t.Fatalf("error = %q", msg)
	}
}

func TestEXCreateLinksOpenPR(t *testing.T) {
	p := newCWProject(t, false)
	fakeGh(t, p.h, `case "$1 $2" in "pr list") echo '[{"number":12,"url":"https://github.com/acme/app/pull/12","title":"Login","isCrossRepository":false,"headRepositoryOwner":{"login":"acme"}}]' ;; esac`)
	gitT(t, p.repo, "branch", "login")

	pending := exCreate(p, map[string]any{"branchName": "login"})
	if pending.PRNumber != nil {
		t.Fatalf("pending PR = %v", *pending.PRNumber)
	}
	wt := p.created()
	if deref(wt.PRNumber) != 12 || deref(wt.PRURL) != "https://github.com/acme/app/pull/12" {
		t.Fatalf("created PR link = %v %v", wt.PRNumber, wt.PRURL)
	}
	if got := p.stored(pending.ID); deref(got.PRNumber) != 12 {
		t.Fatalf("stored PR = %v", got.PRNumber)
	}
}

func TestEXCreateWithPRContextSkipsDetection(t *testing.T) {
	p := newCWProject(t, false)
	log := fakeGh(t, p.h, exNoOpenPRs)
	gitT(t, p.repo, "branch", "fix")

	pr := map[string]any{"number": 3, "title": "Fix", "headRefName": "fix", "baseRefName": "main",
		"comments": []any{}, "reviews": []any{}, "diff": "diff --git a/x b/x", "repo": "acme/app"}
	pending := exCreate(p, map[string]any{"branchName": "fix", "prContext": pr, "autoOpenInJean": false})
	if deref(pending.PRNumber) != 3 || pending.PRURL != nil {
		t.Fatalf("pending = %+v", pending)
	}
	created := decode[projects.WorktreeCreatedEvent](t, p.h.waitEvent("worktree:created"))
	if created.AutoOpenInJean || deref(created.Worktree.PRNumber) != 3 || created.Worktree.PRURL != nil {
		t.Fatalf("created = %+v", created)
	}
	if calls := ghCalls(t, log); len(calls) != 0 {
		t.Fatalf("a given PR context must skip PR detection; gh calls: %v", calls)
	}
	content, err := os.ReadFile(filepath.Join(p.h.rt.DataDir, "git-context", "acme-app-pr-3.md"))
	if err != nil || !strings.Contains(string(content), "diff --git a/x b/x") {
		t.Fatalf("PR context file: %v %q", err, content)
	}
}

func TestEXCreateRejectsBadArguments(t *testing.T) {
	p := newCWProject(t, false)
	cases := map[string]string{
		`{}`:                                    "Missing field: project_id",
		`{"projectId":"p1"}`:                    "Missing field: branch_name",
		`{"projectId":"nope","branchName":"x"}`: "Project not found: nope",
		`{"projectId":"p1","branchName":"--force"}`:  "Invalid branch name: --force (must not start with '-')",
		`{"project_id":"p1","branch_name":"-bmain"}`: "Invalid branch name: -bmain (must not start with '-')",
	}
	for args, want := range cases {
		if _, err := p.h.call("create_worktree_from_existing_branch", args); err == nil || err.Error() != want {
			t.Errorf("%s: got %v, want %q", args, err, want)
		}
	}
	time.Sleep(50 * time.Millisecond)
	for _, e := range p.h.eventsSnapshot() {
		if strings.HasPrefix(e, "worktree:") {
			t.Fatalf("rejected calls must not emit: %s", e)
		}
	}
}
