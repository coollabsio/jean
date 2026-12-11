package model

import (
	"encoding/binary"
	"hash/fnv"
	"maps"
	"slices"
	"strings"

	"github.com/coollabsio/jean/internal/core"
)

// NewSessionMetadata returns metadata for a session created now.
func NewSessionMetadata(sessionID, worktreeID, sessionName string, order uint32) SessionMetadata {
	return SessionMetadata{
		ID:         sessionID,
		WorktreeID: worktreeID,
		Name:       sessionName,
		Order:      order,
		CreatedAt:  core.NowSecs(),
		Version:    1,
	}
}

// IsRenderableInChatHistory reports whether the run shows as messages in the
// chat timeline. Instant user cancellations (no assistant id) are hidden. A
// provider rejection before any output stays visible as the user request.
func (r *RunEntry) IsRenderableInChatHistory() bool {
	if r.ProviderRejected {
		return strings.TrimSpace(r.UserMessage) != ""
	}
	return r.Status != RunCancelled || r.AssistantMessageID != nil
}

// RenderedMessageCount is the number of chat messages the run shows: 0, 1
// (user only), or 2 (user and assistant, partial output included).
func (r *RunEntry) RenderedMessageCount() uint32 {
	switch {
	case !r.IsRenderableInChatHistory():
		return 0
	case r.RendersAssistantMessage():
		return 2
	default:
		return 1
	}
}

// UserTurnOutcome is the outcome of the user turn once the run log is final,
// by the same rule history rendering uses.
func (r *RunEntry) UserTurnOutcome() UserTurnOutcome {
	if r.IsRenderableInChatHistory() {
		return TurnPersisted
	}
	return TurnWithdrawn
}

// UserTurnFailed reports a prompt that stays in history but got no answer: a
// provider rejection or a crash before any assistant output.
func (r *RunEntry) UserTurnFailed() bool {
	return r.AssistantMessageID == nil && (r.ProviderRejected || r.Status == RunCrashed)
}

// RendersAssistantMessage reports whether the run shows an assistant
// message. Resumable counts like Running: a detached host may still write.
func (r *RunEntry) RendersAssistantMessage() bool {
	if !r.IsRenderableInChatHistory() {
		return false
	}
	return r.AssistantMessageID != nil || r.Status == RunRunning || r.Status == RunResumable || r.Status == RunCrashed
}

func (r *RunEntry) unfinished() bool {
	return r.Status == RunRunning || r.Status == RunResumable
}

func (m *SessionMetadata) lastRun() *RunEntry {
	if len(m.Runs) == 0 {
		return nil
	}
	return &m.Runs[len(m.Runs)-1]
}

// HasPendingApproval reports any approval, permission, or user-input request
// a client shows as "waiting" while the turn still runs.
func (m *SessionMetadata) HasPendingApproval() bool {
	return len(m.PendingPermissionDenials) > 0 ||
		len(m.PendingCodexPermissionRequests) > 0 ||
		len(m.PendingOpencodePermissionRequests) > 0 ||
		m.HasPendingACPApproval() ||
		len(m.PendingCodexCommandApprovalRequests) > 0 ||
		len(m.PendingCodexUserInputRequests) > 0 ||
		len(m.PendingCodexMCPElicitationRequests) > 0 ||
		len(m.PendingCodexDynamicToolCallRequests) > 0
}

// HasPendingACPApproval reports an ACP request owned by a live run of the
// same backend.
func (m *SessionMetadata) HasPendingACPApproval() bool {
	for _, req := range m.PendingACPPermissionRequests {
		for i := range m.Runs {
			run := &m.Runs[i]
			if run.RunID == req.RunID && run.unfinished() && run.Backend != nil && *run.Backend == req.Backend {
				return true
			}
		}
	}
	return false
}

