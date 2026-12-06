package github

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/projects"
)

// Context files for issues and PRs: git-context/{repoKey}-issue-{n}.md and
// git-context/{repoKey}-pr-{n}.md, shared by every session that references them.

func contextFile(rt *core.Runtime, name string) string { return filepath.Join(ContextsDir(rt), name) }

func issueFileName(repoKey string, n uint32) string { return fmt.Sprintf("%s-issue-%d.md", repoKey, n) }
func prFileName(repoKey string, n uint32) string    { return fmt.Sprintf("%s-pr-%d.md", repoKey, n) }
func securityFileName(repoKey string, n uint32) string {
	return fmt.Sprintf("%s-security-%d.md", repoKey, n)
}
func advisoryFileName(repoKey, ghsaID string) string {
	return fmt.Sprintf("%s-advisory-%s.md", repoKey, ghsaID)
}
func discussionFileName(repoKey string, n uint32) string {
	return fmt.Sprintf("%s-discussion-%d.md", repoKey, n)
}

// writeContextFile writes a context file, creating git-context first.
func writeContextFile(rt *core.Runtime, name, content, what string) error {
	if err := os.MkdirAll(ContextsDir(rt), 0o755); err != nil {
		return fmt.Errorf("Failed to create git-context directory: %v", err)
	}
	if err := os.WriteFile(contextFile(rt, name), []byte(content), 0o644); err != nil {
		return fmt.Errorf("Failed to write %s context file: %v", what, err)
	}
	return nil
}

// removeContextFile deletes a context file when it exists.
func removeContextFile(rt *core.Runtime, name, what string) error {
	path := contextFile(rt, name)
	if _, err := os.Stat(path); err != nil {
		return nil
	}
	if err := os.Remove(path); err != nil {
		return fmt.Errorf("Failed to remove %s context file: %v", what, err)
	}
	return nil
}

// rustLines is Rust's str::lines: split on \n, drop a trailing \r, and no
// empty last line after a final newline.
func rustLines(s string) []string {
	s = strings.TrimSuffix(s, "\n")
	if s == "" {
		return nil
	}
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimSuffix(l, "\r")
	}
	return lines
}

// titleFromFirstLine reads "<prefix>N: Title" from the first line.
func titleFromFirstLine(content, prefix string) (string, bool) {
	lines := rustLines(content)
	if len(lines) == 0 {
		return "", false
	}
	rest, ok := strings.CutPrefix(lines[0], prefix)
	if !ok {
		return "", false
	}
	_, title, ok := strings.Cut(rest, ": ")
	return title, ok
}

// AttachIssueContextForSession writes an already-fetched issue to its
// context file and references it from sessionID.
func AttachIssueContextForSession(rt *core.Runtime, sessionID, projectPath string, ctx IssueContext) (LoadedIssueContext, error) {
	id, err := RepoIdentifierFor(projectPath)
	if err != nil {
		return LoadedIssueContext{}, err
	}
	repoKey := id.Key()
	if err := writeContextFile(rt, issueFileName(repoKey, ctx.Number), FormatIssueContextMarkdown(ctx), "issue"); err != nil {
		return LoadedIssueContext{}, err
	}
	if err := AddReference(rt, RefIssues, NumberedKey(repoKey, ctx.Number), sessionID); err != nil {
		return LoadedIssueContext{}, err
	}
	return LoadedIssueContext{Number: ctx.Number, Title: ctx.Title, CommentCount: len(ctx.Comments), RepoOwner: id.Owner, RepoName: id.Repo}, nil
}

// LoadIssueContext fetches an issue and saves it as a context of sessionID.
func LoadIssueContext(rt *core.Runtime, sessionID string, number uint32, projectPath string) (LoadedIssueContext, error) {
	issue, err := GetIssue(rt, projectPath, number, "")
	if err != nil {
		return LoadedIssueContext{}, err
	}
	return AttachIssueContextForSession(rt, sessionID, projectPath, IssueContext{
		Number: issue.Number, Title: issue.Title, Body: issue.Body, Comments: issue.Comments,
	})
}

