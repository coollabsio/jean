package chatops

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"

	"github.com/coollabsio/jean/internal/cli/gh"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/integrations/github"
	"github.com/coollabsio/jean/internal/projects"
)

// prPushResult is the result of a push. pushedRemote/pushedBranch are "" on
// fallback, permission denial and pushes on other forges.
type prPushResult struct {
	output           string
	fellBack         bool
	permissionDenied bool
	pushedRemote     string
	pushedBranch     string
}

// prCheckArg rejects a client- or forge-supplied value that git would parse
// as an option (`--receive-pack=...` as a remote name runs a command).
func prCheckArg(kind, value string) error {
	if strings.HasPrefix(value, "-") {
		return fmt.Errorf("Invalid %s: %s", kind, value)
	}
	return nil
}

// prPushOutputText prefers stdout; git push reports on stderr even on success.
func prPushOutputText(r gitRun) string {
	if r.stdout == "" {
		return r.stderr
	}
	return r.stdout
}

func prPushNeedsUpstreamRetry(stderr string) bool {
	return strings.Contains(stderr, "has no upstream branch") ||
		strings.Contains(stderr, "upstream branch of your current branch does not match") ||
		strings.Contains(stderr, "push.default is set to simple")
}

// prPushRejectedAsBehind: the remote branch has commits HEAD lacks, so a
// plain push cannot fast-forward it.
func prPushRejectedAsBehind(stderr string) bool {
	return strings.Contains(stderr, "(non-fast-forward)") || strings.Contains(stderr, "(fetch first)")
}

func prIsPermissionError(stderr string) bool {
	lower := strings.ToLower(stderr)
	for _, s := range []string{"permission", "denied", "403", "could not read username",
		"write access", "authentication failed", "not allowed"} {
		if strings.Contains(lower, s) {
			return true
		}
	}
	return false
}

func prGitPushPlain(repoPath, remote string) (string, error) {
	r, err := runGit(repoPath, "push", remote)
	if err != nil {
		return "", fmt.Errorf("Failed to run git push: %v", err)
	}
	if !r.ok {
		return "", errors.New(r.stderr)
	}
	return prPushOutputText(r), nil
}

func prGitPushSetUpstream(repoPath, remote string) (string, error) {
	r, err := runGit(repoPath, "push", "-u", remote, "HEAD")
	if err != nil {
		return "", fmt.Errorf("Failed to run git push -u: %v", err)
	}
	if !r.ok {
		log.Printf("Failed to push with -u: %s", r.stderr)
		return "", errors.New(r.stderr)
	}
	return prPushOutputText(r), nil
}

// prCurrentUpstream splits @{u} into remote and branch.
func prCurrentUpstream(repoPath string) (remote, branch string, ok bool) {
	r, err := runGit(repoPath, "rev-parse", "--abbrev-ref", "--symbolic-full-name", "@{u}")
	if err != nil || !r.ok {
		return "", "", false
	}
	remote, branch, found := strings.Cut(strings.TrimSpace(r.stdout), "/")
	if !found || remote == "" || branch == "" {
		return "", "", false
	}
	return remote, branch, true
}

