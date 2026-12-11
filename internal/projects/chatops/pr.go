package chatops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"

	"github.com/coollabsio/jean/internal/background"
	"github.com/coollabsio/jean/internal/cli/gh"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/integrations/github"
	"github.com/coollabsio/jean/internal/projects"
)

// PR commands: git_push, link_worktree_pr,
// detect_open_pr_for_branch, detect_and_link_pr, merge_github_pr,
// open_pull_request. The worktree_path argument is trusted: it is not
// checked against a known worktree.

func init() {
	core.CommandRequired("git_push", []string{"worktree_path"}, prGitPushCmd)
	core.CommandRequired("link_worktree_pr", []string{"worktree_id", "worktree_path", "pr_number"}, prLinkWorktreePRCmd)
	core.CommandRequired("detect_open_pr_for_branch", []string{"worktree_path"}, prDetectOpenPRForBranchCmd)
	core.CommandRequired("detect_and_link_pr", []string{"worktree_id", "worktree_path"}, prDetectAndLinkPRCmd)
	core.CommandRequired("merge_github_pr", []string{"worktree_path"}, prMergeGitHubPRCmd)
	core.CommandRequired("open_pull_request", []string{"worktree_id"}, prOpenPullRequestCmd)
}

// =============================================================================
// Loose JSON reads: a wrong type reads as absent, not an error.
// =============================================================================

type prJSONObject map[string]json.RawMessage

// prParseJSONObject fails only on invalid JSON; a non-object reads as empty.
func prParseJSONObject(data []byte) (prJSONObject, error) {
	var v json.RawMessage
	if err := json.Unmarshal(data, &v); err != nil {
		return nil, err
	}
	var obj prJSONObject
	_ = json.Unmarshal(v, &obj)
	return obj, nil
}

func (o prJSONObject) str(key string) (string, bool) {
	var s string
	if err := json.Unmarshal(o[key], &s); err != nil || o[key] == nil {
		return "", false
	}
	return s, true
}

func (o prJSONObject) boolean(key string) (bool, bool) {
	var b bool
	if err := json.Unmarshal(o[key], &b); err != nil || o[key] == nil {
		return false, false
	}
	return b, true
}

// u32 reads a non-negative integer, truncated to 32 bits; anything else is 0.
func (o prJSONObject) u32(key string) uint32 {
	n, err := strconv.ParseUint(strings.TrimSpace(string(o[key])), 10, 64)
	if err != nil {
		return 0
	}
	return uint32(n)
}

func (o prJSONObject) object(key string) prJSONObject {
	var obj prJSONObject
	_ = json.Unmarshal(o[key], &obj)
	return obj
}

// =============================================================================
// Base sessions never carry a PR link
// =============================================================================

// prClearInvalidBasePRLink drops a base session's PR link and reports whether
// it had one.
func prClearInvalidBasePRLink(wt *projects.Worktree) bool {
	if wt.SessionType != projects.SessionBase {
		return false
	}
	had := wt.PRNumber != nil || wt.PRURL != nil || wt.PRPushRemote != nil || wt.PRPushBranch != nil
	if had {
		wt.PRNumber, wt.PRURL, wt.PRPushRemote, wt.PRPushBranch = nil, nil, nil, nil
		wt.CachedPRStatus, wt.CachedCheckStatus = nil, nil
	}
	return had
}

func prWorktreeByPath(data *projects.ProjectsData, path string) *projects.Worktree {
	for i := range data.Worktrees {
		if data.Worktrees[i].Path == path {
			return &data.Worktrees[i]
		}
	}
	return nil
}

// prEffectivePRNumberForPush drops the PR number for a base session: a base
// branch is never a PR head.
func prEffectivePRNumberForPush(data *projects.ProjectsData, worktreePath string, requested *uint32) *uint32 {
	if wt := prWorktreeByPath(data, worktreePath); wt != nil && wt.SessionType == projects.SessionBase {
		return nil
	}
	return requested
}

// =============================================================================
// git_push
// =============================================================================

type prGitPushArgs struct {
	WorktreePath string  `json:"worktreePath"`
	PRNumber     *uint32 `json:"prNumber"`
	Remote       *string `json:"remote"`
}

