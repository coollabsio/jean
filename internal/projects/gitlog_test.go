package projects

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestCommitDiffHandlesNonASCIIFilename(t *testing.T) {
	repo := initRepo(t, t.TempDir())
	gitT(t, repo, "config", "core.quotePath", "true")
	name := "日本語ファイル名.md"
	gsCommit(t, repo, name, "content\n")
	sha := gitT(t, repo, "rev-parse", "HEAD")

	d, err := GetCommitDiff(repo, sha)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Files) != 1 || d.Files[0].Path != name || d.DiffType != "commit" || d.BaseRef != sha+"^" || d.TargetRef != sha {
		t.Fatalf("got %+v", d)
	}
	if !strings.Contains(d.RawPatch, name) || strings.Contains(d.RawPatch, `\346`) {
		t.Fatalf("raw patch:\n%s", d.RawPatch)
	}
}

func TestCommitDiffFallsBackToDiffTreeForRootCommit(t *testing.T) {
	h := newHarness(t)
	repo := initRepo(t, t.TempDir())
	root := gitT(t, repo, "rev-parse", "HEAD")

	var d GitDiff
	json.Unmarshal([]byte(h.mustCall("get_commit_diff", argsJSON(t, map[string]string{"worktreePath": repo, "commitSha": root}))), &d)
	if len(d.Files) != 1 || d.Files[0].Path != "README" || d.Files[0].Status != "added" || d.TotalAdditions != 1 {
		t.Fatalf("got %+v", d)
	}
	_, err := h.call("get_commit_diff", argsJSON(t, map[string]string{"worktreePath": repo, "commitSha": "deadbeef"}))
	if err == nil || !strings.HasPrefix(err.Error(), "Git diff failed for commit deadbeef: ") {
		t.Fatalf("got %v", err)
	}
	if _, err := h.call("get_commit_diff", argsJSON(t, map[string]string{"worktreePath": repo})); err == nil || err.Error() != "Missing field: commit_sha" {
		t.Fatalf("got %v", err)
	}
}

func TestCommitHistoryPaginatesWithStats(t *testing.T) {
	h := newHarness(t)
	repo := initRepo(t, t.TempDir())
	gsCommit(t, repo, "a.txt", "one\ntwo\n")
	gsWrite(t, filepath.Join(repo, "a.txt"), "one\n")
	gitT(t, repo, "commit", "-am", "drop two")

	var page CommitHistoryResult
	json.Unmarshal([]byte(h.mustCall("get_commit_history", argsJSON(t, map[string]any{"worktreePath": repo, "limit": 2}))), &page)
	if page.TotalCount != 3 || !page.HasMore || len(page.Commits) != 2 {
		t.Fatalf("got %+v", page)
	}
	c := page.Commits[0]
	if c.Message != "drop two" || c.Additions != 0 || c.Deletions != 1 || c.AuthorName != "Test" || len(c.ShortSHA) < 7 || !strings.HasPrefix(c.SHA, c.ShortSHA) || c.AuthorDate == "" {
		t.Fatalf("commit %+v", c)
	}
	if page.Commits[1].Additions != 2 {
		t.Fatalf("second %+v", page.Commits[1])
	}

	var last CommitHistoryResult
	json.Unmarshal([]byte(h.mustCall("get_commit_history", argsJSON(t, map[string]any{"worktreePath": repo, "skip": 2, "branch": "main"}))), &last)
	if last.HasMore || len(last.Commits) != 1 || last.Commits[0].Message != "init" {
		t.Fatalf("got %+v", last)
	}

	out := h.mustCall("get_commit_history", argsJSON(t, map[string]any{"worktreePath": repo, "skip": 10}))
	if !strings.Contains(out, `"commits":[]`) || !strings.Contains(out, `"totalCount":3`) {
		t.Fatalf("got %s", out)
	}
	if _, err := h.call("get_commit_history", argsJSON(t, map[string]any{"worktreePath": repo, "branch": "missing"})); err == nil || !strings.HasPrefix(err.Error(), "Git log failed: ") {
		t.Fatalf("got %v", err)
	}
}
