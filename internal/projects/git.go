package projects

import (
	"bytes"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/coollabsio/jean/internal/platform"
)

// Git helpers ported from jean-core/src/projects/git.rs. Every git process
// runs through platform.SilentCommand. Rust's WSL routing (wsl_aware_command)
// is not ported: git always runs natively.

// gitRun is the outcome of a git process that started.
type gitRun struct {
	stdout, stderr string
	ok             bool
}

// runGit runs git in dir. The error is set only when git could not start; a
// non-zero exit is ok=false.
func runGit(dir string, args ...string) (gitRun, error) {
	cmd := platform.SilentCommand("git", args...)
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) {
		return gitRun{}, err
	}
	return gitRun{stdout: platform.Lossy(stdout.Bytes()), stderr: platform.Lossy(stderr.Bytes()), ok: err == nil}, nil
}

// gitSucceeds reports whether git started and exited 0.
func gitSucceeds(dir string, args ...string) bool {
	r, err := runGit(dir, args...)
	return err == nil && r.ok
}

// gitOutput returns stdout, or an error naming the command and its stderr.
func gitOutput(dir string, args ...string) (string, error) {
	r, err := runGit(dir, args...)
	if err != nil {
		return "", fmt.Errorf("Failed to run git %s: %v", strings.Join(args, " "), err)
	}
	if !r.ok {
		return "", fmt.Errorf("git %s failed: %s", strings.Join(args, " "), r.stderr)
	}
	return r.stdout, nil
}

func gitHasHead(dir string) bool { return gitSucceeds(dir, "rev-parse", "--verify", "HEAD") }

// validateGitRepo reports whether path holds a .git directory or file.
func validateGitRepo(path string) (bool, error) {
	info, err := os.Stat(path)
	if err != nil {
		return false, fmt.Errorf("Path does not exist: %s", path)
	}
	if !info.IsDir() {
		return false, fmt.Errorf("Path is not a directory: %s", path)
	}
	return platform.Exists(filepath.Join(path, ".git")), nil
}

// ensureProjectDirectory creates a selected project directory and its parents.
func ensureProjectDirectory(path string) error {
	if err := os.MkdirAll(path, 0o755); err != nil {
		return fmt.Errorf("Failed to create directory %s: %v", path, err)
	}
	if info, err := os.Stat(path); err != nil || !info.IsDir() {
		return fmt.Errorf("Path is not a directory: %s", path)
	}
	return nil
}

// repoName is the last path component, like Rust's Path::file_name.
func repoName(path string) (string, error) {
	base := filepath.Base(filepath.Clean(path))
	if base == string(filepath.Separator) || base == "." || base == ".." || base == "" {
		return "", fmt.Errorf("Could not extract repository name from path: %s", path)
	}
	return base, nil
}

// currentBranch works on empty repos (symbolic-ref) and returns "HEAD" when detached.
func currentBranch(repoPath string) (string, error) {
	if r, err := runGit(repoPath, "symbolic-ref", "--short", "HEAD"); err == nil && r.ok {
		if branch := strings.TrimSpace(r.stdout); branch != "" {
			return branch, nil
		}
	}
	r, err := runGit(repoPath, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return "", fmt.Errorf("Failed to run git command: %v", err)
	}
	if !r.ok {
		return "", fmt.Errorf("Failed to get current branch: %s", r.stderr)
	}
	return strings.TrimSpace(r.stdout), nil
}

func branchExists(repoPath, branch string) bool {
	return gitSucceeds(repoPath, "rev-parse", "--verify", "refs/heads/"+branch)
}

func remoteExists(repoPath, remote string) bool {
	return gitSucceeds(repoPath, "remote", "get-url", remote)
}

// localBranches lists local branches. lstrip=2, not :short, so a branch named
// like a remote-tracking ref keeps its name.
func localBranches(repoPath string) ([]string, error) {
	r, err := runGit(repoPath, "branch", "--format=%(refname:lstrip=2)")
	if err != nil {
		return nil, fmt.Errorf("Failed to run git command: %v", err)
	}
	if !r.ok {
		return nil, fmt.Errorf("Failed to list branches: %s", r.stderr)
	}
	return nonEmptyTrimmedLines(r.stdout), nil
}

