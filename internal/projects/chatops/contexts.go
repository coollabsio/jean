package chatops

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/integrations/github"
	"github.com/coollabsio/jean/internal/integrations/linear"
	"github.com/coollabsio/jean/internal/integrations/orbit"
	"github.com/coollabsio/jean/internal/integrations/plane"
	"github.com/coollabsio/jean/internal/integrations/sentry"
)

// Context files a new worktree starts with. create_worktree,
// create_worktree_from_existing_branch and checkout_pr write the contexts
// they were given to <data>/git-context and reference them from the worktree
// id. Every failure is logged and skipped: a missing context file must not
// fail worktree creation.

// worktreeContexts are the optional contexts of a worktree creation request.
// Field names match the dispatch arguments (issueContext, prContext, ...).
type worktreeContexts struct {
	Issue      *github.IssueContext         `json:"issueContext"`
	PR         *github.PullRequestContext   `json:"prContext"`
	Security   *github.SecurityAlertContext `json:"securityContext"`
	Advisory   *github.AdvisoryContext      `json:"advisoryContext"`
	Linear     *linear.IssueContext         `json:"linearContext"`
	Sentry     *sentry.IssueContext         `json:"sentryContext"`
	Discussion *github.DiscussionContext    `json:"discussionContext"`
	Plane      *plane.WorkItemDetail        `json:"planeContext"`
	Orbit      *orbit.TaskDetail            `json:"orbitContext"`
}

// write writes every context present, in this order: issue, PR, security,
// advisory, Linear, Plane, Orbit, Sentry, discussion.
func (c worktreeContexts) write(rt *core.Runtime, projectPath, projectName, worktreeID string) {
	if c.Issue != nil {
		writeIssueContext(rt, projectPath, worktreeID, *c.Issue)
	}
	if c.PR != nil {
		writePRContext(rt, projectPath, worktreeID, *c.PR)
	}
	if c.Security != nil {
		writeSecurityContext(rt, projectPath, worktreeID, *c.Security)
	}
	if c.Advisory != nil {
		writeAdvisoryContext(rt, projectPath, worktreeID, *c.Advisory)
	}
	if c.Linear != nil {
		writeLinearContext(rt, projectName, worktreeID, *c.Linear)
	}
	if c.Plane != nil {
		if _, err := plane.WriteWorkItemContext(rt, projectName, *c.Plane, worktreeID); err != nil {
			log.Printf("Background: Failed to write Plane context file: %v", err)
		}
	}
	if c.Orbit != nil {
		if _, err := orbit.WriteTaskContext(rt, projectName, *c.Orbit, worktreeID); err != nil {
			log.Printf("Background: Failed to write Orbit context file: %v", err)
		}
	}
	if c.Sentry != nil {
		writeSentryContext(rt, projectName, worktreeID, *c.Sentry)
	}
	if c.Discussion != nil {
		writeDiscussionContext(rt, projectPath, worktreeID, *c.Discussion)
	}
}

