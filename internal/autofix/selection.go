package autofix

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/integrations/github"
	"github.com/coollabsio/jean/internal/preferences"
	"github.com/coollabsio/jean/internal/projects"
)

// Pure selection rules: which issues to start, which
// worktrees stop counting, and what the preview says about each issue.

type labelSet map[string]bool

func normalizedLabelSet(labels []string) labelSet {
	set := labelSet{}
	for _, label := range labels {
		if n := normalizedLabelName(label); n != "" {
			set[n] = true
		}
	}
	return set
}

// normalizedLabelName trims, drops emoji variation selectors (so "🤖️" and
// "🤖" match), and lowercases.
func normalizedLabelName(label string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(label) {
		if r != '\uFE0E' && r != '\uFE0F' {
			b.WriteRune(r)
		}
	}
	return strings.ToLower(b.String())
}

func hasExcludedLabel(issue github.OpenIssue, excluded labelSet) bool {
	for _, label := range issue.Labels {
		if excluded[normalizedLabelName(label)] {
			return true
		}
	}
	return false
}

// matchesIncludedLabels is true when no included labels are set, or the
// issue has any of them.
func matchesIncludedLabels(issue github.OpenIssue, included labelSet) bool {
	if len(included) == 0 {
		return true
	}
	for _, label := range issue.Labels {
		if included[normalizedLabelName(label)] {
			return true
		}
	}
	return false
}

// isTrusted decides if the issue text may reach an agent. Anyone can write an
// issue on a public repository, so it needs a trusted author, or an included
// label that somebody else added to the current text.
func isTrusted(issue github.OpenIssue, included labelSet) bool {
	if issue.TrustedAuthor {
		return true
	}
	for _, label := range issue.ConfirmedLabels {
		if included[normalizedLabelName(label)] {
			return true
		}
	}
	return false
}

func isEligible(issue github.OpenIssue, included, excluded labelSet) bool {
	return matchesIncludedLabels(issue, included) && !hasExcludedLabel(issue, excluded) && isTrusted(issue, included)
}

// issueState is what Mr. Robot and the user already decided per issue.
type issueState struct {
	starting map[uint32]bool
	gaveUp   map[uint32]bool
	skipped  map[uint32]bool
	// startedToday counts against the daily limit; it includes starting.
	startedToday uint32
}

func (s *state) issueState(project *projects.Project) issueState {
	skipped := map[uint32]bool{}
	for _, n := range project.AutoFixSkippedIssues {
		skipped[n] = true
	}
	return issueState{starting: s.startingIssues(project.ID), gaveUp: s.gaveUpIssues(project.ID), skipped: skipped, startedToday: startedToday(project)}
}

// selectIssueNumbersToStart returns up to limit eligible, unhandled issues in
// list order.
func selectIssueNumbersToStart(issues []github.OpenIssue, handled map[uint32]bool, includedLabels, excludedLabels []string, limit int) []uint32 {
	included := normalizedLabelSet(includedLabels)
	excluded := normalizedLabelSet(excludedLabels)
	var out []uint32
	for _, issue := range issues {
		if len(out) >= limit {
			break
		}
		if !handled[issue.Number] && !issue.HasOpenPR && isEligible(issue, included, excluded) {
			out = append(out, issue.Number)
		}
	}
	return out
}

func isLiveAutoFix(w *projects.Worktree) bool {
	return w.ArchivedAt == nil && w.Origin != nil && *w.Origin == projects.OriginAutoFix
}

// closedIssueWorktreeIDs are live Mr. Robot worktrees whose issue is no
// longer open.
func closedIssueWorktreeIDs(worktrees []projects.Worktree, open map[uint32]bool) []string {
	var out []string
	for i := range worktrees {
		w := &worktrees[i]
		if isLiveAutoFix(w) && w.IssueNumber != nil && !open[*w.IssueNumber] {
			out = append(out, w.ID)
		}
	}
	return out
}

