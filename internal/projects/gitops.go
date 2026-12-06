package projects

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// Dispatch arms of the "Git Operations (additional)" group in
// jean-core/src/http_server/dispatch.rs: local merge of a worktree into its
// base branch, and conflict detection. Bodies from projects/commands.rs and
// the merge helpers in projects/git.rs.

func init() {
	core.CommandRequired("merge_worktree_to_base", []string{"worktree_id", "merge_type"}, mergeWorktreeToBase)
	core.CommandRequired("get_merge_conflicts", []string{"worktree_id"}, getMergeConflicts)
	core.CommandRequired("fetch_and_merge_base", []string{"worktree_id"}, fetchAndMergeBase)
}

// GenerateMergeCommitMessage writes the commit message for the changes
// merge_worktree_to_base auto-commits before it merges (Rust builds
// COMMIT_MESSAGE_PROMPT from the staged diff and runs the commit-message magic
// prompt). The changes are staged when it runs. The AI package installs it;
// when nil or failing, the commit uses "Auto-commit before merge".
var GenerateMergeCommitMessage func(rt *core.Runtime, worktreePath, worktreeID string) (string, error)

// CancelWorktreeProcesses stops the chat runs of a worktree
// (chat::registry::cancel_processes_for_worktree). The chat package installs
// it; nil means no runs to stop.
var CancelWorktreeProcesses func(rt *core.Runtime, worktreeID string)

// MergeWorktreeResponse is the result of merge_worktree_to_base.
type MergeWorktreeResponse struct {
	Success      bool     `json:"success"`
	CommitHash   *string  `json:"commit_hash"`
	Conflicts    []string `json:"conflicts"`
	ConflictDiff *string  `json:"conflict_diff"`
	CleanedUp    bool     `json:"cleaned_up"`
}

// MergeConflictsResponse is the result of get_merge_conflicts and fetch_and_merge_base.
type MergeConflictsResponse struct {
	HasConflicts bool     `json:"has_conflicts"`
	Conflicts    []string `json:"conflicts"`
	ConflictDiff string   `json:"conflict_diff"`
}

func noMergeConflicts() *MergeConflictsResponse {
	return &MergeConflictsResponse{Conflicts: []string{}}
}

type gopMergeArgs struct {
	WorktreeID string    `json:"worktreeId"`
	MergeType  MergeType `json:"mergeType"`
}

func mergeWorktreeToBase(_ context.Context, rt *core.Runtime, a gopMergeArgs) (*MergeWorktreeResponse, error) {
	switch a.MergeType {
	case MergeMerge, MergeSquash, MergeRebase:
	default:
		// dispatch.rs `field` falls back to the snake key when the camel value
		// does not parse, so an unknown variant reports the snake key missing.
		return nil, errors.New("Missing field: merge_type")
	}
	data, err := LoadProjectsData(rt)
	if err != nil {
		return nil, err
	}
	wt := data.FindWorktree(a.WorktreeID)
	if wt == nil {
		return nil, errWorktreeNotFound(a.WorktreeID)
	}
	worktree := *wt
	project := data.FindProject(worktree.ProjectID)
	if project == nil {
		return nil, errProjectNotFound(worktree.ProjectID)
	}
	if worktree.SessionType == SessionBase {
		return nil, errors.New("Cannot merge base branch into itself")
	}
	// Checkout may store the PR number before (or without) the URL.
	if worktree.PRNumber != nil || worktree.PRURL != nil {
		return nil, errors.New("Cannot merge locally while a PR is open. Close or merge the PR on GitHub first.")
	}

	if hasUncommittedChanges(worktree.Path) {
		if err := gopAutoCommit(rt, worktree.Path, worktree.ID); err != nil {
			return nil, err
		}
	}

	baseBranch := gopSelectTargetBranch("", deref(worktree.BaseBranch), project.DefaultBranch)
	result := gopMergeBranchToBase(project.Path, worktree.Path, worktree.Branch, baseBranch, a.MergeType)
	switch {
	case result.err != "":
		return nil, errors.New(result.err)
	case result.conflicts != nil:
		return &MergeWorktreeResponse{Conflicts: result.conflicts, ConflictDiff: &result.conflictDiff}, nil
	}

	if CancelWorktreeProcesses != nil {
		CancelWorktreeProcesses(rt, worktree.ID)
	}
	rt.Emit("worktree:deleting", WorktreeDeletingEvent{ID: worktree.ID, ProjectID: worktree.ProjectID})
	// The merge succeeded, so cleanup failures are only logged.
	if err := gopRemoveWorktree(project.Path, worktree.Path); err != nil {
		log.Printf("Failed to remove worktree after merge: %v", err)
	}
	if err := gopDeleteBranch(project.Path, worktree.Branch); err != nil {
		log.Printf("Failed to delete branch after merge: %v", err)
	}
	data, err = LoadProjectsData(rt)
	if err != nil {
		return nil, err
	}
	data.RemoveWorktree(worktree.ID)
	if err := SaveProjectsData(rt, data); err != nil {
		return nil, err
	}
	rt.Emit("worktree:deleted", WorktreeDeletedEvent{ID: worktree.ID, ProjectID: worktree.ProjectID})
	return &MergeWorktreeResponse{Success: true, CommitHash: &result.commitHash, CleanedUp: true}, nil
}

