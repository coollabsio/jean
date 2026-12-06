package aiops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/preferences"
	"github.com/coollabsio/jean/internal/projects"
)

// AI-Powered Commit Creation section of projects/commands.rs.

func init() {
	core.CommandRequired("create_commit_with_ai", []string{"worktree_path"}, createCommitWithAICmd)
	projects.GenerateMergeCommitMessage = generateMergeCommitMessage
}

const commitMessageSchema = `{"type":"object","properties":{"message":{"type":"string","description":"Commit message using Conventional Commits format. First line: type(scope): description (max 72 chars). Types: feat, fix, docs, style, refactor, perf, test, chore, ci. Followed by blank line and optional body explaining what and why."}},"required":["message"],"additionalProperties":false}`

const commitMessagePrompt = `Generate a conventional commit message for these staged changes.

Rules:
- Output only the commit message text.
- Describe the actual staged code changes only.
- Base the subject on the staged diff and file summary, not on recent commits, repository instructions, agent skills, or this prompt.
- Do not describe prompt text, commit-message guidance, instructions, inspection, skills, or the act of generating a commit message.
- Avoid vague/meta subjects like "update files", "inspect changes", "inspect staged changes", "inspect commit-message skill", "generate commit message", "adjust code", or "misc changes".
- Use a specific Conventional Commits subject: type(optional-scope): concrete behavior changed.
- First line must be 72 characters or fewer.
- If prompt/config files changed, name the user-facing behavior affected, not "guidance" or "prompt".
- Do not add Co-Authored-By trailers, "Generated with" lines, or any other AI/tool attribution.

Files changed:
{diff_stat}

Git status:
{status}

Staged diff:
{diff}

Recent commits (style reference only — do not summarize these commits):
{recent_commits}`

// CreateCommitResponse is the result of create_commit_with_ai.
type CreateCommitResponse struct {
	CommitHash           string `json:"commit_hash"`
	Message              string `json:"message"`
	Pushed               bool   `json:"pushed"`
	PushFellBack         bool   `json:"push_fell_back"`
	PushPermissionDenied bool   `json:"push_permission_denied"`
}

// replaceAll applies Rust's chained `.replace(from, to)` calls in order.
func replaceAll(s string, pairs ...string) string {
	for i := 0; i+1 < len(pairs); i += 2 {
		s = strings.ReplaceAll(s, pairs[i], pairs[i+1])
	}
	return s
}

// buildCommitPrompt fills a commit-message template.
func buildCommitPrompt(template, diffStat, status, diff, recentCommits string) string {
	return replaceAll(template,
		"{diff_stat}", diffStat, "{status}", status, "{diff}", diff,
		"{recent_commits}", recentCommits, "{remote_info}", "")
}

// rustLines splits like Rust's str::lines: on "\n", dropping one trailing
// empty line and a "\r" before each "\n".
func rustLines(s string) []string {
	if s == "" {
		return nil
	}
	lines := strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	for i, l := range lines {
		lines[i] = strings.TrimSuffix(l, "\r")
	}
	return lines
}

func commitMessageSubject(message string) string {
	lines := rustLines(message)
	if len(lines) == 0 {
		return ""
	}
	return strings.TrimSpace(lines[0])
}

func normalizeCommitSubjectForMetaChecks(subject string) string {
	lowered := strings.Map(func(r rune) rune {
		if r == '-' || r == '_' {
			return ' '
		}
		return r
	}, strings.ToLower(subject))
	return strings.Join(strings.Fields(lowered), " ")
}

var conventionalCommitRE = regexp.MustCompile(`^[a-z][a-z0-9-]*(\([a-z0-9._-]+\))?!?: .+`)

const errMetaCommit = "commit message is meta/generic instead of describing staged changes"