// writeContextFile writes <git-context>/<name> and then records the
// reference with addRef. label names the context in log lines.
func writeContextFile(rt *core.Runtime, name, content, label string, addRef func() error) {
	// The name embeds client-supplied ids (Sentry id, GHSA id, Linear
	// identifier). Refuse anything that would leave the context directory.
	if strings.ContainsAny(name, `/\`) || name == ".." || filepath.Base(name) != name {
		log.Printf("Background: Refusing %s context file name %q", label, name)
		return
	}
	dir := github.ContextsDir(rt)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		log.Printf("Background: Failed to create git-context directory: %v", err)
		return
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		log.Printf("Background: Failed to write %s context file: %v", label, err)
		return
	}
	if err := addRef(); err != nil {
		log.Printf("Background: Failed to add %s reference: %v", label, err)
	}
}

func writeIssueContext(rt *core.Runtime, projectPath, worktreeID string, ctx github.IssueContext) {
	repoKey, err := github.ContextRepoKey(projectPath, ctx.Repo)
	if err != nil {
		log.Printf("Background: Could not get repo identifier for issue context")
		return
	}
	writeContextFile(rt, fmt.Sprintf("%s-issue-%d.md", repoKey, ctx.Number),
		github.FormatIssueContextMarkdown(ctx), "issue", func() error {
			return github.AddReference(rt, github.RefIssues, github.NumberedKey(repoKey, ctx.Number), worktreeID)
		})
}

// writePRContext fetches the PR diff first when the context has none.
func writePRContext(rt *core.Runtime, projectPath, worktreeID string, ctx github.PullRequestContext) {
	repoKey, err := github.ContextRepoKey(projectPath, ctx.Repo)
	if err != nil {
		log.Printf("Background: Could not get repo identifier for PR context")
		return
	}
	if ctx.Diff == nil {
		if diff, err := github.GetPRDiff(rt, projectPath, ctx.Number, ctx.Repo); err == nil {
			ctx.Diff = &diff
		}
	}
	writeContextFile(rt, fmt.Sprintf("%s-pr-%d.md", repoKey, ctx.Number),
		github.FormatPRContextMarkdown(ctx), "PR", func() error {
			return github.AddReference(rt, github.RefPRs, github.NumberedKey(repoKey, ctx.Number), worktreeID)
		})
}

func writeSecurityContext(rt *core.Runtime, projectPath, worktreeID string, ctx github.SecurityAlertContext) {
	id, err := github.RepoIdentifierFor(projectPath)
	if err != nil {
		log.Printf("Background: Could not get repo identifier for security context")
		return
	}
	repoKey := id.Key()
	writeContextFile(rt, fmt.Sprintf("%s-security-%d.md", repoKey, ctx.Number),
		github.FormatSecurityContextMarkdown(ctx), "security", func() error {
			return github.AddReference(rt, github.RefSecurity, github.NumberedKey(repoKey, ctx.Number), worktreeID)
		})
}

func writeAdvisoryContext(rt *core.Runtime, projectPath, worktreeID string, ctx github.AdvisoryContext) {
	id, err := github.RepoIdentifierFor(projectPath)
	if err != nil {
		log.Printf("Background: Could not get repo identifier for advisory context")
		return
	}
	repoKey := id.Key()
	writeContextFile(rt, fmt.Sprintf("%s-advisory-%s.md", repoKey, ctx.GhsaID),
		github.FormatAdvisoryContextMarkdown(ctx), "advisory", func() error {
			return github.AddReference(rt, github.RefAdvisories, github.AdvisoryKey(repoKey, ctx.GhsaID), worktreeID)
		})
}

func writeLinearContext(rt *core.Runtime, projectName, worktreeID string, ctx linear.IssueContext) {
	name := fmt.Sprintf("%s-linear-%s.md", projectName, strings.ToLower(ctx.Identifier))
	writeContextFile(rt, name, linear.FormatIssueContextMarkdown(linear.ContextToDetail(ctx)), "Linear issue", func() error {
		return linear.AddReference(rt, projectName, ctx.Identifier, worktreeID)
	})
}

func writeSentryContext(rt *core.Runtime, projectName, worktreeID string, ctx sentry.IssueContext) {
	writeContextFile(rt, fmt.Sprintf("%s-sentry-%s.md", projectName, ctx.ID), ctx.Content, "Sentry", func() error {
		return sentry.AddReference(rt, projectName, ctx.ID, worktreeID)
	})
}

func writeDiscussionContext(rt *core.Runtime, projectPath, worktreeID string, ctx github.DiscussionContext) {
	id, err := github.RepoIdentifierFor(projectPath)
	if err != nil {
		log.Printf("Background: Could not resolve repo or context dir for discussion context")
		return
	}
	repoKey := id.Key()
	writeContextFile(rt, fmt.Sprintf("%s-discussion-%d.md", repoKey, ctx.Number), ctx.Content, "discussion", func() error {
		return github.AddReference(rt, github.RefDiscussions, github.NumberedKey(repoKey, ctx.Number), worktreeID)
	})
}
