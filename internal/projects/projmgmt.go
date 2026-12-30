package projects

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// Project management commands that need only git and projects.json.

func init() {
	core.CommandRequired("init_git_in_folder", []string{"path"}, initGitInFolder)
	core.CommandRequired("init_project", []string{"path"}, initProject)
	core.CommandRequired("create_base_session", []string{"project_id"}, createBaseSession)
	core.CommandRequired("rebase_worktree", []string{"worktree_id"}, rebaseWorktree)
	core.CommandRequired("get_pr_prompt", []string{"worktree_path"}, getPRPrompt)
	core.CommandRequired("get_review_prompt", []string{"worktree_path"}, getReviewPrompt)
}

type pmPathArgs struct {
	Path string `json:"path"`
}

// initGitInFolder initializes git in a folder (created if missing) and
// commits everything in it, without adding a project. A repo that exists but
// has no commits only gets the initial commit.
func initGitInFolder(_ context.Context, _ *core.Runtime, a pmPathArgs) (string, error) {
	if !platform.Exists(a.Path) {
		if err := os.MkdirAll(a.Path, 0o755); err != nil {
			return "", fmt.Errorf("Failed to create directory: %v", err)
		}
	}
	if info, err := os.Stat(a.Path); err != nil || !info.IsDir() {
		return "", fmt.Errorf("Path is not a directory: %s", a.Path)
	}
	if platform.Exists(filepath.Join(a.Path, ".git")) {
		if gitSucceeds(a.Path, "rev-parse", "HEAD") {
			return "", errors.New("Directory is already a git repository with commits")
		}
	} else if err := pmGitStep(a.Path, "git init", "init"); err != nil {
		return "", err
	}
	if err := pmGitStep(a.Path, "git add", "add", "."); err != nil {
		return "", err
	}

	r, err := runGit(a.Path, "commit", "-m", "Initial commit")
	if err != nil {
		return "", fmt.Errorf("Failed to run git commit: %v", err)
	}
	if !r.ok {
		// git prints "nothing to commit" on stdout, not stderr.
		if !strings.Contains(r.stderr, "nothing to commit") && !strings.Contains(r.stdout, "nothing to commit") {
			return "", fmt.Errorf("git commit failed: %s", r.stderr)
		}
		empty, err := runGit(a.Path, "commit", "--allow-empty", "-m", "Initial commit")
		if err != nil {
			return "", fmt.Errorf("Failed to create empty commit: %v", err)
		}
		if !empty.ok {
			return "", fmt.Errorf("git commit failed: %s", empty.stderr)
		}
	}
	return a.Path, nil
}

// pmGitStep runs git and maps failures to "Failed to run <label>: …" and
// "<label> failed: <stderr>".
func pmGitStep(dir, label string, args ...string) error {
	r, err := runGit(dir, args...)
	if err != nil {
		return fmt.Errorf("Failed to run %s: %v", label, err)
	}
	if !r.ok {
		return fmt.Errorf("%s failed: %s", label, r.stderr)
	}
	return nil
}

// initProject creates the folder if needed, makes the first commit (an empty
// .gitkeep), and adds the folder as a project.
func initProject(_ context.Context, rt *core.Runtime, a addProjectArgs) (*Project, error) {
	if err := pmInitRepo(a.Path); err != nil {
		return nil, err
	}
	name, err := repoName(a.Path)
	if err != nil {
		return nil, err
	}
	defaultBranch, err := currentBranch(a.Path)
	if err != nil {
		defaultBranch = "main"
	}

	data, err := LoadProjectsData(rt)
	if err != nil {
		return nil, err
	}
	for _, p := range data.Projects {
		if p.Path == a.Path {
			return nil, fmt.Errorf("Project already exists: %s", a.Path)
		}
	}
	project := Project{
		ID:            core.NewUUID(),
		Name:          name,
		Path:          a.Path,
		DefaultBranch: defaultBranch,
		AddedAt:       core.NowSecs(),
		Order:         data.NextOrder(deref(a.ParentID)),
		ParentID:      a.ParentID,
	}
	data.AddProject(project)
	if err := SaveProjectsData(rt, data); err != nil {
		return nil, err
	}
	rt.EmitCacheInvalidation("projects")
	return &project, nil
}