// prGitPushResponse is GitPushResponse (camelCase).
type prGitPushResponse struct {
	Output           string `json:"output"`
	FellBack         bool   `json:"fellBack"`
	PermissionDenied bool   `json:"permissionDenied"`
}

func prGitPushCmd(_ context.Context, rt *core.Runtime, a prGitPushArgs) (prGitPushResponse, error) {
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		return prGitPushResponse{}, err
	}
	effective := prEffectivePRNumberForPush(data, a.WorktreePath, a.PRNumber)
	if wt := prWorktreeByPath(data, a.WorktreePath); wt != nil && prClearInvalidBasePRLink(wt) {
		if err := projects.SaveProjectsData(rt, data); err != nil {
			return prGitPushResponse{}, err
		}
		log.Printf("Removed invalid PR link from base session before push")
	}

	var resp prGitPushResponse
	if effective != nil {
		result, err := prGitPushToPR(a.WorktreePath, *effective, gh.ResolveBinary(rt))
		if err != nil {
			return prGitPushResponse{}, err
		}
		if result.pushedRemote != "" && result.pushedBranch != "" {
			if err := prPersistPushTarget(rt, a.WorktreePath, result.pushedRemote, result.pushedBranch); err != nil {
				log.Printf("Failed to persist PR push target: %v", err)
			}
		}
		resp = prGitPushResponse{Output: result.output, FellBack: result.fellBack, PermissionDenied: result.permissionDenied}
	} else {
		remote := "origin"
		if a.Remote != nil {
			remote = *a.Remote
		}
		out, err := prGitPush(a.WorktreePath, remote)
		if err != nil {
			return prGitPushResponse{}, err
		}
		resp = prGitPushResponse{Output: out}
	}

	// The push can clear or create PR conflicts: refresh the linked PR now.
	if !resp.FellBack && !resp.PermissionDenied {
		for _, wt := range data.Worktrees {
			if wt.Path != a.WorktreePath || wt.SessionType == projects.SessionBase {
				continue
			}
			if wt.PRNumber != nil && wt.PRURL != nil {
				background.RefreshPRStatusAfterPush(rt, wt.ID, a.WorktreePath, *wt.PRNumber, *wt.PRURL)
			}
			break
		}
	}
	return resp, nil
}

// prPersistPushTarget records the remote and branch a PR push updated, so
// branch status counts unpushed commits against the fork ref.
func prPersistPushTarget(rt *core.Runtime, worktreePath, remote, branch string) error {
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		return err
	}
	wt := prWorktreeByPath(data, worktreePath)
	if wt == nil {
		return nil
	}
	wt.PRPushRemote, wt.PRPushBranch = core.Ptr(remote), core.Ptr(branch)
	return projects.SaveProjectsData(rt, data)
}

// =============================================================================
// link_worktree_pr, detect_open_pr_for_branch, detect_and_link_pr
// =============================================================================

type prLinkArgs struct {
	WorktreeID   string `json:"worktreeId"`
	WorktreePath string `json:"worktreePath"`
	PRNumber     uint32 `json:"prNumber"`
}

