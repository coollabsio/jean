package chat

import (
	"fmt"
	"strings"
	"time"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/preferences"
	"github.com/coollabsio/jean/internal/projects"
)

// How a send resolves its settings: the explicit value of the send, then the
// session's saved choice, then the preference default. MCP and other non-UI
// callers often omit per-turn settings, so a session's saved choices must
// still apply.

// normalizeOptional trims and drops empty values (MCP and the UI may send
// "" or whitespace).
func normalizeOptional(value *string) *string {
	if value == nil {
		return nil
	}
	if trimmed := strings.TrimSpace(*value); trimmed != "" {
		return &trimmed
	}
	return nil
}

func firstNormalized(values ...*string) *string {
	for _, value := range values {
		if normalized := normalizeOptional(value); normalized != nil {
			return normalized
		}
	}
	return nil
}

// resolveSendModel: explicit model, then the session's selected model, then
// the backend default.
func resolveSendModel(explicit, sessionSelected, backendDefault *string) *string {
	return firstNormalized(explicit, sessionSelected, backendDefault)
}

// resolveSendExecutionMode: explicit mode, then the session's selection, then
// the default the toolbar shows for sessions without one.
func resolveSendExecutionMode(explicit, sessionSelected, defaultMode *string) *string {
	return firstNormalized(explicit, sessionSelected, defaultMode)
}

// resolveSendProvider: explicit provider, then the session's, then the
// backend default. "__anthropic__" and "__default__" mean the built-in
// provider: no custom profile.
func resolveSendProvider(explicit, session *string, backendDefault func() *string) *string {
	provider := firstNormalized(explicit, session)
	if provider == nil {
		provider = normalizeOptional(backendDefault())
	}
	if provider != nil && (*provider == "__anthropic__" || *provider == "__default__") {
		return nil
	}
	return provider
}

// resolveSendReasoning: Claude uses the effort level when one is present and
// ignores the thinking level, so a Claude send that carries either level
// must not take the session's saved levels (a thinking-only send would get
// --effort and no thinking). Other backends fall back per field.
func resolveSendReasoning(b model.Backend, thinking *model.ThinkingLevel, effort *model.EffortLevel,
	sessionThinking *model.ThinkingLevel, sessionEffort *model.EffortLevel,
) (*model.ThinkingLevel, *model.EffortLevel) {
	if b == model.BackendClaude && (thinking != nil || effort != nil) {
		return thinking, effort
	}
	if thinking == nil {
		thinking = sessionThinking
	}
	if effort == nil {
		effort = sessionEffort
	}
	return thinking, effort
}

// defaultExecutionModeForWorktree: server projects start in Supervised, so
// the agent reads before it changes the host.
func defaultExecutionModeForWorktree(rt *core.Runtime, worktreeID string, preferencesDefault *string) *string {
	if projects.IsServerWorktree(rt, worktreeID) {
		return core.Ptr("supervised")
	}
	return preferencesDefault
}

// parseSendBackend reads the send's backend argument; any other value keeps
// the session's backend.
func parseSendBackend(value *string, sessionBackend model.Backend) model.Backend {
	if value != nil {
		for _, b := range model.Backends {
			if b.String() == *value {
				return b
			}
		}
	}
	return sessionBackend
}

// inferBackendFromModel: the model string always wins over the session's
// backend (a Codex model on a Claude session runs on Codex).
func inferBackendFromModel(m string, fallback model.Backend) model.Backend {
	switch {
	case store.IsCursorModel(m):
		return model.BackendCursor
	case store.IsPiModel(m):
		return model.BackendPi
	case store.IsOpencodeModel(m):
		return model.BackendOpencode
	case strings.HasPrefix(m, "commandcode/"):
		return model.BackendCommandcode
	case store.IsGrokModel(m):
		return model.BackendGrok
	case strings.HasPrefix(m, "kimi/"):
		return model.BackendKimi
	case strings.HasPrefix(m, "devin/"):
		return model.BackendDevin
	case store.IsKiroModel(m):
		return model.BackendKiro
	case store.IsCopilotModel(m):
		return model.BackendCopilot
	case strings.HasPrefix(m, "antigravity/"):
		return model.BackendAntigravity
	case store.IsMuseModel(m):
		return model.BackendMuse
	case fallback == model.BackendOpencode && strings.Contains(m, "/"):
		// "<provider>/<model>", as in openai/gpt-5.3-codex.
		return model.BackendOpencode
	case store.IsCodexModel(m):
		return model.BackendCodex
	}
	return fallback
}