// pmInitRepo makes path a git repository with a first commit (an empty
// .gitkeep). It fails when path is already a repository with commits.
func pmInitRepo(path string) error {
	if err := ensureProjectDirectory(path); err != nil {
		return err
	}
	if platform.Exists(filepath.Join(path, ".git")) {
		if gitSucceeds(path, "rev-parse", "HEAD") {
			return errors.New("Directory is already a git repository")
		}
	} else if err := pmGitStep(path, "git init", "init"); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(path, ".gitkeep"), nil, 0o644); err != nil {
		return fmt.Errorf("Failed to create .gitkeep: %v", err)
	}
	if err := pmGitStep(path, "git add", "add", ".gitkeep"); err != nil {
		return err
	}
	return pmGitStep(path, "git commit", "commit", "-m", "jean's init vibe commit")
}

// createBaseSession returns the project's base session. Storage creates one
// for every project on load, so nothing is created here.
func createBaseSession(_ context.Context, rt *core.Runtime, a projectIDArgs) (*Worktree, error) {
	data, err := LoadProjectsData(rt)
	if err != nil {
		return nil, err
	}
	base := data.FindBaseSession(a.ProjectID)
	if base == nil {
		return nil, fmt.Errorf("Base session not found for project: %s", a.ProjectID)
	}
	rt.EmitCacheInvalidation("projects")
	return base, nil
}

type pmRebaseWorktreeArgs struct {
	WorktreeID    string  `json:"worktreeId"`
	CommitMessage *string `json:"commitMessage"`
}

func rebaseWorktree(_ context.Context, rt *core.Runtime, a pmRebaseWorktreeArgs) (string, error) {
	data, err := LoadProjectsData(rt)
	if err != nil {
		return "", err
	}
	worktree := data.FindWorktree(a.WorktreeID)
	if worktree == nil {
		return "", errWorktreeNotFound(a.WorktreeID)
	}
	project := data.FindProject(worktree.ProjectID)
	if project == nil {
		return "", errProjectNotFound(worktree.ProjectID)
	}
	baseBranch := project.DefaultBranch
	if worktree.BaseBranch != nil {
		baseBranch = *worktree.BaseBranch
	}
	return pmRebaseOntoBase(worktree.Path, baseBranch, a.CommitMessage, worktree.BaseRemote)
}

// pmRebaseOntoBase commits pending changes, fetches <remote> <base>, rebases
// onto <remote>/<base>, and pushes with --force-with-lease. It stops when the
// pushed branch has commits this worktree never had.
func pmRebaseOntoBase(repoPath, baseBranch string, commitMessage, baseRemote *string) (string, error) {
	remote := "origin"
	if baseRemote != nil {
		remote = *baseRemote
	}
	qualifiedBase := remote + "/" + baseBranch

	// Check first: a stop must leave the worktree as it is. A push to the base
	// itself needs no check: the rebase brings in its commits.
	lease := "--force-with-lease"
	if branch, err := currentBranch(repoPath); err == nil {
		if up := gsGetUpstream(repoPath, branch); up != nil && up.remote != "." && up.branch == branch && up.trackingRef != qualifiedBase {
			if lease, err = ForcePushLease(repoPath, up.remote, up.branch); err != nil {
				return "", err
			}
		}
	}

	if hasUncommittedChanges(repoPath) {
		message := "WIP: Committing changes before rebase"
		if commitMessage != nil {
			message = *commitMessage
		}
		r, err := runGit(repoPath, "add", "-A")
		if err != nil {
			return "", fmt.Errorf("Failed to stage changes: %v", err)
		}
		if !r.ok {
			return "", fmt.Errorf("Failed to stage changes: %s", r.stderr)
		}
		r, err = runGit(repoPath, "commit", "-m", message)
		if err != nil {
			return "", fmt.Errorf("Failed to commit changes: %v", err)
		}
		if !r.ok && !strings.Contains(r.stderr, "nothing to commit") {
			return "", fmt.Errorf("Failed to commit changes: %s", r.stderr)
		}
	}

	r, err := runGit(repoPath, "fetch", remote, baseBranch)
	if err != nil {
		return "", fmt.Errorf("Failed to fetch from %s: %v", remote, err)
	}
	if !r.ok {
		return "", fmt.Errorf("Failed to fetch from %s: %s", remote, r.stderr)
	}

	r, err = runGit(repoPath, "rebase", qualifiedBase)
	if err != nil {
		return "", fmt.Errorf("Failed to rebase: %v", err)
	}
	if !r.ok {
		_, _ = runGit(repoPath, "rebase", "--abort")
		return "", fmt.Errorf("Rebase failed (conflicts likely). Rebase has been aborted.\n%s", r.stderr)
	}

	r, err = runGit(repoPath, "push", lease)
	if err != nil {
		return "", fmt.Errorf("Failed to push: %v", err)
	}
	if !r.ok {
		if !pmPushNeedsUpstreamRetry(r.stderr) {
			return "", fmt.Errorf("Failed to push: %s", r.stderr)
		}
		r, err = runGit(repoPath, "push", "-u", "origin", "HEAD")
		if err != nil {
			return "", fmt.Errorf("Failed to push: %v", err)
		}
		if !r.ok {
			return "", fmt.Errorf("Failed to push: %s", r.stderr)
		}
	}
	return "Rebase completed successfully", nil
}