// validateCommitMessage rejects subjects that are not specific Conventional
// Commits. Rust: validate_commit_message.
func validateCommitMessage(message string) error {
	subject := commitMessageSubject(message)
	if subject == "" {
		return errors.New("commit message subject is empty")
	}
	if utf8.RuneCountInString(subject) > 72 {
		return errors.New("commit message subject exceeds 72 characters")
	}
	if !conventionalCommitRE.MatchString(subject) {
		return errors.New("commit message must use Conventional Commits format")
	}
	normalized := normalizeCommitSubjectForMetaChecks(subject)
	description := normalized
	if _, after, ok := strings.Cut(normalized, ": "); ok {
		description = after
	}
	containsAny := func(s string, terms ...string) bool {
		for _, t := range terms {
			if strings.Contains(s, t) {
				return true
			}
		}
		return false
	}
	if containsAny(normalized,
		"commit message guidance", "commit guidance", "message guidance", "commit message prompt",
		"commit message skill", "prompt instructions", "inspect commit message", "inspect staged changes",
		"staged changes for commit message", "generate commit message") ||
		containsAny(normalized, "guidance", "prompt", "instructions") {
		return errors.New(errMetaCommit)
	}
	startsWithMetaAction := false
	for _, action := range []string{"inspect", "review", "summarize", "describe", "generate"} {
		if strings.HasPrefix(description, action) {
			startsWithMetaAction = true
		}
	}
	if startsWithMetaAction && containsAny(description, "commit message", "staged changes", "diff", "prompt", "skill") {
		return errors.New(errMetaCommit)
	}
	switch strings.TrimSpace(strings.ToLower(subject)) {
	case "chore: update files", "chore: update changes", "chore: inspect changes", "chore: adjust files",
		"chore: misc changes", "fix: update files", "fix: update changes", "refactor: update files":
		return errors.New("commit message is too generic for the staged changes")
	}
	return nil
}

func buildCommitRetryPrompt(originalPrompt, reason string) string {
	return "Previous generated commit message was rejected: " + reason + "\n\n" +
		"Generate a replacement commit message that describes the actual staged diff only. " +
		"Never mention commit-message guidance, prompts, instructions, or inspection unless those exact user-facing product concepts are the changed feature.\n\n" +
		originalPrompt
}

// stripCoAuthoredByTrailers drops Co-Authored-By lines: Jean commits never
// carry them.
func stripCoAuthoredByTrailers(message string) string {
	var kept []string
	for _, line := range rustLines(message) {
		if !strings.HasPrefix(strings.ToLower(strings.TrimLeftFunc(line, unicode.IsSpace)), "co-authored-by:") {
			kept = append(kept, line)
		}
	}
	return strings.TrimRightFunc(strings.Join(kept, "\n"), unicode.IsSpace)
}

// pickFallbackCommitMessage keeps a usable message when validation failed
// twice: the retry, else the first, else a default.
func pickFallbackCommitMessage(first, retry string) string {
	if commitMessageSubject(retry) != "" {
		return retry
	}
	if commitMessageSubject(first) != "" {
		return first
	}
	return "chore: commit staged changes"
}

// resolveCommitMessageModel keeps the requested model, except that Codex
// gets a Codex model: the requested one when it is one, else the selected
// Codex model, else the default.
func resolveCommitMessageModel(b model.Backend, requested string, prefs preferences.AppPreferences) string {
	if strings.TrimSpace(requested) == "" {
		requested = ""
	}
	if b != model.BackendCodex || (requested != "" && store.IsCodexModel(requested)) {
		if requested == "" {
			return "sonnet"
		}
		return requested
	}
	if store.IsCodexModel(prefs.SelectedCodexModel) {
		return prefs.SelectedCodexModel
	}
	return preferences.Default().SelectedCodexModel
}

// commitMessageRequest is one commit-message generation. "" means Rust's None.
type commitMessageRequest struct {
	prompt, model, customProfile, dir, worktreeID, magicBackend, effort string
}

// generateCommitMessage generates, validates and retries once; a message
// still invalid after the retry is used anyway. Rust: generate_commit_message.
func generateCommitMessage(ctx context.Context, rt *core.Runtime, req commitMessageRequest) (string, error) {
	first, err := generateCommitMessageOnce(ctx, rt, req, req.prompt)
	if err != nil {
		return "", err
	}
	message := first
	if reason := validateCommitMessage(first); reason != nil {
		log.Printf("Generated commit message rejected, retrying once: %s (%v)", commitMessageSubject(first), reason)
		retry, err := generateCommitMessageOnce(ctx, rt, req, buildCommitRetryPrompt(req.prompt, reason.Error()))
		if err != nil {
			return "", err
		}
		message = retry
		if second := validateCommitMessage(retry); second != nil {
			log.Printf("Commit message still invalid after retry (%v); committing it anyway: %s", second, commitMessageSubject(retry))
			message = pickFallbackCommitMessage(first, retry)
		}
	}
	return stripCoAuthoredByTrailers(message), nil
}