// prGitPull runs fetch <remote> <branch>, then merge
// <remote>/<branch>. Copy of the unexported projects.gitPull.
func prGitPull(repoPath, branch, remote string) (string, error) {
	fetch, err := runGit(repoPath, "fetch", remote, branch)
	if err != nil {
		return "", fmt.Errorf("Failed to run git fetch: %v", err)
	}
	if !fetch.ok {
		return "", errors.New(fetch.stderr)
	}
	merge, err := runGit(repoPath, "merge", remote+"/"+branch)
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

// prGitPush pushes the current branch to remote. It publishes with
// `-u <remote> HEAD` when the upstream is missing or is not the same-named
// branch on remote, and merges the remote branch first when the push is
// rejected as behind (conflicts are an error and nothing is pushed).
func prGitPush(repoPath, remote string) (string, error) {
	if err := prCheckArg("remote", remote); err != nil {
		return "", err
	}
	branch, err := getCurrentBranch(repoPath)
	if err != nil {
		return "", err
	}
	if upRemote, upBranch, ok := prCurrentUpstream(repoPath); !ok || upRemote != remote || upBranch != branch {
		return prGitPushSetUpstream(repoPath, remote)
	}
	out, err := prGitPushPlain(repoPath, remote)
	if err == nil {
		return out, nil
	}
	stderr := err.Error()
	if prPushNeedsUpstreamRetry(stderr) {
		return prGitPushSetUpstream(repoPath, remote)
	}
	if prPushRejectedAsBehind(stderr) {
		if _, err := prGitPull(repoPath, branch, remote); err != nil {
			return "", err
		}
		return prGitPushPlain(repoPath, remote)
	}
	log.Printf("Failed to push to %s: %s", remote, stderr)
	return "", err
}

// prFallbackPush is the regular `origin` push used when the PR push fails.
func prFallbackPush(repoPath string) (prPushResult, error) {
	out, err := prGitPush(repoPath, "origin")
	if err != nil {
		return prPushResult{}, err
	}
	return prPushResult{output: out, fellBack: true}, nil
}

// prForcePushHead pushes HEAD to remote/headRef with --force-with-lease.
func prForcePushHead(repoPath, remote, headRef string, startErr string) (prPushResult, error) {
	return prForcePushHeadOpt(repoPath, remote, headRef, startErr, true)
}

// prForcePushHeadOpt is prForcePushHead; allowFallback false turns a rejected
// push into an error instead of pushing the current branch to origin.
func prForcePushHeadOpt(repoPath, remote, headRef, startErr string, allowFallback bool) (prPushResult, error) {
	r, err := runGit(repoPath, "push", "--force-with-lease", remote, "HEAD:"+headRef)
	if err != nil {
		return prPushResult{}, fmt.Errorf("%s: %v", startErr, err)
	}
	if r.ok {
		return prPushResult{output: prPushOutputText(r), pushedRemote: remote, pushedBranch: headRef}, nil
	}
	if prIsPermissionError(r.stderr) {
		log.Printf("Permission denied pushing to %s/%s: %s", remote, headRef, r.stderr)
		if !allowFallback {
			return prPushResult{}, fmt.Errorf("Permission denied pushing to fork %s/%s: %s", remote, headRef, strings.TrimSpace(r.stderr))
		}
		return prPushResult{output: r.stderr, permissionDenied: true}, nil
	}
	if !allowFallback {
		log.Printf("Failed to push to fork %s/%s: %s", remote, headRef, r.stderr)
		return prPushResult{}, fmt.Errorf("Failed to push to fork %s/%s: %s", remote, headRef, strings.TrimSpace(r.stderr))
	}
	log.Printf("Failed to push to %s/%s, falling back to regular push: %s", remote, headRef, r.stderr)
	return prFallbackPush(repoPath)
}

func prCheckForkRemoteName(name string) error {
	if err := prCheckArg("PR fork owner", name); err != nil {
		return err
	}
	if strings.TrimSpace(name) == "" || strings.ContainsAny(name, " \t\r\n\x00") {
		return fmt.Errorf("Invalid PR fork owner: %s", name)
	}
	return nil
}

// prValidateCloneURL rejects API-supplied clone URLs that git would parse as
// options or that use an unexpected transport.
func prValidateCloneURL(u string) error {
	if err := prCheckArg("fork clone URL", u); err != nil {
		return err
	}
	if u == "" || strings.ContainsAny(u, " \t\r\n\x00") {
		return fmt.Errorf("Invalid fork clone URL: %s", u)
	}
	if strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "http://") ||
		strings.HasPrefix(u, "ssh://") {
		return nil
	}
	// scp form, [user@]host:path. "::" is a git remote helper, not a host.
	if host, ok := projects.ExtractHost(u); ok && !strings.Contains(u, "://") && !strings.Contains(u, "::") && !strings.Contains(host, "/") {
		return nil
	}
	return fmt.Errorf("Invalid fork clone URL: %s", u)
}

// prForkCloneURL picks the fork URL form that matches origin.
func prForkCloneURL(originURL, httpsURL, sshURL string) string {
	if strings.HasPrefix(originURL, "git@") || strings.HasPrefix(originURL, "ssh://") {
		return strings.TrimSpace(sshURL)
	}
	return strings.TrimSpace(httpsURL)
}

