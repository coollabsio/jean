package chatops

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/projects"
)

// =============================================================================
// Ported Rust unit tests
// =============================================================================

func TestPRPushStderrClassification(t *testing.T) {
	if !prPushNeedsUpstreamRetry("fatal: The current branch feature has no upstream branch.") {
		t.Error("no upstream must retry with -u")
	}
	simple := "fatal: The upstream branch of your current branch does not match\nthe name of your current branch.\n" +
		"To choose either option permanently, see push.default in git-config.\nfatal: push.default is set to simple"
	if !prPushNeedsUpstreamRetry(simple) {
		t.Error("simple mismatch must retry with -u")
	}
	denied := "remote: Permission to owner/repo.git denied to user.\n" +
		"fatal: unable to access 'https://github.com/owner/repo.git/': The requested URL returned error: 403"
	if prPushNeedsUpstreamRetry(denied) {
		t.Error("permission errors must not retry with -u")
	}
	if !prPushRejectedAsBehind(" ! [rejected]        fixes -> fixes (non-fast-forward)") ||
		!prPushRejectedAsBehind(" ! [rejected]        fixes -> fixes (fetch first)") ||
		prPushRejectedAsBehind("remote: Permission to owner/repo.git denied to user.") {
		t.Error("rejected-as-behind classification")
	}
	if !prIsPermissionError(denied) || prIsPermissionError(" ! [rejected] x -> x (fetch first)") {
		t.Error("permission error classification")
	}
}

func TestPRMergeFlagFromRepoSettings(t *testing.T) {
	cases := map[string]string{
		`{"squashMergeAllowed":true,"mergeCommitAllowed":true,"rebaseMergeAllowed":true}`:   "--squash",
		`{"squashMergeAllowed":false,"mergeCommitAllowed":true,"rebaseMergeAllowed":true}`:  "--merge",
		`{"squashMergeAllowed":false,"mergeCommitAllowed":false,"rebaseMergeAllowed":true}`: "--rebase",
		`{"squashMergeAllowed":"yes","rebaseMergeAllowed":null}`:                            "--merge",
	}
	for in, want := range cases {
		settings, err := prParseJSONObject([]byte(in))
		if err != nil {
			t.Fatal(err)
		}
		if got := prMergeFlagFromRepoSettings(settings); got != want {
			t.Errorf("%s: got %s, want %s", in, got, want)
		}
	}
}

func TestPRParsePRViewLink(t *testing.T) {
	got, err := prParsePRViewLink([]byte(`{"number":99,"url":"https://github.com/acme/app/pull/99","title":"Checkout fix"}`))
	if err != nil || got == nil || *got != (detectPRResponse{PRNumber: 99, PRURL: "https://github.com/acme/app/pull/99", Title: "Checkout fix"}) {
		t.Fatalf("got %+v, %v", got, err)
	}
	if got, err := prParsePRViewLink([]byte(`{"number":99,"url":"","title":"No url"}`)); err != nil || got != nil {
		t.Fatalf("missing url: got %+v, %v", got, err)
	}
	if got, err := prParsePRViewLink([]byte(`{"number":"99","url":"u"}`)); err != nil || got != nil {
		t.Fatalf("string number reads as 0: got %+v, %v", got, err)
	}
}

func TestPREffectivePRNumberAndBaseLink(t *testing.T) {
	base := projects.Worktree{ID: "base", Path: "/tmp/base", SessionType: projects.SessionBase,
		PRNumber: core.Ptr(uint32(9822)), PRURL: core.Ptr("https://github.com/acme/app/pull/9822"),
		PRPushBranch: core.Ptr("v4.x"), CachedPRStatus: core.Ptr("open")}
	feature := projects.Worktree{ID: "feature", Path: "/tmp/feature", PRNumber: core.Ptr(uint32(42))}
	data := &projects.ProjectsData{Worktrees: []projects.Worktree{base, feature}}
	if got := prEffectivePRNumberForPush(data, "/tmp/base", core.Ptr(uint32(9822))); got != nil {
		t.Errorf("base session must not use the PR-aware push, got %d", *got)
	}
	if got := prEffectivePRNumberForPush(data, "/tmp/feature", core.Ptr(uint32(42))); deref(got) != 42 {
		t.Errorf("regular worktree keeps the PR-aware push, got %v", got)
	}
	if !prClearInvalidBasePRLink(&base) || base.PRNumber != nil || base.PRURL != nil ||
		base.PRPushRemote != nil || base.PRPushBranch != nil || base.CachedPRStatus != nil {
		t.Errorf("base link not cleared: %+v", base)
	}
	if prClearInvalidBasePRLink(&feature) || feature.PRNumber == nil {
		t.Error("a regular worktree link must stay")
	}
}