func generateCommitMessageOnce(ctx context.Context, rt *core.Runtime, req commitMessageRequest, prompt string) (string, error) {
	var worktreeID *string
	if req.worktreeID != "" {
		worktreeID = &req.worktreeID
	}
	b := backend.ResolveMagicPromptBackend(rt, req.magicBackend, worktreeID)
	text, err := runMagicJSON(ctx, rt, magicRequest{
		backend:       b,
		prompt:        prompt,
		model:         resolveCommitMessageModel(b, req.model, readPreferences(rt)),
		schema:        commitMessageSchema,
		dir:           req.dir,
		effort:        req.effort,
		customProfile: req.customProfile,
		claude:        backend.ClaudeOneShotOptions{Tools: noTools(), MaxTurns: 3},
	})
	if err != nil {
		return "", err
	}
	var parsed struct {
		Message *string `json:"message"`
	}
	err = json.Unmarshal([]byte(text), &parsed)
	if err == nil && parsed.Message == nil {
		err = errors.New("missing field `message`")
	}
	if err != nil {
		log.Printf("Failed to parse commit message JSON: %v, content: %s", err, text)
		return "", fmt.Errorf("Failed to parse commit message: %v", err)
	}
	return *parsed.Message, nil
}

// =============================================================================
// git helpers
// =============================================================================

// hasUnpushedCommits reports commits ahead of upstream; no upstream counts
// as unpushed (safe to attempt a push).
func hasUnpushedCommits(repo string) (bool, error) {
	r, err := runGit(repo, "rev-list", "--count", "@{u}..HEAD")
	if err != nil {
		return false, fmt.Errorf("Failed to check unpushed commits: %v", err)
	}
	if !r.ok {
		return true, nil
	}
	count, err := strconv.ParseUint(strings.TrimSpace(r.stdout), 10, 32)
	if err != nil {
		count = 1
	}
	return count > 0, nil
}

// gitStdout returns stdout whatever the exit status, like the Rust helpers
// that ignore it (get_git_status, get_staged_diff_stat, get_recent_commits).
func gitStdout(repo, failure string, args ...string) (string, error) {
	r, err := runGit(repo, args...)
	if err != nil {
		return "", fmt.Errorf("%s: %v", failure, err)
	}
	return r.stdout, nil
}

func getGitStatus(repo string) (string, error) {
	return gitStdout(repo, "Failed to get git status", "status", "--short")
}

func getStagedDiffStat(repo string) (string, error) {
	return gitStdout(repo, "Failed to get staged diff stat", "diff", "--cached", "--stat")
}

func getRecentCommits(repo string, count int) (string, error) {
	return gitStdout(repo, "Failed to get recent commits", "log", "--oneline", fmt.Sprintf("-%d", count))
}

const (
	diffMaxLinesPerFile = 50
	diffMaxChars        = 15_000
)

// getStagedDiff returns the staged diff, keeping each file's headers and at
// most diffMaxLinesPerFile hunk lines, and stopping at diffMaxChars.
func getStagedDiff(repo string) (string, error) {
	raw, err := gitStdout(repo, "Failed to get staged diff", "diff", "--cached")
	if err != nil {
		return "", err
	}
	return truncateStagedDiff(raw), nil
}

func truncateStagedDiff(raw string) string {
	if len(raw) <= diffMaxChars {
		return raw
	}
	var chunks []string
	last := 0
	for search := 0; ; {
		i := strings.Index(raw[search:], "\ndiff --git ")
		if i < 0 {
			break
		}
		i += search
		if last < i {
			chunks = append(chunks, raw[last:i])
		}
		last = i + 1
		search = i + 1
	}
	if last < len(raw) {
		chunks = append(chunks, raw[last:])
	}

	var result strings.Builder
	included := 0
	for _, chunk := range chunks {
		lines := rustLines(chunk)
		hunkStart := len(lines)
		for i, l := range lines {
			if strings.HasPrefix(l, "@@") {
				hunkStart = i
				break
			}
		}
		header, hunks := lines[:hunkStart], lines[hunkStart:]
		file := strings.Join(header, "\n")
		if len(hunks) > diffMaxLinesPerFile {
			file += "\n" + strings.Join(hunks[:diffMaxLinesPerFile], "\n") +
				fmt.Sprintf("\n[... %d more lines in this file]", len(hunks)-diffMaxLinesPerFile)
		} else if len(hunks) > 0 {
			file += "\n" + strings.Join(hunks, "\n")
		}
		if result.Len()+len(file) > diffMaxChars && included > 0 {
			fmt.Fprintf(&result, "\n[... %d more files omitted]", len(chunks)-included)
			break
		}
		if included > 0 {
			result.WriteByte('\n')
		}
		result.WriteString(file)
		included++
	}
	return result.String()
}

// addCommitPromptRule inserts rule into the prompt's "Rules:" list, or
// appends it.
func addCommitPromptRule(prompt, rule string) string {
	if i := strings.Index(prompt, "Rules:\n"); i >= 0 {
		at := i + len("Rules:\n")
		return prompt[:at] + "- " + rule + "\n" + prompt[at:]
	}
	return prompt + "\n\nAdditional rule:\n- " + rule
}

