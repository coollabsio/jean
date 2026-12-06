package chatops

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/projects"
)

// Ports of the jean-core/src/projects/git.rs functions the worktree
// lifecycle commands share. git runs through platform.WSLAwareCommand like
// Rust's wsl_aware_command.

// gitRun is the outcome of a git process that started.
type gitRun struct {
	stdout, stderr string
	ok             bool
}

// runGit runs git in dir. The error is set only when git could not start; a
// non-zero exit is ok=false.
func runGit(dir string, args ...string) (gitRun, error) {
	return runCmd(platform.WSLAwareCommand("git", dir, args...))
}

// runCmd runs cmd and captures its output. The error is set only when the
// process could not start.
func runCmd(cmd *exec.Cmd) (gitRun, error) {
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

// ghCommand is git.rs gh_command: the resolved gh binary run in dir.
func ghCommand(gh, dir string, args ...string) *exec.Cmd {
	return platform.ResolvedCLICommand(gh, dir, args...)
}

func gitSucceeds(dir string, args ...string) bool {
	r, err := runGit(dir, args...)
	return err == nil && r.ok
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

// =============================================================================
// Branches and remotes
// =============================================================================

// getCurrentBranch works on empty repos (symbolic-ref) and returns "HEAD"
// when detached.
func getCurrentBranch(repoPath string) (string, error) {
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

// remoteBranchExists checks refs/remotes/origin/<branch>.
func remoteBranchExists(repoPath, branch string) bool {
	return gitSucceeds(repoPath, "rev-parse", "--verify", "refs/remotes/origin/"+branch)
}

func remoteExists(repoPath, remote string) bool {
	return gitSucceeds(repoPath, "remote", "get-url", remote)
}

func remoteTrackingBranchExists(repoPath, remote, branch string) bool {
	return gitSucceeds(repoPath, "rev-parse", "--verify", "refs/remotes/"+remote+"/"+branch)
}

// splitRemoteQualifiedBase splits `fork/main` into ("fork", "main") when the
// prefix is a configured remote. Plain names, local branches containing a
// slash and branches tracked on origin return ok=false.
func splitRemoteQualifiedBase(repoPath, base string) (remote, branch string, ok bool) {
	if branchExists(repoPath, base) || remoteBranchExists(repoPath, base) {
		return "", "", false
	}
	remote, branch, found := strings.Cut(base, "/")
	if !found || remote == "" || branch == "" || !remoteExists(repoPath, remote) {
		return "", "", false
	}
	return remote, branch, true
}

func hasCommits(repoPath string) bool { return gitSucceeds(repoPath, "rev-parse", "HEAD") }

// getValidBaseBranch tries the preferred branch (local or origin), then main,
// master, then the current branch. A repo without commits is an error.
func getValidBaseBranch(repoPath, preferred string) (string, error) {
	if !hasCommits(repoPath) {
		return "", errors.New("Cannot create worktree: repository has no commits yet. " +
			"Please make an initial commit first.")
	}
	if branchExists(repoPath, preferred) || remoteBranchExists(repoPath, preferred) {
		return preferred, nil
	}
	log.Printf("Preferred branch '%s' not found, trying fallbacks", preferred)
	for _, fallback := range []string{"main", "master"} {
		if branchExists(repoPath, fallback) {
			return fallback, nil
		}
	}
	return getCurrentBranch(repoPath)
}

// gitFetch fetches <remote>/<branch>; remote "" is origin. The error is git's stderr.
func gitFetch(repoPath, branch, remote string) error {
	if remote == "" {
		remote = "origin"
	}
	r, err := runGit(repoPath, "fetch", remote, branch)
	if err != nil {
		return fmt.Errorf("Failed to run git fetch: %v", err)
	}
	if !r.ok {
		log.Printf("Failed to fetch %s/%s: %s", remote, branch, r.stderr)
		return errors.New(r.stderr)
	}
	return nil
}

// setUpstreamTracking points localBranch at origin/<remoteBranch>. Config
// failures are logged, not returned, as in Rust.
func setUpstreamTracking(repoPath, localBranch, remoteBranch string) error {
	_, _ = runGit(repoPath, "config", "branch."+localBranch+".remote", "origin")
	r, err := runGit(repoPath, "config", "branch."+localBranch+".merge", "refs/heads/"+remoteBranch)
	if err != nil {
		return fmt.Errorf("Failed to set upstream config: %v", err)
	}
	if !r.ok {
		log.Printf("Failed to set upstream config for %s: %s", localBranch, r.stderr)
	}
	return nil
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

// tryRemoveEphemeralRemote removes a PR/fork remote, best effort.
func tryRemoveEphemeralRemote(repoPath, remote string) {
	if !isEphemeralPRRemote(remote) || !remoteExists(repoPath, remote) {
		return
	}
	r, err := runGit(repoPath, "remote", "remove", remote)
	switch {
	case err != nil:
		log.Printf("Failed to remove ephemeral PR remote '%s': Failed to remove remote: %v", remote, err)
	case !r.ok:
		log.Printf("Failed to remove ephemeral PR remote '%s': Failed to remove remote: %s", remote, r.stderr)
	}
}

// =============================================================================
// Forge remotes (git.rs get_github_remotes)
// =============================================================================

// getGitHubRemotes lists remotes whose URL is a GitHub or GitLab repository,
// as web URLs, origin first.
func getGitHubRemotes(repoPath string) ([]projects.GitHubRemote, error) {
	r, err := runGit(repoPath, "remote")
	if err != nil {
		return nil, fmt.Errorf("Failed to list remotes: %v", err)
	}
	if !r.ok {
		return nil, fmt.Errorf("Failed to list remotes: %s", r.stderr)
	}
	provider, _ := projects.ResolveGitProvider(repoPath)
	treatAsGitLab := provider == projects.ProviderGitLab
	remotes := []projects.GitHubRemote{}
	for _, name := range nonEmptyTrimmedLines(r.stdout) {
		u, err := runGit(repoPath, "remote", "get-url", name)
		if err != nil || !u.ok {
			continue
		}
		if url, ok := forgeWebBaseURL(strings.TrimSpace(u.stdout), treatAsGitLab); ok {
			remotes = append(remotes, projects.GitHubRemote{Name: name, URL: url})
		}
	}
	sort.SliceStable(remotes, func(i, j int) bool { return remotes[i].Name == "origin" && remotes[j].Name != "origin" })
	return remotes, nil
}

// forgeWebBaseURL turns a git remote into a web base URL for github.com and
// GitLab hosts; other forges are rejected.
func forgeWebBaseURL(remoteURL string, treatAsGitLab bool) (string, bool) {
	host, ok := projects.ExtractHost(remoteURL)
	if !ok {
		return "", false
	}
	path, ok := projects.ExtractRepoPath(remoteURL)
	if !ok {
		return "", false
	}
	lower := asciiLower(host)
	isGitLab := strings.Contains(lower, "gitlab") || (treatAsGitLab && !strings.Contains(lower, "github"))
	if lower != "github.com" && !isGitLab {
		return "", false
	}
	for _, scheme := range []string{"https", "http"} {
		rest, found := strings.CutPrefix(remoteURL, scheme+"://")
		if !found {
			continue
		}
		authority, _, _ := strings.Cut(rest, "/")
		if i := strings.LastIndex(authority, "@"); i >= 0 {
			authority = authority[i+1:]
		}
		if authority == "" {
			return "", false
		}
		return scheme + "://" + authority + "/" + path, true
	}
	return "https://" + lower + "/" + path, true
}

func isGitLabRepo(repoPath string) bool {
	provider, _ := projects.ResolveGitProvider(repoPath)
	return provider == projects.ProviderGitLab
}

// =============================================================================
// Worktree creation
// =============================================================================

const worktreeCreateAttempts = 4

// worktreeCreateMu serializes `git worktree add` across the process, like
// WORKTREE_CREATE_LOCK: concurrent adds race on .git/config.lock.
var worktreeCreateMu sync.Mutex

func isRetryableWorktreeCreateError(stderr string) bool {
	lower := strings.ToLower(stderr)
	return strings.Contains(lower, "could not lock config file") ||
		strings.Contains(lower, "config.lock") ||
		(strings.Contains(lower, ".git/config") && strings.Contains(lower, "file exists")) ||
		strings.Contains(lower, "unable to write upstream branch configuration")
}

func runGitWorktreeAddWithRetry(repoPath string, args ...string) error {
	worktreeCreateMu.Lock()
	defer worktreeCreateMu.Unlock()
	for attempt := 1; attempt <= worktreeCreateAttempts; attempt++ {
		_, _ = runGit(repoPath, "worktree", "prune")
		r, err := runGit(repoPath, args...)
		if err != nil {
			return fmt.Errorf("Failed to run git worktree add: %v", err)
		}
		if r.ok {
			return nil
		}
		if attempt < worktreeCreateAttempts && isRetryableWorktreeCreateError(r.stderr) {
			log.Printf("Retrying git worktree add after retryable config-lock error (attempt %d/%d): %s", attempt, worktreeCreateAttempts, r.stderr)
			time.Sleep(time.Duration(150*attempt) * time.Millisecond)
			continue
		}
		return fmt.Errorf("Failed to create worktree: %s", r.stderr)
	}
	return errors.New("Failed to create worktree: retry attempts exhausted")
}

// createWorktree runs `git worktree add -b <newBranch> <path> <base>`.
func createWorktree(repoPath, worktreePath, newBranch, baseBranch string) error {
	if err := os.MkdirAll(filepath.Dir(worktreePath), 0o755); err != nil {
		return fmt.Errorf("Failed to create parent directory: %v", err)
	}
	return runGitWorktreeAddWithRetry(repoPath, "worktree", "add", "-b", newBranch, worktreePath, baseBranch)
}

// existingBranchCheckout is how to check out an existing branch into a new
// worktree (git.rs ExistingBranchCheckout). Remote == "" is the Local
// variant: `git worktree add <path> <LocalBranch>`. Otherwise it is
// TrackRemote: `git worktree add --track -b <LocalBranch> <path> <Remote>/<RemoteBranch>`.
type existingBranchCheckout struct {
	LocalBranch  string
	Remote       string
	RemoteBranch string
}

// base is the (base_branch, base_remote) to store on the worktree, so pull
// and status read <remote>/<branch> and not origin/<remote>/<branch>.
func (c existingBranchCheckout) base() (string, *string) {
	if c.Remote == "" {
		return c.LocalBranch, nil
	}
	return c.RemoteBranch, core.Ptr(c.Remote)
}

// planExistingBranchCheckout follows the requested remote when the ref is
// qualified. `origin/next` checks out a local `next`; `fork/feature` creates
// a local `fork/feature` tracking it.
func planExistingBranchCheckout(repoPath, requested string) existingBranchCheckout {
	if remote, name, ok := splitRemoteQualifiedBase(repoPath, requested); ok &&
		remoteTrackingBranchExists(repoPath, remote, name) {
		if remote == "origin" && branchExists(repoPath, name) {
			return existingBranchCheckout{LocalBranch: name}
		}
		local := requested
		if remote == "origin" {
			local = name
		}
		return existingBranchCheckout{LocalBranch: local, Remote: remote, RemoteBranch: name}
	}
	return existingBranchCheckout{LocalBranch: requested}
}

func createWorktreeFromExistingBranch(repoPath, worktreePath string, c existingBranchCheckout) error {
	if err := os.MkdirAll(filepath.Dir(worktreePath), 0o755); err != nil {
		return fmt.Errorf("Failed to create parent directory: %v", err)
	}
	if c.Remote != "" {
		return runGitWorktreeAddWithRetry(repoPath, "worktree", "add", "--track", "-b", c.LocalBranch, worktreePath, c.Remote+"/"+c.RemoteBranch)
	}
	return runGitWorktreeAddWithRetry(repoPath, "worktree", "add", worktreePath, c.LocalBranch)
}

// fetchPRToBranch fetches a PR (GitLab: MR) head into localBranch, bypassing
// gh. remote "" is origin.
func fetchPRToBranch(repoPath string, prNumber uint32, localBranch, remote string) error {
	if remote == "" {
		remote = "origin"
	}
	refspec := fmt.Sprintf("pull/%d/head:%s", prNumber, localBranch)
	if isGitLabRepo(repoPath) {
		refspec = fmt.Sprintf("merge-requests/%d/head:%s", prNumber, localBranch)
	}
	r, err := runGit(repoPath, "fetch", remote, refspec)
	if err != nil {
		return fmt.Errorf("Failed to fetch PR #%d: %v", prNumber, err)
	}
	if !r.ok {
		return fmt.Errorf("Failed to fetch PR #%d into %s: %s", prNumber, localBranch, r.stderr)
	}
	return nil
}

// ghPRCheckout runs `gh pr checkout` in worktreePath and returns the branch
// checked out. branchName and repo are optional (""). GitLab fetches the MR
// head with plain git instead.
func ghPRCheckout(worktreePath string, prNumber uint32, branchName, gh, repo string) (string, error) {
	if isGitLabRepo(worktreePath) {
		branch := branchName
		if branch == "" {
			branch = fmt.Sprintf("mr-%d", prNumber)
		}
		if err := fetchPRToBranch(worktreePath, prNumber, branch, ""); err != nil {
			return "", err
		}
		if err := checkoutBranch(worktreePath, branch); err != nil {
			return "", err
		}
		return branch, nil
	}
	args := []string{"pr", "checkout", strconv.FormatUint(uint64(prNumber), 10)}
	if branchName != "" {
		args = append(args, "-b", branchName)
	}
	if repo = strings.TrimSpace(repo); repo != "" {
		args = append(args, "--repo", repo)
	}
	r, err := runCmd(ghCommand(gh, worktreePath, args...))
	if err != nil {
		return "", fmt.Errorf("Failed to run gh pr checkout: %v", err)
	}
	if !r.ok {
		return "", fmt.Errorf("Failed to checkout PR #%d: %s", prNumber, r.stderr)
	}
	b, err := runGit(worktreePath, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return "", fmt.Errorf("Failed to get branch name: %v", err)
	}
	return strings.TrimSpace(b.stdout), nil
}

// =============================================================================
// Worktree and branch removal
// =============================================================================

// isMainWorktree reports whether worktreePath is the repo's main working tree.
func isMainWorktree(repoPath, worktreePath string) bool {
	cmd := platform.SilentCommand("git", "worktree", "list", "--porcelain")
	cmd.Dir = repoPath
	r, err := runCmd(cmd)
	if err != nil || !r.ok {
		return false
	}
	for _, line := range strings.Split(r.stdout, "\n") {
		main, ok := strings.CutPrefix(strings.TrimRight(line, "\r"), "worktree ")
		if !ok {
			continue
		}
		m, errM := filepath.EvalSymlinks(main)
		w, errW := filepath.EvalSymlinks(worktreePath)
		if errM != nil || errW != nil {
			return main == worktreePath
		}
		return m == w
	}
	return false
}

// samePath reports whether both paths resolve to the same existing path.
func samePath(a, b string) bool {
	ra, errA := filepath.EvalSymlinks(a)
	rb, errB := filepath.EvalSymlinks(b)
	return errA == nil && errB == nil && ra == rb
}

// removeDirAll retries removals that race a process still writing into the tree.
func removeDirAll(path string) error {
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

// removeWorktree removes a git worktree, falling back to deleting its
// directory. It never removes the main working tree or the repo root.
func removeWorktree(repoPath, worktreePath string) error {
	if isMainWorktree(repoPath, worktreePath) {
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
		case samePath(worktreePath, repoPath):
			return fmt.Errorf("Refusing to remove directory: path matches repository root (%s)", repoPath)
		case platform.Exists(worktreePath):
			if err := removeDirAll(worktreePath); err != nil {
				return fmt.Errorf("Failed to remove worktree: %s (manual cleanup also failed: %v)", r.stderr, err)
			}
			_, _ = runGit(repoPath, "worktree", "prune")
		default:
			return fmt.Errorf("Failed to remove worktree: %s", r.stderr)
		}
	}
	if platform.Exists(worktreePath) && !samePath(worktreePath, repoPath) {
		if err := removeDirAll(worktreePath); err != nil {
			log.Printf("Best-effort cleanup of %s failed: %v", worktreePath, err)
		}
	}
	return nil
}

// deleteBranch is `git branch -D`; a missing branch is not an error.
func deleteBranch(repoPath, branch string) error {
	r, err := runGit(repoPath, "branch", "-D", branch)
	if err != nil {
		return fmt.Errorf("Failed to run git branch -D: %v", err)
	}
	if !r.ok && !strings.Contains(r.stderr, "not found") {
		return fmt.Errorf("Failed to delete branch: %s", r.stderr)
	}
	return nil
}

// findWorktreeForBranch is the path of the worktree that has branch checked out.
func findWorktreeForBranch(repoPath, branch string) (string, bool) {
	r, err := runGit(repoPath, "worktree", "list", "--porcelain")
	if err != nil || !r.ok {
		return "", false
	}
	target := "refs/heads/" + branch
	current := ""
	for _, line := range strings.Split(r.stdout, "\n") {
		line = strings.TrimRight(line, "\r")
		if p, ok := strings.CutPrefix(line, "worktree "); ok {
			current = p
		} else if ref, ok := strings.CutPrefix(line, "branch "); ok {
			if ref == target && current != "" {
				return current, true
			}
		} else if line == "" {
			current = ""
		}
	}
	return "", false
}

// cleanupStaleBranch removes a branch left behind by an archived or deleted
// worktree (and that worktree, if git still has it checked out), best effort.
func cleanupStaleBranch(repoPath, branch string) {
	_, _ = runGit(repoPath, "worktree", "prune")
	if wt, ok := findWorktreeForBranch(repoPath, branch); ok {
		_ = removeWorktree(repoPath, wt)
	}
	if branchExists(repoPath, branch) {
		_ = deleteBranch(repoPath, branch)
	}
}

// =============================================================================
// jean.json (git.rs resolve_jean_config and the setup/teardown scripts)
// =============================================================================

type jeanConfigCandidate struct {
	config      *projects.JeanConfig
	dirty       bool
	committedAt uint64
}

// resolveJeanConfig reads jean.json for a worktree, preferring the newest
// project-level copy: an uncommitted copy wins over a committed one, then the
// newer commit wins (ties go to the project). projectPath "" skips the project.
func resolveJeanConfig(worktreePath, projectPath string) *projects.JeanConfig {
	worktree := jeanConfigCandidateAt(worktreePath)
	var project *jeanConfigCandidate
	if projectPath != "" && !sameRepoPath(projectPath, worktreePath) {
		project = jeanConfigCandidateAt(projectPath)
	}
	switch {
	case worktree == nil && project == nil:
		return nil
	case project == nil:
		return worktree.config
	case worktree == nil:
		return project.config
	case project.dirty && !worktree.dirty:
		return project.config
	case worktree.dirty && !project.dirty:
		return worktree.config
	case project.committedAt >= worktree.committedAt:
		return project.config
	default:
		return worktree.config
	}
}

func jeanConfigCandidateAt(path string) *jeanConfigCandidate {
	config := projects.ReadJeanConfig(path)
	if config == nil {
		return nil
	}
	c := &jeanConfigCandidate{config: config, dirty: true}
	if r, err := runGit(path, "status", "--porcelain", "--untracked-files=normal", "--", "jean.json"); err == nil && r.ok {
		c.dirty = strings.TrimSpace(r.stdout) != ""
	}
	if r, err := runGit(path, "log", "-1", "--format=%ct", "--", "jean.json"); err == nil && r.ok {
		c.committedAt, _ = strconv.ParseUint(strings.TrimSpace(r.stdout), 10, 64)
	}
	return c
}

func sameRepoPath(left, right string) bool {
	return filepath.Clean(strings.TrimRight(left, `/\`)) == filepath.Clean(strings.TrimRight(right, `/\`))
}

// jeanScriptTimeout bounds setup and teardown scripts (JEAN_SCRIPT_TIMEOUT).
var jeanScriptTimeout = 15 * time.Minute

// runSetupScript runs a jean.json setup script in the worktree with
// JEAN_WORKSPACE_PATH, JEAN_ROOT_PATH and JEAN_BRANCH set, and returns its
// combined output.
func runSetupScript(worktreePath, rootPath, branch, script string) (string, error) {
	return runJeanScript("setup", worktreePath, rootPath, branch, script)
}

// runTeardownScript runs a jean.json teardown script before deletion.
func runTeardownScript(worktreePath, rootPath, branch, script string) (string, error) {
	return runJeanScript("teardown", worktreePath, rootPath, branch, script)
}

// validateScriptEnv rejects empty and relative paths, so `rm -rf
// $JEAN_WORKSPACE_PATH/node_modules` can never expand to `rm -rf /node_modules`.
func validateScriptEnv(worktreePath, rootPath, branch string) error {
	switch {
	case worktreePath == "":
		return errors.New("JEAN_WORKSPACE_PATH is empty — refusing to run script")
	case rootPath == "":
		return errors.New("JEAN_ROOT_PATH is empty — refusing to run script")
	case branch == "":
		return errors.New("JEAN_BRANCH is empty — refusing to run script")
	case !filepath.IsAbs(worktreePath):
		return fmt.Errorf("JEAN_WORKSPACE_PATH is not an absolute path: %s", worktreePath)
	case !filepath.IsAbs(rootPath):
		return fmt.Errorf("JEAN_ROOT_PATH is not an absolute path: %s", rootPath)
	}
	return nil
}

// userShell is the shell scripts run in and whether it takes -l.
func userShell() (string, bool) {
	if runtime.GOOS == "windows" {
		return "powershell.exe", false
	}
	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "/bin/sh"
	}
	for _, suffix := range []string{"bash", "zsh", "fish", "ksh", "tcsh"} {
		if strings.HasSuffix(shell, suffix) {
			return shell, true
		}
	}
	return shell, false
}

// jeanScriptShellArgs uses a login shell (-l) so profiles contribute PATH,
// but never an interactive one (-i): without a TTY that prints job-control noise.
func jeanScriptShellArgs(supportsLogin bool, script string) []string {
	if supportsLogin {
		return []string{"-l", "-c", script}
	}
	return []string{"-c", script}
}

// stripNonTTYShellNoise drops "no TTY / no job control" lines from script output.
func stripNonTTYShellNoise(output string) string {
	kept := []string{}
	for _, line := range strings.Split(output, "\n") {
		t := strings.TrimSpace(line)
		switch {
		case t == "":
		case strings.HasPrefix(t, "bash: cannot set terminal process group"),
			strings.Contains(t, "Inappropriate ioctl for device") &&
				(strings.HasPrefix(t, "bash:") || strings.Contains(t, "process group")),
			t == "bash: no job control in this shell",
			strings.HasPrefix(t, "zsh: job control"),
			strings.HasPrefix(t, "zsh: can't set tty"):
			continue
		}
		kept = append(kept, line)
	}
	return strings.TrimSpace(strings.Join(kept, "\n"))
}

func runJeanScript(kind, worktreePath, rootPath, branch, script string) (string, error) {
	if err := validateScriptEnv(worktreePath, rootPath, branch); err != nil {
		return "", err
	}
	shell, login := userShell()
	cmd := platform.SilentCommand(shell, jeanScriptShellArgs(login, script)...)
	cmd.Dir = worktreePath
	cmd.Env = append(os.Environ(),
		"JEAN_WORKSPACE_PATH="+worktreePath,
		"JEAN_ROOT_PATH="+rootPath,
		"JEAN_BRANCH="+branch)
	out, err := platform.OutputWithTimeout(cmd, jeanScriptTimeout)
	if err != nil {
		return "", fmt.Errorf("Failed to run %s script: %v", kind, err)
	}
	combined := stripNonTTYShellNoise(platform.Lossy(out.Stdout) + platform.Lossy(out.Stderr))
	if out.TimedOut {
		minutes := int((jeanScriptTimeout + time.Minute - 1) / time.Minute)
		suffix := ""
		if combined != "" {
			suffix = "\n" + combined
		}
		return "", fmt.Errorf("%s script timed out after %d minute(s)%s", kind, minutes, suffix)
	}
	if cmd.ProcessState == nil || !cmd.ProcessState.Success() {
		return "", fmt.Errorf("%s script failed:\n%s", kind, combined)
	}
	return combined, nil
}