// =============================================================================
// End to end through core.Dispatch
// =============================================================================

// prRepos is an origin bare repo and a clone of it with one commit on main.
type prRepos struct {
	root, origin, clone string
}

func newPRRepos(t *testing.T) prRepos {
	t.Helper()
	root := t.TempDir()
	seed := initRepo(t, filepath.Join(root, "seed"))
	origin := filepath.Join(root, "origin.git")
	gitT(t, root, "clone", "-q", "--bare", seed, origin)
	clone := filepath.Join(root, "clone")
	gitT(t, root, "clone", "-q", origin, clone)
	gitT(t, clone, "config", "user.email", "test@example.com")
	gitT(t, clone, "config", "user.name", "Test")
	gitT(t, clone, "config", "commit.gpgsign", "false")
	return prRepos{root: root, origin: origin, clone: clone}
}

func (h *harness) savePRWorktree(path string, mutate func(*projects.Worktree)) {
	wt := projects.Worktree{ID: "wt1", ProjectID: "p1", Name: "wt", Path: path, Branch: "feature"}
	if mutate != nil {
		mutate(&wt)
	}
	h.save(&projects.ProjectsData{
		Projects:  []projects.Project{{ID: "p1", Name: "p", Path: path, DefaultBranch: "main"}},
		Worktrees: []projects.Worktree{wt},
	})
}

func (h *harness) invalidations() int {
	n := 0
	for _, e := range h.eventsSnapshot() {
		if strings.HasPrefix(e, "cache:invalidate ") && strings.Contains(e, `"projects"`) {
			n++
		}
	}
	return n
}

func TestPRGitPushPublishesNewUpstream(t *testing.T) {
	h := newHarness(t)
	r := newPRRepos(t)
	gitT(t, r.clone, "checkout", "-q", "-b", "feature", "--track", "origin/main")
	commitFile(t, r.clone, "a.txt", "a\n")

	got := decode[prGitPushResponse](t, h.mustCall("git_push", fmt.Sprintf(`{"worktreePath":%q}`, r.clone)))
	if got.FellBack || got.PermissionDenied {
		t.Fatalf("response %+v", got)
	}
	if up := gitT(t, r.clone, "rev-parse", "--abbrev-ref", "@{u}"); up != "origin/feature" {
		t.Fatalf("upstream %q, want origin/feature", up)
	}
	if gitT(t, r.origin, "rev-parse", "feature") != gitT(t, r.clone, "rev-parse", "HEAD") {
		t.Fatal("origin/feature is not HEAD")
	}
}

func TestPRGitPushMergesNewRemoteCommitsThenPushes(t *testing.T) {
	h := newHarness(t)
	r := newPRRepos(t)
	theirs := filepath.Join(r.root, "theirs")
	gitT(t, r.root, "clone", "-q", r.origin, theirs)
	gitT(t, theirs, "config", "user.email", "test@example.com")
	gitT(t, theirs, "config", "user.name", "Test")
	commitFile(t, theirs, "theirs.txt", "theirs\n")
	gitT(t, theirs, "push", "-q")
	commitFile(t, r.clone, "mine.txt", "mine\n")

	h.mustCall("git_push", fmt.Sprintf(`{"worktree_path":%q}`, r.clone))
	if files := gitT(t, r.origin, "ls-tree", "--name-only", "main"); files != "README\nmine.txt\ntheirs.txt" {
		t.Fatalf("origin main files %q", files)
	}
}

func TestPRGitPushMergeConflictPushesNothing(t *testing.T) {
	h := newHarness(t)
	r := newPRRepos(t)
	theirs := filepath.Join(r.root, "theirs")
	gitT(t, r.root, "clone", "-q", r.origin, theirs)
	gitT(t, theirs, "config", "user.email", "test@example.com")
	gitT(t, theirs, "config", "user.name", "Test")
	commitFile(t, theirs, "README", "theirs\n")
	gitT(t, theirs, "push", "-q")
	commitFile(t, r.clone, "README", "mine\n")
	before := gitT(t, r.origin, "rev-parse", "main")

	_, err := h.call("git_push", fmt.Sprintf(`{"worktreePath":%q}`, r.clone))
	if err == nil || !strings.HasPrefix(err.Error(), "Merge conflicts in: README.") {
		t.Fatalf("err = %v", err)
	}
	if gitT(t, r.origin, "rev-parse", "main") != before {
		t.Fatal("origin main moved")
	}
}