// HasPendingPlanWaiting reports a plan that waits for approval after a
// completed plan-mode run.
func (m *SessionMetadata) HasPendingPlanWaiting() bool {
	if m.PendingPlanMessageID == nil {
		return false
	}
	last := m.lastRun()
	return m.WaitingForInputType != nil && *m.WaitingForInputType == "plan" &&
		!slices.Contains(m.ApprovedPlanMessageIDs, *m.PendingPlanMessageID) &&
		last != nil && last.Status == RunCompleted && last.ExecutionMode != nil && *last.ExecutionMode == "plan"
}

// UpdatedAt is the session's freshness: the last run's end (or start), else
// created_at, and never older than terminal or review activity.
func (m *SessionMetadata) UpdatedAt() uint64 {
	at := m.CreatedAt
	if last := m.lastRun(); last != nil {
		at = last.StartedAt
		if last.EndedAt != nil {
			at = *last.EndedAt
		}
	}
	if m.TerminalActivityAt != nil {
		at = max(at, *m.TerminalActivityAt)
	}
	if m.ReviewActivityAt != nil {
		at = max(at, *m.ReviewActivityAt)
	}
	return at
}

// ToUnreadSummary builds the index-sized unread state.
func (m *SessionMetadata) ToUnreadSummary() SessionUnreadSummary {
	last := m.lastRun()
	finished := last != nil && (last.Status == RunCompleted || last.Status == RunCancelled || last.Status == RunCrashed)
	return SessionUnreadSummary{
		UpdatedAt:    m.UpdatedAt(),
		LastOpenedAt: clonePtr(m.LastOpenedAt),
		HasUnreadActivity: finished || m.WaitingForInput || m.HasPendingPlanWaiting() || m.HasPendingApproval() ||
			hasReviewUnreadActivity(m.IsReviewing, m.ReviewResults),
	}
}

