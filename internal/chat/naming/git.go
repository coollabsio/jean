package naming

import (
	"bytes"
	"errors"
	"fmt"
	"math/rand/v2"
	"os/exec"
	"strings"

	"github.com/coollabsio/jean/internal/platform"
)

// Git branch helpers from jean-core/src/projects/git.rs. internal/projects
// keeps its own copies unexported.

type gitResult struct {
	ok     bool
	stdout string
	stderr string
}

// runGit runs git in repoPath. err is set only when git could not start.
func runGit(repoPath string, args ...string) (gitResult, error) {
	cmd := platform.WSLAwareCommand("git", repoPath, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) {
		return gitResult{}, err
	}
	return gitResult{ok: err == nil, stdout: stdout.String(), stderr: stderr.String()}, nil
}

// getCurrentBranch tries symbolic-ref (works on empty repos), then
// rev-parse (returns "HEAD" when detached). Rust: get_current_branch.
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

// renameBranch renames the checked-out branch to newName, or to newName
// with a random suffix when that branch exists. It returns the final name.
// Rust: rename_branch.
func renameBranch(repoPath, newName string) (string, error) {
	head, err := runGit(repoPath, "symbolic-ref", "--short", "HEAD")
	if err != nil {
		return "", fmt.Errorf("Failed to check HEAD state: %v", err)
	}
	if !head.ok {
		return "", errors.New("Cannot rename branch: HEAD is detached")
	}
	oldName := strings.TrimSpace(head.stdout)
	if oldName == newName {
		return oldName, nil
	}
	finalName := newName
	if branchExists(repoPath, newName) {
		if finalName, err = findUniqueBranchName(repoPath, newName); err != nil {
			return "", err
		}
	}
	r, err := runGit(repoPath, "branch", "-m", finalName)
	if err != nil {
		return "", fmt.Errorf("Failed to rename branch: %v", err)
	}
	if !r.ok {
		return "", fmt.Errorf("Git branch rename failed: %s", r.stderr)
	}
	return finalName, nil
}

func branchExists(repoPath, name string) bool {
	r, err := runGit(repoPath, "rev-parse", "--verify", "refs/heads/"+name)
	return err == nil && r.ok
}

const suffixAlphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"

// findUniqueBranchName appends a random 4-character lowercase suffix.
func findUniqueBranchName(repoPath, base string) (string, error) {
	for range 10 {
		var suffix [4]byte
		for i := range suffix {
			c := suffixAlphabet[rand.IntN(len(suffixAlphabet))]
			if 'A' <= c && c <= 'Z' {
				c += 'a' - 'A'
			}
			suffix[i] = c
		}
		candidate := base + "-" + string(suffix[:])
		if !branchExists(repoPath, candidate) {
			return candidate, nil
		}
	}
	return "", errors.New("Could not find unique branch name after 10 attempts")
}