func TestPRGitPushRejectsOptionAsRemote(t *testing.T) {
	h := newHarness(t)
	r := newPRRepos(t)
	marker := filepath.Join(r.root, "pwned")
	_, err := h.call("git_push", fmt.Sprintf(`{"worktreePath":%q,"remote":%q}`, r.clone, "--receive-pack=touch "+marker))
	if err == nil || !strings.HasPrefix(err.Error(), "Invalid remote: ") {
		t.Fatalf("err = %v", err)
	}
	if platform.Exists(marker) {
		t.Fatal("option injected through the remote name ran")
	}
}

func TestPRGitPushToSameRepoPRHead(t *testing.T) {
	h := newHarness(t)
	r := newPRRepos(t)
	gitT(t, r.clone, "checkout", "-q", "-b", "local-name")
	commitFile(t, r.clone, "a.txt", "a\n")
	h.savePRWorktree(r.clone, func(w *projects.Worktree) {
		w.PRNumber, w.PRURL = core.Ptr(uint32(7)), core.Ptr("https://github.com/acme/app/pull/7")
	})
	log := fakeGh(t, h, `case "$1 $2" in
"pr view") echo '{"headRefName":"pr-head","isCrossRepository":false}' ;;
*) exit 1 ;;
esac`)

	got := decode[prGitPushResponse](t, h.mustCall("git_push", fmt.Sprintf(`{"worktreePath":%q,"prNumber":7}`, r.clone)))
	if got.FellBack || got.PermissionDenied {
		t.Fatalf("response %+v", got)
	}
	if gitT(t, r.origin, "rev-parse", "pr-head") != gitT(t, r.clone, "rev-parse", "HEAD") {
		t.Fatal("origin pr-head is not HEAD")
	}
	wt := h.load().FindWorktree("wt1")
	if deref(wt.PRPushRemote) != "origin" || deref(wt.PRPushBranch) != "pr-head" {
		t.Fatalf("push target %v/%v", wt.PRPushRemote, wt.PRPushBranch)
	}
	if calls := ghCalls(t, log); calls[0] != "pr view 7 --json headRefName,isCrossRepository,headRepositoryOwner,headRepository" {
		t.Fatalf("gh calls %v", calls)
	}
}

func TestPRGitPushToForkPRUsesForkRemote(t *testing.T) {
	h := newHarness(t)
	r := newPRRepos(t)
	fork := filepath.Join(r.root, "contrib", "app.git")
	gitT(t, r.root, "clone", "-q", "--bare", r.origin, fork)
	gitT(t, fork, "branch", "fix", "main")
	gitT(t, r.clone, "remote", "add", "contrib", fork)
	gitT(t, r.clone, "fetch", "-q", "contrib")
	gitT(t, r.clone, "checkout", "-q", "-b", "pr-5", "contrib/fix")
	commitFile(t, r.clone, "b.txt", "b\n")
	h.savePRWorktree(r.clone, nil)
	fakeGh(t, h, `echo '{"headRefName":"fix","isCrossRepository":true,"headRepositoryOwner":{"login":"contrib"},"headRepository":{"name":"app"}}'`)

	got := decode[prGitPushResponse](t, h.mustCall("git_push", fmt.Sprintf(`{"worktreePath":%q,"prNumber":5}`, r.clone)))
	if got.FellBack || got.PermissionDenied {
		t.Fatalf("response %+v", got)
	}
	if gitT(t, fork, "rev-parse", "fix") != gitT(t, r.clone, "rev-parse", "HEAD") {
		t.Fatal("fork fix is not HEAD")
	}
	if wt := h.load().FindWorktree("wt1"); deref(wt.PRPushRemote) != "contrib" || deref(wt.PRPushBranch) != "fix" {
		t.Fatalf("push target %v/%v", wt.PRPushRemote, wt.PRPushBranch)
	}
}