// pmPushNeedsUpstreamRetry: the branch has no upstream, or its upstream has a
// different name (worktrees created from origin/main).
func pmPushNeedsUpstreamRetry(stderr string) bool {
	return strings.Contains(stderr, "has no upstream branch") ||
		strings.Contains(stderr, "upstream branch of your current branch does not match") ||
		strings.Contains(stderr, "push.default is set to simple")
}

// pmFindWorktreeByPath finds the worktree stored at exactly path, and the
// branch a PR or review targets: its base branch, else the project default.
func pmFindWorktreeByPath(rt *core.Runtime, path string) (*Worktree, string, error) {
	data, err := LoadProjectsData(rt)
	if err != nil {
		return nil, "", err
	}
	var worktree *Worktree
	for i := range data.Worktrees {
		if data.Worktrees[i].Path == path {
			worktree = &data.Worktrees[i]
			break
		}
	}
	if worktree == nil {
		return nil, "", fmt.Errorf("Worktree not found: %s", path)
	}
	project := data.FindProject(worktree.ProjectID)
	if project == nil {
		return nil, "", errProjectNotFound(worktree.ProjectID)
	}
	target := project.DefaultBranch
	if worktree.BaseBranch != nil && strings.TrimSpace(*worktree.BaseBranch) != "" {
		target = *worktree.BaseBranch
	}
	return worktree, target, nil
}

// getPRPrompt is the prompt that tells the agent to commit, push and open a PR.
func getPRPrompt(_ context.Context, rt *core.Runtime, a worktreePathArgs) (string, error) {
	worktree, target, err := pmFindWorktreeByPath(rt, a.WorktreePath)
	if err != nil {
		return "", err
	}
	status, err := runGit(a.WorktreePath, "status", "--porcelain")
	if err != nil {
		return "", fmt.Errorf("Failed to get git status: %v", err)
	}
	uncommitted := 0
	for _, line := range gsLines(status.stdout) {
		if line != "" {
			uncommitted++
		}
	}
	branch, err := currentBranch(a.WorktreePath)
	if err != nil {
		return "", err
	}
	upstream := "none"
	if gitSucceeds(a.WorktreePath, "rev-parse", "--abbrev-ref", "@{upstream}") {
		upstream = "exists"
	}

	prompt := fmt.Sprintf(pmPRPromptFormat, worktree.ID, uncommitted, branch, target, upstream, branch, target, target)
	if template, ok := pmReadUTF8(filepath.Join(a.WorktreePath, ".github", "pull_request_template.md")); ok {
		prompt += fmt.Sprintf(pmPRTemplateSectionFormat, template)
	}
	return prompt, nil
}

// ReviewPromptResponse is the full review prompt: instructions, diff, commits.
type ReviewPromptResponse struct {
	Prompt string `json:"prompt"`
}