// ToSession converts the metadata to the Session API shape with no
// messages; callers load messages from the run logs.
func (m *SessionMetadata) ToSession() Session {
	last := m.lastRun()
	planWaiting := m.HasPendingPlanWaiting()

	var lastMessageAt *uint64
	var lastRunStatus *RunStatus
	var lastRunExecutionMode *string
	var lastRunStartedAt *uint64
	if last != nil {
		at := last.StartedAt
		if last.EndedAt != nil {
			at = *last.EndedAt
		}
		lastMessageAt = &at
		lastRunStatus = core.Ptr(last.Status)
		lastRunExecutionMode = clonePtr(last.ExecutionMode)
		lastRunStartedAt = core.Ptr(last.StartedAt)
	}

	// Token totals come from run metadata, so the toolbar chip needs no
	// second command or a partial message window.
	var total SessionUsageTotals
	var totalUsage, latestUsage *SessionUsageTotals
	for i := range m.Runs {
		if u := m.Runs[i].Usage; u != nil {
			total.add(u)
			latestUsage = core.Ptr(u.UsageTotals())
		}
	}
	if latestUsage != nil {
		totalUsage = &total
	}

	var delegatedBy *SessionDelegatedBy
	if link := m.DelegatedBy; link != nil {
		delegatedBy = &SessionDelegatedBy{
			OriginSessionID:  link.OriginSessionID,
			OriginWorktreeID: link.OriginWorktreeID,
			Outcome:          clonePtr(link.Outcome),
		}
	}
	messageCount := m.ToIndexEntry().MessageCount

	return Session{
		ID:                                  m.ID,
		Name:                                m.Name,
		Order:                               m.Order,
		CreatedAt:                           m.CreatedAt,
		UpdatedAt:                           m.UpdatedAt(),
		LastMessageAt:                       lastMessageAt,
		MessageCount:                        &messageCount,
		TotalUsage:                          totalUsage,
		LatestUsage:                         latestUsage,
		Backend:                             m.Backend,
		ClaudeSessionID:                     clonePtr(m.ClaudeSessionID),
		CodexThreadID:                       clonePtr(m.CodexThreadID),
		CodexGoal:                           clonePtr(m.CodexGoal),
		OpencodeSessionID:                   clonePtr(m.OpencodeSessionID),
		CursorChatID:                        clonePtr(m.CursorChatID),
		PiSessionID:                         clonePtr(m.PiSessionID),
		CommandcodeSessionID:                clonePtr(m.CommandcodeSessionID),
		GrokSessionID:                       clonePtr(m.GrokSessionID),
		KimiSessionID:                       clonePtr(m.KimiSessionID),
		DevinSessionID:                      clonePtr(m.DevinSessionID),
		DevinLocation:                       m.DevinLocation,
		DevinConfigOptions:                  m.DevinConfigOptions,
		DevinConfigOverrides:                maps.Clone(m.DevinConfigOverrides),
		AntigravitySessionID:                clonePtr(m.AntigravitySessionID),
		MuseSessionID:                       clonePtr(m.MuseSessionID),
		KiroSessionID:                       clonePtr(m.KiroSessionID),
		CopilotSessionID:                    clonePtr(m.CopilotSessionID),
		SelectedModel:                       clonePtr(m.SelectedModel),
		SelectedThinkingLevel:               clonePtr(m.SelectedThinkingLevel),
		SelectedEffortLevel:                 clonePtr(m.SelectedEffortLevel),
		SelectedProvider:                    clonePtr(m.SelectedProvider),
		SelectedExecutionMode:               clonePtr(m.SelectedExecutionMode),
		SelectedPermissionMode:              clonePtr(m.SelectedPermissionMode),
		SessionNamingCompleted:              m.SessionNamingCompleted,
		ArchivedAt:                          clonePtr(m.ArchivedAt),
		LastOpenedAt:                        clonePtr(m.LastOpenedAt),
		PrimarySurface:                      clonePtr(m.PrimarySurface),
		TerminalCommand:                     clonePtr(m.TerminalCommand),
		TerminalCommandArgs:                 slices.Clone(m.TerminalCommandArgs),
		TerminalLabel:                       clonePtr(m.TerminalLabel),
		AnsweredQuestions:                   slices.Clone(m.AnsweredQuestions),
		SubmittedAnswers:                    maps.Clone(m.SubmittedAnswers),
		FixedFindings:                       slices.Clone(m.FixedFindings),
		ReviewResults:                       m.ReviewResults,
		PendingPermissionDenials:            slices.Clone(m.PendingPermissionDenials),
		PendingCodexPermissionRequests:      slices.Clone(m.PendingCodexPermissionRequests),
		PendingOpencodePermissionRequests:   slices.Clone(m.PendingOpencodePermissionRequests),
		PendingCodexCommandApprovalRequests: slices.Clone(m.PendingCodexCommandApprovalRequests),
		PendingCodexUserInputRequests:       slices.Clone(m.PendingCodexUserInputRequests),
		PendingCodexMCPElicitationRequests:  slices.Clone(m.PendingCodexMCPElicitationRequests),
		PendingCodexDynamicToolCallRequests: slices.Clone(m.PendingCodexDynamicToolCallRequests),
		DeniedMessageContext:                clonePtr(m.DeniedMessageContext),
		IsReviewing:                         m.IsReviewing && !planWaiting,
		StatusOverride:                      clonePtr(m.StatusOverride),
		WaitingForInput:                     m.WaitingForInput || planWaiting || m.HasPendingACPApproval(),
		WaitingForInputType:                 clonePtr(m.WaitingForInputType),
		ApprovedPlanMessageIDs:              slices.Clone(m.ApprovedPlanMessageIDs),
		PlanFilePath:                        clonePtr(m.PlanFilePath),
		PendingPlanMessageID:                clonePtr(m.PendingPlanMessageID),
		EnabledMCPServers:                   slices.Clone(m.EnabledMCPServers),
		TableCheckedRows:                    cloneRows(m.TableCheckedRows),
		HiddenTableChecklists:               slices.Clone(m.HiddenTableChecklists),
		PinnedTables:                        slices.Clone(m.PinnedTables),
		LastRunStatus:                       lastRunStatus,
		LastRunExecutionMode:                lastRunExecutionMode,
		LastRunStartedAt:                    lastRunStartedAt,
		Label:                               clonePtr(m.Label),
		QueuedMessages:                      slices.Clone(m.QueuedMessages),
		TotalRuns:                           uint64(len(m.Runs)),
		LoadedRunStartIndex:                 uint64(len(m.Runs)),
		ScheduledWakeup:                     clonePtr(m.ScheduledWakeup),
		DelegatedBy:                         delegatedBy,
	}
}

