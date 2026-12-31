package chatops

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/integrations/github"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/preferences"
	"github.com/coollabsio/jean/internal/projects"
)

func TestCWParseWorktreeOrigin(t *testing.T) {
	manual := "manual"
	got, err := cwParseWorktreeOrigin(&manual)
	if err != nil || got == nil || *got != projects.OriginManual {
		t.Fatalf("manual: got %v, %v", got, err)
	}
	autoFix := "auto_fix"
	if got, err := cwParseWorktreeOrigin(&autoFix); err != nil || *got != projects.OriginAutoFix {
		t.Fatalf("auto_fix: got %v, %v", got, err)
	}
	if got, err := cwParseWorktreeOrigin(nil); err != nil || got != nil {
		t.Fatalf("nil: got %v, %v", got, err)
	}
	other := "robot"
	if _, err := cwParseWorktreeOrigin(&other); err == nil || err.Error() != "Unsupported worktree origin: robot" {
		t.Fatalf("robot: %v", err)
	}
}

func TestCWAutoFixOriginAutoResolvesConflicts(t *testing.T) {
	if !cwShouldAutoResolveConflict(core.Ptr(projects.OriginAutoFix)) {
		t.Error("auto_fix must auto-resolve")
	}
	if cwShouldAutoResolveConflict(core.Ptr(projects.OriginManual)) || cwShouldAutoResolveConflict(nil) {
		t.Error("manual and none must not auto-resolve")
	}
}

func TestCWPRWorktreeName(t *testing.T) {
	cases := []struct {
		n    uint32
		head string
		want string
	}{
		{42, "feature/cool-thing", "pr-42-feature_cool-thing"},
		{7, "main", "pr-7-main"},
		{7, "", "pr-7"},
		{396, "main", "pr-396-main"},
		{397, "feature/notifications", "pr-397-feature_notifications"},
	}
	for _, c := range cases {
		if got := cwPRWorktreeName(c.n, c.head); got != c.want {
			t.Errorf("cwPRWorktreeName(%d, %q) = %q, want %q", c.n, c.head, got, c.want)
		}
	}
}

func TestCWPRLocalBranchNameAvoidsBaseAndExistingBranches(t *testing.T) {
	repo := initRepo(t, filepath.Join(t.TempDir(), "repo"))
	// Fork PR `fork:next` -> `next`: no local `next`, but it must not take the base name.
	if name, collides := cwPRLocalBranchName(repo, 7, "next", "next"); name != "pr-7-next" || !collides {
		t.Errorf("same as base: %s %v", name, collides)
	}
	// Head name already used by a local branch.
	if name, collides := cwPRLocalBranchName(repo, 8, "main", "next"); name != "pr-8-main" || !collides {
		t.Errorf("existing branch: %s %v", name, collides)
	}
	// Normal PR keeps its head name.
	if name, collides := cwPRLocalBranchName(repo, 9, "feature", "next"); name != "feature" || collides {
		t.Errorf("normal: %s %v", name, collides)
	}
}

// =============================================================================
// End to end through core.Dispatch
// =============================================================================

// cwProject is a project "p1" (repo with one commit on main) whose worktrees
// go under a temp directory.
type cwProject struct {
	h            *harness
	repo         string
	worktreesDir string // <base>/proj
}

// newCWProject saves the project and preferences with autoPull. Saving the
// preferences file also pins gh_cli_source to "jean", so a fake gh wins.
func newCWProject(t *testing.T, autoPull bool) *cwProject {
	t.Helper()
	h := newHarness(t)
	repo := initRepo(t, filepath.Join(t.TempDir(), "repo"))
	base := t.TempDir()
	h.save(&projects.ProjectsData{Projects: []projects.Project{{
		ID: "p1", Name: "proj", Path: repo, DefaultBranch: "main", WorktreesDir: &base,
	}}})
	prefs := preferences.Default()
	prefs.AutoPullBaseBranch = autoPull
	if err := preferences.Save(context.Background(), h.rt, prefs); err != nil {
		t.Fatal(err)
	}
	return &cwProject{h: h, repo: repo, worktreesDir: filepath.Join(base, "proj")}
}

