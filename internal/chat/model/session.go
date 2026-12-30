package model

import (
	"errors"
	"slices"
	"strings"

	"github.com/coollabsio/jean/internal/core"
)

// ClaudeCompactionSummaryPrefix starts the summary text Claude CLI writes
// after it compacts a conversation.
const ClaudeCompactionSummaryPrefix = "This session is being continued from a previous conversation that ran out of context. " +
	"The summary below covers the earlier portion of the conversation."

// IsClaudeCompactionSummaryText reports whether text is a Claude compaction
// summary (leading whitespace ignored).
func IsClaudeCompactionSummaryText(text string) bool {
	return strings.HasPrefix(trimStartSpace(text), ClaudeCompactionSummaryPrefix)
}

// NewClaudeContext returns the context for worktreePath.
func NewClaudeContext(worktreePath string) ClaudeContext {
	return ClaudeContext{WorktreePath: worktreePath}
}

func (t *SessionUsageTotals) add(u *UsageData) {
	t.InputTokens += u.InputTokens
	t.OutputTokens += u.OutputTokens
	t.CacheReadInputTokens += u.CacheReadInputTokens
	t.CacheCreationInputTokens += u.CacheCreationInputTokens
}

// UsageTotals is From<&UsageData> for SessionUsageTotals.
func (u UsageData) UsageTotals() SessionUsageTotals {
	return SessionUsageTotals{
		InputTokens:              u.InputTokens,
		OutputTokens:             u.OutputTokens,
		CacheReadInputTokens:     u.CacheReadInputTokens,
		CacheCreationInputTokens: u.CacheCreationInputTokens,
		ContextTokens:            u.ContextTokens,
		ContextWindow:            u.ContextWindow,
	}
}

// NewSession returns a session with a fresh UUID, both timestamps now, and
// Full access (yolo) as execution and permission mode.
func NewSession(name string, order uint32, backend Backend) Session {
	now := core.NowSecs()
	return Session{
		ID:                     core.NewUUID(),
		Name:                   name,
		Order:                  order,
		CreatedAt:              now,
		UpdatedAt:              now,
		Backend:                backend,
		SelectedExecutionMode:  core.Ptr("yolo"),
		SelectedPermissionMode: core.Ptr("yolo"),
	}
}

// DefaultSession is "Session 1" on Claude.
func DefaultSession() Session {
	return NewSession("Session 1", 0, BackendClaude)
}

// DefaultSessionWithBackend is "Session 1" on the given backend.
func DefaultSessionWithBackend(backend Backend) Session {
	return NewSession("Session 1", 0, backend)
}

// ActivityAt is the latest real activity, matching getSessionActivityTimestamp
// in the frontend. false for a session that was only created.
func (s *Session) ActivityAt() (uint64, bool) {
	if s.LastMessageAt != nil {
		return *s.LastMessageAt, true
	}
	if s.UpdatedAt > s.CreatedAt {
		return s.UpdatedAt, true
	}
	return 0, false
}

// SetExecutionPolicy sets the execution mode and keeps the Build policy when
// switching to Plan, including for IPC/MCP callers.
func (s *Session) SetExecutionPolicy(mode *string) {
	if mode != nil && *mode != "plan" {
		s.SelectedPermissionMode = core.Ptr(*mode)
	} else if s.SelectedExecutionMode != nil && *s.SelectedExecutionMode != "plan" {
		s.SelectedPermissionMode = core.Ptr(*s.SelectedExecutionMode)
	}
	s.SelectedExecutionMode = clonePtr(mode)
}