// defaultProviderForBackend: project then global default for Claude, global
// for Codex, none for the others.
func defaultProviderForBackend(rt *core.Runtime, worktreeID string, b model.Backend, prefs *preferences.AppPreferences) *string {
	switch b {
	case model.BackendClaude:
		if data, err := projects.LoadProjectsData(rt); err == nil {
			if project := data.ProjectForWorktree(worktreeID); project != nil && project.DefaultProvider != nil {
				return project.DefaultProvider
			}
		}
		if prefs != nil {
			return prefs.DefaultProvider
		}
	case model.BackendCodex:
		if prefs != nil {
			return prefs.DefaultCodexProvider
		}
	}
	return nil
}

// runThinkingLevel is the thinking level recorded on the run; backends
// without thinking levels record none.
func runThinkingLevel(b model.Backend, thinking *model.ThinkingLevel) *string {
	switch b {
	case model.BackendCursor, model.BackendPi, model.BackendCommandcode:
		return nil
	}
	if thinking == nil {
		return nil
	}
	return core.Ptr(thinking.ThinkingValue())
}

// runEffortLevel is the effort recorded on the run, in the backend's scale
// for Pi.
func runEffortLevel(b model.Backend, effort *model.EffortLevel) *string {
	if effort == nil {
		return nil
	}
	switch b {
	case model.BackendCursor, model.BackendCommandcode:
		return nil
	case model.BackendPi:
		switch *effort {
		case model.EffortAdaptive:
			// Adaptive omits the flag so PI can choose its own depth.
			return nil
		case model.EffortXhigh, model.EffortMax, model.EffortUltracode:
			return core.Ptr("xhigh")
		}
		return core.Ptr(string(*effort))
	}
	if value, ok := effort.EffortValue(); ok {
		return &value
	}
	return nil
}

// sessionHasNoPriorUserMessages decides auto-naming. Messages live in run
// logs, so message_count and total_runs from metadata decide; in-memory
// messages are the fallback.
func sessionHasNoPriorUserMessages(session *model.Session) bool {
	if session.MessageCount != nil {
		return *session.MessageCount == 0
	}
	if session.TotalRuns > 0 {
		return false
	}
	for i := range session.Messages {
		if session.Messages[i].Role == model.RoleUser {
			return false
		}
	}
	return true
}

// shouldAutoNameBranch: only Jean's random placeholder names of worktree
// sessions without a PR are renamed. Names from PRs, issues, existing
// branches or the user must survive the first prompt.
func shouldAutoNameBranch(worktree *projects.Worktree) bool {
	if worktree == nil {
		return true
	}
	return worktree.SessionType != projects.SessionBase &&
		worktree.PRNumber == nil &&
		(worktree.BaseBranch == nil || *worktree.BaseBranch != worktree.Branch) &&
		projects.IsGeneratedWorkspaceName(worktree.Name)
}

// ensureSessionCanRun rejects deleted sessions and inactive worktrees.
func ensureSessionCanRun(sessionID string, sessionArchivedAt *uint64, worktreeID string, worktreeArchivedAt *uint64) error {
	if sessionArchivedAt != nil {
		return fmt.Errorf("Session was deleted and cannot run (sessionId: %s).", sessionID)
	}
	if worktreeArchivedAt != nil {
		return fmt.Errorf("Worktree is no longer active and cannot run sessions (worktreeId: %s).", worktreeID)
	}
	return nil
}

// --- turn outcome rules ---

func isUnavailableToolError(output *string) bool {
	return output != nil && (strings.Contains(*output, "No such tool available") || strings.Contains(*output, "not enabled in this context"))
}

func isPendingBlockingToolCall(call *model.ToolCall) bool {
	switch call.Name {
	case "AskUserQuestion", "ExitPlanMode", "CodexPlan", "question":
		return !isUnavailableToolError(call.Output)
	}
	return false
}

func isPendingQuestionToolCall(call *model.ToolCall) bool {
	return (call.Name == "AskUserQuestion" || call.Name == "question") && !isUnavailableToolError(call.Output)
}

func isPendingPlanToolCall(call *model.ToolCall) bool {
	return (call.Name == "ExitPlanMode" || call.Name == "CodexPlan") && !isUnavailableToolError(call.Output)
}

