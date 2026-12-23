package chat

import (
	"github.com/coollabsio/jean/internal/platform"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/integrations/github"
	"github.com/coollabsio/jean/internal/integrations/orbit"
	"github.com/coollabsio/jean/internal/integrations/plane"
)

// Loaded context: the GitHub, Linear, Sentry, Plane and saved-context files a
// session (or its worktree) has attached. Some backends leave out Sentry
// (collectContextPaths withSentry).

const loadedContextIntro = "The following context has been loaded. You should be aware of this when working on this task.\n\n---\n\n"

// contextEntrySeparator follows every inlined context file.
const contextEntrySeparator = "\n\n---\n\n"

// collectContextPaths lists the existing context files of a session in this
// order: issues, PRs, security alerts, advisories, Linear, Sentry (only
// withSentry), discussions, Plane, saved contexts.
func collectContextPaths(rt *core.Runtime, sessionID, worktreeID string, withSentry bool) []string {
	dir := github.ContextsDir(rt)
	var paths []string
	add := func(name string) {
		path := filepath.Join(dir, name)
		if platform.Exists(path) {
			paths = append(paths, path)
		}
	}
	// Numbered keys are "{repo_key}-{number}".
	numbered := func(keys []string, kind string) {
		for _, key := range keys {
			if repoKey, number, ok := cutLast(key, "-"); ok {
				add(repoKey + "-" + kind + "-" + number + ".md")
			}
		}
	}
	numbered(github.PreferredRefs(rt, github.RefIssues, sessionID, worktreeID), "issue")
	numbered(github.PreferredRefs(rt, github.RefPRs, sessionID, worktreeID), "pr")
	numbered(mergedRefs(rt, github.RefSecurity, sessionID, worktreeID), "security")
	for _, key := range mergedRefs(rt, github.RefAdvisories, sessionID, worktreeID) {
		if repoKey, ghsaID, ok := strings.Cut(key, "::"); ok {
			add(repoKey + "-advisory-" + ghsaID + ".md")
		}
	}
	// Linear keys are "{project_name}-{TEAM}-{number}"; Linear identifiers
	// have exactly one dash, so the last two dashes split them.
	for _, key := range mergedRefs(rt, github.RefLinear, sessionID, worktreeID) {
		rest, number, ok := cutLast(key, "-")
		if !ok {
			continue
		}
		projectName, team, ok := cutLast(rest, "-")
		if !ok {
			continue
		}
		add(projectName + "-linear-" + strings.ToLower(team) + "-" + number + ".md")
	}
	if withSentry {
		for _, key := range mergedRefs(rt, github.RefSentry, sessionID, worktreeID) {
			if projectName, issueID, ok := strings.Cut(key, "::"); ok {
				add(projectName + "-sentry-" + issueID + ".md")
			}
		}
	}
	paths = append(paths, github.DiscussionContextPaths(rt, sessionID, worktreeID)...)
	paths = append(paths, plane.ContextPaths(rt, sessionID, worktreeID)...)
	paths = append(paths, orbit.ContextPaths(rt, sessionID, worktreeID)...)
	return append(paths, savedContextPaths(rt, sessionID)...)
}

// mergedRefs is the session's refs of kind followed by the worktree's that
// the session does not have. A failed read counts as no refs.
func mergedRefs(rt *core.Runtime, kind github.RefKind, sessionID, worktreeID string) []string {
	keys, _ := github.SessionRefs(rt, kind, sessionID)
	more, err := github.SessionRefs(rt, kind, worktreeID)
	if err != nil {
		return keys
	}
	for _, key := range more {
		if !slices.Contains(keys, key) {
			keys = append(keys, key)
		}
	}
	return keys
}

