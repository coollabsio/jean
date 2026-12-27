package autofix

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/projects"
)

// A backend usage limit pauses Mr. Robot for the project. When the pause
// ends, the scan sends the interrupted prompts again. A login error is
// different: it needs the user, so it switches Mr. Robot off.

const (
	// quotaRetryDelay applies when the backend reports no reset time.
	quotaRetryDelay uint64 = 30 * 60
	// quotaResetMargin keeps the retry behind the reported reset time.
	quotaResetMargin uint64 = 60
)

// interruptedTurn is a prompt that a usage limit stopped.
type interruptedTurn struct {
	projectID string
	// runs is the session's run count at the interruption. A different count
	// later means the user already continued the session.
	runs    int
	request backend.SendRequest
}

// isBackendAuthError detects expired or missing backend logins.
func isBackendAuthError(errText string) bool {
	lower := strings.ToLower(errText)
	for _, s := range []string{
		"token expired", "not authenticated", "authrequired",
		// Claude CLI headless auth prompts (issue #387)
		"not logged in", "please run /login", "session expired",
	} {
		if strings.Contains(lower, s) {
			return true
		}
	}
	return strings.Contains(lower, "isn't available in this environment") && strings.Contains(lower, "login")
}

// isBackendQuotaError detects usage and rate limits, which end on their own.
func isBackendQuotaError(errText string) bool {
	if isBackendAuthError(errText) {
		return false
	}
	lower := strings.ToLower(errText)
	for _, s := range []string{
		"quota", "rate limit", "rate_limit", "usage limit", "session limit", "weekly limit",
		"hit your limit", "out of tokens", "too many requests", "resource_exhausted",
	} {
		if strings.Contains(lower, s) {
			return true
		}
	}
	return false
}

// handleSessionError reacts to a chat:error in a Mr. Robot worktree.
func (s *state) handleSessionError(ctx context.Context, rt *core.Runtime, sessionID, errText string) {
	quota := isBackendQuotaError(errText)
	if !quota && !isBackendAuthError(errText) {
		return
	}
	metadata, data, worktree := autoFixWorktree(rt, sessionID)
	if worktree == nil {
		return
	}
	project := data.FindProject(worktree.ProjectID)
	if project == nil {
		return
	}
	if !quota {
		s.emitStopped(rt, project.ID, project.Name, metadata.Backend.String(), errText)
		return
	}
	provider := metadata.SelectedProvider
	if n := len(metadata.Runs); n > 0 {
		request := replayRequest(metadata, worktree, &metadata.Runs[n-1])
		provider = request.CustomProfileName
		s.interrupt(project.ID, n, request)
	}
	s.pauseForQuota(ctx, rt, project.ID, metadata.Backend.String(), provider)
}

// replayRequest sends the run's prompt again with the run's own settings.
func replayRequest(metadata *model.SessionMetadata, worktree *projects.Worktree, run *model.RunEntry) backend.SendRequest {
	name := metadata.Backend.String()
	if run.Backend != nil {
		name = run.Backend.String()
	}
	return backend.SendRequest{
		SessionID:         metadata.ID,
		WorktreeID:        worktree.ID,
		WorktreePath:      worktree.Path,
		Message:           run.UserMessage,
		Model:             clonePtr(run.Model),
		ExecutionMode:     clonePtr(run.ExecutionMode),
		CustomProfileName: clonePtr(run.CustomProfileName),
		Backend:           &name,
		ThinkingLevel:     (*model.ThinkingLevel)(clonePtr(run.ThinkingLevel)),
		EffortLevel:       (*model.EffortLevel)(clonePtr(run.EffortLevel)),
	}
}

func (s *state) interrupt(projectID string, runs int, request backend.SendRequest) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.interrupted[request.SessionID] = interruptedTurn{projectID: projectID, runs: runs, request: request}
}

// pauseForQuota pauses the project at once, then moves the end of the pause
// to the reset time when the backend reports one.
func (s *state) pauseForQuota(ctx context.Context, rt *core.Runtime, projectID, backendName string, provider *string) {
	if !s.setQuotaPause(projectID, backendName, core.NowSecs()+quotaRetryDelay) {
		return // another session of the project already reported the limit
	}
	s.recordActivity(projectID, fmt.Sprintf("Paused: %s usage limit reached", backendName), nil)
	if reset, ok := quotaResetAt(ctx, rt, backendName, provider); ok && reset > core.NowSecs() {
		s.moveQuotaPause(projectID, reset+quotaResetMargin)
	}
	rt.EmitCacheInvalidation("projects")
}