// ineligibleIssueWorktreeIDs are live Mr. Robot worktrees whose (open) issue
// no longer passes the label and author rules.
func ineligibleIssueWorktreeIDs(worktrees []projects.Worktree, issues []github.OpenIssue, includedLabels, excludedLabels []string) []string {
	included := normalizedLabelSet(includedLabels)
	excluded := normalizedLabelSet(excludedLabels)
	byNumber := make(map[uint32]github.OpenIssue, len(issues))
	for _, issue := range issues {
		byNumber[issue.Number] = issue
	}
	var out []string
	for i := range worktrees {
		w := &worktrees[i]
		if !isLiveAutoFix(w) || w.IssueNumber == nil {
			continue
		}
		if issue, ok := byNumber[*w.IssueNumber]; ok && !isEligible(issue, included, excluded) {
			out = append(out, w.ID)
		}
	}
	return out
}

// inactiveWorktreeIDs are the Mr. Robot worktrees that stop using capacity:
// their issue closed, is no longer eligible, or was skipped by the user.
func inactiveWorktreeIDs(worktrees []projects.Worktree, issues []github.OpenIssue, settings *projects.ProjectAutoFixSettings, skipped map[uint32]bool) map[string]bool {
	open := make(map[uint32]bool, len(issues))
	for _, issue := range issues {
		open[issue.Number] = true
	}
	inactive := map[string]bool{}
	for _, id := range closedIssueWorktreeIDs(worktrees, open) {
		inactive[id] = true
	}
	for _, id := range ineligibleIssueWorktreeIDs(worktrees, issues, settings.IncludedLabels, settings.ExcludedLabels) {
		inactive[id] = true
	}
	for i := range worktrees {
		if w := &worktrees[i]; isLiveAutoFix(w) && w.IssueNumber != nil && skipped[*w.IssueNumber] {
			inactive[w.ID] = true
		}
	}
	return inactive
}

// buildIssuePreview explains, per open issue, what the next scan does with it,
// in start order.
// The selection is the scheduler's own.
func buildIssuePreview(issues []github.OpenIssue, worktrees []projects.Worktree, settings *projects.ProjectAutoFixSettings, state issueState, room capacity) []issuePreview {
	included := normalizedLabelSet(settings.IncludedLabels)
	excluded := normalizedLabelSet(settings.ExcludedLabels)
	issues = startOrder(issues, settings.PriorityLabels)
	handled := handledIssueNumbers(worktrees, state)
	selected := map[uint32]bool{}
	for _, n := range selectIssueNumbersToStart(issues, handled, settings.IncludedLabels, settings.ExcludedLabels,
		min(room.slots, int(max(settings.IssueLimit, 1)))) {
		selected[n] = true
	}
	out := make([]issuePreview, 0, len(issues))
	for _, issue := range issues {
		var reason string
		canStart := false
		switch {
		case state.skipped[issue.Number]:
			reason = "Skipped"
		case hasExcludedLabel(issue, excluded):
			reason = "Excluded label"
		case !matchesIncludedLabels(issue, included):
			reason = "No included label"
		case !isTrusted(issue, included) && len(included) > 0:
			reason = "A maintainer must add the label again"
		case !isTrusted(issue, included):
			reason = "Author not trusted"
		case state.starting[issue.Number]:
			reason = "Starting"
		case state.gaveUp[issue.Number]:
			reason = "Retry required"
			canStart = !hasWorktree(worktrees, issue.Number) && !issue.HasOpenPR
		case handled[issue.Number]:
			reason = "Worktree already exists"
		case issue.HasOpenPR:
			reason = "Open PR exists"
		case selected[issue.Number]:
			reason = "Next scan candidate"
			canStart = true
		case room.reviewFull:
			reason = "Waiting for your review"
			canStart = true
		case room.dayFull:
			reason = "Daily limit reached"
			canStart = true
		case room.slots == 0:
			reason = "Waiting for capacity"
			canStart = true
		default:
			reason = "Waiting for a later scan"
			canStart = true
		}
		labels := issue.Labels
		if labels == nil {
			labels = []string{}
		}
		out = append(out, issuePreview{
			IssueNumber: issue.Number, Title: issue.Title, Labels: labels, Reason: reason,
			Selected: selected[issue.Number], CanStart: canStart,
		})
	}
	return out
}

func hasWorktree(worktrees []projects.Worktree, number uint32) bool {
	return slices.ContainsFunc(worktrees, func(w projects.Worktree) bool { return w.IssueNumber != nil && *w.IssueNumber == number })
}