func TestPRGitPushFallsBackWhenGhFails(t *testing.T) {
	h := newHarness(t)
	r := newPRRepos(t)
	gitT(t, r.clone, "checkout", "-q", "-b", "feature")
	commitFile(t, r.clone, "a.txt", "a\n")
	h.savePRWorktree(r.clone, nil)
	fakeGh(t, h, `echo 'no PR' >&2; exit 1`)

	got := decode[prGitPushResponse](t, h.mustCall("git_push", fmt.Sprintf(`{"worktreePath":%q,"prNumber":3}`, r.clone)))
	if !got.FellBack {
		t.Fatalf("response %+v, want fellBack", got)
	}
	if gitT(t, r.origin, "rev-parse", "feature") != gitT(t, r.clone, "rev-parse", "HEAD") {
		t.Fatal("fallback push did not publish feature")
	}
	if wt := h.load().FindWorktree("wt1"); wt.PRPushRemote != nil {
		t.Fatal("a fallback push must not record a PR push target")
	}
}

func TestPRGitPushBaseSessionIgnoresPRAndClearsLink(t *testing.T) {
	h := newHarness(t)
	r := newPRRepos(t)
	commitFile(t, r.clone, "a.txt", "a\n")
	h.savePRWorktree(r.clone, func(w *projects.Worktree) {
		w.SessionType = projects.SessionBase
		w.PRNumber, w.PRURL, w.PRPushBranch = core.Ptr(uint32(9)), core.Ptr("https://github.com/acme/app/pull/9"), core.Ptr("v4.x")
	})
	log := fakeGh(t, h, `exit 1`)

	got := decode[prGitPushResponse](t, h.mustCall("git_push", fmt.Sprintf(`{"worktreePath":%q,"prNumber":9}`, r.clone)))
	if got.FellBack {
		t.Fatalf("response %+v", got)
	}
	if calls := ghCalls(t, log); calls != nil {
		t.Fatalf("base push called gh: %v", calls)
	}
	if wt := h.load().FindWorktree("wt1"); wt.PRNumber != nil || wt.PRURL != nil || wt.PRPushBranch != nil {
		t.Fatalf("base link kept: %+v", wt)
	}
	if gitT(t, r.origin, "rev-parse", "main") != gitT(t, r.clone, "rev-parse", "HEAD") {
		t.Fatal("main not pushed")
	}
}

func TestPRLinkWorktreePRByNumber(t *testing.T) {
	h := newHarness(t)
	r := newPRRepos(t)
	h.savePRWorktree(r.clone, func(w *projects.Worktree) { w.PRPushRemote, w.PRPushBranch = core.Ptr("old"), core.Ptr("old") })
	log := fakeGh(t, h, `case "$3" in
42) echo '{"number":42,"url":"https://github.com/acme/app/pull/42","title":"Fix it"}' ;;
*) echo "GraphQL: Could not resolve to a PullRequest" >&2; exit 1 ;;
esac`)

	args := func(n int) string {
		return fmt.Sprintf(`{"worktreeId":"wt1","worktreePath":%q,"prNumber":%d}`, r.clone, n)
	}
	got := decode[map[string]any](t, h.mustCall("link_worktree_pr", args(42)))
	if got["pr_number"] != float64(42) || got["pr_url"] != "https://github.com/acme/app/pull/42" || got["title"] != "Fix it" {
		t.Fatalf("response %v", got)
	}
	wt := h.load().FindWorktree("wt1")
	if deref(wt.PRNumber) != 42 || deref(wt.PRURL) != "https://github.com/acme/app/pull/42" || wt.PRPushRemote != nil || wt.PRPushBranch != nil {
		t.Fatalf("worktree %+v", wt)
	}
	if h.invalidations() != 1 {
		t.Fatalf("events %v", h.eventsSnapshot())
	}
	if calls := ghCalls(t, log); calls[0] != "pr view 42 --json number,url,title" {
		t.Fatalf("gh calls %v", calls)
	}

	for n, want := range map[int]string{0: "PR number must be greater than 0", 5: "PR #5 not found"} {
		if _, err := h.call("link_worktree_pr", args(n)); err == nil || err.Error() != want {
			t.Errorf("pr %d: err = %v, want %s", n, err, want)
		}
	}
	if _, err := h.call("link_worktree_pr", `{"worktreeId":"wt1","worktreePath":"/x"}`); err == nil || err.Error() != "Missing field: pr_number" {
		t.Errorf("missing pr_number: %v", err)
	}
	if _, err := h.call("link_worktree_pr", fmt.Sprintf(`{"worktreeId":"nope","worktreePath":%q,"prNumber":42}`, r.clone)); err == nil || err.Error() != "Worktree not found: nope" {
		t.Errorf("unknown worktree: %v", err)
	}
}