// gopAutoCommit stages and commits a worktree's changes before a merge.
func gopAutoCommit(rt *core.Runtime, worktreePath, worktreeID string) error {
	r, err := runGit(worktreePath, "add", "-A")
	if err != nil {
		return fmt.Errorf("Failed to stage changes: %v", err)
	}
	if !r.ok {
		return fmt.Errorf("Failed to stage changes: %s", r.stderr)
	}
	message := "Auto-commit before merge"
	if GenerateMergeCommitMessage != nil {
		if generated, err := GenerateMergeCommitMessage(rt, worktreePath, worktreeID); err != nil {
			log.Printf("AI commit message generation failed, using fallback: %v", err)
		} else {
			message = generated
		}
	}
	if _, err := gopCreateCommit(worktreePath, message); err != nil {
		if msg := err.Error(); !strings.Contains(msg, "Nothing to commit") && !strings.Contains(msg, "nothing to commit") {
			return fmt.Errorf("Failed to auto-commit changes: %s", msg)
		}
	}
	return nil
}

// gopCreateCommit is create_git_commit: commit staged changes, return HEAD.
func gopCreateCommit(repoPath, message string) (string, error) {
	r, err := runGit(repoPath, "commit", "-m", message)
	if err != nil {
		return "", fmt.Errorf("Failed to create commit: %v", err)
	}
	if !r.ok {
		return "", fmt.Errorf("Failed to commit: %s", r.stderr)
	}
	hash, err := runGit(repoPath, "rev-parse", "HEAD")
	if err != nil {
		return "", fmt.Errorf("Failed to get commit hash: %v", err)
	}
	return strings.TrimSpace(hash.stdout), nil
}

// gopSelectTargetBranch is select_target_branch: linked PR base, then the
// worktree's base branch, then the project default. Blank values count as missing.
func gopSelectTargetBranch(linkedPRBase, worktreeBase, projectDefault string) string {
	for _, branch := range []string{linkedPRBase, worktreeBase} {
		if strings.TrimSpace(branch) != "" {
			return branch
		}
	}
	return projectDefault
}

// gopMergeResult is git::MergeResult. Exactly one outcome is set: err
// (Error), conflicts non-nil (Conflict), or otherwise Success.
type gopMergeResult struct {
	commitHash   string
	conflicts    []string
	conflictDiff string
	err          string
}