// isPendingBlockingToolCallForMode: in yolo a plan tool does not wait.
func isPendingBlockingToolCallForMode(call *model.ToolCall, mode string) bool {
	return isPendingQuestionToolCall(call) || (mode != "yolo" && isPendingPlanToolCall(call))
}

// planModeContentWaitsForApproval: a plain-text plan-mode answer waits for
// approval on these backends. Grok is left out on purpose: its research
// preambles must not park the session; it waits only on an ExitPlanMode tool.
func planModeContentWaitsForApproval(b model.Backend, mode string, hasContent, hasPlanTool bool) bool {
	switch b {
	case model.BackendClaude, model.BackendCodex, model.BackendOpencode, model.BackendKimi, model.BackendMuse, model.BackendDevin, model.BackendKiro, model.BackendCopilot:
		return mode == "plan" && hasContent && !hasPlanTool
	}
	return false
}

// queuedPromptSkipsPlanWait: a queued prompt is an explicit "continue now",
// so a plan wait does not park the session; a question still does.
func queuedPromptSkipsPlanWait(hasQueued, hasQuestionTool, hasPlanWait bool) bool {
	return hasQueued && hasPlanWait && !hasQuestionTool
}

func applyNonWaitingCompletionState(session *model.Session) {
	session.WaitingForInput = false
	session.IsReviewing = false
	if session.StatusOverride != nil && *session.StatusOverride == "review" {
		session.StatusOverride = nil
	}
	session.WaitingForInputType = nil
}

// resumeIDForPersistedClaudeRun: only a Claude run with assistant output
// stores its session id on the run.
func resumeIDForPersistedClaudeRun(b model.Backend, resumeID string, hasAssistantPayload bool) *string {
	if b == model.BackendClaude && resumeID != "" && hasAssistantPayload {
		return &resumeID
	}
	return nil
}

// undoCancelledUserMessage removes this turn's user message only: a
// cancellation can finish after a replacement send.
func undoCancelledUserMessage(session *model.Session, userMessageID string) bool {
	last := len(session.Messages) - 1
	if last >= 0 && session.Messages[last].Role == model.RoleUser && session.Messages[last].ID == userMessageID {
		session.Messages = session.Messages[:last]
		return true
	}
	return false
}

// setResumeID stores a backend's native conversation id on its session
// field.
func setResumeID(session *model.Session, b model.Backend, id string) {
	switch b {
	case model.BackendClaude:
		session.ClaudeSessionID = &id
	case model.BackendCodex:
		session.CodexThreadID = &id
	case model.BackendOpencode:
		session.OpencodeSessionID = &id
	case model.BackendCursor:
		session.CursorChatID = &id
	case model.BackendPi:
		session.PiSessionID = &id
	case model.BackendCommandcode:
		// No native resume id: a sentinel makes the next run continue the
		// worktree conversation with -c.
		session.CommandcodeSessionID = &id
	case model.BackendGrok:
		session.GrokSessionID = &id
	case model.BackendKimi:
		session.KimiSessionID = &id
	case model.BackendDevin:
		session.DevinSessionID = &id
	case model.BackendKiro:
		session.KiroSessionID = &id
	case model.BackendCopilot:
		session.CopilotSessionID = &id
	case model.BackendAntigravity:
		session.AntigravitySessionID = &id
	case model.BackendMuse:
		session.MuseSessionID = &id
	}
}

// sessionResumeID is the session's native conversation id for b.
func sessionResumeID(session *model.Session, b model.Backend) *string {
	switch b {
	case model.BackendCodex:
		return session.CodexThreadID
	case model.BackendOpencode:
		return session.OpencodeSessionID
	case model.BackendCursor:
		return session.CursorChatID
	case model.BackendPi:
		return session.PiSessionID
	case model.BackendCommandcode:
		return session.CommandcodeSessionID
	case model.BackendGrok:
		return session.GrokSessionID
	case model.BackendKimi:
		return session.KimiSessionID
	case model.BackendDevin:
		return session.DevinSessionID
	case model.BackendKiro:
		return session.KiroSessionID
	case model.BackendCopilot:
		return session.CopilotSessionID
	case model.BackendAntigravity:
		return session.AntigravitySessionID
	case model.BackendMuse:
		return session.MuseSessionID
	}
	return session.ClaudeSessionID
}

// --- small helpers ---

func nowMillis() uint64 { return uint64(time.Now().UnixMilli()) }

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
