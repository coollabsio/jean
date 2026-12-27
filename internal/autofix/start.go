package autofix

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"time"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/integrations/github"
	"github.com/coollabsio/jean/internal/projects"
)

// Order, daily limit, and manual start of issues.

// startOrder sorts by the first matching priority label, then oldest first.
func startOrder(issues []github.OpenIssue, priorityLabels []string) []github.OpenIssue {
	rank := func(issue github.OpenIssue) int {
		for i, label := range priorityLabels {
			if matchesIncludedLabels(issue, normalizedLabelSet([]string{label})) {
				return i
			}
		}
		return len(priorityLabels)
	}
	out := slices.Clone(issues)
	slices.SortStableFunc(out, func(a, b github.OpenIssue) int {
		if d := rank(a) - rank(b); d != 0 {
			return d
		}
		return int(a.Number) - int(b.Number)
	})
	return out
}

// today is the day of the daily limit, in the server's local time.
func today() string { return time.Now().Format(time.DateOnly) }

func startedToday(project *projects.Project) uint32 {
	if d := project.AutoFixDaily; d != nil && d.Day == today() {
		return d.Started
	}
	return 0
}

var errDailyLimit = errors.New("the daily limit is reached")

// reserveStart counts the start before any work, so that a crash or two
// starts at the same time cannot exceed the daily limit. A manual start counts
// too, but the limit does not stop it.
func reserveStart(rt *core.Runtime, key startingKey, manual bool) error {
	return projects.UpdateProjectsData(rt, func(data *projects.ProjectsData) error {
		project := data.FindProject(key.projectID)
		if project == nil || project.AutoFixSettings == nil {
			return errors.New("Project not found")
		}
		for i := range data.Worktrees {
			w := &data.Worktrees[i]
			if w.ProjectID == key.projectID && w.IssueNumber != nil && *w.IssueNumber == key.issueNumber {
				return errors.New("The issue already has a worktree")
			}
		}
		started, limit := startedToday(project), project.AutoFixSettings.MaxIssuesPerDay
		if !manual && limit != 0 && started >= limit {
			return errDailyLimit
		}
		project.AutoFixDaily = &projects.AutoFixDaily{Day: today(), Started: started + 1}
		return nil
	})
}

// releaseStart gives the place back when no worktree was created.
func releaseStart(rt *core.Runtime, projectID string) {
	err := projects.UpdateProjectsData(rt, func(data *projects.ProjectsData) error {
		if project := data.FindProject(projectID); project != nil && startedToday(project) > 0 {
			project.AutoFixDaily.Started--
		}
		return nil
	})
	if err != nil {
		log.Printf("Mr. Robot: failed to save the daily count: %v", err)
	}
}

// beginStart claims the issue and starts it in the background.
func (s *state) beginStart(ctx context.Context, rt *core.Runtime, project projects.Project, settings projects.ProjectAutoFixSettings, number uint32, manual bool) error {
	key := startingKey{projectID: project.ID, issueNumber: number}
	if !s.claimStarting(key) {
		return errors.New("The issue is already starting")
	}
	if err := reserveStart(rt, key, manual); err != nil {
		s.releaseStarting(key)
		return err
	}
	go s.startIssue(ctx, rt, project, settings, key)
	return nil
}

type startIssueArgs struct {
	ProjectID   string `json:"projectId"`
	IssueNumber uint32 `json:"issueNumber"`
}

// startIssueNow starts one issue that the user chose. It ignores the order,
// the active hours, and the limits, but not the label and author rules: the
// next scan stops an issue that does not pass them.
func startIssueNow(ctx context.Context, rt *core.Runtime, a startIssueArgs) (any, error) {
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		return nil, err
	}
	project := data.FindProject(a.ProjectID)
	if project == nil || project.AutoFixSettings == nil {
		return nil, errors.New("Configure Mr. Robot first")
	}
	settings := *project.AutoFixSettings
	st := robot.status(project.ID)
	switch {
	case !settings.Enabled:
		return nil, errors.New("Mr. Robot is off")
	case st.QuotaPausedUntil != nil:
		return nil, fmt.Errorf("Waiting for the %s usage limit to reset", st.QuotaBackend)
	case st.RateLimitedUntil != nil:
		return nil, errors.New("Waiting for the GitHub rate limit to reset")
	case slices.Contains(project.AutoFixSkippedIssues, a.IssueNumber):
		return nil, errors.New("The issue is skipped. Allow it first")
	}
	issue, err := github.GetOpenIssue(rt, project.Path, a.IssueNumber)
	switch {
	case err != nil:
		return nil, err
	case issue == nil:
		return nil, errors.New("The issue is not open")
	case issue.HasOpenPR:
		return nil, errors.New("The issue already has an open pull request")
	case !isEligible(*issue, normalizedLabelSet(settings.IncludedLabels), normalizedLabelSet(settings.ExcludedLabels)):
		return nil, errors.New("The label or author rules do not allow this issue")
	}
	// The work continues after this command returns.
	if err := robot.beginStart(context.WithoutCancel(ctx), rt, *project, settings, a.IssueNumber, true); err != nil {
		return nil, err
	}
	robot.clearIssueFailure(project.ID, a.IssueNumber)
	robot.recordActivity(project.ID, "Started by you", &a.IssueNumber)
	rt.EmitCacheInvalidation("projects")
	return nil, nil
}