// stageSpecificFiles resets the index, then stages only files.
func stageSpecificFiles(repo string, files []string) error {
	r, err := runGit(repo, "reset", "HEAD")
	if err != nil {
		return fmt.Errorf("Failed to reset staging area: %v", err)
	}
	// "Failed to resolve 'HEAD'" happens before the first commit.
	if !r.ok && !strings.Contains(r.stderr, "Failed to resolve") {
		return fmt.Errorf("Failed to reset staging area: %s", r.stderr)
	}
	r, err = runGit(repo, append([]string{"add", "--"}, files...)...)
	if err != nil {
		return fmt.Errorf("Failed to stage files: %v", err)
	}
	if !r.ok {
		return fmt.Errorf("Failed to stage files: %s", r.stderr)
	}
	return nil
}

func stageAllChanges(repo string) error {
	r, err := runGit(repo, "add", "-A")
	if err != nil {
		return fmt.Errorf("Failed to stage changes: %v", err)
	}
	if !r.ok {
		return fmt.Errorf("Failed to stage changes: %s", r.stderr)
	}
	return nil
}

// createGitCommit commits the staged changes and returns HEAD.
func createGitCommit(repo, message string) (string, error) {
	r, err := runGit(repo, "commit", "-m", message)
	if err != nil {
		return "", fmt.Errorf("Failed to create commit: %v", err)
	}
	if !r.ok {
		return "", fmt.Errorf("Failed to commit: %s", r.stderr)
	}
	hash, err := runGit(repo, "rev-parse", "HEAD")
	if err != nil {
		return "", fmt.Errorf("Failed to get commit hash: %v", err)
	}
	return strings.TrimSpace(hash.stdout), nil
}

// validRemoteName rejects remote names git would read as options.
func validRemoteName(remote string) error {
	if strings.HasPrefix(remote, "-") {
		return fmt.Errorf("Invalid remote name: %s", remote)
	}
	return nil
}

func pushToRemote(repo, remote string) error {
	if remote == "" {
		remote = "origin"
	}
	if err := validRemoteName(remote); err != nil {
		return err
	}
	r, err := runGit(repo, "push", "-u", remote, "HEAD")
	if err != nil {
		return fmt.Errorf("Failed to push: %v", err)
	}
	if !r.ok {
		return fmt.Errorf("Failed to push: %s", r.stderr)
	}
	return nil
}

