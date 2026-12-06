package sentry

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/integrations/github"
	"github.com/coollabsio/jean/internal/preferences"
	"github.com/coollabsio/jean/internal/projects"
)

func init() {
	preferences.OnBeforeSave(clearInheritedRegionCaches)
}

// clearInheritedRegionCaches keeps per-project Sentry region caches consistent
// with the global token: setting, changing or removing the global token drops
// the cached region host of projects that inherit it (no per-project token).
// Rust does this at the start of save_preferences.
func clearInheritedRegionCaches(_ context.Context, rt *core.Runtime, old, next *preferences.AppPreferences) error {
	if old == nil || equalPtr(old.SentryAuthToken, next.SentryAuthToken) {
		return nil
	}
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		return err
	}
	changed := false
	for i := range data.Projects {
		p := &data.Projects[i]
		if p.SentryAuthToken == nil && p.SentryBaseURL != nil {
			p.SentryBaseURL = nil
			changed = true
		}
	}
	if !changed {
		return nil
	}
	return projects.SaveProjectsData(rt, data)
}

func equalPtr(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// =============================================================================
// Context files and references ("sentry" key "{project_name}::{issue_id}")
// =============================================================================

func contextFile(rt *core.Runtime, projectName, issueID string) string {
	return filepath.Join(github.ContextsDir(rt), fmt.Sprintf("%s-sentry-%s.md", projectName, issueID))
}

func refKey(projectName, issueID string) string { return projectName + "::" + issueID }

// AddReference mirrors add_sentry_reference.
func AddReference(rt *core.Runtime, projectName, issueID, sessionID string) error {
	return github.AddReference(rt, github.RefSentry, refKey(projectName, issueID), sessionID)
}

// RemoveReference mirrors remove_sentry_reference. It reports whether the
// context just became orphaned.
func RemoveReference(rt *core.Runtime, projectName, issueID, sessionID string) (bool, error) {
	return github.RemoveReference(rt, github.RefSentry, refKey(projectName, issueID), sessionID)
}

// SessionRefs mirrors get_session_sentry_refs: the Sentry keys a session (or
// worktree) references, sorted.
func SessionRefs(rt *core.Runtime, sessionID string) ([]string, error) {
	return github.SessionRefs(rt, github.RefSentry, sessionID)
}

// LoadIssueContext mirrors load_sentry_issue_context: it writes the issue's
// context file and references it from the session.
func LoadIssueContext(ctx context.Context, rt *core.Runtime, sessionID, projectID, issueID string) (IssueContext, error) {
	cfg, err := getConfig(ctx, rt, projectID)
	if err != nil {
		return IssueContext{}, err
	}
	issue, err := GetIssue(ctx, rt, projectID, issueID)
	if err != nil {
		return IssueContext{}, err
	}
	if err := os.MkdirAll(github.ContextsDir(rt), 0o755); err != nil {
		return IssueContext{}, fmt.Errorf("Failed to create git-context directory: %v", err)
	}
	if err := os.WriteFile(contextFile(rt, cfg.projectName, issue.ID), []byte(issue.Content), 0o644); err != nil {
		return IssueContext{}, fmt.Errorf("Failed to write Sentry context file: %v", err)
	}
	if err := AddReference(rt, cfg.projectName, issue.ID, sessionID); err != nil {
		return IssueContext{}, err
	}
	return issue, nil
}

// RemoveIssueContext mirrors remove_sentry_issue_context. It needs only the
// project name, so stale contexts stay removable after the Sentry token or
// organization is unset.
func RemoveIssueContext(rt *core.Runtime, sessionID, projectID, issueID string) error {
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		return err
	}
	project := data.FindProject(projectID)
	if project == nil {
		return fmt.Errorf("Project not found: %s", projectID)
	}
	orphaned, err := RemoveReference(rt, project.Name, issueID, sessionID)
	if err != nil || !orphaned {
		return err
	}
	path := contextFile(rt, project.Name, issueID)
	if _, err := os.Stat(path); err == nil {
		if err := os.Remove(path); err != nil {
			return fmt.Errorf("Failed to remove Sentry context file: %v", err)
		}
	}
	return nil
}

// GetIssueContextContents mirrors get_sentry_issue_context_contents: the
// Sentry contexts loaded into a session or its worktree, read from disk.
func GetIssueContextContents(ctx context.Context, rt *core.Runtime, sessionID string, worktreeID *string, projectID string) ([]IssueContext, error) {
	cfg, err := getConfig(ctx, rt, projectID)
	if err != nil {
		return nil, err
	}
	keys, err := SessionRefs(rt, sessionID)
	if err != nil {
		return nil, err
	}
	if worktreeID != nil {
		if more, err := SessionRefs(rt, *worktreeID); err == nil {
			for _, key := range more {
				if !slices.Contains(keys, key) {
					keys = append(keys, key)
				}
			}
		}
	}
	contexts := []IssueContext{}
	for _, key := range keys {
		projectName, issueID, ok := strings.Cut(key, "::")
		if !ok || projectName != cfg.projectName {
			continue
		}
		data, err := os.ReadFile(contextFile(rt, projectName, issueID))
		if err != nil {
			continue
		}
		content := string(data)
		heading, _, _ := strings.Cut(content, "\n")
		heading = strings.TrimSuffix(heading, "\r")
		shortID, title := issueID, "Sentry issue"
		if rest, ok := strings.CutPrefix(heading, "# Sentry Issue "); ok {
			if s, t, ok := strings.Cut(rest, ": "); ok {
				shortID, title = s, t
			}
		}
		permalink := ""
		for _, line := range strings.Split(content, "\n") {
			if rest, ok := strings.CutPrefix(strings.TrimSuffix(line, "\r"), "- **URL**: "); ok {
				permalink = rest
				break
			}
		}
		contexts = append(contexts, IssueContext{ID: issueID, ShortID: shortID, Title: title, Permalink: permalink, Content: content})
	}
	return contexts, nil
}