// AttachLoadedContextToSession scopes an already-saved issue ("issue") or PR
// ("pr") context to one session, without fetching from GitHub.
func AttachLoadedContextToSession(rt *core.Runtime, sessionID, kind string, number uint32, projectPath string) error {
	id, err := RepoIdentifierFor(projectPath)
	if err != nil {
		return err
	}
	switch kind {
	case "issue":
		return AddReference(rt, RefIssues, NumberedKey(id.Key(), number), sessionID)
	case "pr":
		return AddReference(rt, RefPRs, NumberedKey(id.Key(), number), sessionID)
	}
	return fmt.Errorf("Unsupported context kind: %s", kind)
}

// effectiveRefs: the preferred refs with a worktree, else the session's own.
func effectiveRefs(rt *core.Runtime, kind RefKind, sessionID string, worktreeID *string) ([]string, error) {
	if worktreeID != nil {
		return PreferredRefs(rt, kind, sessionID, *worktreeID), nil
	}
	return SessionRefs(rt, kind, sessionID)
}

// ListLoadedIssueContexts lists the issue contexts a session sees, by number.
func ListLoadedIssueContexts(rt *core.Runtime, sessionID string, worktreeID *string) ([]LoadedIssueContext, error) {
	keys, err := effectiveRefs(rt, RefIssues, sessionID, worktreeID)
	if err != nil {
		return nil, err
	}
	contexts := []LoadedIssueContext{}
	for _, key := range keys {
		owner, repo, number, ok := parseContextKey(key)
		if !ok {
			continue
		}
		content, err := os.ReadFile(contextFile(rt, issueFileName(owner+"-"+repo, number)))
		if err != nil {
			continue
		}
		title, ok := titleFromFirstLine(string(content), "# GitHub Issue #")
		if !ok {
			title = fmt.Sprintf("Issue #%d", number)
		}
		contexts = append(contexts, LoadedIssueContext{
			Number: number, Title: title, CommentCount: strings.Count(string(content), "### @"), RepoOwner: owner, RepoName: repo,
		})
	}
	sort.SliceStable(contexts, func(i, j int) bool { return contexts[i].Number < contexts[j].Number })
	return contexts, nil
}

// RemoveIssueContext drops a session's issue context, deleting the file when
// no session uses it any more. A session-level attachment never removes the
// worktree's fallback reference.
func RemoveIssueContext(rt *core.Runtime, sessionID string, worktreeID *string, number uint32, projectPath string) error {
	id, err := RepoIdentifierFor(projectPath)
	if err != nil {
		return err
	}
	repoKey := id.Key()
	key := NumberedKey(repoKey, number)
	sessionKeys, err := SessionRefs(rt, RefIssues, sessionID)
	if err != nil {
		return err
	}
	orphaned, err := RemoveReference(rt, RefIssues, key, sessionID)
	if err != nil {
		return err
	}
	if !slices.Contains(sessionKeys, key) && worktreeID != nil && *worktreeID != sessionID {
		if orphaned, err = RemoveReference(rt, RefIssues, key, *worktreeID); err != nil {
			return err
		}
	}
	if orphaned {
		return removeContextFile(rt, issueFileName(repoKey, number), "issue")
	}
	return nil
}

// LoadPRContext fetches a PR with its diff and saves it as a context of sessionID.
func LoadPRContext(rt *core.Runtime, sessionID string, number uint32, projectPath string) (LoadedPullRequestContext, error) {
	id, err := RepoIdentifierFor(projectPath)
	if err != nil {
		return LoadedPullRequestContext{}, err
	}
	repoKey := id.Key()
	pr, err := GetPR(rt, projectPath, number, "")
	if err != nil {
		return LoadedPullRequestContext{}, err
	}
	ctx := PullRequestContext{
		Number: pr.Number, Title: pr.Title, Body: pr.Body, HeadRefName: pr.HeadRefName, BaseRefName: pr.BaseRefName,
		Comments: pr.Comments, Reviews: pr.Reviews,
	}
	if diff, err := GetPRDiff(rt, projectPath, number, ""); err == nil {
		ctx.Diff = &diff
	}
	if err := writeContextFile(rt, prFileName(repoKey, number), FormatPRContextMarkdown(ctx), "PR"); err != nil {
		return LoadedPullRequestContext{}, err
	}
	if err := AddReference(rt, RefPRs, NumberedKey(repoKey, number), sessionID); err != nil {
		return LoadedPullRequestContext{}, err
	}
	return LoadedPullRequestContext{
		Number: pr.Number, Title: pr.Title, CommentCount: len(ctx.Comments), ReviewCount: len(pr.Reviews),
		RepoOwner: id.Owner, RepoName: id.Repo,
	}, nil
}