// create calls create_worktree and returns the pending worktree.
func (p *cwProject) create(args map[string]any) projects.Worktree {
	p.h.t.Helper()
	args["projectId"] = "p1"
	raw, err := json.Marshal(args)
	if err != nil {
		p.h.t.Fatal(err)
	}
	return decode[projects.Worktree](p.h.t, p.h.mustCall("create_worktree", string(raw)))
}

// created waits for worktree:created.
func (p *cwProject) created() projects.Worktree {
	p.h.t.Helper()
	return decode[projects.WorktreeCreatedEvent](p.h.t, p.h.waitEvent("worktree:created")).Worktree
}

// cwWaitEvents waits up to 30s for n events named name and returns their payloads.
func cwWaitEvents(h *harness, name string, n int) []string {
	h.t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		var payloads []string
		for _, e := range h.eventsSnapshot() {
			if event, payload, _ := strings.Cut(e, " "); event == name {
				payloads = append(payloads, payload)
			}
		}
		if len(payloads) >= n {
			return payloads
		}
		if time.Now().After(deadline) {
			h.t.Fatalf("want %d %s events; got %v", n, name, h.eventsSnapshot())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (p *cwProject) createError() string {
	p.h.t.Helper()
	return decode[projects.WorktreeCreateErrorEvent](p.h.t, p.h.waitEvent("worktree:error")).Error
}

func (p *cwProject) stored(id string) projects.Worktree {
	p.h.t.Helper()
	w := p.h.load().FindWorktree(id)
	if w == nil {
		p.h.t.Fatalf("worktree %s not in projects.json", id)
	}
	return *w
}

func TestCWCreateWorktreeWithNewBranch(t *testing.T) {
	p := newCWProject(t, true) // no origin: the fetch fails and main is used
	pending := p.create(map[string]any{"customName": "feature-one"})

	wantPath := filepath.Join(p.worktreesDir, "feature-one")
	if pending.Name != "feature-one" || pending.Branch != "feature-one" || pending.Path != wantPath ||
		deref(pending.BaseBranch) != "main" || pending.ID == "" || pending.Order != 0 {
		t.Fatalf("pending = %+v", pending)
	}
	creating := decode[projects.WorktreeCreatingEvent](t, p.h.waitEvent("worktree:creating"))
	if creating.ID != pending.ID || creating.ProjectID != "p1" || creating.Path != wantPath || !creating.AutoOpenInJean {
		t.Fatalf("creating = %+v", creating)
	}

	wt := p.created()
	if wt.ID != pending.ID || wt.Branch != "feature-one" || wt.Order != 1 || wt.SetupScript != nil {
		t.Fatalf("created = %+v", wt)
	}
	if got := p.stored(pending.ID); got.Path != wantPath || got.Branch != "feature-one" {
		t.Fatalf("stored = %+v", got)
	}
	if got := gitT(t, wantPath, "rev-parse", "--abbrev-ref", "HEAD"); got != "feature-one" {
		t.Fatalf("worktree HEAD = %s", got)
	}
	if gitT(t, wantPath, "rev-parse", "HEAD") != gitT(t, p.repo, "rev-parse", "main") {
		t.Fatal("worktree must start at main")
	}
	if !strings.HasPrefix(p.h.eventsSnapshot()[0], "worktree:creating ") {
		t.Fatalf("first event: %v", p.h.eventsSnapshot())
	}
}

func TestCWCreateWorktreeGeneratedNameAndOrder(t *testing.T) {
	p := newCWProject(t, false)
	data := p.h.load()
	data.AddWorktree(projects.Worktree{ID: "old", ProjectID: "p1", Name: "old", Path: t.TempDir(), Branch: "old", Order: 4})
	p.h.save(data)

	pending := p.create(map[string]any{})
	if pending.Name == "" || pending.Name != pending.Branch {
		t.Fatalf("pending = %+v", pending)
	}
	if wt := p.created(); wt.Order != 5 {
		t.Fatalf("order = %d, want 5", wt.Order)
	}
}

func TestCWCreateWorktreeRunsSetupScript(t *testing.T) {
	p := newCWProject(t, false)
	commitFile(t, p.repo, "jean.json", `{"scripts":{"setup":"echo setup-ran-on-$JEAN_BRANCH"}}`)

	pending := p.create(map[string]any{"customName": "with-setup"})
	if wt := p.created(); deref(wt.SetupScript) == "" || wt.SetupOutput != nil {
		t.Fatalf("created must announce a pending setup: %+v", wt)
	}
	done := decode[projects.WorktreeSetupCompleteEvent](t, p.h.waitEvent("worktree:setup_complete"))
	if !done.SetupSuccess || !strings.Contains(done.SetupOutput, "setup-ran-on-with-setup") || done.ID != pending.ID {
		t.Fatalf("setup_complete = %+v", done)
	}
	got := p.stored(pending.ID)
	if !deref(got.SetupSuccess) || !strings.Contains(deref(got.SetupOutput), "setup-ran-on-with-setup") {
		t.Fatalf("stored = %+v", got)
	}
}

func TestCWCreateWorktreeFailingSetupScript(t *testing.T) {
	p := newCWProject(t, false)
	commitFile(t, p.repo, "jean.json", `{"scripts":{"setup":"echo boom; exit 3"}}`)

	pending := p.create(map[string]any{"customName": "bad-setup"})
	p.created()
	done := decode[projects.WorktreeSetupCompleteEvent](t, p.h.waitEvent("worktree:setup_complete"))
	if done.SetupSuccess || !strings.Contains(done.SetupOutput, "setup script failed") || !strings.Contains(done.SetupOutput, "boom") {
		t.Fatalf("setup_complete = %+v", done)
	}
	if got := p.stored(pending.ID); got.SetupSuccess == nil || *got.SetupSuccess {
		t.Fatalf("stored setup_success = %v", got.SetupSuccess)
	}
}

func TestCWCreateWorktreeExistingBranchConflict(t *testing.T) {
	p := newCWProject(t, false)
	gitT(t, p.repo, "branch", "taken")

	pending := p.create(map[string]any{"customName": "taken"})
	exists := decode[projects.WorktreeBranchExistsEvent](t, p.h.waitEvent("worktree:branch_exists"))
	if exists.ID != pending.ID || exists.Branch != "taken" || !strings.HasPrefix(exists.SuggestedName, "taken-") ||
		len(exists.SuggestedName) != len("taken-")+4 || string(exists.IssueContext) != "null" {
		t.Fatalf("branch_exists = %+v", exists)
	}
	if msg := p.createError(); msg != "Branch already exists: taken" {
		t.Fatalf("error = %q", msg)
	}
	if p.h.load().FindWorktree(pending.ID) != nil {
		t.Fatal("no record for a conflicting worktree")
	}
}

func TestCWCreateWorktreeExistingPathConflict(t *testing.T) {
	p := newCWProject(t, false)
	dir := filepath.Join(p.worktreesDir, "feat_x")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	pending := p.create(map[string]any{"customName": "feat/x"})
	exists := decode[projects.WorktreePathExistsEvent](t, p.h.waitEvent("worktree:path_exists"))
	if exists.ID != pending.ID || exists.Path != dir || !strings.HasPrefix(exists.SuggestedName, "feat/x-") {
		t.Fatalf("path_exists = %+v", exists)
	}
	if msg := p.createError(); msg != "Directory already exists: "+dir {
		t.Fatalf("error = %q", msg)
	}
}

func TestCWCreateWorktreeAutoFixRenamesOnConflict(t *testing.T) {
	p := newCWProject(t, false)
	gitT(t, p.repo, "branch", "taken")

	p.create(map[string]any{"customName": "taken", "origin": "auto_fix", "autoOpenInJean": false})
	wt := p.created()
	if !strings.HasPrefix(wt.Name, "taken-") || len(wt.Name) != len("taken-")+4 || wt.Branch != wt.Name ||
		wt.Path != filepath.Join(p.worktreesDir, wt.Name) || wt.Origin == nil || *wt.Origin != projects.OriginAutoFix {
		t.Fatalf("created = %+v", wt)
	}
	ev := decode[projects.WorktreeCreatedEvent](t, p.h.waitEvent("worktree:created"))
	if ev.AutoOpenInJean {
		t.Fatal("autoOpenInJean false must reach worktree:created")
	}
}

func TestCWCreateWorktreeWritesIssueContext(t *testing.T) {
	p := newCWProject(t, false)
	issue := map[string]any{"number": 12, "title": "Fix login bug", "body": "Steps", "comments": []any{}, "repo": "acme/app"}

	pending := p.create(map[string]any{"issueContext": issue})
	if want := github.BranchNameFromIssue(12, "Fix login bug"); pending.Name != want || deref(pending.IssueNumber) != 12 {
		t.Fatalf("pending = %+v, want name %s", pending, want)
	}
	creating := decode[projects.WorktreeCreatingEvent](t, p.h.waitEvent("worktree:creating"))
	if deref(creating.IssueNumber) != 12 {
		t.Fatalf("creating = %+v", creating)
	}
	p.created()
	file := filepath.Join(p.h.rt.DataDir, "git-context", "acme-app-issue-12.md")
	content, err := os.ReadFile(file)
	if err != nil || !strings.Contains(string(content), "Fix login bug") {
		t.Fatalf("context file: %v %q", err, content)
	}

	// A second worktree for the same issue gets a -2 suffix.
	if second := p.create(map[string]any{"issueContext": issue}); second.Name != pending.Name+"-2" {
		t.Fatalf("second name = %s", second.Name)
	}
	cwWaitEvents(p.h, "worktree:created", 2)
}

const cwOrbitWS, cwOrbitTaskID = "0190a000-0000-7000-8000-000000000001", "0190a000-0000-7000-8000-000000000901"

// cwOrbitTask is an Orbit task context for ENG-7 and the link it produces.
func cwOrbitTask() (map[string]any, projects.OrbitTaskLink) {
	task := map[string]any{
		"id": cwOrbitTaskID, "identifier": "ENG-7", "title": "Fix login bug", "state": map[string]any{"name": "Todo", "type": "started", "color": "#111"},
		"labels": []any{}, "createdAt": "2026-12-01T00:00:00Z", "updatedAt": "2026-12-01T00:00:00Z", "url": "https://app.orbit.so/tasks/" + cwOrbitTaskID,
		"priority": 2, "priorityLabel": "High", "projectId": "0190a000-0000-7000-8000-0000000000a1", "workspaceId": cwOrbitWS,
		"instanceUrl": "HTTPS://App.Orbit.so/", "comments": []any{},
	}
	link := projects.OrbitTaskLink{InstanceURL: "https://app.orbit.so", WorkspaceID: cwOrbitWS, TaskID: cwOrbitTaskID, Identifier: "ENG-7", URL: "https://app.orbit.so/tasks/" + cwOrbitTaskID}
	return task, link
}

// The branch conflict event carries the Orbit task, and the "use existing
// branch" retry with it keeps the task link.
func TestCWOrbitContextSurvivesBranchConflict(t *testing.T) {
	p := newCWProject(t, false)
	fakeGh(t, p.h, exNoOpenPRs)
	orbitTask, want := cwOrbitTask()
	gitT(t, p.repo, "branch", "orbit-eng-7-fix-login-bug")

	p.create(map[string]any{"orbitContext": orbitTask})
	exists := decode[projects.WorktreeBranchExistsEvent](t, p.h.waitEvent("worktree:branch_exists"))
	var ctx map[string]any
	if err := json.Unmarshal(exists.OrbitContext, &ctx); err != nil || ctx["identifier"] != "ENG-7" {
		t.Fatalf("orbit_context = %s (%v)", exists.OrbitContext, err)
	}
	p.createError()

	pending := exCreate(p, map[string]any{"branchName": exists.Branch, "orbitContext": json.RawMessage(exists.OrbitContext)})
	if pending.OrbitTask == nil || *pending.OrbitTask != want {
		t.Fatalf("pending = %+v", pending.OrbitTask)
	}
	if stored := p.stored(p.created().ID); stored.OrbitTask == nil || *stored.OrbitTask != want {
		t.Fatalf("stored = %+v", stored.OrbitTask)
	}
}

func TestCWCreateWorktreeFromOrbitTaskLinksTaskAndWritesContext(t *testing.T) {
	p := newCWProject(t, false)
	orbitTask, want := cwOrbitTask()

	pending := p.create(map[string]any{"orbitContext": orbitTask})
	if pending.Name != "orbit-eng-7-fix-login-bug" || pending.OrbitTask == nil || *pending.OrbitTask != want {
		t.Fatalf("pending = %s %+v", pending.Name, pending.OrbitTask)
	}
	created := p.created()
	if stored := p.stored(created.ID); stored.OrbitTask == nil || *stored.OrbitTask != want {
		t.Fatalf("stored = %+v", stored.OrbitTask)
	}
	matches, _ := filepath.Glob(filepath.Join(p.h.rt.DataDir, "git-context", "proj-orbit-*.md"))
	if len(matches) != 1 {
		t.Fatalf("context files = %v", matches)
	}
	content, _ := os.ReadFile(matches[0])
	if !strings.HasPrefix(string(content), "# Orbit Task ENG-7: Fix login bug") {
		t.Fatalf("content = %q", content)
	}
}

func TestCWCreateWorktreeFromPR(t *testing.T) {
	r := newPRRepos(t)
	p := newCWProject(t, true)
	p.repo = r.clone
	data := p.h.load()
	data.Projects[0].Path = r.clone
	p.h.save(data)
	log := fakeGh(t, p.h, `case "$1 $2" in
"pr checkout") git checkout -q -b "$5" ;;
"pr diff") echo "diff --git a/f b/f" ;;
esac`)

	pr := map[string]any{"number": 5, "title": "Add feature", "headRefName": "feature-x", "baseRefName": "main",
		"comments": []any{}, "reviews": []any{}, "repo": "acme/app"}
	pending := p.create(map[string]any{"prContext": pr})
	if pending.Name != "pr-5-feature-x" || deref(pending.PRNumber) != 5 || deref(pending.BaseBranch) != "main" {
		t.Fatalf("pending = %+v", pending)
	}
	wt := p.created()
	if wt.Branch != "feature-x" || wt.PRPushRemote != nil {
		t.Fatalf("created = %+v", wt)
	}
	if got := gitT(t, wt.Path, "rev-parse", "--abbrev-ref", "HEAD"); got != "feature-x" {
		t.Fatalf("worktree HEAD = %s", got)
	}
	if temps := gitT(t, r.clone, "branch", "--list", "pr-5-temp-*"); temps != "" {
		t.Fatalf("temp branch left behind: %s", temps)
	}
	calls := strings.Join(ghCalls(t, log), "\n")
	if !strings.Contains(calls, "pr checkout 5 -b feature-x --repo acme/app") {
		t.Fatalf("gh calls: %s", calls)
	}
	content, err := os.ReadFile(filepath.Join(p.h.rt.DataDir, "git-context", "acme-app-pr-5.md"))
	if err != nil || !strings.Contains(string(content), "diff --git a/f b/f") {
		t.Fatalf("PR context file: %v %q", err, content)
	}
}

func TestCWCreateWorktreeFromPRCheckoutFailureCleansUp(t *testing.T) {
	r := newPRRepos(t)
	p := newCWProject(t, false)
	data := p.h.load()
	data.Projects[0].Path = r.clone
	p.h.save(data)
	fakeGh(t, p.h, `echo "no such PR" >&2; exit 1`)

	pending := p.create(map[string]any{"prContext": map[string]any{"number": 9, "title": "t", "headRefName": "gone",
		"baseRefName": "main", "comments": []any{}, "reviews": []any{}}})
	if msg := p.createError(); !strings.Contains(msg, "Failed to checkout PR #9") {
		t.Fatalf("error = %q", msg)
	}
	if platform.Exists(pending.Path) {
		t.Fatal("worktree directory must be removed")
	}
	if temps := gitT(t, r.clone, "branch", "--list", "pr-9-temp-*"); temps != "" {
		t.Fatalf("temp branch left behind: %s", temps)
	}
}

func TestCWCreateWorktreeRemoteQualifiedBase(t *testing.T) {
	p := newCWProject(t, false)
	fork := initRepo(t, filepath.Join(t.TempDir(), "fork"))
	commitFile(t, fork, "fork.txt", "fork only\n")
	gitT(t, p.repo, "remote", "add", "fork", fork)
	gitT(t, p.repo, "fetch", "-q", "fork")

	pending := p.create(map[string]any{"customName": "on-fork", "baseBranch": "fork/main"})
	if deref(pending.BaseBranch) != "main" || deref(pending.BaseRemote) != "fork" {
		t.Fatalf("pending base = %v %v", deref(pending.BaseBranch), deref(pending.BaseRemote))
	}
	wt := p.created()
	if gitT(t, wt.Path, "rev-parse", "HEAD") != gitT(t, fork, "rev-parse", "main") {
		t.Fatal("worktree must start at fork/main")
	}
	if got := p.stored(pending.ID); deref(got.BaseRemote) != "fork" {
		t.Fatalf("stored base_remote = %v", got.BaseRemote)
	}
}

func TestCWCreateWorktreeMissingBase(t *testing.T) {
	p := newCWProject(t, false)
	gitT(t, p.repo, "remote", "add", "fork", t.TempDir())

	_, err := p.h.call("create_worktree", `{"projectId":"p1","baseBranch":"fork/nope"}`)
	if err == nil || err.Error() != "Base branch 'fork/nope' not found locally. Fetch 'fork' first." {
		t.Fatalf("qualified missing base: %v", err)
	}
	// A plain missing base falls back to main.
	pending := p.create(map[string]any{"customName": "fallback", "baseBranch": "nope"})
	if deref(pending.BaseBranch) != "main" {
		t.Fatalf("base = %s", deref(pending.BaseBranch))
	}
	p.created()
}

func TestCWCreateWorktreeRejectsBadArguments(t *testing.T) {
	p := newCWProject(t, false)
	cases := map[string]string{
		`{}`:                                  "Missing field: project_id",
		`{"projectId":"nope"}`:                "Project not found: nope",
		`{"projectId":"p1","origin":"robot"}`: "Unsupported worktree origin: robot",
		`{"projectId":"p1","customName":"--force"}`: "Invalid worktree name: --force (must not start with '-')",
		`{"projectId":"p1","customName":"  "}`:      "Invalid worktree name: name is empty",
		`{"project_id":"p1","custom_name":"-b"}`:    "Invalid worktree name: -b (must not start with '-')",
	}
	for args, want := range cases {
		if _, err := p.h.call("create_worktree", args); err == nil || err.Error() != want {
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

func TestCWCreateWorktreeSnakeCaseArgs(t *testing.T) {
	p := newCWProject(t, false)
	out := p.h.mustCall("create_worktree", `{"project_id":"p1","custom_name":"snake","auto_open_in_jean":false}`)
	if decode[projects.Worktree](t, out).Name != "snake" {
		t.Fatalf("pending = %s", out)
	}
	if decode[projects.WorktreeCreatedEvent](t, p.h.waitEvent("worktree:created")).AutoOpenInJean {
		t.Fatal("auto_open_in_jean false")
	}
}

// A worktree stacked on another worktree's branch starts at the local tip
// (unpushed commits included), even with auto-pull on and a stale origin.
func TestCWCreateWorktreeFromLocalBase(t *testing.T) {
	p := newCWProject(t, true)
	origin := filepath.Join(t.TempDir(), "origin.git")
	gitT(t, p.repo, "init", "-q", "--bare", origin)
	gitT(t, p.repo, "remote", "add", "origin", origin)
	gitT(t, p.repo, "checkout", "-q", "-b", "feat")
	commitFile(t, p.repo, "pushed.txt", "pushed\n")
	gitT(t, p.repo, "push", "-q", "origin", "feat")
	commitFile(t, p.repo, "local.txt", "not pushed\n")
	gitT(t, p.repo, "checkout", "-q", "main")

	pending := p.create(map[string]any{"customName": "stacked", "baseBranch": "feat", "fromLocalBase": true})
	if deref(pending.BaseBranch) != "feat" {
		t.Fatalf("base = %s", deref(pending.BaseBranch))
	}
	wt := p.created()
	if gitT(t, wt.Path, "rev-parse", "HEAD") != gitT(t, p.repo, "rev-parse", "feat") {
		t.Fatal("stacked worktree must start at the local feat branch")
	}
	if got := p.stored(pending.ID); deref(got.BaseBranch) != "feat" {
		t.Fatalf("stored base_branch = %v", got.BaseBranch)
	}

	// Without the flag, origin/feat wins.
	p.create(map[string]any{"customName": "from-origin", "baseBranch": "feat"})
	events := cwWaitEvents(p.h, "worktree:created", 2)
	second := decode[projects.WorktreeCreatedEvent](t, events[1]).Worktree
	if gitT(t, second.Path, "rev-parse", "HEAD") != gitT(t, p.repo, "rev-parse", "origin/feat") {
		t.Fatal("default worktree must start at origin/feat")
	}
}

// PRs from different forks often have the same head name (patch-1). Created
// at the same time, each must still get its own branch and worktree.
func TestCWCreateWorktreeFromPRsWithSameHeadInParallel(t *testing.T) {
	r := newPRRepos(t)
	p := newCWProject(t, false)
	data := p.h.load()
	data.Projects[0].Path = r.clone
	p.h.save(data)
	const n = 4
	for i := 1; i <= n; i++ {
		gitT(t, r.clone, "push", "-q", "origin", fmt.Sprintf("main:refs/pull/%d/head", i))
	}
	// The sleep keeps the checkout open while the other jobs pick a name.
	fakeGh(t, p.h, `case "$1 $2" in
"pr checkout") sleep 0.5; git checkout -q -b "$5" ;;
esac`)

	for i := 1; i <= n; i++ {
		p.create(map[string]any{"prContext": map[string]any{"number": i, "title": "t", "headRefName": "patch-1",
			"baseRefName": "main", "comments": []any{}, "reviews": []any{}}})
	}
	branches := map[string]bool{}
	for _, raw := range cwWaitEvents(p.h, "worktree:created", n) {
		wt := decode[projects.WorktreeCreatedEvent](t, raw).Worktree
		branches[wt.Branch] = true
		if got := gitT(t, wt.Path, "rev-parse", "--abbrev-ref", "HEAD"); got != wt.Branch {
			t.Errorf("%s HEAD = %s, want %s", wt.Name, got, wt.Branch)
		}
	}
	if len(branches) != n || !branches["patch-1"] {
		t.Fatalf("branches = %v", branches)
	}
}

// gh writes the branch config after it creates the branch. A config lock held
// by another git process must not fail the checkout or leave that branch.
func TestCWCreateWorktreeFromPRRetriesConfigLock(t *testing.T) {
	r := newPRRepos(t)
	p := newCWProject(t, false)
	data := p.h.load()
	data.Projects[0].Path = r.clone
	p.h.save(data)
	marker := filepath.Join(t.TempDir(), "failed-once")
	fakeGh(t, p.h, `case "$1 $2" in
"pr checkout") git checkout -q -b "$5" || exit 1
if [ ! -e '`+marker+`' ]; then
  touch '`+marker+`'; echo "error: could not lock config file .git/config: File exists" >&2; exit 1
fi ;;
esac`)

	p.create(map[string]any{"prContext": map[string]any{"number": 5, "title": "t", "headRefName": "feature-x",
		"baseRefName": "main", "comments": []any{}, "reviews": []any{}}})
	if wt := p.created(); wt.Branch != "feature-x" {
		t.Fatalf("created = %+v", wt)
	}
}
