package aiops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/integrations/github"
	"github.com/coollabsio/jean/internal/integrations/linear"
	"github.com/coollabsio/jean/internal/projects"
)

func init() {
	core.CommandRequired("create_pr_with_ai_content", []string{"worktree_path"}, createPRWithAIContent)
	core.CommandRequired("cancel_create_pr_with_ai_content", []string{"worktree_path"}, cancelCreatePRWithAIContent)
}

const prContentSchema = `{"type":"object","properties":{"title":{"type":"string","description":"PR title under 72 chars using conventional commit format: type(scope): description. Types: feat, fix, docs, style, refactor, perf, test, chore. Example: 'feat(auth): add OAuth2 login flow'"},"body":{"type":"string","description":"PR description in markdown. Start with ## Summary containing bullet points of key changes. Add ## Breaking Changes section if any. Keep concise but informative."}},"required":["title","body"],"additionalProperties":false}`

const prContentPrompt = "<task>Generate a pull request title and description</task>\n" +
	"\n" +
	"<context>\n" +
	"<source_branch>{current_branch}</source_branch>\n" +
	"<target_branch>{target_branch}</target_branch>\n" +
	"<commit_count>{commit_count}</commit_count>\n" +
	"</context>\n" +
	"\n" +
	"<related_context>\n" +
	"{context}\n" +
	"</related_context>\n" +
	"\n" +
	"<related_pull_requests>\n" +
	"{related_pull_requests}\n" +
	"</related_pull_requests>\n" +
	"\n" +
	"<commits>\n" +
	"{commits}\n" +
	"</commits>\n" +
	"\n" +
	"<diff>\n" +
	"{diff}\n" +
	"</diff>\n" +
	"\n" +
	"<instructions>\n" +
	"- Use merged pull request metadata as the primary source when present; use commits and diff as fallback context.\n" +
	"- Inspect pull request titles, bodies, and commit messages for GitHub closing keywords: close/closes/closed, fix/fixes/fixed, resolve/resolves/resolved.\n" +
	"- Normalize closing keywords in the final body to lowercase forms: closes, fixes, resolves.\n" +
	"- Reference the pull request number for each relevant bullet when known: `(#123)`.\n" +
	"- If a pull request closes/fixes/resolves issues, include the issue refs after the PR using the detected keyword: `(#123, fixes #456, #789)`.\n" +
	"- Do not invent pull request numbers or issue references; only use detected metadata.\n" +
	"- Keep the description concise and user-facing; avoid internal implementation details unless needed for review.\n" +
	"</instructions>"

// closesIssue reports whether the text already closes the issue with a GitHub
// keyword, for example "fixes #12".
func closesIssue(body string, issue uint32) bool {
	return regexp.MustCompile(fmt.Sprintf(`(?i)\b(close[sd]?|fix(es|ed)?|resolve[sd]?):?\s+#%d\b`, issue)).MatchString(body)
}

// CreatePRResponse is the result of create_pr_with_ai_content.
type CreatePRResponse struct {
	PRNumber uint32 `json:"pr_number"`
	PRURL    string `json:"pr_url"`
	Title    string `json:"title"`
	// Existing is true when the PR already existed and was linked.
	Existing bool `json:"existing"`
}

// prContent is the AI-written PR title and body.
type prContent struct {
	Title string
	Body  string
}

// =============================================================================
// Cancellation
// =============================================================================

// prCreation is one running create_pr_with_ai_content. The command checks
// cancelled between its git, AI and gh steps; cancel also stops the AI
// one-shot that is running.
type prCreation struct {
	cancelled atomic.Bool
	cancel    context.CancelFunc
}

var (
	prCreationsMu sync.Mutex
	prCreations   = map[string]*prCreation{}
)

var errPRCreationCancelled = errors.New("PR creation cancelled")

func beginPRCreation(ctx context.Context, worktreePath string) (*prCreation, context.Context, error) {
	prCreationsMu.Lock()
	defer prCreationsMu.Unlock()
	if _, running := prCreations[worktreePath]; running {
		return nil, nil, errors.New("PR creation is already running for this worktree")
	}
	runCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	c := &prCreation{cancel: cancel}
	prCreations[worktreePath] = c
	return c, runCtx, nil
}

func finishPRCreation(worktreePath string, c *prCreation) {
	prCreationsMu.Lock()
	if prCreations[worktreePath] == c {
		delete(prCreations, worktreePath)
	}
	prCreationsMu.Unlock()
	c.cancel()
}

func (c *prCreation) check() error {
	if c.cancelled.Load() {
		return errPRCreationCancelled
	}
	return nil
}