// countPRSections counts "### @" headers in the Comments section and in the
// Reviews section (which ends where Comments starts).
func countPRSections(content string) (comments, reviews int) {
	if i := strings.Index(content, "## Comments"); i >= 0 {
		comments = strings.Count(content[i:], "### @")
	}
	if i := strings.Index(content, "## Reviews"); i >= 0 {
		section := content[i:]
		if end := strings.Index(section, "## Comments"); end >= 0 {
			section = section[:end]
		}
		reviews = strings.Count(section, "### @")
	}
	return comments, reviews
}

// ListLoadedPRContexts lists the PR contexts a session sees, by number.
func ListLoadedPRContexts(rt *core.Runtime, sessionID string, worktreeID *string) ([]LoadedPullRequestContext, error) {
	keys, err := effectiveRefs(rt, RefPRs, sessionID, worktreeID)
	if err != nil {
		return nil, err
	}
	contexts := []LoadedPullRequestContext{}
	for _, key := range keys {
		owner, repo, number, ok := parseContextKey(key)
		if !ok {
			continue
		}
		content, err := os.ReadFile(contextFile(rt, prFileName(owner+"-"+repo, number)))
		if err != nil {
			continue
		}
		title, ok := titleFromFirstLine(string(content), "# GitHub Pull Request #")
		if !ok {
			title = fmt.Sprintf("PR #%d", number)
		}
		comments, reviews := countPRSections(string(content))
		contexts = append(contexts, LoadedPullRequestContext{
			Number: number, Title: title, CommentCount: comments, ReviewCount: reviews, RepoOwner: owner, RepoName: repo,
		})
	}
	sort.SliceStable(contexts, func(i, j int) bool { return contexts[i].Number < contexts[j].Number })
	return contexts, nil
}

// RemovePRContext drops a session's PR context, deleting the file when no
// session uses it any more.
func RemovePRContext(rt *core.Runtime, sessionID string, number uint32, projectPath string) error {
	return removeNumberedContext(rt, RefPRs, sessionID, number, projectPath, prFileName, "PR")
}

func removeNumberedContext(rt *core.Runtime, kind RefKind, sessionID string, number uint32, projectPath string, fileName func(string, uint32) string, what string) error {
	id, err := RepoIdentifierFor(projectPath)
	if err != nil {
		return err
	}
	orphaned, err := RemoveReference(rt, kind, NumberedKey(id.Key(), number), sessionID)
	if err != nil {
		return err
	}
	if orphaned {
		return removeContextFile(rt, fileName(id.Key(), number), what)
	}
	return nil
}

// readLoadedContext returns a context file's content after checking that
// the session sees expectedKey.
func readLoadedContext(rt *core.Runtime, keys []string, expectedKey, name, notLoaded, notFound, what string) (string, error) {
	if !slices.Contains(keys, expectedKey) {
		return "", errors.New(notLoaded)
	}
	path := contextFile(rt, name)
	if _, err := os.Stat(path); err != nil {
		return "", errors.New(notFound)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("Failed to read %s context file: %v", what, err)
	}
	return string(content), nil
}

// IssueContextContent returns a loaded issue context file.
func IssueContextContent(rt *core.Runtime, sessionID string, worktreeID *string, number uint32, projectPath string) (string, error) {
	id, err := RepoIdentifierFor(projectPath)
	if err != nil {
		return "", err
	}
	keys, err := effectiveRefs(rt, RefIssues, sessionID, worktreeID)
	if err != nil {
		return "", err
	}
	return readLoadedContext(rt, keys, NumberedKey(id.Key(), number), issueFileName(id.Key(), number),
		fmt.Sprintf("Session does not have issue #%d loaded", number),
		fmt.Sprintf("Issue context file not found for issue #%d", number), "issue")
}

// PRContextContent returns a loaded PR context file.
func PRContextContent(rt *core.Runtime, sessionID string, worktreeID *string, number uint32, projectPath string) (string, error) {
	id, err := RepoIdentifierFor(projectPath)
	if err != nil {
		return "", err
	}
	keys, err := effectiveRefs(rt, RefPRs, sessionID, worktreeID)
	if err != nil {
		return "", err
	}
	return readLoadedContext(rt, keys, NumberedKey(id.Key(), number), prFileName(id.Key(), number),
		fmt.Sprintf("Session does not have PR #%d loaded", number),
		fmt.Sprintf("PR context file not found for PR #%d", number), "PR")
}