// setQuotaPause returns false when the project is already paused.
func (s *state) setQuotaPause(projectID, backendName string, until uint64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.project(projectID)
	if p.quotaPaused(core.NowSecs()) {
		return false
	}
	p.quotaPausedUntil = until
	p.quotaBackend = backendName
	p.nextScanAt = until
	return true
}

// moveQuotaPause changes the end of a pause, unless the user ended it.
func (s *state) moveQuotaPause(projectID string, until uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.project(projectID)
	if p.quotaPaused(core.NowSecs()) {
		p.quotaPausedUntil = until
		p.nextScanAt = until
	}
}

func (s *state) isQuotaPaused(projectID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.project(projectID).quotaPaused(core.NowSecs())
}

type usageWindow struct {
	UsedPercent float64 `json:"usedPercent"`
	ResetsAt    *uint64 `json:"resetsAt"`
}

// quotaResetAt asks the backend when its limit resets. Only Claude and Codex
// accounts report it; a custom provider has its own limits.
func quotaResetAt(ctx context.Context, rt *core.Runtime, backendName string, provider *string) (uint64, bool) {
	if (backendName != "claude" && backendName != "codex") || normalizeClaudeProvider(backendName, provider) != nil {
		return 0, false
	}
	raw, err := dispatch(ctx, rt, "get_"+backendName+"_usage", map[string]any{})
	if err != nil {
		log.Printf("Mr. Robot: no %s reset time: %v", backendName, err)
		return 0, false
	}
	var usage struct {
		Session *usageWindow `json:"session"`
		Weekly  *usageWindow `json:"weekly"`
	}
	if err := json.Unmarshal(raw, &usage); err != nil {
		log.Printf("Mr. Robot: no %s reset time: %v", backendName, err)
		return 0, false
	}
	return limitReset(usage.Session, usage.Weekly)
}

// limitReset is the latest reset of the exhausted windows, else the session
// window's (same rule as getLimitResetAtMs in src/lib/usage-limit.ts).
func limitReset(session, weekly *usageWindow) (uint64, bool) {
	var reset uint64
	for _, w := range []*usageWindow{session, weekly} {
		if w != nil && w.ResetsAt != nil && w.UsedPercent >= 100 {
			reset = max(reset, *w.ResetsAt)
		}
	}
	if reset == 0 && session != nil && session.ResetsAt != nil {
		reset = *session.ResetsAt
	}
	return reset, reset != 0
}

// resumeInterrupted sends the prompts that a usage limit stopped again. It
// drops those whose worktree is no longer active.
func (s *state) resumeInterrupted(ctx context.Context, rt *core.Runtime, project *projects.Project, settings *projects.ProjectAutoFixSettings, active []*projects.Worktree) {
	for _, turn := range s.takeInterrupted(project.ID) {
		var worktree *projects.Worktree
		for _, w := range active {
			if w.ID == turn.request.WorktreeID {
				worktree = w
			}
		}
		if worktree == nil {
			continue
		}
		metadata, err := store.LoadMetadata(rt, turn.request.SessionID)
		if err != nil || metadata == nil || metadata.ArchivedAt != nil || metadata.WaitingForInput ||
			len(metadata.Runs) != turn.runs || registry.IsSessionActivelyManaged(metadata.ID) {
			continue // the session ended or the user continued it
		}
		planning := turn.request.ExecutionMode != nil && *turn.request.ExecutionMode == "plan"
		if !planning && !settings.AutoYoloEnabled {
			s.recordActivity(project.ID, "Not continued: automatic plan approval is off", clonePtr(worktree.IssueNumber))
			continue
		}
		s.recordActivity(project.ID, "Continuing after the usage limit", clonePtr(worktree.IssueNumber))
		s.markInFlight(metadata.ID)
		go s.sendInterrupted(ctx, rt, turn, clonePtr(worktree.IssueNumber))
	}
}

func (s *state) sendInterrupted(ctx context.Context, rt *core.Runtime, turn interruptedTurn, issueNumber *uint32) {
	defer s.releaseYolo(turn.request.SessionID)
	_, err := backend.Send(context.WithoutCancel(ctx), rt, turn.request)
	// The backend reports a limit or login failure through chat:error too.
	if err == nil || isBackendQuotaError(err.Error()) || isBackendAuthError(err.Error()) {
		return
	}
	log.Printf("Mr. Robot: failed to continue session %s: %v", turn.request.SessionID, err)
	s.recordActivity(turn.projectID, "Cannot continue: "+err.Error(), issueNumber)
}

// takeInterrupted removes and returns the project's interrupted turns.
func (s *state) takeInterrupted(projectID string) []interruptedTurn {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []interruptedTurn
	for id, turn := range s.interrupted {
		if turn.projectID == projectID {
			out = append(out, turn)
			delete(s.interrupted, id)
		}
	}
	return out
}