// handledIssueNumbers are issues that already have a worktree (any origin),
// are starting, gave up, or were skipped.
func handledIssueNumbers(worktrees []projects.Worktree, state issueState) map[uint32]bool {
	handled := map[uint32]bool{}
	for i := range worktrees {
		if n := worktrees[i].IssueNumber; n != nil {
			handled[*n] = true
		}
	}
	for _, set := range []map[uint32]bool{state.starting, state.gaveUp, state.skipped} {
		for n := range set {
			handled[n] = true
		}
	}
	return handled
}

func withinActiveWindow(start, end, hour uint8) bool {
	if start == end {
		return true // empty/full = no restriction
	}
	if start < end {
		return hour >= start && hour < end
	}
	return hour >= start || hour < end // crosses midnight (e.g. 20->8)
}

// activeNow applies the project's active hours in the server's local time.
func activeNow(settings *projects.ProjectAutoFixSettings) bool {
	if !settings.ActiveHoursEnabled {
		return true
	}
	return withinActiveWindow(settings.ActiveHoursStart, settings.ActiveHoursEnd, uint8(time.Now().Hour()))
}

// normalizeClaudeProvider keeps only Claude custom CLI profile names; other
// backends and the Anthropic/default sentinels have no provider.
func normalizeClaudeProvider(backend string, provider *string) *string {
	if backend != "claude" || provider == nil {
		return nil
	}
	trimmed := strings.TrimSpace(*provider)
	if trimmed == "" || trimmed == "__anthropic__" || trimmed == "__default__" ||
		strings.EqualFold(trimmed, "anthropic") || strings.EqualFold(trimmed, "default") {
		return nil
	}
	return &trimmed
}

// inheritedModel is the model of a new session: the one from the preferences.
func inheritedModel(ctx context.Context, rt *core.Runtime, name string, prefs *preferences.AppPreferences) string {
	if m := backend.ResolveDefaultModelForBackend(ctx, rt, model.ParseBackend(name), prefs); m != nil {
		return *m
	}
	return defaultModelForBackend(name)
}

// defaultModelForBackend applies when the preferences have no model.
func defaultModelForBackend(backend string) string {
	switch backend {
	case "codex":
		return "gpt-6.3-astra" // the preferences default Codex model
	case "opencode":
		return "opencode/gpt-6.1-sol" // the preferences default OpenCode model
	case "cursor":
		return "cursor/auto"
	case "pi":
		return "pi/sonnet"
	case "commandcode":
		return "commandcode/default"
	case "grok":
		return "grok/grok-4.6"
	case "antigravity":
		return "antigravity/auto"
	case "muse":
		return "muse/default"
	}
	return "claude-opus-5-5"
}

// worktreeNeedsInvestigation is true when no live session ever ran or queued
// a message: the investigation never started.
func worktreeNeedsInvestigation(sessions []model.Session) bool {
	for i := range sessions {
		s := &sessions[i]
		if s.ArchivedAt == nil && (s.TotalRuns != 0 || len(s.QueuedMessages) != 0) {
			return false
		}
	}
	return true
}

type stopAction int

const (
	stopNone stopAction = iota
	stopClearQueue
	stopCancel
)

// investigationStopAction decides how to stop a session of a worktree whose
// issue became inactive: cancel a running plan turn, drop the queued prompt
// of a session that never ran. Yolo turns are left alone (they may be
// editing files).
func investigationStopAction(s *model.Session, activelyRunning bool) stopAction {
	if activelyRunning {
		if s.LastRunExecutionMode != nil && *s.LastRunExecutionMode == "plan" {
			return stopCancel
		}
		return stopNone
	}
	if s.TotalRuns == 0 && len(s.QueuedMessages) != 0 {
		return stopClearQueue
	}
	return stopNone
}

// investigationPrompt is the investigation prompt for an issue worktree: the investigate_issue magic prompt for "#<n>".
func investigationPrompt(investigateIssue *string, defaultPrompt string, issueNumber *uint32) string {
	refs := "the loaded issue"
	if issueNumber != nil {
		refs = "#" + strconv.FormatUint(uint64(*issueNumber), 10)
	}
	template := defaultPrompt
	if investigateIssue != nil && strings.TrimSpace(*investigateIssue) != "" {
		template = *investigateIssue
	}
	template = strings.ReplaceAll(template, "{issueWord}", "issue")
	return strings.ReplaceAll(template, "{issueRefs}", refs) + verdictPrompt
}