type worktreePathArgs struct {
	WorktreePath string `json:"worktreePath"`
}

func cancelCreatePRWithAIContent(_ context.Context, _ *core.Runtime, a worktreePathArgs) (bool, error) {
	prCreationsMu.Lock()
	c, ok := prCreations[a.WorktreePath]
	prCreationsMu.Unlock()
	if !ok {
		return false, nil
	}
	c.cancelled.Store(true)
	c.cancel()
	return true, nil
}

// =============================================================================
// git helpers
// =============================================================================

// getCurrentBranch reads the branch with symbolic-ref (works before the
// first commit), else rev-parse (detached HEAD).
func getCurrentBranch(repo string) (string, error) {
	if r, err := runGit(repo, "symbolic-ref", "--short", "HEAD"); err == nil && r.ok {
		if branch := strings.TrimSpace(r.stdout); branch != "" {
			return branch, nil
		}
	}
	r, err := runGit(repo, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return "", fmt.Errorf("Failed to run git command: %v", err)
	}
	if !r.ok {
		return "", fmt.Errorf("Failed to get current branch: %s", r.stderr)
	}
	return strings.TrimSpace(r.stdout), nil
}

// getUncommittedCount counts the lines of `git status --porcelain`.
func getUncommittedCount(repo string) (int, error) {
	r, err := runGit(repo, "status", "--porcelain")
	if err != nil {
		return 0, fmt.Errorf("Failed to get git status: %v", err)
	}
	count := 0
	for _, l := range splitLines(r.stdout) {
		if l != "" {
			count++
		}
	}
	return count, nil
}

// selectTargetBranch picks the linked PR base, then the
// worktree's base branch, then the project default; blank counts as missing.
func selectTargetBranch(linkedPRBase, worktreeBase, projectDefault string) string {
	for _, branch := range []string{linkedPRBase, worktreeBase} {
		if strings.TrimSpace(branch) != "" {
			return branch
		}
	}
	return projectDefault
}

// truncateDiffAtFileBoundaries keeps whole file diffs until maxChars.
func truncateDiffAtFileBoundaries(diff string, maxChars int) string {
	if len(diff) <= maxChars {
		return diff
	}
	var result strings.Builder
	skipped := 0
	for i, fileDiff := range strings.Split(diff, "\ndiff --git ") {
		chunk := fileDiff
		if i > 0 {
			chunk = "\ndiff --git " + fileDiff
		}
		if result.Len()+len(chunk) > maxChars && result.Len() > 0 {
			skipped++
			continue
		}
		result.WriteString(chunk)
	}
	if skipped > 0 {
		fmt.Fprintf(&result, "\n\n[%d file(s) omitted — diff was %d chars total]", skipped, len(diff))
	}
	return result.String()
}

// getBranchDiff, getBranchCommits and countBranchCommits compare headRef
// with origin/<target>.
func getBranchDiff(repo, target, headRef string) (string, error) {
	r, err := runGit(repo, "diff", "-U10", "origin/"+target+"..."+headRef)
	if err != nil {
		return "", fmt.Errorf("Failed to get git diff: %v", err)
	}
	if !r.ok {
		return "", fmt.Errorf("Failed to get diff: %s", r.stderr)
	}
	return truncateDiffAtFileBoundaries(r.stdout, 200_000), nil
}

func getBranchCommits(repo, target, headRef string) (string, error) {
	r, err := runGit(repo, "log", "--oneline", "origin/"+target+".."+headRef)
	if err != nil {
		return "", fmt.Errorf("Failed to get git log: %v", err)
	}
	if !r.ok {
		return "", fmt.Errorf("Failed to get commits: %s", r.stderr)
	}
	return r.stdout, nil
}

func countBranchCommits(repo, target, headRef string) (uint32, error) {
	r, err := runGit(repo, "rev-list", "--count", "origin/"+target+".."+headRef)
	if err != nil {
		return 0, fmt.Errorf("Failed to count commits: %v", err)
	}
	if !r.ok {
		return 0, nil
	}
	n, err := strconv.ParseUint(strings.TrimSpace(r.stdout), 10, 32)
	if err != nil {
		return 0, errors.New("Failed to parse commit count")
	}
	return uint32(n), nil
}

// parsePROutput reads the PR number from the URL `gh pr create` prints.
func parsePROutput(output string) (uint32, string, error) {
	url := strings.TrimSpace(output)
	last := url[strings.LastIndexByte(url, '/')+1:]
	n, err := strconv.ParseUint(last, 10, 32)
	if err != nil {
		return 0, "", fmt.Errorf("Failed to parse PR number from: %s", url)
	}
	return uint32(n), url, nil
}