// prPushToFork pushes HEAD to headRef on the fork remote, adding the remote
// when it is missing.
func prPushToFork(repoPath, forkOwner, forkRepo, httpsURL, sshURL, headRef string, allowFallback bool) (prPushResult, error) {
	if err := prCheckArg("PR head branch", headRef); err != nil {
		return prPushResult{}, err
	}
	if err := prCheckForkRemoteName(forkOwner); err != nil {
		return prPushResult{}, err
	}
	if err := prCheckArg("PR fork repository", forkRepo); err != nil {
		return prPushResult{}, err
	}

	origin, err := runGit(repoPath, "remote", "get-url", "origin")
	if err != nil {
		return prPushResult{}, fmt.Errorf("Failed to get origin URL: %v", err)
	}
	forkURL := prForkCloneURL(strings.TrimSpace(origin.stdout), httpsURL, sshURL)
	if forkURL == "" {
		return prPushResult{}, fmt.Errorf("Fork repository %s/%s did not return a clone URL", forkOwner, forkRepo)
	}
	if err := prValidateCloneURL(forkURL); err != nil {
		return prPushResult{}, err
	}

	remotes, err := runGit(repoPath, "remote", "-v")
	if err != nil {
		return prPushResult{}, fmt.Errorf("Failed to list remotes: %v", err)
	}
	var remoteName string
	if allowFallback {
		remoteName = prFindRemoteLine(remotes.stdout, forkURL, forkOwner+"/"+forkRepo)
	} else {
		// `remote -v` shows URLs after insteadOf rewrites; the config has them as added.
		known := remotes.stdout
		if r, err := runGit(repoPath, "config", "--get-regexp", `^remote\..*\.url$`); err == nil && r.ok {
			for _, line := range nonEmptyTrimmedLines(r.stdout) {
				if key, url, ok := strings.Cut(line, " "); ok {
					known += "\n" + strings.TrimSuffix(strings.TrimPrefix(key, "remote."), ".url") + " " + url
				}
			}
		}
		remoteName = prFindRemoteByRepo(known, forkURL)
	}
	if remoteName == "" {
		remoteName = forkOwner
		add, err := runGit(repoPath, "remote", "add", forkOwner, forkURL)
		switch {
		case !allowFallback && err != nil:
			return prPushResult{}, fmt.Errorf("Failed to add fork remote: %v", err)
		case !allowFallback && !add.ok:
			// A remote with this name can point at another repository.
			return prPushResult{}, fmt.Errorf("Failed to add remote '%s' for the fork %s: %s", forkOwner, forkURL, strings.TrimSpace(add.stderr))
		case err != nil:
			log.Printf("Failed to add fork remote: %v", err)
		case !add.ok:
			log.Printf("git remote add failed: %s", add.stderr)
		}
	}

	fetch, err := runGit(repoPath, "fetch", remoteName, headRef)
	if err != nil {
		return prPushResult{}, fmt.Errorf("Failed to fetch from fork: %v", err)
	}
	if !fetch.ok {
		log.Printf("Fetch from fork failed (continuing with push): %s", fetch.stderr)
	}
	return prForcePushHeadOpt(repoPath, remoteName, headRef, "Failed to push to fork", allowFallback)
}

// prGitPushToPR pushes to the PR's head branch: origin for same-repo PRs,
// the fork remote (added when missing) for fork PRs. For GitHub it falls back
// to a regular push when gh or the PR push fails; other forges return lookup
// and fork push errors.
func prGitPushToPR(ctx context.Context, rt *core.Runtime, repoPath string, prNumber uint32) (prPushResult, error) {
	if gitProvider(repoPath) != projects.ProviderGitHub {
		forge := github.ForgeFor(repoPath)
		if forge == nil {
			return prPushResult{}, errors.New("No forge is available for this project")
		}
		head, err := forge.GetPRHead(ctx, rt, repoPath, prNumber)
		if err != nil {
			return prPushResult{}, err
		}
		if head.Branch == "" {
			return prPushResult{}, fmt.Errorf("PR #%d did not return a head branch", prNumber)
		}
		if err := prCheckArg("PR head branch", head.Branch); err != nil {
			return prPushResult{}, err
		}
		if !head.IsFork {
			return prForcePushHead(repoPath, "origin", head.Branch, "Failed to run git push")
		}
		if head.Owner == "" || head.Repo == "" {
			return prPushResult{}, fmt.Errorf("Fork repository for PR #%d did not return a repository name", prNumber)
		}
		return prPushToFork(repoPath, head.Owner, head.Repo, head.HTTPSURL, head.SSHURL, head.Branch, false)
	}

	r, err := runCmd(ghCommand(gh.ResolveBinary(rt), repoPath, "pr", "view", strconv.FormatUint(uint64(prNumber), 10),
		"--json", "headRefName,isCrossRepository,headRepositoryOwner,headRepository"))
	if err != nil {
		return prPushResult{}, fmt.Errorf("Failed to run gh pr view: %v", err)
	}
	if !r.ok {
		log.Printf("gh pr view failed, falling back to regular push: %s", r.stderr)
		return prFallbackPush(repoPath)
	}
	info, err := prParseJSONObject([]byte(r.stdout))
	if err != nil {
		return prPushResult{}, fmt.Errorf("Failed to parse gh pr view output: %v", err)
	}
	headRef, ok := info.str("headRefName")
	if !ok {
		return prPushResult{}, errors.New("Missing headRefName in PR info")
	}
	if err := prCheckArg("PR head branch", headRef); err != nil {
		return prPushResult{}, err
	}
	if cross, _ := info.boolean("isCrossRepository"); !cross {
		return prForcePushHead(repoPath, "origin", headRef, "Failed to run git push")
	}

	forkOwner, ok := info.object("headRepositoryOwner").str("login")
	if !ok {
		return prPushResult{}, errors.New("Missing headRepositoryOwner.login in PR info")
	}
	forkRepo, ok := info.object("headRepository").str("name")
	if !ok {
		return prPushResult{}, errors.New("Missing headRepository.name in PR info")
	}
	return prPushToFork(repoPath, forkOwner, forkRepo,
		fmt.Sprintf("https://github.com/%s/%s.git", forkOwner, forkRepo),
		fmt.Sprintf("git@github.com:%s/%s.git", forkOwner, forkRepo),
		headRef, true)
}