// UpdateFromSession syncs the UI state of a Session back into the metadata.
// It never touches queued_messages: only the enqueue/dequeue operations
// write the queue, with an atomic read-modify-write. Copying it here would
// bring back a stale queue and run a message twice.
func (m *SessionMetadata) UpdateFromSession(s *Session) {
	m.Name = s.Name
	m.Order = s.Order
	m.Backend = s.Backend
	m.ClaudeSessionID = clonePtr(s.ClaudeSessionID)
	m.CodexThreadID = clonePtr(s.CodexThreadID)
	m.CodexGoal = clonePtr(s.CodexGoal)
	m.OpencodeSessionID = clonePtr(s.OpencodeSessionID)
	m.CursorChatID = clonePtr(s.CursorChatID)
	m.PiSessionID = clonePtr(s.PiSessionID)
	m.CommandcodeSessionID = clonePtr(s.CommandcodeSessionID)
	m.GrokSessionID = clonePtr(s.GrokSessionID)
	m.KimiSessionID = clonePtr(s.KimiSessionID)
	m.DevinSessionID = clonePtr(s.DevinSessionID)
	m.DevinLocation = s.DevinLocation
	m.DevinConfigOptions = s.DevinConfigOptions
	m.DevinConfigOverrides = maps.Clone(s.DevinConfigOverrides)
	m.AntigravitySessionID = clonePtr(s.AntigravitySessionID)
	m.MuseSessionID = clonePtr(s.MuseSessionID)
	m.KiroSessionID = clonePtr(s.KiroSessionID)
	m.CopilotSessionID = clonePtr(s.CopilotSessionID)
	m.SelectedModel = clonePtr(s.SelectedModel)
	m.SelectedThinkingLevel = clonePtr(s.SelectedThinkingLevel)
	m.SelectedEffortLevel = clonePtr(s.SelectedEffortLevel)
	m.SelectedProvider = clonePtr(s.SelectedProvider)
	m.SelectedExecutionMode = clonePtr(s.SelectedExecutionMode)
	m.SelectedPermissionMode = clonePtr(s.SelectedPermissionMode)
	m.SessionNamingCompleted = s.SessionNamingCompleted
	m.ArchivedAt = clonePtr(s.ArchivedAt)
	m.PrimarySurface = clonePtr(s.PrimarySurface)
	m.TerminalCommand = clonePtr(s.TerminalCommand)
	m.TerminalCommandArgs = slices.Clone(s.TerminalCommandArgs)
	m.TerminalLabel = clonePtr(s.TerminalLabel)
	m.AnsweredQuestions = slices.Clone(s.AnsweredQuestions)
	m.SubmittedAnswers = maps.Clone(s.SubmittedAnswers)
	m.FixedFindings = slices.Clone(s.FixedFindings)
	m.ReviewResults = s.ReviewResults
	m.PendingPermissionDenials = slices.Clone(s.PendingPermissionDenials)
	m.PendingCodexPermissionRequests = slices.Clone(s.PendingCodexPermissionRequests)
	m.PendingOpencodePermissionRequests = slices.Clone(s.PendingOpencodePermissionRequests)
	m.PendingCodexCommandApprovalRequests = slices.Clone(s.PendingCodexCommandApprovalRequests)
	m.PendingCodexUserInputRequests = slices.Clone(s.PendingCodexUserInputRequests)
	m.PendingCodexMCPElicitationRequests = slices.Clone(s.PendingCodexMCPElicitationRequests)
	m.PendingCodexDynamicToolCallRequests = slices.Clone(s.PendingCodexDynamicToolCallRequests)
	m.DeniedMessageContext = clonePtr(s.DeniedMessageContext)
	m.IsReviewing = s.IsReviewing
	m.StatusOverride = clonePtr(s.StatusOverride)
	// ACP waiting is derived from run-owned requests, not a durable UI flag.
	if !m.HasPendingACPApproval() {
		m.WaitingForInput = s.WaitingForInput
	}
	m.WaitingForInputType = clonePtr(s.WaitingForInputType)
	m.ApprovedPlanMessageIDs = slices.Clone(s.ApprovedPlanMessageIDs)
	m.PlanFilePath = clonePtr(s.PlanFilePath)
	m.PendingPlanMessageID = clonePtr(s.PendingPlanMessageID)
	m.EnabledMCPServers = slices.Clone(s.EnabledMCPServers)
	m.TableCheckedRows = cloneRows(s.TableCheckedRows)
	m.HiddenTableChecklists = slices.Clone(s.HiddenTableChecklists)
	m.PinnedTables = slices.Clone(s.PinnedTables)
	m.Label = clonePtr(s.Label)
	m.ScheduledWakeup = clonePtr(s.ScheduledWakeup)
}