// =============================================================================
// PR content
// =============================================================================

type prContentRequest struct {
	repo, currentBranch, targetBranch, customPrompt, model, context string
	customProfile, worktreeID, magicBackend, effort, headRef        string
}

// generatePRContent collects the branch diff, commits and merged-PR
// metadata, and asks the magic-prompt backend for a title and body.
func generatePRContent(ctx context.Context, rt *core.Runtime, req prContentRequest) (*prContent, error) {
	diff, err := getBranchDiff(req.repo, req.targetBranch, req.headRef)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(diff) == "" {
		return nil, errors.New("No changes to create PR for")
	}
	commits, err := getBranchCommits(req.repo, req.targetBranch, req.headRef)
	if err != nil {
		return nil, err
	}
	count, err := countBranchCommits(req.repo, req.targetBranch, req.headRef)
	if err != nil {
		return nil, err
	}
	prCtx, err := projects.BuildPRPromptContextFromRevisionRange(req.repo, "origin/"+req.targetBranch+".."+req.headRef, ghPullRequestSource{rt, req.repo})
	if err != nil {
		prCtx = &projects.ReleaseNotesPromptContext{PRIssueRefs: projects.PRIssueRefsMap{}}
	}

	related := prCtx.PullRequests
	if strings.TrimSpace(related) == "" {
		related = formatRelatedPullRequests(prCtx.PRIssueRefs)
	}
	template := prContentPrompt
	if strings.TrimSpace(req.customPrompt) != "" {
		template = req.customPrompt
	}
	prompt := replaceAll(template,
		"{current_branch}", req.currentBranch,
		"{target_branch}", req.targetBranch,
		"{commit_count}", strconv.FormatUint(uint64(count), 10),
		"{context}", req.context,
		"{related_pull_requests}", related,
		"{commits}", commits,
		"{diff}", diff)

	modelName := req.model
	if modelName == "" {
		modelName = "sonnet"
	}
	var worktreeID *string
	if req.worktreeID != "" {
		worktreeID = &req.worktreeID
	}
	text, err := runMagicJSON(ctx, rt, magicRequest{
		backend:       backend.ResolveMagicPromptBackend(rt, req.magicBackend, worktreeID),
		prompt:        prompt,
		model:         modelName,
		schema:        prContentSchema,
		dir:           req.repo,
		effort:        req.effort,
		customProfile: req.customProfile,
		claude:        backend.ClaudeOneShotOptions{Tools: noTools(), MaxTurns: 3},
	})
	if err != nil {
		return nil, err
	}
	var parsed struct {
		Title *string `json:"title"`
		Body  *string `json:"body"`
	}
	err = json.Unmarshal([]byte(text), &parsed)
	if err == nil && parsed.Title == nil {
		err = errors.New("missing field `title`")
	}
	if err == nil && parsed.Body == nil {
		err = errors.New("missing field `body`")
	}
	if err != nil {
		log.Printf("Failed to parse PR content JSON: %v, content: %s", err, text)
		return nil, fmt.Errorf("Failed to parse PR content: %v", err)
	}
	return &prContent{Title: *parsed.Title, Body: augmentPRReferencesInBody(*parsed.Body, prCtx.PRIssueRefs)}, nil
}

// =============================================================================
// create_pr_with_ai_content
// =============================================================================

type createPRArgs struct {
	WorktreePath      string  `json:"worktreePath"`
	SessionID         *string `json:"sessionId"`
	CustomPrompt      *string `json:"customPrompt"`
	Model             *string `json:"model"`
	CustomProfileName *string `json:"customProfileName"`
	ReasoningEffort   *string `json:"reasoningEffort"`
	Draft             bool    `json:"draft"`
}

// saveWorktreePRLinkByPath stores the PR link on the worktree at path; best
// effort.
func saveWorktreePRLinkByPath(rt *core.Runtime, path string, number uint32, url string) {
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		return
	}
	for i := range data.Worktrees {
		if data.Worktrees[i].Path == path {
			data.Worktrees[i].PRNumber = &number
			data.Worktrees[i].PRURL = &url
			_ = projects.SaveProjectsData(rt, data)
			return
		}
	}
}