// DevinCloudModel is the model of a cloud Devin session, from the remote
// session's config options, not the local CLI catalog.
func (s *Session) DevinCloudModel() string {
	var option map[string]any
	if options, ok := s.DevinConfigOptions.Any().([]any); ok {
		for _, o := range options {
			if m, ok := o.(map[string]any); ok && m["category"] == "model" {
				option = m
				break
			}
		}
	}
	id := "model"
	if v, ok := option["id"].(string); ok {
		id = v
	}
	model, ok := s.DevinConfigOverrides[id]
	if !ok {
		model, ok = option["currentValue"].(string)
	}
	if !ok || strings.TrimSpace(model) == "" {
		model = "default"
	}
	return "devin/" + strings.TrimPrefix(model, "devin/")
}

// SetDevinConfig records a Devin config override after checking that Devin
// advertises the value.
func (s *Session) SetDevinConfig(configID, value string) error {
	if s.Backend != BackendDevin {
		return errors.New("Configuration is only available for Devin sessions")
	}
	valid := false
	if options, ok := s.DevinConfigOptions.Any().([]any); ok {
		for _, o := range options {
			m, _ := o.(map[string]any)
			if m["id"] == configID && m["category"] != "mode" && m["options"] != nil && containsDevinValue(m["options"], value) {
				valid = true
				break
			}
		}
	}
	if !valid {
		return errors.New("Devin does not advertise this configuration value")
	}
	if s.DevinConfigOverrides == nil {
		s.DevinConfigOverrides = map[string]string{}
	}
	s.DevinConfigOverrides[configID] = value
	return nil
}

func containsDevinValue(options any, value string) bool {
	items, ok := options.([]any)
	if !ok {
		return false
	}
	for _, item := range items {
		m, _ := item.(map[string]any)
		if m["value"] == value || (m["options"] != nil && containsDevinValue(m["options"], value)) {
			return true
		}
	}
	return false
}

// SetDevinLocation moves a Devin session between local and cloud, which is
// only allowed before the session starts.
func (s *Session) SetDevinLocation(location DevinLocation) error {
	if s.DevinLocation == location {
		return nil
	}
	if s.Backend != BackendDevin {
		return errors.New("Location is only available for Devin sessions")
	}
	if s.DevinSessionID != nil || len(s.Messages) > 0 || (s.MessageCount != nil && *s.MessageCount > 0) {
		return errors.New("Start a new session to change the Devin location")
	}
	s.DevinLocation = location
	s.DevinConfigOptions = nil
	s.DevinConfigOverrides = map[string]string{}
	return nil
}

// hasReviewUnreadActivity: review state counts as unread activity, but not
// while a review job is still running. The session must surface when the
// review finishes, not when it starts.
func hasReviewUnreadActivity(isReviewing bool, reviewResults Value) bool {
	running := false
	if results, ok := reviewResults.Any().(map[string]any); ok {
		if reviews, ok := results["reviews"].([]any); ok {
			for _, entry := range reviews {
				if m, ok := entry.(map[string]any); ok && m["status"] == "running" {
					running = true
					break
				}
			}
		}
	}
	return !running && (isReviewing || !reviewResults.IsNull())
}

// runNeedsLook: the user has to see that a run ended. A sub-session reports to
// its lead, so only its crash counts, as in the sidebar Inbox.
// Keep in sync with isUnreadSession in src/components/unread/unread-utils.ts.
func runNeedsLook(status RunStatus, isSubSession bool) bool {
	if isSubSession {
		return status == RunCrashed
	}
	return status == RunCompleted || status == RunCancelled || status == RunCrashed
}

// UnreadSummaryFromSession returns the unread summary of s.
func UnreadSummaryFromSession(s *Session) SessionUnreadSummary {
	finished := s.LastRunStatus != nil && runNeedsLook(*s.LastRunStatus, s.DelegatedBy != nil)
	pendingApproval := len(s.PendingPermissionDenials) > 0 ||
		len(s.PendingCodexPermissionRequests) > 0 ||
		len(s.PendingOpencodePermissionRequests) > 0 ||
		len(s.PendingCodexCommandApprovalRequests) > 0 ||
		len(s.PendingCodexUserInputRequests) > 0 ||
		len(s.PendingCodexMCPElicitationRequests) > 0 ||
		len(s.PendingCodexDynamicToolCallRequests) > 0
	return SessionUnreadSummary{
		UpdatedAt:    s.UpdatedAt,
		LastOpenedAt: clonePtr(s.LastOpenedAt),
		HasUnreadActivity: finished || s.WaitingForInput || pendingApproval ||
			hasReviewUnreadActivity(s.IsReviewing, s.ReviewResults),
	}
}