func getReviewPrompt(_ context.Context, rt *core.Runtime, a worktreePathArgs) (*ReviewPromptResponse, error) {
	_, target, err := pmFindWorktreeByPath(rt, a.WorktreePath)
	if err != nil {
		return nil, err
	}
	dir := a.WorktreePath
	branch, err := currentBranch(dir)
	if err != nil {
		return nil, err
	}

	diff, err := runGit(dir, "diff", "origin/"+target+"...HEAD")
	if err != nil {
		return nil, fmt.Errorf("Failed to run git diff: %v", err)
	}
	if !diff.ok {
		return nil, fmt.Errorf("Git diff failed: %s", diff.stderr)
	}
	log, err := runGit(dir, "log", "origin/"+target+"..HEAD", "--pretty=format:%h %s")
	if err != nil {
		return nil, fmt.Errorf("Failed to run git log: %v", err)
	}
	if !log.ok {
		return nil, fmt.Errorf("Git log failed: %s", log.stderr)
	}
	// core.quotePath=false: raw UTF-8 paths for non-ASCII names (#631).
	uncommitted, err := runGit(dir, "-c", "core.quotePath=false", "diff", "HEAD")
	if err != nil {
		return nil, fmt.Errorf("Failed to run git diff HEAD: %v", err)
	}
	uncommittedDiff := ""
	if uncommitted.ok {
		uncommittedDiff = uncommitted.stdout
	}
	untracked, err := runGit(dir, "-c", "core.quotePath=false", "ls-files", "--others", "--exclude-standard")
	if err != nil {
		return nil, fmt.Errorf("Failed to list untracked files: %v", err)
	}
	var untrackedFiles []string
	if untracked.ok {
		untrackedFiles = gsLines(untracked.stdout)
	}

	var untrackedContent strings.Builder
	for _, file := range untrackedFiles {
		path := filepath.Join(dir, file)
		if info, err := os.Stat(path); err == nil && info.Size() > 100_000 {
			fmt.Fprintf(&untrackedContent, "\n--- New file: %s (skipped: file too large)\n", file)
			continue
		}
		if content, ok := pmReadUTF8(path); ok {
			fmt.Fprintf(&untrackedContent, "\n--- New file: %s\n%s\n", file, content)
		} else {
			fmt.Fprintf(&untrackedContent, "\n--- New file: %s (binary or unreadable)\n", file)
		}
	}

	blank := func(s string) bool { return strings.TrimSpace(s) == "" }
	newFiles := untrackedContent.String()
	if blank(diff.stdout) && blank(log.stdout) && blank(uncommittedDiff) && blank(newFiles) {
		return nil, errors.New("No changes to review. The branch is identical to the target branch and there are no uncommitted changes.")
	}

	var uncommittedSection strings.Builder
	if !blank(uncommittedDiff) || !blank(newFiles) {
		uncommittedSection.WriteString("\n## Uncommitted Changes\n\n")
		if !blank(uncommittedDiff) {
			uncommittedSection.WriteString("### Modified Files\n\n```diff\n" + uncommittedDiff + "\n```\n")
		}
		if !blank(newFiles) {
			uncommittedSection.WriteString("\n### New Untracked Files\n\n```\n" + newFiles + "\n```\n")
		}
	}
	commitSection := ""
	if !blank(log.stdout) {
		commitSection = "## Commit History\n\n" + log.stdout + "\n"
	}
	diffSection := ""
	if !blank(diff.stdout) {
		diffSection = "## Full Diff\n\n```diff\n" + diff.stdout + "\n```\n"
	}

	prompt := strings.NewReplacer(
		"{current_branch}", branch,
		"{target_branch}", target,
		"{uncommitted_section}", uncommittedSection.String(),
		"{commit_section}", commitSection,
		"{diff_section}", diffSection,
	).Replace(pmReviewPromptTemplate)
	return &ReviewPromptResponse{Prompt: prompt}, nil
}

// pmReadUTF8 reads a file as text; it fails on invalid UTF-8.
func pmReadUTF8(path string) (string, bool) {
	b, err := os.ReadFile(path)
	if err != nil || !utf8.Valid(b) {
		return "", false
	}
	return string(b), true
}

// Prompt templates of get_pr_prompt and get_review_prompt.