// SessionContextNumbers returns the issue, PR and security alert numbers a
// session sees (Rust get_session_context_numbers).
func SessionContextNumbers(rt *core.Runtime, sessionID, worktreeID string) (issues, prs, security []uint32, err error) {
	securityKeys, err := CombinedRefs(rt, RefSecurity, sessionID, worktreeID)
	if err != nil {
		return nil, nil, nil, err
	}
	numbers := func(keys []string) []uint32 {
		out := []uint32{}
		for _, key := range keys {
			if n, ok := numberFromRefKey(key); ok {
				out = append(out, n)
			}
		}
		return out
	}
	return numbers(PreferredRefs(rt, RefIssues, sessionID, worktreeID)),
		numbers(PreferredRefs(rt, RefPRs, sessionID, worktreeID)),
		numbers(securityKeys), nil
}

// SessionContextContent concatenates every GitHub context file a session
// sees (issues, PRs, security alerts, advisories, discussions), or "".
func SessionContextContent(rt *core.Runtime, sessionID, worktreeID, projectPath string) (string, error) {
	id, err := RepoIdentifierFor(projectPath)
	if err != nil {
		return "", err
	}
	repoKey := id.Key()
	issueKeys := PreferredRefs(rt, RefIssues, sessionID, worktreeID)
	prKeys := PreferredRefs(rt, RefPRs, sessionID, worktreeID)
	securityKeys, err := CombinedRefs(rt, RefSecurity, sessionID, worktreeID)
	if err != nil {
		return "", err
	}
	advisoryKeys, err := CombinedRefs(rt, RefAdvisories, sessionID, worktreeID)
	if err != nil {
		return "", err
	}
	discussionKeys := combinedDiscussionRefs(rt, sessionID, worktreeID)

	var parts []string
	add := func(name, heading string) {
		if content, err := os.ReadFile(contextFile(rt, name)); err == nil {
			parts = append(parts, heading+"\n\n"+string(content))
		}
	}
	for _, key := range issueKeys {
		if n, ok := numberFromRefKey(key); ok {
			add(issueFileName(repoKey, n), fmt.Sprintf("### Issue #%d", n))
		}
	}
	for _, key := range prKeys {
		if n, ok := numberFromRefKey(key); ok {
			add(prFileName(repoKey, n), fmt.Sprintf("### PR #%d", n))
		}
	}
	for _, key := range securityKeys {
		if n, ok := numberFromRefKey(key); ok {
			add(securityFileName(repoKey, n), fmt.Sprintf("### Security Alert #%d", n))
		}
	}
	for _, key := range advisoryKeys {
		if owner, repo, ghsaID, ok := parseAdvisoryContextKey(key); ok {
			add(advisoryFileName(owner+"-"+repo, ghsaID), "### Advisory "+ghsaID)
		}
	}
	for _, key := range discussionKeys {
		i := strings.LastIndex(key, "-")
		if i < 0 || key[:i] != repoKey {
			continue
		}
		number := key[i+1:]
		add(fmt.Sprintf("%s-discussion-%s.md", repoKey, number), "### Discussion #"+number)
	}
	return strings.Join(parts, "\n\n"), nil
}

// GetContextLinkUsage lists which sessions and worktrees use each context
// item of a project. projectPath selects the GitHub items; projectID the
// Linear items.
func GetContextLinkUsage(rt *core.Runtime, projectPath, projectID *string) (ContextLinkUsage, error) {
	refs, err := LoadContextReferences(rt)
	if err != nil {
		return ContextLinkUsage{}, err
	}
	var repoKey, linearName *string
	if projectPath != nil {
		if id, err := RepoIdentifierFor(*projectPath); err == nil {
			key := id.Key()
			repoKey = &key
		}
	}
	if projectID != nil {
		data, err := projects.LoadProjectsData(rt)
		if err != nil {
			return ContextLinkUsage{}, err
		}
		if p := data.FindProject(*projectID); p != nil {
			linearName = &p.Name
		}
	}
	return collectContextLinkUsage(refs, repoKey, linearName), nil
}
