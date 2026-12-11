package chatops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/coollabsio/jean/internal/cli/gh"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/integrations/github"
)

// detectPRResponse is the result of PR detection (snake_case JSON).
type detectPRResponse struct {
	PRNumber uint32 `json:"pr_number"`
	PRURL    string `json:"pr_url"`
	Title    string `json:"title"`
}

// parseOpenPRList picks the first open PR from `gh pr list --json
// number,url,title,isCrossRepository,headRepositoryOwner`. `--head` matches
// by branch name only, so a fork PR is accepted only when its head owner owns
// one of the local remotes.
func parseOpenPRList(output []byte, remoteOwners []string) (*detectPRResponse, error) {
	var prs []struct {
		Number              uint64 `json:"number"`
		URL                 string `json:"url"`
		Title               string `json:"title"`
		IsCrossRepository   bool   `json:"isCrossRepository"`
		HeadRepositoryOwner struct {
			Login string `json:"login"`
		} `json:"headRepositoryOwner"`
	}
	if err := json.Unmarshal(output, &prs); err != nil {
		return nil, fmt.Errorf("Failed to parse open PR response: %v", err)
	}
	for _, pr := range prs {
		if pr.IsCrossRepository {
			owner := pr.HeadRepositoryOwner.Login
			if owner == "" || !containsFold(remoteOwners, owner) {
				continue
			}
		}
		if uint32(pr.Number) == 0 || pr.URL == "" {
			return nil, nil
		}
		return &detectPRResponse{PRNumber: uint32(pr.Number), PRURL: pr.URL, Title: pr.Title}, nil
	}
	return nil, nil
}

func containsFold(list []string, s string) bool {
	for _, v := range list {
		if strings.EqualFold(v, s) {
			return true
		}
	}
	return false
}

// remoteOwnerFromWebURL is the owner segment of https://github.com/owner/repo.
func remoteOwnerFromWebURL(url string) (string, bool) {
	rest := url
	if _, after, found := strings.Cut(url, "://"); found {
		rest = after
	}
	parts := strings.Split(rest, "/")
	if len(parts) < 2 || parts[1] == "" {
		return "", false
	}
	return parts[1], true
}

// findOpenPRForBranch finds the open PR (GitLab: MR) whose head is the
// worktree's current branch, or nil.
func findOpenPRForBranch(ctx context.Context, rt *core.Runtime, worktreePath string) (*detectPRResponse, error) {
	branch, err := getCurrentBranch(worktreePath)
	if err != nil {
		return nil, err
	}
	if forge := github.ForgeFor(worktreePath); forge != nil {
		pr, err := forge.FindOpenPRForBranch(ctx, rt, worktreePath, branch)
		if err != nil || pr == nil {
			return nil, err
		}
		return &detectPRResponse{PRNumber: pr.Number, PRURL: pr.URL, Title: pr.Title}, nil
	}
	r, err := runCmd(ghCommand(gh.ResolveBinary(rt), worktreePath,
		"pr", "list", "--state", "open", "--head", branch,
		"--json", "number,url,title,isCrossRepository,headRepositoryOwner", "--limit", "30"))
	if err != nil {
		return nil, fmt.Errorf("Failed to check open PRs for branch %s: %v", branch, err)
	}
	if !r.ok {
		if strings.Contains(r.stderr, "gh auth login") || strings.Contains(r.stderr, "authentication") {
			return nil, errors.New("GitHub CLI not authenticated. Run 'gh auth login' first.")
		}
		return nil, fmt.Errorf("Failed to check open PRs for branch %s: %s", branch, r.stderr)
	}
	remotes, _ := getGitHubRemotes(worktreePath)
	owners := []string{}
	for _, remote := range remotes {
		if owner, ok := remoteOwnerFromWebURL(remote.URL); ok {
			owners = append(owners, owner)
		}
	}
	return parseOpenPRList([]byte(r.stdout), owners)
}