// RunStateSignature hashes everything a client's running and waiting
// indicators depend on. Equal signatures need no version bump. The value is
// only compared within one process (FNV-1a), so it never has to be stable
// across versions.
func (m *SessionMetadata) RunStateSignature() uint64 {
	h := fnv.New64a()
	var buf [8]byte
	num := func(n uint64) {
		binary.LittleEndian.PutUint64(buf[:], n)
		h.Write(buf[:])
	}
	flag := func(b bool) {
		if b {
			num(1)
		} else {
			num(0)
		}
	}
	str := func(s string) {
		num(uint64(len(s)))
		h.Write([]byte(s))
	}
	optStr := func(s *string) {
		flag(s != nil)
		if s != nil {
			str(*s)
		}
	}
	for i := range m.Runs {
		run := &m.Runs[i]
		str(run.RunID)
		str(string(run.Status))
		flag(run.Cancelled)
		flag(run.ProviderRejected)
		flag(run.AssistantMessageID != nil)
	}
	flag(m.WaitingForInput)
	optStr(m.WaitingForInputType)
	optStr(m.PendingPlanMessageID)
	num(uint64(len(m.ApprovedPlanMessageIDs)))
	for _, id := range m.ApprovedPlanMessageIDs {
		str(id)
	}
	for _, n := range []int{
		len(m.PendingACPPermissionRequests),
		len(m.PendingPermissionDenials),
		len(m.PendingCodexPermissionRequests),
		len(m.PendingOpencodePermissionRequests),
		len(m.PendingCodexCommandApprovalRequests),
		len(m.PendingCodexUserInputRequests),
		len(m.PendingCodexMCPElicitationRequests),
		len(m.PendingCodexDynamicToolCallRequests),
	} {
		num(uint64(n))
	}
	return h.Sum64()
}

// RunStateStamp captures the version and run-state signature before a
// mutation, so the write path can decide whether the version must advance.
func (m *SessionMetadata) RunStateStamp() RunStateStamp {
	return RunStateStamp{Version: m.StatusVersion, Signature: m.RunStateSignature()}
}