// prLinkWorktreePRCmd validates a PR by exact number and links it. It
// returns LinkWorktreePrResponse, whose JSON is detectPRResponse's.
func prLinkWorktreePRCmd(ctx context.Context, rt *core.Runtime, a prLinkArgs) (detectPRResponse, error) {
	if a.PRNumber == 0 {
		return detectPRResponse{}, errors.New("PR number must be greater than 0")
	}
	var link detectPRResponse
	if forge := github.ForgeFor(a.WorktreePath); forge != nil {
		pr, err := forge.GetPRLink(ctx, rt, a.WorktreePath, a.PRNumber)
		if err != nil {
			return detectPRResponse{}, err
		}
		link = detectPRResponse{PRNumber: pr.Number, PRURL: pr.URL, Title: pr.Title}
	} else {
		r, err := runCmd(ghCommand(gh.ResolveBinary(rt), a.WorktreePath,
			"pr", "view", strconv.FormatUint(uint64(a.PRNumber), 10), "--json", "number,url,title"))
		if err != nil {
			return detectPRResponse{}, fmt.Errorf("Failed to run gh pr view: %v", err)
		}
		if !r.ok {
			switch {
			case strings.Contains(r.stderr, "gh auth login") || strings.Contains(r.stderr, "authentication"):
				return detectPRResponse{}, errors.New("GitHub CLI not authenticated. Run 'gh auth login' first.")
			case strings.Contains(r.stderr, "Could not resolve") || strings.Contains(r.stderr, "not found"):
				return detectPRResponse{}, fmt.Errorf("PR #%d not found", a.PRNumber)
			}
			return detectPRResponse{}, fmt.Errorf("Failed to load PR #%d: %s", a.PRNumber, r.stderr)
		}
		view, err := prParseJSONObject([]byte(r.stdout))
		if err != nil {
			return detectPRResponse{}, fmt.Errorf("Failed to parse PR #%d: %v", a.PRNumber, err)
		}
		url, _ := view.str("url")
		title, _ := view.str("title")
		link = detectPRResponse{PRNumber: view.u32("number"), PRURL: url, Title: title}
	}
	if link.PRNumber == 0 || link.PRURL == "" {
		return detectPRResponse{}, fmt.Errorf("PR #%d did not return a valid URL", a.PRNumber)
	}

	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		return detectPRResponse{}, err
	}
	wt := data.FindWorktree(a.WorktreeID)
	if wt == nil {
		return detectPRResponse{}, errWorktreeNotFound(a.WorktreeID)
	}
	wt.PRNumber, wt.PRURL = core.Ptr(link.PRNumber), core.Ptr(link.PRURL)
	wt.PRPushRemote, wt.PRPushBranch = nil, nil
	if err := projects.SaveProjectsData(rt, data); err != nil {
		return detectPRResponse{}, err
	}
	rt.EmitCacheInvalidation("projects")
	return link, nil
}

type prPathArgs struct {
	WorktreePath string `json:"worktreePath"`
}

func prDetectOpenPRForBranchCmd(ctx context.Context, rt *core.Runtime, a prPathArgs) (*detectPRResponse, error) {
	return findOpenPRForBranch(ctx, rt, a.WorktreePath)
}

// prParsePRViewLink parses `gh pr view --json number,url,title`; a PR without
// number or URL is nil.
func prParsePRViewLink(output []byte) (*detectPRResponse, error) {
	view, err := prParseJSONObject(output)
	if err != nil {
		return nil, fmt.Errorf("Failed to parse PR view response: %v", err)
	}
	url, _ := view.str("url")
	title, _ := view.str("title")
	number := view.u32("number")
	if number == 0 || url == "" {
		return nil, nil
	}
	return &detectPRResponse{PRNumber: number, PRURL: url, Title: title}, nil
}

// prViewPRLinkByNumber resolves a PR (GitLab: MR) by number; a failed lookup
// is nil, not an error.
func prViewPRLinkByNumber(ctx context.Context, rt *core.Runtime, worktreePath string, prNumber uint32) (*detectPRResponse, error) {
	if forge := github.ForgeFor(worktreePath); forge != nil {
		pr, err := forge.GetPRLink(ctx, rt, worktreePath, prNumber)
		if err != nil {
			log.Printf("%s PR #%d lookup failed: %v", forge.Provider().DisplayName(), prNumber, err)
			return nil, nil
		}
		return &detectPRResponse{PRNumber: pr.Number, PRURL: pr.URL, Title: pr.Title}, nil
	}
	r, err := runCmd(ghCommand(gh.ResolveBinary(rt), worktreePath,
		"pr", "view", strconv.FormatUint(uint64(prNumber), 10), "--json", "number,url,title"))
	if err != nil {
		return nil, fmt.Errorf("Failed to run gh pr view #%d: %v", prNumber, err)
	}
	if !r.ok {
		log.Printf("gh pr view #%d failed: %s", prNumber, r.stderr)
		return nil, nil
	}
	return prParsePRViewLink([]byte(r.stdout))
}

// prSaveWorktreePRLink sets the number and URL; a missing worktree is not an error.
func prSaveWorktreePRLink(rt *core.Runtime, worktreeID string, prNumber uint32, prURL string) error {
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		return err
	}
	wt := data.FindWorktree(worktreeID)
	if wt == nil {
		return nil
	}
	wt.PRNumber, wt.PRURL = core.Ptr(prNumber), core.Ptr(prURL)
	return projects.SaveProjectsData(rt, data)
}