// pushForCommit pushes after a commit. With a PR number (ignored for base
// sessions) it runs the PR-aware git_push command (fork remotes,
// --force-with-lease, fallback); otherwise `git push -u <remote> HEAD`.
// It returns (fellBack, permissionDenied). Rust: push_for_commit.
func pushForCommit(ctx context.Context, rt *core.Runtime, repo, remote string, prNumber *uint32) (bool, bool, error) {
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		return false, false, err
	}
	effective := prNumber
	for i := range data.Worktrees {
		wt := &data.Worktrees[i]
		if wt.Path != repo {
			continue
		}
		if wt.SessionType == projects.SessionBase {
			effective = nil
			if clearInvalidBasePRLink(wt) {
				if err := projects.SaveProjectsData(rt, data); err != nil {
					return false, false, err
				}
				log.Printf("Removed invalid PR link from base session before commit push")
			}
		}
		break
	}
	if effective == nil {
		return false, false, pushToRemote(repo, remote)
	}
	// git::git_push_to_pr lives with git_push (projects-chatops). The
	// command runs the same PR-aware push for the same effective PR number.
	args, _ := json.Marshal(map[string]any{"worktreePath": repo, "prNumber": *effective})
	raw, err := core.Dispatch(ctx, rt, "git_push", args)
	if err != nil {
		return false, false, err
	}
	var resp struct {
		FellBack         bool `json:"fellBack"`
		PermissionDenied bool `json:"permissionDenied"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return false, false, err
	}
	return resp.FellBack, resp.PermissionDenied, nil
}

// clearInvalidBasePRLink drops a PR link from a base session (a base branch
// never has its own PR). Rust: clear_invalid_base_pr_link.
func clearInvalidBasePRLink(wt *projects.Worktree) bool {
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

// =============================================================================
// create_commit_with_ai
// =============================================================================

type commitArgs struct {
	WorktreePath      string   `json:"worktreePath"`
	CustomPrompt      *string  `json:"customPrompt"`
	Push              *bool    `json:"push"`
	Remote            *string  `json:"remote"`
	PRNumber          *uint32  `json:"prNumber"`
	Model             *string  `json:"model"`
	CustomProfileName *string  `json:"customProfileName"`
	ReasoningEffort   *string  `json:"reasoningEffort"`
	SpecificFiles     []string `json:"specificFiles"`
}

func createCommitWithAICmd(ctx context.Context, rt *core.Runtime, a commitArgs) (*CreateCommitResponse, error) {
	// Like Rust, the commit finishes when the client goes away.
	return createCommitWithAI(context.WithoutCancel(ctx), rt, a)
}

func createCommitWithAI(ctx context.Context, rt *core.Runtime, a commitArgs) (*CreateCommitResponse, error) {
	path := a.WorktreePath
	push := deref(a.Push)
	remote := deref(a.Remote)
	prefs := readPreferences(rt)
	var worktree *projects.Worktree
	if data, err := projects.LoadProjectsData(rt); err == nil {
		for i := range data.Worktrees {
			if data.Worktrees[i].Path == path {
				worktree = &data.Worktrees[i]
				break
			}
		}
	}

	status, err := getGitStatus(path)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(status) == "" {
		if !push {
			return nil, errors.New("No changes to commit")
		}
		unpushed, err := hasUnpushedCommits(path)
		if err != nil {
			return nil, err
		}
		if !unpushed {
			return nil, errors.New("Nothing to commit or push")
		}
		fellBack, denied, err := pushForCommit(ctx, rt, path, remote, a.PRNumber)
		if err != nil {
			return nil, err
		}
		return &CreateCommitResponse{Pushed: true, PushFellBack: fellBack, PushPermissionDenied: denied}, nil
	}

	if len(a.SpecificFiles) > 0 {
		err = stageSpecificFiles(path, a.SpecificFiles)
	} else {
		err = stageAllChanges(path)
	}
	if err != nil {
		return nil, err
	}
	diff, err := getStagedDiff(path)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(diff) == "" {
		return nil, errors.New("No staged changes to commit")
	}
	diffStat, err := getStagedDiffStat(path)
	if err != nil {
		return nil, err
	}
	recent, err := getRecentCommits(path, 5)
	if err != nil {
		return nil, err
	}

	template := commitMessagePrompt
	if a.CustomPrompt != nil && strings.TrimSpace(*a.CustomPrompt) != "" {
		template = *a.CustomPrompt
	}
	prompt := buildCommitPrompt(template, diffStat, status, diff, recent)
	if worktree != nil && worktree.IssueNumber != nil && prefs.CommitCloseIssue {
		n := *worktree.IssueNumber
		prompt = addCommitPromptRule(prompt, fmt.Sprintf("Add a \"Closes #%d\" footer line so the commit closes GitHub issue #%d.", n, n))
	}

	var worktreeID string
	if worktree != nil {
		worktreeID = worktree.ID
	}
	message, err := generateCommitMessage(ctx, rt, commitMessageRequest{
		prompt: prompt, model: deref(a.Model), customProfile: deref(a.CustomProfileName),
		dir: path, worktreeID: worktreeID, magicBackend: deref(prefs.MagicPromptBackends.CommitMessageBackend),
		effort: deref(a.ReasoningEffort),
	})
	if err != nil {
		return nil, err
	}
	hash, err := createGitCommit(path, message)
	if err != nil {
		return nil, err
	}
	resp := &CreateCommitResponse{CommitHash: hash, Message: message}
	if push {
		fellBack, denied, err := pushForCommit(ctx, rt, path, remote, a.PRNumber)
		if err != nil {
			return nil, err
		}
		resp.Pushed, resp.PushFellBack, resp.PushPermissionDenied = true, fellBack, denied
	}
	return resp, nil
}

// generateMergeCommitMessage is the AI message merge_worktree_to_base
// commits with before it merges (the changes are staged). It uses the
// commit-message backend and effort preferences.
func generateMergeCommitMessage(rt *core.Runtime, worktreePath, worktreeID string) (string, error) {
	status, _ := getGitStatus(worktreePath)
	diff, _ := getStagedDiff(worktreePath)
	diffStat, _ := getStagedDiffStat(worktreePath)
	recent, _ := getRecentCommits(worktreePath, 5)
	prefs := readPreferences(rt)
	return generateCommitMessage(context.Background(), rt, commitMessageRequest{
		prompt:       buildCommitPrompt(commitMessagePrompt, diffStat, status, diff, recent),
		dir:          worktreePath,
		worktreeID:   worktreeID,
		magicBackend: deref(prefs.MagicPromptBackends.CommitMessageBackend),
		effort:       deref(prefs.MagicPromptEfforts.CommitMessageEffort),
	})
}