// gopMergeBranchToBase merges featureBranch into baseBranch in the main repo.
// Rebase rebases in the worktree, then fast-forwards the base. A conflict
// aborts the merge or rebase and reports the conflicting files.
func gopMergeBranchToBase(repoPath, worktreePath, featureBranch, baseBranch string, mergeType MergeType) gopMergeResult {
	if hasUncommittedChanges(repoPath) {
		return gopMergeResult{err: "Cannot merge: there are uncommitted changes in the base branch. Please commit or stash them first."}
	}
	r, err := runGit(repoPath, "checkout", baseBranch)
	if err != nil {
		return gopMergeResult{err: fmt.Sprintf("Failed to run git checkout: %v", err)}
	}
	if !r.ok {
		return gopMergeResult{err: fmt.Sprintf("Failed to checkout %s: %s", baseBranch, r.stderr)}
	}
	// Best effort: a repo without a reachable origin still merges locally.
	if pull, err := runGit(repoPath, "pull", "origin", baseBranch); err == nil && !pull.ok {
		if !strings.Contains(pull.stderr, "does not appear to be a git repository") &&
			!strings.Contains(pull.stderr, "Could not read from remote") &&
			!strings.Contains(pull.stderr, "couldn't find remote ref") {
			log.Printf("Pull warning (continuing anyway): %s", pull.stderr)
		}
	}
	if mergeType == MergeRebase {
		return gopRebaseAndMerge(repoPath, worktreePath, featureBranch, baseBranch)
	}
	return gopPerformMerge(repoPath, featureBranch, mergeType == MergeSquash)
}

func gopPerformMerge(repoPath, featureBranch string, squash bool) gopMergeResult {
	message := fmt.Sprintf("Merge branch '%s'", featureBranch)
	args := []string{"merge", "--no-ff", featureBranch, "-m", message}
	if squash {
		message = fmt.Sprintf("Squashed commit from '%s'", featureBranch)
		args = []string{"merge", "--squash", featureBranch}
	}
	r, err := runGit(repoPath, args...)
	if err != nil {
		return gopMergeResult{err: fmt.Sprintf("Failed to run git merge: %v", err)}
	}
	if !r.ok {
		return gopHandleMergeFailure(repoPath, r)
	}
	if squash {
		// --squash stages the changes without committing them.
		commit, err := runGit(repoPath, "commit", "-m", message)
		if err != nil {
			return gopMergeResult{err: fmt.Sprintf("Failed to run git commit: %v", err)}
		}
		if !commit.ok {
			if strings.Contains(commit.stderr, "nothing to commit") {
				return gopMergeResult{err: "No changes to merge"}
			}
			return gopMergeResult{err: fmt.Sprintf("Failed to commit squashed changes: %s", commit.stderr)}
		}
	}
	return gopHeadCommit(repoPath)
}

func gopRebaseAndMerge(repoPath, worktreePath, featureBranch, baseBranch string) gopMergeResult {
	r, err := runGit(worktreePath, "rebase", baseBranch)
	if err != nil {
		return gopMergeResult{err: fmt.Sprintf("Failed to run git rebase: %v", err)}
	}
	if !r.ok {
		combined := r.stdout + "\n" + r.stderr
		if strings.Contains(combined, "CONFLICT") || strings.Contains(combined, "could not apply") || strings.Contains(combined, "fix conflicts") {
			result := gopConflictState(worktreePath)
			_, _ = runGit(worktreePath, "rebase", "--abort")
			return result
		}
		_, _ = runGit(worktreePath, "rebase", "--abort")
		return gopMergeResult{err: gopErrorDetail(r, "Unknown rebase error")}
	}
	ff, err := runGit(repoPath, "merge", "--ff-only", featureBranch)
	if err != nil {
		return gopMergeResult{err: fmt.Sprintf("Failed to run git merge --ff-only: %v", err)}
	}
	if !ff.ok {
		return gopMergeResult{err: fmt.Sprintf("Fast-forward merge failed: %s", ff.stderr)}
	}
	return gopHeadCommit(repoPath)
}

func gopHeadCommit(repoPath string) gopMergeResult {
	r, err := runGit(repoPath, "rev-parse", "HEAD")
	if err != nil {
		return gopMergeResult{commitHash: "unknown"}
	}
	return gopMergeResult{commitHash: strings.TrimSpace(r.stdout)}
}

func gopHandleMergeFailure(repoPath string, r gitRun) gopMergeResult {
	combined := r.stdout + "\n" + r.stderr
	if strings.Contains(combined, "CONFLICT") || strings.Contains(combined, "Automatic merge failed") || strings.Contains(combined, "fix conflicts") {
		// Read the conflict markers before aborting.
		result := gopConflictState(repoPath)
		_, _ = runGit(repoPath, "merge", "--abort")
		return result
	}
	_, _ = runGit(repoPath, "merge", "--abort")
	return gopMergeResult{err: gopErrorDetail(r, "Unknown error")}
}