// savedContextPaths are session-context/{session_id}-context-*.md, sorted by
// file name.
func savedContextPaths(rt *core.Runtime, sessionID string) []string {
	dir := filepath.Join(rt.DataDir, "session-context")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	prefix := sessionID + "-context-"
	var names []string
	for _, entry := range entries {
		if name := entry.Name(); strings.HasPrefix(name, prefix) && strings.HasSuffix(name, ".md") {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	paths := make([]string, len(names))
	for i, name := range names {
		paths[i] = filepath.Join(dir, name)
	}
	return paths
}

// formatLoadedContext inlines every readable context file under one
// "# Loaded Context" header; "" when none is readable.
func formatLoadedContext(paths []string) string {
	var b strings.Builder
	for _, path := range paths {
		content, ok := readText(path)
		if !ok {
			continue
		}
		if b.Len() == 0 {
			b.WriteString("# Loaded Context\n\n")
			b.WriteString(loadedContextIntro)
		}
		b.WriteString(content)
		b.WriteString(contextEntrySeparator)
	}
	return b.String()
}

// loadedContextContent is build_loaded_context_content.
func loadedContextContent(rt *core.Runtime, sessionID, worktreeID string) string {
	return formatLoadedContext(collectContextPaths(rt, sessionID, worktreeID, true))
}

// inlineContexts concatenates the readable files, each followed by the
// separator, with no header (the OpenCode arm adds its own).
func inlineContexts(paths []string) string {
	var b strings.Builder
	for _, path := range paths {
		if content, ok := readText(path); ok {
			b.WriteString(content)
			b.WriteString(contextEntrySeparator)
		}
	}
	return b.String()
}

// instructionsBlock is "# Instructions" with one part per line, then a rule.
// Shared by the Claude and Codex combined files and the terminal context.
func instructionsBlock(parts []string) string {
	if len(parts) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("# Instructions\n\n")
	for _, part := range parts {
		b.WriteString(part)
		b.WriteByte('\n')
	}
	b.WriteString("\n---\n\n")
	return b.String()
}

// claudeContextSummary counts the loaded context files by kind, as the
// Claude combined file lists them.
func claudeContextSummary(paths []string) string {
	in := func(dir, marker string) func(string) bool {
		return func(path string) bool { return strings.Contains(path, dir) && strings.Contains(path, marker) }
	}
	kinds := []struct {
		label string
		is    func(path string) bool
	}{
		{"GitHub Issue(s)", in("git-context", "-issue-")},
		{"GitHub Pull Request(s)", in("git-context", "-pr-")},
		{"Security Alert(s)", in("git-context", "-security-")},
		{"Security Advisory(s)", in("git-context", "-advisory-")},
		{"GitHub Discussion(s)", in("git-context", "-discussion-")},
		{"Linear Issue(s)", in("git-context", "-linear-")},
		{"Plane Work Item(s)", in("git-context", "-plane-")},
		// The file name ends in the task hash, so a repository or project
		// name with "-orbit-" in it does not count.
		{"Orbit Task(s)", func(path string) bool { return strings.Contains(path, "git-context") && orbit.IsContextFile(path) }},
		{"Saved Context(s)", in("session-context", "-context-")},
	}
	var lines strings.Builder
	for _, kind := range kinds {
		count := 0
		for _, path := range paths {
			if kind.is(path) {
				count++
			}
		}
		if count > 0 {
			lines.WriteString("- " + strconv.Itoa(count) + " " + kind.label + "\n")
		}
	}
	if lines.Len() == 0 {
		return ""
	}
	return "**Summary:**\n" + lines.String() + "\n---\n\n"
}

// cutLast splits s around its last sep.
func cutLast(s, sep string) (before, after string, ok bool) {
	i := strings.LastIndex(s, sep)
	if i < 0 {
		return "", "", false
	}
	return s[:i], s[i+len(sep):], true
}

// readText reads a file as text: a file that is not UTF-8 fails.
func readText(path string) (string, bool) {
	data, err := os.ReadFile(path)
	if err != nil || !utf8.Valid(data) {
		return "", false
	}
	return string(data), true
}