// prFindRemoteLine is the name of the first `git remote -v` line that
// mentions the fork, or "".
func prFindRemoteLine(remoteV, forkURL, ownerRepo string) string {
	for _, line := range strings.Split(remoteV, "\n") {
		if strings.Contains(line, forkURL) || strings.Contains(line, ownerRepo) {
			if fields := strings.Fields(line); len(fields) > 0 {
				return fields[0]
			}
			return ""
		}
	}
	return ""
}

// prFindRemoteByRepo is the name of the first remote on the same host and
// repository path as forkURL, or "".
func prFindRemoteByRepo(remoteV, forkURL string) string {
	forkHost, okHost := projects.ExtractHost(forkURL)
	forkPath, okPath := projects.ExtractRepoPath(forkURL)
	if !okHost || !okPath {
		return ""
	}
	for _, line := range strings.Split(remoteV, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		host, okHost := projects.ExtractHost(fields[1])
		path, okPath := projects.ExtractRepoPath(fields[1])
		if okHost && okPath && strings.EqualFold(host, forkHost) && strings.EqualFold(strings.Trim(path, "/"), strings.Trim(forkPath, "/")) {
			return fields[0]
		}
	}
	return ""
}

// prOpenPullRequest pushes HEAD to origin, then runs `gh pr create --fill
// --web`, returning gh's trimmed stdout.
func prOpenPullRequest(repoPath string, title, body *string, draft bool, baseBranch, ghBinary string) (string, error) {
	push, err := runGit(repoPath, "push", "-u", "origin", "HEAD")
	if err != nil {
		return "", fmt.Errorf("Failed to push to remote: %v", err)
	}
	if !push.ok && !strings.Contains(push.stderr, "Everything up-to-date") && !strings.Contains(push.stderr, "set up to track") {
		log.Printf("Push warning: %s", push.stderr)
	}

	args := []string{"pr", "create", "--fill"}
	if strings.TrimSpace(baseBranch) != "" {
		args = append(args, "--base", baseBranch)
	}
	if title != nil {
		args = append(args, "--title", *title)
	}
	if body != nil {
		args = append(args, "--body", *body)
	}
	if draft {
		args = append(args, "--draft")
	}
	args = append(args, "--web")

	r, err := runCmd(ghCommand(ghBinary, repoPath, args...))
	if err != nil {
		return "", fmt.Errorf("Failed to run gh pr create: %v", err)
	}
	if !r.ok {
		switch {
		case strings.Contains(r.stderr, "already exists"):
			return "", errors.New("A pull request for this branch already exists")
		case strings.Contains(r.stderr, "no commits") || strings.Contains(r.stderr, "nothing to compare"):
			return "", errors.New("No commits to create a pull request. Make sure you have commits that differ from the base branch.")
		}
		return "", fmt.Errorf("Failed to create pull request: %s", r.stderr)
	}
	return strings.TrimSpace(r.stdout), nil
}