// gitPull fetches <remote>/<base> and merges it. It avoids `git pull`, which
// fails with "Cannot rebase onto multiple branches" when pull.rebase is set.
func gitPull(repoPath, baseBranch, remote string) (string, error) {
	if remote == "" {
		remote = "origin"
	}
	fetch, err := runGit(repoPath, "fetch", remote, baseBranch)
	if err != nil {
		return "", fmt.Errorf("Failed to run git fetch: %v", err)
	}
	if !fetch.ok {
		return "", errors.New(fetch.stderr)
	}
	merge, err := runGit(repoPath, "merge", remote+"/"+baseBranch)
	if err != nil {
		return "", fmt.Errorf("Failed to run git merge: %v", err)
	}
	if merge.ok {
		return merge.stdout, nil
	}
	if strings.Contains(merge.stdout, "CONFLICT") || strings.Contains(merge.stdout, "Automatic merge failed") {
		conflicts := ""
		if r, err := runGit(repoPath, "diff", "--name-only", "--diff-filter=U"); err == nil {
			conflicts = strings.TrimSpace(r.stdout)
		}
		return "", fmt.Errorf("Merge conflicts in: %s. Resolve manually or run 'git merge --abort'", conflicts)
	}
	if msg := strings.TrimSpace(merge.stderr); msg != "" {
		return "", errors.New(msg)
	}
	return "", errors.New(strings.TrimSpace(merge.stdout))
}

// fetchAllRemotes runs `git fetch --all`, best effort: once git starts, a
// failing remote is not an error, because the other remotes still update.
func fetchAllRemotes(repoPath string) error {
	if _, err := runGit(repoPath, "fetch", "--all"); err != nil {
		return fmt.Errorf("Failed to run git fetch: %v", err)
	}
	return nil
}

// RemoteBranch is a remote-tracking branch, distinct from the same name on
// another remote.
type RemoteBranch struct {
	Remote    string `json:"remote"`
	Name      string `json:"name"`      // without the remote prefix (feature/login)
	Qualified string `json:"qualified"` // git ref and identity (upstream/feature/login)
}

// parseRemoteTrackingRef parses one `git branch -r --format=%(refname:lstrip=2)`
// line. It skips symbolic HEAD refs.
func parseRemoteTrackingRef(raw string) (RemoteBranch, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.HasSuffix(raw, "/HEAD") || strings.Contains(raw, "HEAD ->") {
		return RemoteBranch{}, false
	}
	remote, name, found := strings.Cut(raw, "/")
	if !found || remote == "" || name == "" {
		return RemoteBranch{}, false
	}
	return RemoteBranch{Remote: remote, Name: name, Qualified: remote + "/" + name}, true
}

// distinctRemoteBranches dedupes refs and sorts origin first, then by name,
// then by remote.
func distinctRemoteBranches(lines []string) []RemoteBranch {
	seen := map[string]bool{}
	branches := []RemoteBranch{}
	for _, line := range lines {
		b, ok := parseRemoteTrackingRef(line)
		if !ok || seen[b.Qualified] {
			continue
		}
		seen[b.Qualified] = true
		branches = append(branches, b)
	}
	rank := func(b RemoteBranch) int {
		if b.Remote == "origin" {
			return 0
		}
		return 1
	}
	sort.SliceStable(branches, func(i, j int) bool {
		a, b := branches[i], branches[j]
		if rank(a) != rank(b) {
			return rank(a) < rank(b)
		}
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		return a.Remote < b.Remote
	})
	return branches
}

// listRemoteBranches lists remote-tracking branches of every remote.
func listRemoteBranches(repoPath string) ([]RemoteBranch, error) {
	r, err := runGit(repoPath, "branch", "-r", "--format=%(refname:lstrip=2)")
	if err != nil {
		return nil, fmt.Errorf("Failed to run git command: %v", err)
	}
	if !r.ok {
		return nil, fmt.Errorf("Failed to list remote branches: %s", r.stderr)
	}
	return distinctRemoteBranches(strings.Split(r.stdout, "\n")), nil
}