const prListGh = `case "$1 $2" in
"pr list") echo '[{"number":11,"url":"https://github.com/acme/app/pull/11","title":"Open one","isCrossRepository":false,"headRepositoryOwner":{"login":"acme"}}]' ;;
"pr view") echo '{"number":8,"url":"https://github.com/acme/app/pull/8","title":"By number"}' ;;
*) exit 1 ;;
esac`

func TestPRDetectOpenPRForBranch(t *testing.T) {
	h := newHarness(t)
	r := newPRRepos(t)
	gitT(t, r.clone, "checkout", "-q", "-b", "feature")
	log := fakeGh(t, h, prListGh)

	got := decode[*detectPRResponse](t, h.mustCall("detect_open_pr_for_branch", fmt.Sprintf(`{"worktreePath":%q}`, r.clone)))
	if got == nil || got.PRNumber != 11 || got.Title != "Open one" {
		t.Fatalf("got %+v", got)
	}
	if calls := ghCalls(t, log); !strings.HasPrefix(calls[0], "pr list --state open --head feature ") {
		t.Fatalf("gh calls %v", calls)
	}
	if h.invalidations() != 0 {
		t.Fatal("detect_open_pr_for_branch must not invalidate")
	}
}

func TestPRDetectAndLinkPR(t *testing.T) {
	args := func(path string) string { return fmt.Sprintf(`{"worktreeId":"wt1","worktreePath":%q}`, path) }

	t.Run("links the open branch PR", func(t *testing.T) {
		h := newHarness(t)
		r := newPRRepos(t)
		gitT(t, r.clone, "checkout", "-q", "-b", "feature")
		h.savePRWorktree(r.clone, nil)
		fakeGh(t, h, prListGh)
		got := decode[*detectPRResponse](t, h.mustCall("detect_and_link_pr", args(r.clone)))
		if got == nil || got.PRNumber != 11 {
			t.Fatalf("got %+v", got)
		}
		if wt := h.load().FindWorktree("wt1"); deref(wt.PRNumber) != 11 || deref(wt.PRURL) != "https://github.com/acme/app/pull/11" {
			t.Fatalf("worktree %+v", wt)
		}
		if h.invalidations() != 1 {
			t.Fatalf("events %v", h.eventsSnapshot())
		}
	})

	t.Run("no PR links nothing and does not invalidate", func(t *testing.T) {
		h := newHarness(t)
		r := newPRRepos(t)
		h.savePRWorktree(r.clone, nil)
		fakeGh(t, h, `echo '[]'`)
		if out := h.mustCall("detect_and_link_pr", args(r.clone)); out != "null" {
			t.Fatalf("got %s", out)
		}
		if wt := h.load().FindWorktree("wt1"); wt.PRNumber != nil || h.invalidations() != 0 {
			t.Fatalf("worktree %+v events %v", wt, h.eventsSnapshot())
		}
	})

	t.Run("fills a missing URL by exact number", func(t *testing.T) {
		h := newHarness(t)
		r := newPRRepos(t)
		h.savePRWorktree(r.clone, func(w *projects.Worktree) { w.PRNumber = core.Ptr(uint32(8)) })
		log := fakeGh(t, h, prListGh)
		got := decode[*detectPRResponse](t, h.mustCall("detect_and_link_pr", args(r.clone)))
		if got == nil || got.PRNumber != 8 || deref(h.load().FindWorktree("wt1").PRURL) != "https://github.com/acme/app/pull/8" {
			t.Fatalf("got %+v", got)
		}
		if calls := ghCalls(t, log); len(calls) != 1 || calls[0] != "pr view 8 --json number,url,title" {
			t.Fatalf("gh calls %v", calls)
		}
	})

	t.Run("keeps a full link without calling gh", func(t *testing.T) {
		h := newHarness(t)
		r := newPRRepos(t)
		h.savePRWorktree(r.clone, func(w *projects.Worktree) { w.PRNumber, w.PRURL = core.Ptr(uint32(3)), core.Ptr("u3") })
		log := fakeGh(t, h, prListGh)
		if out := h.mustCall("detect_and_link_pr", args(r.clone)); out != "null" || ghCalls(t, log) != nil {
			t.Fatalf("got %s, gh %v", out, ghCalls(t, log))
		}
	})

	t.Run("base session clears its link", func(t *testing.T) {
		h := newHarness(t)
		r := newPRRepos(t)
		h.savePRWorktree(r.clone, func(w *projects.Worktree) {
			w.SessionType = projects.SessionBase
			w.PRNumber, w.PRURL = core.Ptr(uint32(3)), core.Ptr("u3")
		})
		log := fakeGh(t, h, prListGh)
		if out := h.mustCall("detect_and_link_pr", args(r.clone)); out != "null" || ghCalls(t, log) != nil {
			t.Fatalf("got %s, gh %v", out, ghCalls(t, log))
		}
		if wt := h.load().FindWorktree("wt1"); wt.PRNumber != nil || wt.PRURL != nil {
			t.Fatalf("base link kept: %+v", wt)
		}
	})
}