// viewCurrentPR is `gh pr view --json number,url,title` for the checked-out
// branch; nil when there is none or gh fails.
func viewCurrentPR(rt *core.Runtime, dir string) *CreatePRResponse {
	r, err := runGh(rt, dir, "pr", "view", "--json", "number,url,title")
	if err != nil || !r.ok {
		return nil
	}
	var v struct {
		Number json.Number `json:"number"`
		URL    any         `json:"url"`
		Title  any         `json:"title"`
	}
	if json.Unmarshal([]byte(r.stdout), &v) != nil {
		return nil
	}
	n, _ := strconv.ParseUint(v.Number.String(), 10, 64)
	url, _ := v.URL.(string)
	title, _ := v.Title.(string)
	if uint32(n) == 0 || url == "" {
		return nil
	}
	return &CreatePRResponse{PRNumber: uint32(n), PRURL: url, Title: title, Existing: true}
}

func createPRWithAIContent(ctx context.Context, rt *core.Runtime, a createPRArgs) (*CreatePRResponse, error) {
	path := a.WorktreePath
	creation, runCtx, err := beginPRCreation(ctx, path)
	if err != nil {
		return nil, err
	}
	defer finishPRCreation(path, creation)
	if err := creation.check(); err != nil {
		return nil, err
	}

	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		return nil, err
	}
	var worktree *projects.Worktree
	for i := range data.Worktrees {
		if data.Worktrees[i].Path == path {
			worktree = &data.Worktrees[i]
			break
		}
	}
	if worktree == nil {
		return nil, fmt.Errorf("Worktree not found: %s", path)
	}
	project := data.FindProject(worktree.ProjectID)
	if project == nil {
		return nil, fmt.Errorf("Project not found: %s", worktree.ProjectID)
	}

	target := selectTargetBranch("", deref(worktree.BaseBranch), project.DefaultBranch)
	current, err := getCurrentBranch(path)
	if err != nil {
		return nil, err
	}
	if err := creation.check(); err != nil {
		return nil, err
	}
	if current == target {
		return nil, fmt.Errorf("Cannot create PR: current branch '%s' is the same as target branch", current)
	}

	uncommitted, err := getUncommittedCount(path)
	if err != nil {
		return nil, err
	}
	if uncommitted > 0 {
		if err := stageAllChanges(path); err != nil {
			return nil, err
		}
		message, err := prCommitMessage(runCtx, rt, path, worktree.ID, a)
		if err != nil {
			log.Printf("Failed to generate commit message, using fallback: %v", err)
			message = "chore: prepare for PR"
		}
		r, err := runGit(path, "commit", "-m", message)
		if err != nil {
			return nil, fmt.Errorf("Failed to commit: %v", err)
		}
		if !r.ok && !strings.Contains(r.stderr, "nothing to commit") {
			return nil, fmt.Errorf("Failed to commit: %s", r.stderr)
		}
		if err := creation.check(); err != nil {
			return nil, err
		}
	}

	if r, err := runGit(path, "push", "-u", "origin", "HEAD"); err != nil {
		return nil, fmt.Errorf("Failed to push: %v", err)
	} else if !r.ok && !strings.Contains(r.stderr, "Everything up-to-date") {
		log.Printf("Push warning: %s", r.stderr)
	}
	if err := creation.check(); err != nil {
		return nil, err
	}

	forge := github.ForgeFor(path)

	// An open PR/MR for the branch is linked without spending AI tokens.
	var existing *CreatePRResponse
	if forge != nil {
		if pr, err := forge.FindOpenPRForBranch(runCtx, rt, path, current); err == nil && pr != nil {
			existing = &CreatePRResponse{PRNumber: pr.Number, PRURL: pr.URL, Title: pr.Title, Existing: true}
		}
	} else {
		existing = viewCurrentPR(rt, path)
	}
	if existing != nil {
		saveWorktreePRLinkByPath(rt, path, existing.PRNumber, existing.PRURL)
		return existing, nil
	}

	// Session issue/PR attachments replace worktree attachments of the same type.
	sessionID := deref(a.SessionID)
	issueNums, prNums, _, _ := github.SessionContextNumbers(rt, sessionID, worktree.ID)
	contextContent, _ := github.SessionContextContent(rt, sessionID, worktree.ID, project.Path)

	content, err := generatePRContent(runCtx, rt, prContentRequest{
		repo: path, currentBranch: current, targetBranch: target,
		customPrompt: deref(a.CustomPrompt), model: deref(a.Model), context: contextContent,
		customProfile: deref(a.CustomProfileName), worktreeID: worktree.ID,
		magicBackend: deref(readMagicPreferences(rt, worktree.ID, "").MagicPromptBackends.PRContentBackend),
		effort:       deref(a.ReasoningEffort), headRef: "HEAD",
	})
	if cerr := creation.check(); cerr != nil {
		return nil, cerr
	}
	if err != nil {
		return nil, err
	}

	linearIDs, _ := linear.SessionIdentifiers(rt, sessionID, project.Name)
	if worktree.ID != sessionID {
		worktreeIDs, _ := linear.SessionIdentifiers(rt, worktree.ID, project.Name)
		for _, id := range worktreeIDs {
			if !slices.Contains(linearIDs, id) {
				linearIDs = append(linearIDs, id)
			}
		}
	}
	if id := worktree.LinearIssueIdentifier; id != nil && !slices.Contains(linearIDs, *id) {
		linearIDs = append(linearIDs, *id)
	}
	var refs []string
	for _, n := range issueNums {
		if !closesIssue(content.Body, n) {
			refs = append(refs, fmt.Sprintf("Fixes #%d", n))
		}
	}
	for _, n := range prNums {
		refs = append(refs, fmt.Sprintf("Related to #%d", n))
	}
	for _, id := range linearIDs {
		refs = append(refs, "Addresses "+id)
	}
	if len(refs) > 0 {
		content.Body = content.Body + "\n\n---\n\n" + strings.Join(refs, "\n")
	}
	if err := creation.check(); err != nil {
		return nil, err
	}

	if forge != nil {
		if a.Draft {
			return nil, errors.New("Draft pull requests are only supported for GitHub projects")
		}
		noun := forge.Provider().PRNoun()
		created, err := forge.CreatePR(runCtx, rt, path, current, target, content.Title, content.Body)
		if err := creation.check(); err != nil {
			return nil, err
		}
		if err != nil {
			if msg := err.Error(); strings.Contains(msg, "already exists") || strings.Contains(msg, "409") {
				if pr, verr := forge.FindOpenPRForBranch(runCtx, rt, path, current); verr == nil && pr != nil {
					saveWorktreePRLinkByPath(rt, path, pr.Number, pr.URL)
					return &CreatePRResponse{PRNumber: pr.Number, PRURL: pr.URL, Title: pr.Title, Existing: true}, nil
				}
				return nil, fmt.Errorf("A %s for this branch already exists", noun)
			}
			return nil, fmt.Errorf("Failed to create %s: %v", noun, err)
		}
		saveWorktreePRLinkByPath(rt, path, created.Number, created.URL)
		return &CreatePRResponse{PRNumber: created.Number, PRURL: created.URL, Title: content.Title}, nil
	}

	createArgs := []string{"pr", "create", "--base", target, "--title", content.Title, "--body", content.Body}
	if a.Draft {
		createArgs = append(createArgs, "--draft")
	}
	r, err := runGh(rt, path, createArgs...)
	if err != nil {
		return nil, fmt.Errorf("Failed to run gh pr create: %v", err)
	}
	if err := creation.check(); err != nil {
		return nil, err
	}
	if !r.ok {
		if strings.Contains(r.stderr, "already exists") {
			if pr := viewCurrentPR(rt, path); pr != nil {
				saveWorktreePRLinkByPath(rt, path, pr.PRNumber, pr.PRURL)
				return pr, nil
			}
			return nil, errors.New("A pull request for this branch already exists")
		}
		return nil, fmt.Errorf("Failed to create PR: %s", r.stderr)
	}
	number, url, err := parsePROutput(r.stdout)
	if err != nil {
		return nil, err
	}
	saveWorktreePRLinkByPath(rt, path, number, url)
	return &CreatePRResponse{PRNumber: number, PRURL: url, Title: content.Title}, nil
}

// prCommitMessage generates the message for the changes committed before
// the PR (staged already).
func prCommitMessage(ctx context.Context, rt *core.Runtime, path, worktreeID string, a createPRArgs) (string, error) {
	status, err := getGitStatus(path)
	if err != nil {
		return "", err
	}
	diff, err := getStagedDiff(path)
	if err != nil {
		return "", err
	}
	diffStat, err := getStagedDiffStat(path)
	if err != nil {
		return "", err
	}
	recent, err := getRecentCommits(path, 5)
	if err != nil {
		return "", err
	}
	return generateCommitMessage(ctx, rt, commitMessageRequest{
		prompt:        buildCommitPrompt(commitMessagePrompt, diffStat, status, diff, recent),
		model:         deref(a.Model),
		customProfile: deref(a.CustomProfileName),
		dir:           path,
		worktreeID:    worktreeID,
		magicBackend:  deref(readMagicPreferences(rt, worktreeID, "").MagicPromptBackends.CommitMessageBackend),
		effort:        deref(a.ReasoningEffort),
	})
}
