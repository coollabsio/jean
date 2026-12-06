package projects

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestParsesIssueKeywordsCaseInsensitively(t *testing.T) {
	got := rnParseIssueKeywords("CLOSES #12 and #13. fixed #14. Resolves #15")
	want := []rnIssueRef{{12, "closes"}, {13, "closes"}, {14, "fixes"}, {15, "resolves"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
}

func TestParsesIssueKeywordsFromGitHubIssueURLs(t *testing.T) {
	got := rnParseIssueKeywords("Fixes https://github.com/coollabsio/coolify/issues/9501 and https://github.com/coollabsio/coolify/issues/9504")
	if want := []rnIssueRef{{9501, "fixes"}, {9504, "fixes"}}; !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
}

func TestCollectsMatchedCommitsAndSubjectPRNumbers(t *testing.T) {
	commits := []GitCommitRecord{{OID: "abc123", Subject: "feat: add thing (#42)"}}
	matched := rnMatchedCommits([]GitHubPullRequestCommit{{OID: "abc123", MessageHeadline: "headline"}}, commits, rnShaSet(commits))
	if len(matched) != 1 || !rnPRNumbersFromSubjects(commits)[42] {
		t.Fatal(matched)
	}
}

func TestCollectsIssueRefsFromPRTitleBodyAndCommits(t *testing.T) {
	got := rnCollectIssueRefs(
		GitHubPullRequestCandidate{Number: 42, Title: "Add thing, fixes #11", Body: "Closes #12"},
		[]GitHubPullRequestCommit{{OID: "abc123", MessageHeadline: "implementation", MessageBody: "Resolved #13"}},
		[]GitCommitRecord{{OID: "abc123", Subject: "squash subject", Body: "FIXED #14"}},
	)
	if want := []rnIssueRef{{11, "fixes"}, {12, "closes"}, {13, "resolves"}, {14, "fixes"}}; !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
	got = rnCollectIssueRefs(GitHubPullRequestCandidate{Number: 42, Title: "Add thing", ClosingIssuesReferences: []GitHubIssueRef{{77}}}, nil, nil)
	if want := []rnIssueRef{{77, "fixes"}}; !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
}

func TestBuildsPromptContextFromCommitRecords(t *testing.T) {
	commits := []GitCommitRecord{{OID: "abc1234567", Subject: "feat: add thing (#42)", Body: "Fixes #99"}}
	prs := []GitHubPullRequestCandidate{{Number: 42, Title: "Add thing", Body: "Closes #12"}, {Number: 7, Title: "Unrelated"}}
	prCommits := map[uint32][]GitHubPullRequestCommit{42: {{OID: "abc1234567", MessageHeadline: "implementation", MessageBody: "Resolved #13"}}}
	ctx := BuildPRPromptContextFromCommitRecords(commits, prs, prCommits)
	want := "- PR #42: Add thing\n  - Related issues: closes #12, fixes #99, resolves #13\n  - Matched commits:\n    - abc1234 feat: add thing (#42)"
	if ctx.PullRequests != want {
		t.Fatalf("%q", ctx.PullRequests)
	}
	if len(ctx.PRIssueRefs) != 1 || FormatIssueGroups(ctx.PRIssueRefs[42]) != "closes #12, fixes #99, resolves #13" {
		t.Fatal(ctx.PRIssueRefs)
	}
	if empty := BuildPRPromptContextFromCommitRecords(commits, nil, nil); !strings.HasPrefix(empty.PullRequests, "No merged pull request metadata") {
		t.Fatal(empty.PullRequests)
	}
}

type rnFakeSource struct {
	merged  []GitHubPullRequestCandidate
	commits map[uint32][]GitHubPullRequestCommit
	tagDate string
}

func (f *rnFakeSource) MergedPullRequests(tagDate string) ([]GitHubPullRequestCandidate, error) {
	f.tagDate = tagDate
	return f.merged, nil
}

func (f *rnFakeSource) PullRequestCommits(n uint32) ([]GitHubPullRequestCommit, error) {
	return f.commits[n], nil
}

func (f *rnFakeSource) PullRequestDetail(n uint32) (GitHubPullRequestCandidate, []GitHubPullRequestCommit, error) {
	for _, pr := range f.merged {
		if pr.Number == n {
			pr.MergeCommit = nil
			return pr, f.commits[n], nil
		}
	}
	return GitHubPullRequestCandidate{Number: n}, nil, nil
}

func TestBuildReleaseNotesPromptContextAgainstARepo(t *testing.T) {
	repo := initRepo(t, filepath.Join(t.TempDir(), "r"))
	gitT(t, repo, "tag", "v1")
	if _, err := BuildReleaseNotesPromptContext(repo, "v1", &rnFakeSource{}); err == nil || err.Error() != "No changes found since v1" {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(repo, "a"), []byte("a"), 0o644)
	gitT(t, repo, "add", ".")
	gitT(t, repo, "commit", "-m", "feat: a (#5)", "-m", "closes #50")
	squash := gitT(t, repo, "rev-parse", "HEAD")
	os.WriteFile(filepath.Join(repo, "b"), []byte("b"), 0o644)
	gitT(t, repo, "add", ".")
	gitT(t, repo, "commit", "-m", "fix: b")
	direct := gitT(t, repo, "rev-parse", "HEAD")

	src := &rnFakeSource{
		merged: []GitHubPullRequestCandidate{
			{Number: 5, Title: "Feature A", MergeCommit: &GitHubCommitRef{OID: squash}},
			{Number: 6, Title: "Fix B", Body: "Fixes #60"},
			{Number: 8, Title: "Elsewhere"},
		},
		commits: map[uint32][]GitHubPullRequestCommit{5: {{OID: squash, MessageHeadline: "feat: a", MessageBody: "closes #50"}}, 6: {{OID: direct}}, 8: {{OID: "other"}}},
	}
	ctx, err := BuildReleaseNotesPromptContext(repo, "v1", src)
	if err != nil {
		t.Fatal(err)
	}
	if src.tagDate == "" || !strings.Contains(ctx.PullRequests, "- PR #5: Feature A") || !strings.Contains(ctx.PullRequests, "- PR #6: Fix B") || strings.Contains(ctx.PullRequests, "#8") {
		t.Fatal(ctx.PullRequests)
	}
	if FormatIssueGroups(ctx.PRIssueRefs[5]) != "closes #50" || FormatIssueGroups(ctx.PRIssueRefs[6]) != "fixes #60" {
		t.Fatal(ctx.PRIssueRefs)
	}

	refs, err := BuildPRIssueRefsFromCommitRange(repo, "v1..HEAD", src)
	if err != nil || len(refs) != 1 || FormatIssueGroups(refs[5]) != "closes #50" {
		t.Fatal(refs, err)
	}
	if _, err := BuildReleaseNotesPromptContext(repo, "nope", src); err == nil || !strings.HasPrefix(err.Error(), "Failed to get commits since nope: ") {
		t.Fatal(err)
	}
}

func TestParseGitLog(t *testing.T) {
	got := rnParseGitLog("a\x1fsubj\x1fbody\n\x1e\nb\x1fonly\x1f\x1e\nbroken\x1e")
	want := []GitCommitRecord{{"a", "subj", "body"}, {"b", "only", ""}}
	if !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
}