func TestPRMergeGitHubPR(t *testing.T) {
	gh := func(view string) string {
		return `case "$1 $2" in
"pr view") echo '` + view + `' ;;
"repo view") echo '{"squashMergeAllowed":false,"mergeCommitAllowed":false,"rebaseMergeAllowed":true}' ;;
"pr merge") exit 0 ;;
*) exit 1 ;;
esac`
	}
	h := newHarness(t)
	r := newPRRepos(t)
	log := fakeGh(t, h, gh(`{"number":4,"state":"OPEN","mergeable":"MERGEABLE","mergeStateStatus":"CLEAN","title":"Ship it"}`))
	args := fmt.Sprintf(`{"worktreePath":%q}`, r.clone)

	got := decode[prMergePRResponse](t, h.mustCall("merge_github_pr", args))
	if got != (prMergePRResponse{Merged: true, Message: "Merged: Ship it"}) {
		t.Fatalf("got %+v", got)
	}
	if calls := ghCalls(t, log); !slices.Contains(calls, "pr merge --rebase") {
		t.Fatalf("gh calls %v, want the repo's only allowed method", calls)
	}
	if h.invalidations() != 1 {
		t.Fatalf("events %v", h.eventsSnapshot())
	}

	for view, want := range map[string]string{
		`{"state":"MERGED"}`:                            "PR is not open (state: MERGED)",
		`{"state":"OPEN","mergeable":"CONFLICTING"}`:    "PR has merge conflicts that must be resolved first",
		`{"state":"OPEN","mergeStateStatus":"BLOCKED"}`: "PR is blocked (required checks or reviews may be pending)",
	} {
		log := fakeGh(t, h, gh(view))
		if _, err := h.call("merge_github_pr", args); err == nil || err.Error() != want {
			t.Errorf("%s: err = %v, want %s", view, err, want)
		}
		if slices.ContainsFunc(ghCalls(t, log), func(c string) bool { return strings.HasPrefix(c, "pr merge") }) {
			t.Errorf("%s: merged anyway", view)
		}
	}
}

func TestPROpenPullRequest(t *testing.T) {
	h := newHarness(t)
	r := newPRRepos(t)
	gitT(t, r.clone, "checkout", "-q", "-b", "feature")
	commitFile(t, r.clone, "a.txt", "a\n")
	h.savePRWorktree(r.clone, func(w *projects.Worktree) { w.BaseBranch = core.Ptr("develop") })
	log := fakeGh(t, h, `echo 'https://github.com/acme/app/pull/new/feature'`)

	out := h.mustCall("open_pull_request", `{"worktreeId":"wt1","title":"T","body":"-B","draft":true}`)
	if out != `"https://github.com/acme/app/pull/new/feature"` {
		t.Fatalf("got %s", out)
	}
	if calls := ghCalls(t, log); calls[0] != "pr create --fill --base develop --title T --body -B --draft --web" {
		t.Fatalf("gh calls %v", calls)
	}
	if gitT(t, r.origin, "rev-parse", "feature") != gitT(t, r.clone, "rev-parse", "HEAD") {
		t.Fatal("branch not pushed before gh pr create")
	}

	fakeGh(t, h, `echo 'a pull request for branch "feature" already exists' >&2; exit 1`)
	if _, err := h.call("open_pull_request", `{"worktreeId":"wt1"}`); err == nil || err.Error() != "A pull request for this branch already exists" {
		t.Fatalf("err = %v", err)
	}
	if _, err := h.call("open_pull_request", `{"worktreeId":"zz"}`); err == nil || err.Error() != "Worktree not found: zz" {
		t.Fatalf("err = %v", err)
	}
}