// NextStatusVersion is the version this copy must carry when written over
// prior: never lower than either side, one higher when the run state differs.
func (m *SessionMetadata) NextStatusVersion(prior *RunStateStamp) uint64 {
	if prior == nil {
		return m.StatusVersion
	}
	base := max(prior.Version, m.StatusVersion)
	if prior.Signature == m.RunStateSignature() {
		return base
	}
	return base + 1
}

// PersistedRunState is the part of RunState this metadata decides.
func (m *SessionMetadata) PersistedRunState() PersistedRunState {
	var latest *PersistedLatestRun
	if last := m.lastRun(); last != nil {
		latest = &PersistedLatestRun{
			RunID:         last.RunID,
			Status:        last.Status,
			StartedAt:     last.StartedAt,
			ExecutionMode: clonePtr(last.ExecutionMode),
		}
	}
	unfinished := false
	for i := range m.Runs {
		unfinished = unfinished || m.Runs[i].unfinished()
	}
	return PersistedRunState{
		SessionID:           m.ID,
		WorktreeID:          m.WorktreeID,
		StatusVersion:       m.StatusVersion,
		LatestRun:           latest,
		HasUnfinishedRun:    unfinished,
		WaitingForInput:     m.WaitingForInput || m.HasPendingPlanWaiting() || m.HasPendingApproval(),
		WaitingForInputType: clonePtr(m.WaitingForInputType),
	}
}

// RunState is the run-state snapshot clients reconcile against.
// activelyManaged is the registry's view and wins over persisted status.
func (m *SessionMetadata) RunState(activelyManaged bool) RunState {
	p := m.PersistedRunState()
	return p.Resolve(activelyManaged)
}

// Resolve combines the persisted state with the registry's view.
func (p *PersistedRunState) Resolve(activelyManaged bool) RunState {
	latest := p.LatestRun
	status := RunStateIdle
	switch {
	case activelyManaged:
		status = RunStateRunning
	case latest == nil:
	case latest.Status == RunRunning || latest.Status == RunResumable:
		status = RunStateResumable
	case latest.Status == RunCancelled:
		status = RunStateCancelled
	case latest.Status == RunCrashed:
		status = RunStateError
	}
	state := RunState{
		SessionID:           p.SessionID,
		WorktreeID:          p.WorktreeID,
		Status:              status,
		StatusVersion:       p.StatusVersion,
		ActivelyManaged:     activelyManaged,
		WaitingForInput:     p.WaitingForInput,
		WaitingForInputType: clonePtr(p.WaitingForInputType),
	}
	if latest != nil {
		state.RunID = core.Ptr(latest.RunID)
		if status.IsLive() && (latest.Status == RunRunning || latest.Status == RunResumable) {
			state.StartedAt = core.Ptr(latest.StartedAt)
			state.ExecutionMode = clonePtr(latest.ExecutionMode)
		}
	}
	return state
}

// FindRun returns the run with the ID, or nil.
func (m *SessionMetadata) FindRun(runID string) *RunEntry {
	for i := range m.Runs {
		if m.Runs[i].RunID == runID {
			return &m.Runs[i]
		}
	}
	return nil
}

// LatestClaudeSessionID is the Claude session id of the newest run that has one.
func (m *SessionMetadata) LatestClaudeSessionID() (string, bool) {
	for i := len(m.Runs) - 1; i >= 0; i-- {
		if id := m.Runs[i].ClaudeSessionID; id != nil {
			return *id, true
		}
	}
	return "", false
}

// ToIndexEntry is the lightweight index entry for tab rendering.
func (m *SessionMetadata) ToIndexEntry() SessionIndexEntry {
	var count uint32
	for i := range m.Runs {
		count += m.Runs[i].RenderedMessageCount()
	}
	summary := m.ToUnreadSummary()
	return SessionIndexEntry{
		ID:            m.ID,
		Name:          m.Name,
		Order:         m.Order,
		MessageCount:  count,
		ArchivedAt:    clonePtr(m.ArchivedAt),
		UnreadSummary: &summary,
	}
}
