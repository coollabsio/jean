package projects

import (
	"context"
	"fmt"
	"strings"

	"github.com/coollabsio/jean/internal/core"
)

// Git log reads and the get_commit_history / get_commit_diff commands.

func init() {
	core.CommandRequired("get_commit_history", []string{"worktree_path"}, getCommitHistoryCmd)
	core.CommandRequired("get_commit_diff", []string{"worktree_path", "commit_sha"}, getCommitDiffCmd)
}

// CommitInfo is one commit of get_commit_history.
type CommitInfo struct {
	SHA        string `json:"sha"`
	ShortSHA   string `json:"shortSha"`
	Message    string `json:"message"` // subject line
	AuthorName string `json:"authorName"`
	AuthorDate string `json:"authorDate"` // ISO 8601
	Additions  uint32 `json:"additions"`
	Deletions  uint32 `json:"deletions"`
}

type CommitHistoryResult struct {
	Commits    []CommitInfo `json:"commits"`
	TotalCount uint32       `json:"totalCount"`
	HasMore    bool         `json:"hasMore"`
}

// gsCommitMarker starts each metadata line of the structured git log output.
// Fields are NUL-delimited; git metadata never contains NUL.
const gsCommitMarker = "COMMIT\x00"

// GetCommitHistory returns one page of first-parent history of branch (HEAD
// when nil) with +/- line stats, without checking anything out.
func GetCommitHistory(repoPath string, branch *string, limit, skip uint32) (*CommitHistoryResult, error) {
	ref := "HEAD"
	if branch != nil {
		ref = *branch
	}

	r, err := runGit(repoPath, "rev-list", "--count", ref, "--")
	if err != nil {
		return nil, fmt.Errorf("Failed to count commits: %v", err)
	}
	var total uint32
	if r.ok {
		total = gsParseU32(strings.TrimSpace(r.stdout))
	}

	// Fetch limit+1 to detect has_more.
	r, err = runGit(repoPath, "log",
		fmt.Sprintf("-%d", uint64(limit)+1),
		fmt.Sprintf("--skip=%d", skip),
		"--format=COMMIT%x00%H%x00%h%x00%s%x00%an%x00%aI",
		"--numstat", "-m", "--first-parent", ref, "--")
	if err != nil {
		return nil, fmt.Errorf("Failed to run git log: %v", err)
	}
	if !r.ok {
		return nil, fmt.Errorf("Git log failed: %s", r.stderr)
	}

	commits := []CommitInfo{}
	var current *CommitInfo
	for _, line := range gsLines(r.stdout) {
		if rest, ok := strings.CutPrefix(line, gsCommitMarker); ok {
			if current != nil {
				commits = append(commits, *current)
			}
			current = nil
			if f := strings.Split(rest, "\x00"); len(f) >= 5 {
				current = &CommitInfo{SHA: f[0], ShortSHA: f[1], Message: f[2], AuthorName: f[3], AuthorDate: f[4]}
			}
		} else if current != nil {
			// numstat: "added\tremoved\tfile"; binary files show "-" and are skipped.
			if parts := strings.Split(line, "\t"); len(parts) >= 3 && parts[0] != "-" {
				current.Additions += gsParseU32(parts[0])
				current.Deletions += gsParseU32(parts[1])
			}
		}
	}
	if current != nil {
		commits = append(commits, *current)
	}

	hasMore := len(commits) > int(limit)
	if hasMore {
		commits = commits[:limit]
	}
	return &CommitHistoryResult{Commits: commits, TotalCount: total, HasMore: hasMore}, nil
}

// GetCommitDiff returns one commit's diff: <sha>^..<sha>, or diff-tree --root
// for a root commit.
func GetCommitDiff(repoPath, sha string) (*GitDiff, error) {
	parent := sha + "^"
	b := &diffBuilder{}
	stderr, code, err := streamGitDiff(b, repoPath, nil, append(append([]string{}, gsNoQuotePathArgs...), "diff", "--unified=3", parent+".."+sha)...)
	if err != nil {
		return nil, fmt.Errorf("Failed to run git diff: %v", err)
	}
	if code != 0 {
		b = &diffBuilder{}
		stderr, code, err = streamGitDiff(b, repoPath, nil, append(append([]string{}, gsNoQuotePathArgs...), "diff-tree", "-p", "--unified=3", "--root", sha)...)
		if err != nil {
			return nil, fmt.Errorf("Failed to run git diff-tree: %v", err)
		}
		if code != 0 {
			return nil, fmt.Errorf("Git diff failed for commit %s: %s", sha, stderr)
		}
	}
	files, rawPatch := b.finish()
	return newGitDiff("commit", parent, sha, files, rawPatch), nil
}

type gsCommitHistoryArgs struct {
	WorktreePath string  `json:"worktreePath"`
	Branch       *string `json:"branch"`
	Limit        *uint32 `json:"limit"`
	Skip         *uint32 `json:"skip"`
}

func getCommitHistoryCmd(_ context.Context, _ *core.Runtime, a gsCommitHistoryArgs) (*CommitHistoryResult, error) {
	limit, skip := uint32(50), uint32(0)
	if a.Limit != nil {
		limit = min(*a.Limit, 500) // a page, never the whole history
	}
	if a.Skip != nil {
		skip = *a.Skip
	}
	return GetCommitHistory(a.WorktreePath, a.Branch, limit, skip)
}

type gsCommitDiffArgs struct {
	WorktreePath string `json:"worktreePath"`
	CommitSHA    string `json:"commitSha"`
}

func getCommitDiffCmd(_ context.Context, _ *core.Runtime, a gsCommitDiffArgs) (*GitDiff, error) {
	return GetCommitDiff(a.WorktreePath, a.CommitSHA)
}
