package projects

import (
	"fmt"
	"log"
	"strings"
)

// ForcePushLease fetches <remote>/<branch> and returns the --force-with-lease
// argument for a push to it. It returns an error when the remote branch has
// commits this worktree never had: a force push would remove them. The plain
// lease does not protect them, because background fetches move the
// remote-tracking ref it compares with.
func ForcePushLease(repoPath, remote, branch string) (string, error) {
	const plain = "--force-with-lease"
	trackingRef := "refs/remotes/" + remote + "/" + branch
	fetch, err := runGit(repoPath, "fetch", remote, "+refs/heads/"+branch+":"+trackingRef)
	if err != nil {
		return "", fmt.Errorf("Failed to fetch %s/%s: %v", remote, branch, err)
	}
	if !fetch.ok {
		if strings.Contains(fetch.stderr, "couldn't find remote ref") {
			return plain, nil // the push creates the branch
		}
		log.Printf("Fetch of %s/%s failed (continuing with push): %s", remote, branch, fetch.stderr)
	}
	r, err := runGit(repoPath, "rev-parse", "--verify", "--quiet", trackingRef+"^{commit}")
	if err != nil {
		return "", fmt.Errorf("Failed to read %s/%s: %v", remote, branch, err)
	}
	if !r.ok {
		return plain, nil
	}
	tip := strings.TrimSpace(r.stdout)
	seen, err := worktreeHadCommit(repoPath, tip)
	if err != nil {
		return "", err
	}
	if !seen {
		// The "Pull & push" button reads the command from this text
		// (unseenRemoteCommits in src/services/git-status.ts).
		return "", fmt.Errorf("The remote branch %s/%s has commits that you do not have. Run 'git pull --no-rebase %s %s' in this worktree, then try again.", remote, branch, remote, branch)
	}
	return plain + "=" + branch + ":" + tip, nil
}

// worktreeHadCommit reports whether commit is in HEAD's history, or was before
// a rebase, amend or reset (HEAD's reflog).
func worktreeHadCommit(repoPath, commit string) (bool, error) {
	r, err := runGit(repoPath, "merge-base", "--is-ancestor", commit, "HEAD")
	if err != nil {
		return false, fmt.Errorf("Failed to compare with the remote branch: %v", err)
	}
	if r.ok {
		return true, nil
	}
	reflog, err := runGit(repoPath, "log", "-g", "-n", "500", "--format=%H", "HEAD")
	if err != nil {
		return false, fmt.Errorf("Failed to read the worktree history: %v", err)
	}
	entries := nonEmptyTrimmedLines(reflog.stdout)
	if !reflog.ok || len(entries) == 0 {
		return false, nil
	}
	// Empty output: every commit up to this one is reachable from the reflog.
	missing, err := runGit(repoPath, append([]string{"rev-list", "-n", "1", commit, "--not"}, entries...)...)
	if err != nil {
		return false, fmt.Errorf("Failed to compare with the remote branch: %v", err)
	}
	return missing.ok && strings.TrimSpace(missing.stdout) == "", nil
}
