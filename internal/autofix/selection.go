package autofix

import (
	"strconv"
	"strings"
	"time"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/integrations/github"
	"github.com/coollabsio/jean/internal/projects"
)

// Pure selection rules from scheduler.rs: which issues to start, which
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

func isLabelEligible(issue github.OpenIssue, included, excluded labelSet) bool {
	return matchesIncludedLabels(issue, included) && !hasExcludedLabel(issue, excluded)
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
		if !handled[issue.Number] && isLabelEligible(issue, included, excluded) {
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
// no longer passes the label filters.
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
		if issue, ok := byNumber[*w.IssueNumber]; ok && !isLabelEligible(issue, included, excluded) {
			out = append(out, w.ID)
		}
	}
	return out
}

// inactiveWorktreeIDs are the Mr. Robot worktrees that stop using capacity:
// their issue closed or no longer matches the label filters.
func inactiveWorktreeIDs(worktrees []projects.Worktree, issues []github.OpenIssue, settings *projects.ProjectAutoFixSettings) map[string]bool {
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
	return inactive
}

// buildIssuePreview explains, per open issue, what the next scan does with it.
// The selection is the scheduler's own.
func buildIssuePreview(issues []github.OpenIssue, worktrees []projects.Worktree, settings *projects.ProjectAutoFixSettings, starting, gaveUp map[uint32]bool) []issuePreview {
	included := normalizedLabelSet(settings.IncludedLabels)
	excluded := normalizedLabelSet(settings.ExcludedLabels)
	inactive := inactiveWorktreeIDs(worktrees, issues, settings)
	active := len(starting)
	for i := range worktrees {
		if isLiveAutoFix(&worktrees[i]) && !inactive[worktrees[i].ID] {
			active++
		}
	}
	capacity := max(int(max(settings.MaxParallelWorktrees, 1))-active, 0)
	handled := handledIssueNumbers(worktrees, starting, gaveUp)
	selected := map[uint32]bool{}
	for _, n := range selectIssueNumbersToStart(issues, handled, settings.IncludedLabels, settings.ExcludedLabels,
		min(capacity, int(max(settings.IssueLimit, 1)))) {
		selected[n] = true
	}
	out := make([]issuePreview, 0, len(issues))
	for _, issue := range issues {
		var reason string
		switch {
		case hasExcludedLabel(issue, excluded):
			reason = "Excluded label"
		case !matchesIncludedLabels(issue, included):
			reason = "No included label"
		case starting[issue.Number]:
			reason = "Starting"
		case gaveUp[issue.Number]:
			reason = "Retry required"
		case handled[issue.Number]:
			reason = "Worktree already exists"
		case selected[issue.Number]:
			reason = "Next scan candidate"
		case capacity == 0:
			reason = "Waiting for capacity"
		default:
			reason = "Waiting for a later scan"
		}
		labels := issue.Labels
		if labels == nil {
			labels = []string{}
		}
		out = append(out, issuePreview{IssueNumber: issue.Number, Labels: labels, Reason: reason, Selected: selected[issue.Number]})
	}
	return out
}

// handledIssueNumbers are issues that already have a worktree (any origin),
// are starting, or gave up.
func handledIssueNumbers(worktrees []projects.Worktree, starting, gaveUp map[uint32]bool) map[uint32]bool {
	handled := map[uint32]bool{}
	for i := range worktrees {
		if n := worktrees[i].IssueNumber; n != nil {
			handled[*n] = true
		}
	}
	for n := range starting {
		handled[n] = true
	}
	for n := range gaveUp {
		handled[n] = true
	}
	return handled
}

// isBackendQuotaOrAuthError detects backend failures that stop Mr. Robot for
// the project: quota, rate limits, and expired or missing logins.
func isBackendQuotaOrAuthError(errText string) bool {
	lower := strings.ToLower(errText)
	for _, s := range []string{
		"quota", "rate limit", "usage limit", "out of tokens", "token expired",
		"not authenticated", "authrequired",
		// Claude CLI headless auth prompts (issue #387)
		"not logged in", "please run /login", "session expired",
	} {
		if strings.Contains(lower, s) {
			return true
		}
	}
	return strings.Contains(lower, "isn't available in this environment") && strings.Contains(lower, "login")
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

func defaultModelForBackend(backend string) string {
	switch backend {
	case "codex":
		return "gpt-6.2-sol" // Rust default_codex_model
	case "opencode":
		return "opencode/gpt-6.1-sol" // Rust default_opencode_model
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

// investigationPrompt is jean_mcp_core::build_investigation_prompt for an
// issue worktree: the investigate_issue magic prompt for "#<n>".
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
	return strings.ReplaceAll(template, "{issueRefs}", refs)
}