type prDetectAndLinkArgs struct {
	WorktreeID   string `json:"worktreeId"`
	WorktreePath string `json:"worktreePath"`
}

func prDetectAndLinkPRCmd(ctx context.Context, rt *core.Runtime, a prDetectAndLinkArgs) (*detectPRResponse, error) {
	// A base session is the default branch, never a PR head: `--head <branch>`
	// would also match fork PRs that share its name.
	if data, err := projects.LoadProjectsData(rt); err == nil {
		if wt := data.FindWorktree(a.WorktreeID); wt != nil && wt.SessionType == projects.SessionBase {
			if prClearInvalidBasePRLink(wt) {
				if err := projects.SaveProjectsData(rt, data); err != nil {
					return nil, err
				}
				log.Printf("Removed invalid PR link from base session %s", a.WorktreeID)
			}
			return nil, nil
		}
	}
	link, err := prDetectAndLinkPRForWorktree(ctx, rt, a.WorktreeID, a.WorktreePath)
	if err != nil {
		return nil, err
	}
	if link != nil {
		rt.EmitCacheInvalidation("projects")
	}
	return link, nil
}

// prDetectAndLinkPRForWorktree keeps an intentional link: a full link is
// left alone, a number without URL is completed by exact number only, and a
// branch match never replaces a different linked number.
func prDetectAndLinkPRForWorktree(ctx context.Context, rt *core.Runtime, worktreeID, worktreePath string) (*detectPRResponse, error) {
	var existingNumber *uint32
	var existingURL *string
	if data, err := projects.LoadProjectsData(rt); err == nil {
		if wt := data.FindWorktree(worktreeID); wt != nil {
			existingNumber, existingURL = wt.PRNumber, wt.PRURL
		}
	}
	if existingNumber != nil && existingURL != nil {
		return nil, nil
	}
	if existingNumber != nil {
		link, err := prViewPRLinkByNumber(ctx, rt, worktreePath, *existingNumber)
		if err != nil || link == nil {
			return nil, err
		}
		_ = prSaveWorktreePRLink(rt, worktreeID, link.PRNumber, link.PRURL)
		return link, nil
	}

	link, err := findOpenPRForBranch(ctx, rt, worktreePath)
	if err != nil || link == nil {
		return nil, err
	}
	_ = prSaveWorktreePRLink(rt, worktreeID, link.PRNumber, link.PRURL)
	return link, nil
}

// =============================================================================
// merge_github_pr
// =============================================================================

// prMergePRResponse is MergePrResponse.
type prMergePRResponse struct {
	Merged  bool   `json:"merged"`
	Message string `json:"message"`
}

// prMergeFlagFromRepoSettings prefers squash, then merge commit, then rebase;
// unreadable settings give --merge.
func prMergeFlagFromRepoSettings(settings prJSONObject) string {
	if ok, _ := settings.boolean("squashMergeAllowed"); ok {
		return "--squash"
	}
	if ok, _ := settings.boolean("mergeCommitAllowed"); ok {
		return "--merge"
	}
	if ok, _ := settings.boolean("rebaseMergeAllowed"); ok {
		return "--rebase"
	}
	return "--merge"
}

// prResolveRepoMergeFlag reads the repo's allowed merge methods via gh.
func prResolveRepoMergeFlag(ghBinary, worktreePath string) string {
	r, err := runCmd(ghCommand(ghBinary, worktreePath,
		"repo", "view", "--json", "squashMergeAllowed,mergeCommitAllowed,rebaseMergeAllowed"))
	if err != nil || !r.ok {
		return "--merge"
	}
	settings, err := prParseJSONObject([]byte(r.stdout))
	if err != nil {
		return "--merge"
	}
	return prMergeFlagFromRepoSettings(settings)
}

func prMergeGitHubPRCmd(ctx context.Context, rt *core.Runtime, a prPathArgs) (prMergePRResponse, error) {
	resp, err := prMergeGitHubPR(ctx, rt, a.WorktreePath)
	if err != nil {
		return prMergePRResponse{}, err
	}
	rt.EmitCacheInvalidation("projects")
	return resp, nil
}