// pmPRPromptFormat takes, in order: worktree id, uncommitted count, current
// branch, target branch, upstream ("exists"/"none"), current branch, target
// branch, target branch.
const pmPRPromptFormat = "The user likes the state of the code and wants to open a PR.\n\n## Context\n- Worktree ID: %v\n- Uncommitted changes: %v\n- Current branch: %v\n- Target branch: origin/%v\n- Upstream: %v\n\n## Instructions\n\nFollow these **exact steps** in order. Do NOT ask any questions - just execute each step:\n\n1. If there are uncommitted changes, stage ALL changes with `git add -A` and commit with a proper Conventional Commits message\n2. Push the branch to remote (use `git push -u origin %v` if no upstream exists, otherwise `git push`)\n3. Review the diff with `git diff origin/%v...HEAD`\n4. Create the PR with `gh pr create --base %v` - keep the title under 80 characters and the description concise\n5. After the PR is created, output the PR info in this EXACT format on its own line:\n   `PR_CREATED: #<number> <url>`\n   For example: `PR_CREATED: #123 https://github.com/owner/repo/pull/123`\n\nIf any step fails, ask the user for help."

// pmPRTemplateSectionFormat takes the PR template.
const pmPRTemplateSectionFormat = "\n\n## PR Description Template\n\nThis workspace has a PR template, which is provided below. Use it for writing the PR description, filling it in based on the changes made.\n\n```markdown\n%s\n```"

// pmReviewPromptTemplate has {current_branch}, {target_branch},
// {uncommitted_section}, {commit_section} and {diff_section} placeholders.
const pmReviewPromptTemplate = "# Code Review: {current_branch}\n\nTarget branch: origin/{target_branch}\n\n## Code Review Instructions\n\nYou are performing a code review on the changes in the current branch.\n\nCRITICAL: EVERYTHING YOU NEED IS ALREADY PROVIDED. The complete git diff, full commit history, and any uncommitted changes are included below.\n\nDO NOT run git diff, git log, git status, or ANY other git commands. All the information you need to perform this review is already here.\n\nWhen reviewing the diff:\n\n- Security & supply-chain risks:\n  - Malicious or obfuscated code (eval, encoded strings, hidden network calls, data exfiltration)\n  - Suspicious dependency additions or version changes (typosquatting, hijacked packages)\n  - Hardcoded secrets, tokens, API keys, or credentials\n  - Backdoors, reverse shells, or unauthorized remote access\n  - Unsafe deserialization, command injection, SQL injection, XSS\n  - Weakened auth/permissions (removed checks, broadened access, disabled validation)\n  - Suspicious file system or environment variable access\n- Focus on logic and correctness - Check for bugs, edge cases, and potential issues.\n- Consider readability - Is the code clear and maintainable? Does it follow best practices in this repository?\n- Evaluate performance - Are there obvious performance concerns or optimizations that could be made?\n- Assess test coverage - Does the repository have testing patterns? If so, are there adequate tests for these changes?\n- Ask clarifying questions - Ask the user for clarification if you are unsure about the changes or need more context.\n- Don't be overly pedantic - Nitpicks are fine, but only if they are relevant issues within reason.\n\n## Output Format\n\nStart with a brief summary (2-3 sentences) of the overall code quality.\n\nThen output each finding in the following EXACT machine-parseable format:\n\n<<<FINDING>>>\nseverity: error | warning | info\nfile: <relative file path>\nline: <line number or range, e.g., \"42\" or \"42-45\">\ntitle: <short title, max 80 chars>\ndescription: <detailed explanation of the issue>\ncode: <the problematic code snippet>\nsuggestions:\n- Option label: suggested fix or code\n- Another option: alternative approach\n<<<END_FINDING>>>\n\nIMPORTANT: The suggestions field supports multiple options. If there are multiple valid ways to fix an issue, list them all as separate options with descriptive labels. The user will be able to choose which approach to implement. For simple fixes with only one obvious solution, just provide a single option.\n\nExample with multiple suggestions:\nsuggestions:\n- Add null check: if (value != null) { doSomething(value) }\n- Use optional chaining: value?.doSomething()\n- Provide default: const safeValue = value ?? defaultValue\n\nExample with single suggestion:\nsuggestions:\n- Fix typo: rename 'recieve' to 'receive'\n\nSeverity levels:\n- `error`: Bugs, security issues, logic errors that will cause problems\n- `warning`: Code smells, potential issues, suboptimal patterns\n- `info`: Style suggestions, minor improvements, nitpicks\n\nIf no issues are found, output:\n\n<<<NO_FINDINGS>>>\nThe code meets best practices and no issues were identified.\n<<<END_NO_FINDINGS>>>\n\n---\n{uncommitted_section}{commit_section}{diff_section}"