// remoteBranchNames lists remote branches, origin's without the "origin/" prefix.
func remoteBranchNames(repoPath string) ([]string, error) {
	branches, err := listRemoteBranches(repoPath)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(branches))
	for _, b := range branches {
		if b.Remote == "origin" {
			names = append(names, b.Name)
		} else {
			names = append(names, b.Qualified)
		}
	}
	return names, nil
}

func checkoutBranch(worktreePath, branch string) error {
	r, err := runGit(worktreePath, "checkout", branch)
	if err != nil {
		return fmt.Errorf("Failed to checkout branch %s: %v", branch, err)
	}
	if !r.ok {
		return fmt.Errorf("Failed to checkout branch %s: %s", branch, r.stderr)
	}
	return nil
}

func hasUncommittedChanges(repoPath string) bool {
	r, err := runGit(repoPath, "status", "--porcelain")
	return err == nil && r.ok && strings.TrimSpace(r.stdout) != ""
}

// commitChanges commits staged changes (all changes when stageAll) and returns the new HEAD.
func commitChanges(repoPath, message string, stageAll bool) (string, error) {
	if stageAll {
		r, err := runGit(repoPath, "add", "-A")
		if err != nil {
			return "", fmt.Errorf("Failed to run git add: %v", err)
		}
		if !r.ok {
			return "", fmt.Errorf("Failed to stage changes: %s", r.stderr)
		}
	}
	status, err := runGit(repoPath, "status", "--porcelain")
	if err != nil {
		return "", fmt.Errorf("Failed to check git status: %v", err)
	}
	if strings.TrimSpace(status.stdout) == "" {
		return "", errors.New("Nothing to commit, working tree clean")
	}
	// `diff --cached --quiet` exits 0 when nothing is staged.
	staged, err := runGit(repoPath, "diff", "--cached", "--quiet")
	if err != nil {
		return "", fmt.Errorf("Failed to check staged changes: %v", err)
	}
	if staged.ok {
		return "", errors.New("No staged changes to commit. Stage your changes first or enable 'Stage all changes'.")
	}
	commit, err := runGit(repoPath, "commit", "-m", message)
	if err != nil {
		return "", fmt.Errorf("Failed to run git commit: %v", err)
	}
	if !commit.ok {
		if msg := strings.TrimSpace(commit.stderr); msg != "" {
			return "", errors.New(msg)
		}
		if msg := strings.TrimSpace(commit.stdout); msg != "" {
			return "", errors.New(msg)
		}
		return "", errors.New("Unknown git error")
	}
	hash, err := runGit(repoPath, "rev-parse", "HEAD")
	if err != nil {
		return "", fmt.Errorf("Failed to get commit hash: %v", err)
	}
	return strings.TrimSpace(hash.stdout), nil
}

// configuredBranchRemote is `branch.<name>.remote`, or "" when unset.
func configuredBranchRemote(repoPath, branch string) string {
	if branch == "" {
		return ""
	}
	r, err := runGit(repoPath, "config", "--get", "branch."+branch+".remote")
	if err != nil || !r.ok {
		return ""
	}
	return strings.TrimSpace(r.stdout)
}

// isEphemeralPRRemote reports whether Jean may remove the remote when a PR is
// cleared. origin and empty names are permanent.
func isEphemeralPRRemote(remote string) bool {
	name := strings.TrimSpace(remote)
	return name != "" && name != "origin"
}

func removeGitRemote(repoPath, remote string) error {
	r, err := runGit(repoPath, "remote", "remove", remote)
	if err != nil {
		return fmt.Errorf("Failed to remove remote: %v", err)
	}
	if !r.ok {
		return fmt.Errorf("Failed to remove remote: %s", r.stderr)
	}
	return nil
}

// tryRemoveEphemeralRemote removes a PR/fork remote, best effort.
func tryRemoveEphemeralRemote(repoPath, remote string) {
	if !isEphemeralPRRemote(remote) || !remoteExists(repoPath, remote) {
		return
	}
	if err := removeGitRemote(repoPath, remote); err != nil {
		log.Printf("Failed to remove ephemeral PR remote '%s': %v", remote, err)
	}
}

func nonEmptyTrimmedLines(s string) []string {
	out := []string{}
	for _, line := range strings.Split(s, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			out = append(out, line)
		}
	}
	return out
}