// gopErrorDetail is the trimmed stderr, else the trimmed stdout, else fallback.
func gopErrorDetail(r gitRun, fallback string) string {
	if s := strings.TrimSpace(r.stderr); s != "" {
		return s
	}
	if s := strings.TrimSpace(r.stdout); s != "" {
		return s
	}
	return fallback
}

// gopConflictState lists the unmerged paths and the diff with conflict markers.
func gopConflictState(dir string) gopMergeResult {
	files, _ := gopUnmergedFiles(dir)
	diff := ""
	if r, err := runGit(dir, "diff"); err == nil {
		diff = r.stdout
	}
	return gopMergeResult{conflicts: files, conflictDiff: diff}
}

// gopUnmergedFiles is `git diff --name-only --diff-filter=U`, never nil.
// Like Rust it reads stdout whatever the exit status.
func gopUnmergedFiles(dir string) ([]string, error) {
	r, err := runGit(dir, "diff", "--name-only", "--diff-filter=U")
	if err != nil {
		return []string{}, err
	}
	files := []string{}
	for _, line := range strings.Split(r.stdout, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if line != "" {
			files = append(files, line)
		}
	}
	return files, nil
}

// gopConflictsResponse reports the conflicts in dir, or none.
func gopConflictsResponse(dir string, files []string) (*MergeConflictsResponse, error) {
	if len(files) == 0 {
		return noMergeConflicts(), nil
	}
	diff, err := runGit(dir, "diff")
	if err != nil {
		return nil, fmt.Errorf("Failed to get conflict diff: %v", err)
	}
	return &MergeConflictsResponse{HasConflicts: true, Conflicts: files, ConflictDiff: diff.stdout}, nil
}

func getMergeConflicts(_ context.Context, rt *core.Runtime, a worktreeIDArgs) (*MergeConflictsResponse, error) {
	data, err := LoadProjectsData(rt)
	if err != nil {
		return nil, err
	}
	worktree := data.FindWorktree(a.WorktreeID)
	if worktree == nil {
		return nil, errWorktreeNotFound(a.WorktreeID)
	}
	files, err := gopUnmergedFiles(worktree.Path)
	if err != nil {
		return nil, fmt.Errorf("Failed to check conflicts: %v", err)
	}
	return gopConflictsResponse(worktree.Path, files)
}

// fetchAndMergeBase merges the latest base branch into the worktree branch so
// GitHub-side conflicts show up locally. A clean merge keeps its commit.
func fetchAndMergeBase(_ context.Context, rt *core.Runtime, a worktreeIDArgs) (*MergeConflictsResponse, error) {
	data, err := LoadProjectsData(rt)
	if err != nil {
		return nil, err
	}
	worktree := data.FindWorktree(a.WorktreeID)
	if worktree == nil {
		return nil, errWorktreeNotFound(a.WorktreeID)
	}
	project := data.FindProject(worktree.ProjectID)
	if project == nil {
		return nil, errProjectNotFound(worktree.ProjectID)
	}
	baseBranch := project.DefaultBranch
	if worktree.BaseBranch != nil {
		baseBranch = *worktree.BaseBranch
	}
	remote := "origin"
	if worktree.BaseRemote != nil {
		remote = *worktree.BaseRemote
	}
	qualifiedBase := remote + "/" + baseBranch

	fetch, err := runGit(worktree.Path, "fetch", remote, baseBranch)
	if err != nil {
		return nil, fmt.Errorf("Failed to fetch %s: %v", remote, err)
	}
	if !fetch.ok {
		return nil, fmt.Errorf("Failed to fetch %s: %s", qualifiedBase, fetch.stderr)
	}
	merge, err := runGit(worktree.Path, "merge", qualifiedBase)
	if err != nil {
		return nil, fmt.Errorf("Failed to merge: %v", err)
	}
	if merge.ok {
		return noMergeConflicts(), nil
	}
	files, err := gopUnmergedFiles(worktree.Path)
	if err != nil {
		return nil, fmt.Errorf("Failed to check conflicts: %v", err)
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("Merge failed: %s", merge.stderr)
	}
	return gopConflictsResponse(worktree.Path, files)
}