// IsUnread reports activity the user has not opened since it happened.
func (u SessionUnreadSummary) IsUnread() bool {
	if !u.HasUnreadActivity {
		return false
	}
	return u.LastOpenedAt == nil || *u.LastOpenedAt == 0 || *u.LastOpenedAt < u.UpdatedAt
}

// IndexEntryFromSession returns the index entry of s.
func IndexEntryFromSession(s *Session) SessionIndexEntry {
	count := uint32(0)
	if s.MessageCount != nil {
		count = *s.MessageCount
	}
	summary := UnreadSummaryFromSession(s)
	return SessionIndexEntry{
		ID:            s.ID,
		Name:          s.Name,
		Order:         s.Order,
		MessageCount:  count,
		ArchivedAt:    clonePtr(s.ArchivedAt),
		UnreadSummary: &summary,
	}
}

// DefaultWorktreeIndex is an index with one "Session 1" entry.
func DefaultWorktreeIndex() WorktreeIndex {
	return NewWorktreeIndex("")
}

// NewWorktreeIndex is an index for a worktree with one default session.
func NewWorktreeIndex(worktreeID string) WorktreeIndex {
	id := core.NewUUID()
	return WorktreeIndex{
		WorktreeID:      worktreeID,
		ActiveSessionID: core.Ptr(id),
		Sessions: []SessionIndexEntry{{
			ID:            id,
			Name:          "Session 1",
			UnreadSummary: &SessionUnreadSummary{},
		}},
		Version: 1,
	}
}

// NewEmptyWorktreeIndex is an index with no session, for worktrees whose
// sessions are added explicitly. Branch naming is marked done so the worktree
// is not renamed.
func NewEmptyWorktreeIndex(worktreeID string) WorktreeIndex {
	return WorktreeIndex{WorktreeID: worktreeID, Sessions: []SessionIndexEntry{}, Version: 1, BranchNamingCompleted: true}
}

// FindSession returns the entry with the ID, or nil.
func (w *WorktreeIndex) FindSession(sessionID string) *SessionIndexEntry {
	for i := range w.Sessions {
		if w.Sessions[i].ID == sessionID {
			return &w.Sessions[i]
		}
	}
	return nil
}

// NextSessionNumber is the number for the next "Session N" name.
func (w *WorktreeIndex) NextSessionNumber() uint32 {
	return uint32(len(w.Sessions)) + 1
}

// DefaultWorktreeSessions holds one default session.
func DefaultWorktreeSessions() WorktreeSessions {
	s := DefaultSession()
	return WorktreeSessions{Sessions: []Session{s}, ActiveSessionID: core.Ptr(s.ID), Version: 1}
}

// FindSession returns the session with the ID, or nil.
func (w *WorktreeSessions) FindSession(sessionID string) *Session {
	for i := range w.Sessions {
		if w.Sessions[i].ID == sessionID {
			return &w.Sessions[i]
		}
	}
	return nil
}

// NextSessionNumber is the number for the next "Session N" name.
func (w *WorktreeSessions) NextSessionNumber() uint32 {
	return uint32(len(w.Sessions)) + 1
}

// Clones are deep. These keep copies from sharing collections.

func clonePtr[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func cloneRows(m map[string][]uint32) map[string][]uint32 {
	if m == nil {
		return nil
	}
	out := make(map[string][]uint32, len(m))
	for k, v := range m {
		out[k] = slices.Clone(v)
	}
	return out
}