func prMergeGitHubPR(ctx context.Context, rt *core.Runtime, worktreePath string) (prMergePRResponse, error) {
	// Forges check mergeability in MergePR.
	if forge := github.ForgeFor(worktreePath); forge != nil {
		branch, err := getCurrentBranch(worktreePath)
		if err != nil {
			return prMergePRResponse{}, err
		}
		pr, err := forge.FindOpenPRForBranch(ctx, rt, worktreePath, branch)
		if err != nil {
			return prMergePRResponse{}, err
		}
		if pr == nil {
			return prMergePRResponse{}, fmt.Errorf("No open %s found for this branch", forge.Provider().PRNoun())
		}
		if err := forge.MergePR(ctx, rt, worktreePath, pr.Number); err != nil {
			return prMergePRResponse{}, err
		}
		return prMergePRResponse{Merged: true, Message: "Merged: " + pr.Title}, nil
	}

	ghBinary := gh.ResolveBinary(rt)
	view, err := runCmd(ghCommand(ghBinary, worktreePath,
		"pr", "view", "--json", "number,state,mergeable,mergeStateStatus,url,title"))
	if err != nil {
		return prMergePRResponse{}, fmt.Errorf("Failed to run gh pr view: %v", err)
	}
	if !view.ok {
		return prMergePRResponse{}, fmt.Errorf("No PR found for this branch: %s", view.stderr)
	}
	info, err := prParseJSONObject([]byte(view.stdout))
	if err != nil {
		return prMergePRResponse{}, fmt.Errorf("Failed to parse PR info: %v", err)
	}
	if state, _ := info.str("state"); state != "OPEN" {
		return prMergePRResponse{}, fmt.Errorf("PR is not open (state: %s)", state)
	}
	if mergeable, ok := info.str("mergeable"); ok && mergeable == "CONFLICTING" {
		return prMergePRResponse{}, errors.New("PR has merge conflicts that must be resolved first")
	}
	if mergeState, ok := info.str("mergeStateStatus"); ok && mergeState == "BLOCKED" {
		return prMergePRResponse{}, errors.New("PR is blocked (required checks or reviews may be pending)")
	}
	title, _ := info.str("title")

	merge, err := runCmd(ghCommand(ghBinary, worktreePath, "pr", "merge", prResolveRepoMergeFlag(ghBinary, worktreePath)))
	if err != nil {
		return prMergePRResponse{}, fmt.Errorf("Failed to run gh pr merge: %v", err)
	}
	if !merge.ok {
		return prMergePRResponse{}, fmt.Errorf("Failed to merge PR: %s", merge.stderr)
	}
	log.Printf("Merged PR: %s", title)
	return prMergePRResponse{Merged: true, Message: "Merged: " + title}, nil
}

// =============================================================================
// open_pull_request
// =============================================================================

type prOpenArgs struct {
	WorktreeID string  `json:"worktreeId"`
	Title      *string `json:"title"`
	Body       *string `json:"body"`
	Draft      *bool   `json:"draft"`
}

// prOpenPullRequestCmd opens a PR (GitLab: MR) against the worktree base, so
// stacked branches target the right base, else the project default.
func prOpenPullRequestCmd(ctx context.Context, rt *core.Runtime, a prOpenArgs) (string, error) {
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		return "", err
	}
	wt := data.FindWorktree(a.WorktreeID)
	if wt == nil {
		return "", errWorktreeNotFound(a.WorktreeID)
	}
	project := data.FindProject(wt.ProjectID)
	if project == nil {
		return "", errProjectNotFound(wt.ProjectID)
	}
	base := project.DefaultBranch
	if b := deref(wt.BaseBranch); strings.TrimSpace(b) != "" {
		base = b
	}
	draft := deref(a.Draft)
	if forge := github.ForgeFor(wt.Path); forge != nil {
		return forge.OpenNewPRPage(ctx, rt, wt.Path, draft, base)
	}
	return prOpenPullRequest(wt.Path, a.Title, a.Body, draft, base, gh.ResolveBinary(rt))
}
