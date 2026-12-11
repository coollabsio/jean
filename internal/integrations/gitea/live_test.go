package gitea

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/cli/tea"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/integrations/github"
)

// TestLiveGitea runs the GitHub commands against a real Gitea through a real
// tea. It needs:
//
//	JEAN_GITEA_LIVE_REPO    a clone whose origin is on the Gitea server
//	JEAN_GITEA_LIVE_TEA     a tea binary (0.13+) with a login for that server
//	JEAN_GITEA_LIVE_BRANCH  a pushed branch with no PR yet (this test opens
//	                        and merges one)
//
// The repository needs an issue with "widgets" in its title, and PR #3 with
// an inline review comment and a commit status on its head.
func TestLiveGitea(t *testing.T) {
	repo, teaBin, branch := os.Getenv("JEAN_GITEA_LIVE_REPO"), os.Getenv("JEAN_GITEA_LIVE_TEA"), os.Getenv("JEAN_GITEA_LIVE_BRANCH")
	if repo == "" || teaBin == "" || branch == "" {
		t.Skip("set JEAN_GITEA_LIVE_REPO, JEAN_GITEA_LIVE_TEA and JEAN_GITEA_LIVE_BRANCH")
	}
	rt, err := core.NewRuntime(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(tea.ManagedBinaryPath(rt)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(teaBin, tea.ManagedBinaryPath(rt)); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()

	f := github.ForgeFor(repo)
	if f == nil || f.Provider() != "gitea" {
		t.Fatalf("project does not resolve to the Gitea forge: %v", f)
	}

	auth, err := tea.CheckAuth(ctx, rt, "127.0.0.1")
	t.Logf("check_tea_cli_auth: %+v %v", auth, err)
	if err != nil || !auth.Authenticated {
		t.Fatalf("auth %+v %v", auth, err)
	}

	issues, err := github.ListIssues(rt, repo, nil)
	t.Logf("list issues: %d issues, total %d, err %v", len(issues.Issues), issues.TotalCount, err)
	if err != nil || len(issues.Issues) == 0 || issues.TotalCount == 0 {
		t.Fatalf("list issues %+v %v", issues, err)
	}
	for _, i := range issues.Issues {
		t.Logf("  #%d %s %s labels=%v", i.Number, i.State, i.Title, i.Labels)
	}
	found, err := github.SearchIssues(rt, repo, "widgets")
	if err != nil || len(found) != 1 || !strings.Contains(found[0].Title, "widgets") {
		t.Fatalf("search issues %+v %v", found, err)
	}
	t.Logf("search 'widgets': #%d %s", found[0].Number, found[0].Title)
	detail, err := github.GetIssue(rt, repo, found[0].Number, "")
	if err != nil || detail.URL == "" {
		t.Fatalf("issue detail %+v %v", detail, err)
	}
	t.Logf("issue detail: #%d %q url=%s comments=%d", detail.Number, detail.Title, detail.URL, len(detail.Comments))
	labels, err := github.ListLabels(rt, repo)
	t.Logf("labels: %+v %v", labels, err)

	prs, err := github.ListPRs(rt, repo, core.Ptr("all"))
	if err != nil || len(prs) == 0 {
		t.Fatalf("list prs %+v %v", prs, err)
	}
	for _, p := range prs {
		t.Logf("  PR #%d %s %s %s->%s draft=%v", p.Number, p.State, p.Title, p.HeadRefName, p.BaseRefName, p.IsDraft)
	}
	searched, err := github.SearchPRs(rt, repo, "hello")
	t.Logf("search PRs 'hello': %d %v", len(searched), err)
	prDetail, err := github.GetPR(rt, repo, 3, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("PR detail: #%d %q head=%s base=%s +%d -%d reviews=%d comments=%d url=%s",
		prDetail.Number, prDetail.Title, prDetail.HeadRefName, prDetail.BaseRefName, prDetail.Additions, prDetail.Deletions,
		len(prDetail.Reviews), len(prDetail.Comments), prDetail.URL)
	diff, err := github.GetPRDiff(rt, repo, 3, "")
	if err != nil || !strings.Contains(diff, "diff --git") {
		t.Fatalf("diff %q %v", diff, err)
	}
	t.Logf("PR diff: %d bytes, first line %q", len(diff), strings.SplitN(diff, "\n", 2)[0])
	rc, err := github.GetPRReviewComments(rt, repo, 3)
	if err != nil || len(rc) == 0 {
		t.Fatalf("review comments %+v %v", rc, err)
	}
	t.Logf("review comment: %s:%v %q resolved=%v", rc[0].Path, *rc[0].Line, rc[0].Body, rc[0].IsResolved)
	status, err := github.GetPRStatus(rt, repo, 3, prDetail.URL, "wt")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("PR #3 status: state=%s draft=%v display=%s check=%v mergeable=%v base=%s",
		status.State, status.IsDraft, status.DisplayStatus, deref(status.CheckStatus), deref(status.Mergeable), status.BaseBranch)

	created, err := f.CreatePR(ctx, rt, repo, branch, "main", "Live test PR, from "+branch, strings.Repeat("Long body line.\n", 2000))
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("create PR: %+v", created)
	if _, err := f.CreatePR(ctx, rt, repo, branch, "main", "dup", "dup"); err == nil {
		t.Fatal("second PR for the branch was created")
	} else {
		t.Logf("create duplicate PR: %v", err)
	}
	open, err := f.FindOpenPRForBranch(ctx, rt, repo, branch)
	if err != nil || open == nil || open.Number != created.Number {
		t.Fatalf("find open PR %+v %v", open, err)
	}
	t.Logf("find open PR for %s: %+v", branch, *open)
	link, err := f.GetPRLink(ctx, rt, repo, created.Number)
	t.Logf("PR link: %+v %v", link, err)
	if err := f.MergePR(ctx, rt, repo, created.Number); err != nil {
		t.Fatal(err)
	}
	merged, err := github.GetPRStatus(rt, repo, created.Number, created.URL, "wt")
	if err != nil || merged.State != github.PRStateMerged {
		t.Fatalf("after merge %+v %v", merged, err)
	}
	t.Logf("after merge: state=%s display=%s", merged.State, merged.DisplayStatus)
	if err := f.MergePR(ctx, rt, repo, created.Number); err == nil {
		t.Fatal("merged twice")
	} else {
		t.Logf("merge again: %v", err)
	}
}

func deref[T any](p *T) any {
	if p == nil {
		return nil
	}
	return *p
}