// =============================================================================
// Worktree and branch removal (git::remove_worktree, git::delete_branch)
// =============================================================================

// gopIsMainWorktree reports whether worktreePath is the repo's main working tree.
func gopIsMainWorktree(repoPath, worktreePath string) bool {
	r, err := runGit(repoPath, "worktree", "list", "--porcelain")
	if err != nil || !r.ok {
		return false
	}
	for _, line := range strings.Split(r.stdout, "\n") {
		main, ok := strings.CutPrefix(line, "worktree ")
		if !ok {
			continue
		}
		// The first "worktree" entry is the main working tree.
		m, errM := filepath.EvalSymlinks(main)
		w, errW := filepath.EvalSymlinks(worktreePath)
		if errM != nil || errW != nil {
			return main == worktreePath
		}
		return m == w
	}
	return false
}

// gopSamePath reports whether both paths resolve to the same existing path.
func gopSamePath(a, b string) bool {
	ra, errA := filepath.EvalSymlinks(a)
	rb, errB := filepath.EvalSymlinks(b)
	return errA == nil && errB == nil && ra == rb
}

// gopRemoveDirAll retries removals that race a process still writing into the tree.
func gopRemoveDirAll(path string) error {
	const attempts = 5
	for attempt := 1; ; attempt++ {
		err := os.RemoveAll(path)
		transient := errors.Is(err, syscall.ENOTEMPTY) || errors.Is(err, fs.ErrPermission)
		if err == nil || attempt >= attempts || !transient {
			return err
		}
		time.Sleep(time.Duration(150*attempt) * time.Millisecond)
	}
}

// gopRemoveWorktree removes a git worktree, falling back to deleting its
// directory. It never removes the main working tree or the repo root.
func gopRemoveWorktree(repoPath, worktreePath string) error {
	if gopIsMainWorktree(repoPath, worktreePath) {
		return fmt.Errorf("Refusing to remove main working tree at %s", worktreePath)
	}
	_, _ = runGit(repoPath, "worktree", "prune")
	r, err := runGit(repoPath, "worktree", "remove", worktreePath, "--force")
	if err != nil {
		return fmt.Errorf("Failed to run git worktree remove: %v", err)
	}
	if !r.ok {
		switch {
		case strings.Contains(r.stderr, "is not a working tree") ||
			strings.Contains(r.stderr, "does not exist") ||
			strings.Contains(r.stderr, "No such file or directory"):
			_, _ = runGit(repoPath, "worktree", "prune")
		case gopSamePath(worktreePath, repoPath):
			return fmt.Errorf("Refusing to remove directory: path matches repository root (%s)", repoPath)
		case platform.Exists(worktreePath):
			if err := gopRemoveDirAll(worktreePath); err != nil {
				return fmt.Errorf("Failed to remove worktree: %s (manual cleanup also failed: %v)", r.stderr, err)
			}
			_, _ = runGit(repoPath, "worktree", "prune")
		default:
			return fmt.Errorf("Failed to remove worktree: %s", r.stderr)
		}
	}
	if platform.Exists(worktreePath) && !gopSamePath(worktreePath, repoPath) {
		if err := gopRemoveDirAll(worktreePath); err != nil {
			log.Printf("Best-effort cleanup of %s failed: %v", worktreePath, err)
		}
	}
	return nil
}

// gopDeleteBranch is `git branch -D`; a missing branch is not an error.
func gopDeleteBranch(repoPath, branch string) error {
	r, err := runGit(repoPath, "branch", "-D", branch)
	if err != nil {
		return fmt.Errorf("Failed to run git branch -D: %v", err)
	}
	if !r.ok && !strings.Contains(r.stderr, "not found") {
		return fmt.Errorf("Failed to delete branch: %s", r.stderr)
	}
	return nil
}
