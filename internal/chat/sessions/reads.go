package sessions

import (
	"fmt"
	"log"
	"slices"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/projects"
)

// Session reads. These run on every app
// start (/api/init) and every session click.

// GetSessions returns a worktree's sessions for the tab bar, without deleted
// sessions. With includeMessageCounts each session's message_count comes
// from its metadata (no run log reads).
func GetSessions(rt *core.Runtime, worktreeID string, includeMessageCounts bool) (model.WorktreeSessions, error) {
	sessions, err := store.LoadLiveSessions(rt, worktreeID)
	if err != nil {
		return sessions, err
	}
	sessions.Sessions = slices.DeleteFunc(sessions.Sessions, func(s model.Session) bool { return s.ArchivedAt != nil })
	if includeMessageCounts {
		for i := range sessions.Sessions {
			session := &sessions.Sessions[i]
			metadata, err := store.LoadMetadata(rt, session.ID)
			if err != nil || metadata == nil {
				continue
			}
			var count uint32
			for j := range metadata.Runs {
				count += metadata.Runs[j].RenderedMessageCount()
			}
			session.MessageCount = &count
		}
	}
	return sessions, nil
}

// ListSessionsSummary returns lightweight session summaries for a worktree
// without message history. Keys are sorted.
func ListSessionsSummary(rt *core.Runtime, worktreeID string) (map[string]any, error) {
	sessions, err := store.LoadSessions(rt, worktreeID)
	if err != nil {
		return nil, err
	}
	summaries := []map[string]any{}
	for _, s := range sessions.Sessions {
		if s.ArchivedAt != nil {
			continue
		}
		summaries = append(summaries, map[string]any{
			"id":                     s.ID,
			"name":                   s.Name,
			"order":                  s.Order,
			"backend":                s.Backend,
			"selectedModel":          s.SelectedModel,
			"selectedProvider":       s.SelectedProvider,
			"selectedExecutionMode":  s.SelectedExecutionMode,
			"selectedPermissionMode": s.SelectedPermissionMode,
			"createdAt":              s.CreatedAt,
			"updatedAt":              s.UpdatedAt,
			"lastMessageAt":          s.LastMessageAt,
			"messageCount":           s.MessageCount,
			"archivedAt":             s.ArchivedAt,
			"lastRunStatus":          s.LastRunStatus,
			"lastRunStartedAt":       s.LastRunStartedAt,
			"waitingForInput":        s.WaitingForInput,
			"waitingForInputType":    s.WaitingForInputType,
			"delegatedBy":            s.DelegatedBy,
		})
	}
	return map[string]any{
		"worktreeId":      worktreeID,
		"activeSessionId": sessions.ActiveSessionID,
		"sessions":        summaries,
	}, nil
}

// GetSessionStatus returns the latest run and session status, for polling
// background work.
func GetSessionStatus(rt *core.Runtime, sessionID string) (map[string]any, error) {
	var metadata *model.SessionMetadata
	if validSessionID(sessionID) {
		var err error
		if metadata, err = store.LoadMetadata(rt, sessionID); err != nil {
			return nil, err
		}
	}
	if metadata == nil {
		return nil, fmt.Errorf("Unknown sessionId: %s", sessionID)
	}
	state := metadata.RunState(registry.IsSessionActivelyManaged(sessionID))
	var latestRun any
	if n := len(metadata.Runs); n > 0 {
		run := &metadata.Runs[n-1]
		latestRun = map[string]any{
			"runId":         run.RunID,
			"status":        run.Status,
			"startedAt":     run.StartedAt,
			"endedAt":       run.EndedAt,
			"model":         run.Model,
			"executionMode": run.ExecutionMode,
			"cancelled":     run.Cancelled,
			"recovered":     run.Recovered,
		}
	}
	return map[string]any{
		"sessionId":              sessionID,
		"worktreeId":             metadata.WorktreeID,
		"status":                 state.Status,
		"statusVersion":          state.StatusVersion,
		"activelyManaged":        state.ActivelyManaged,
		"backend":                metadata.Backend,
		"selectedModel":          metadata.SelectedModel,
		"selectedProvider":       metadata.SelectedProvider,
		"selectedExecutionMode":  metadata.SelectedExecutionMode,
		"selectedPermissionMode": metadata.SelectedPermissionMode,
		"waitingForInput":        metadata.WaitingForInput,
		"waitingForInputType":    metadata.WaitingForInputType,
		"waitingForMonitor":      registry.MonitorWait(sessionID),
		"latestRun":              latestRun,
	}, nil
}

// GetRunStates is the versioned run-state snapshot clients reconcile their
// running/waiting indicators from. sessionIDs nil returns every live
// session (unfinished last run, or managed by the registry); a non-nil list
// returns those sessions in any state. Orphaned runs are repaired before the
// read, so a crashed run never reports as running. It waits for the startup
// index load.
func GetRunStates(rt *core.Runtime, sessionIDs []string) ([]model.RunState, error) {
	index, err := store.LoadedRunStateIndex(rt)
	if err != nil {
		return nil, err
	}
	snapshot := func() []model.PersistedRunState {
		if sessionIDs == nil {
			return index.SnapshotAll()
		}
		return index.Snapshot(sessionIDs)
	}
	managed := registry.ActivelyManagedSessions()
	// Only an unmanaged session with an unfinished run can be an orphan.
	var toRepair []string
	for _, state := range snapshot() {
		if state.HasUnfinishedRun && !managed[state.SessionID] {
			toRepair = append(toRepair, state.SessionID)
		}
	}
	if len(toRepair) > 0 {
		store.RecoverIncompleteRunsFor(rt, toRepair)
	}
	explicit := sessionIDs != nil
	states := []model.RunState{}
	for _, persisted := range snapshot() {
		state := persisted.Resolve(managed[persisted.SessionID])
		state.WaitingForMonitor = registry.MonitorWait(persisted.SessionID)
		if explicit || state.Status.IsLive() {
			states = append(states, state)
		}
	}
	return states, nil
}

// ListAllSessions lists every session of every worktree, grouped by project
// and worktree, for the Load Context modal. Deleted sessions and archived
// worktrees are included.
func ListAllSessions(rt *core.Runtime) (model.AllSessionsResponse, error) {
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		return model.AllSessionsResponse{}, err
	}
	entries := []model.AllSessionsEntry{}
	for _, project := range data.Projects {
		for _, worktree := range data.WorktreesForProject(project.ID) {
			sessions, err := store.LoadSessions(rt, worktree.ID)
			if err != nil {
				log.Printf("Failed to load sessions for worktree %s: %v", worktree.ID, err)
				continue
			}
			entries = append(entries, allSessionsEntry(&project, worktree, sessions.Sessions))
		}
	}
	return model.AllSessionsResponse{Entries: entries}, nil
}

// GetUnreadSessionCount counts unread sessions across active worktrees from
// the index summaries.
func GetUnreadSessionCount(rt *core.Runtime) (int, error) {
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, project := range data.Projects {
		for _, worktree := range data.WorktreesForProject(project.ID) {
			if worktree.ArchivedAt != nil {
				continue
			}
			ids, err := unreadSessionIDsForWorktree(rt, worktree.ID)
			if err != nil {
				return 0, err
			}
			count += len(ids)
		}
	}
	return count, nil
}

// ListUnreadSessions lists only unread sessions, grouped like
// ListAllSessions; worktrees without one are left out.
func ListUnreadSessions(rt *core.Runtime) (model.AllSessionsResponse, error) {
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		return model.AllSessionsResponse{}, err
	}
	entries := []model.AllSessionsEntry{}
	for _, project := range data.Projects {
		for _, worktree := range data.WorktreesForProject(project.ID) {
			if worktree.ArchivedAt != nil {
				continue
			}
			ids, err := unreadSessionIDsForWorktree(rt, worktree.ID)
			if err != nil {
				return model.AllSessionsResponse{}, err
			}
			var sessions []model.Session
			for _, id := range ids {
				metadata, err := store.LoadMetadata(rt, id)
				if err != nil {
					log.Printf("Failed to load unread session %s: %v", id, err)
					continue
				}
				if metadata == nil {
					continue
				}
				if session := store.ClientSession(rt, metadata); isUnreadSession(&session) {
					sessions = append(sessions, session)
				} else if err := store.UpdateSessionIndexUnreadSummary(rt, metadata); err != nil {
					// The index had an old summary, so the count was too high.
					log.Printf("Failed to update unread summary of session %s: %v", id, err)
				}
			}
			if len(sessions) > 0 {
				entries = append(entries, allSessionsEntry(&project, worktree, sessions))
			}
		}
	}
	return model.AllSessionsResponse{Entries: entries}, nil
}

func allSessionsEntry(project *projects.Project, worktree *projects.Worktree, sessions []model.Session) model.AllSessionsEntry {
	return model.AllSessionsEntry{
		ProjectID:    project.ID,
		ProjectName:  project.Name,
		WorktreeID:   worktree.ID,
		WorktreeName: worktree.Name,
		WorktreePath: worktree.Path,
		Sessions:     sessions,
	}
}

// unreadSessionIDsForWorktree returns the unread sessions of a worktree from
// its index summaries. An entry from an older index without a summary is
// read from its metadata once, and the summary is written back so later
// checks stay index-only.
func unreadSessionIDsForWorktree(rt *core.Runtime, worktreeID string) ([]string, error) {
	index, err := store.LoadIndex(rt, worktreeID)
	if err != nil {
		return nil, err
	}
	legacy := map[string]model.SessionUnreadSummary{}
	var unread []string
	for _, entry := range index.Sessions {
		if entry.ArchivedAt != nil {
			continue
		}
		var summary model.SessionUnreadSummary
		if entry.UnreadSummary != nil {
			summary = *entry.UnreadSummary
		} else {
			metadata, err := store.LoadMetadata(rt, entry.ID)
			if err != nil {
				log.Printf("Failed to load legacy unread metadata for session %s: %v", entry.ID, err)
				continue
			}
			if metadata != nil {
				summary = metadata.ToUnreadSummary()
			}
			legacy[entry.ID] = summary
		}
		if summary.IsUnread() {
			unread = append(unread, entry.ID)
		}
	}
	if len(legacy) > 0 {
		err := store.WithIndexMut(rt, worktreeID, func(index *model.WorktreeIndex) error {
			for id, summary := range legacy {
				if entry := index.FindSession(id); entry != nil && entry.UnreadSummary == nil {
					s := summary
					entry.UnreadSummary = &s
				}
			}
			return nil
		})
		if err != nil {
			log.Printf("Failed to persist unread index migration for worktree %s: %v", worktreeID, err)
		}
	}
	return unread, nil
}

func isUnreadSession(s *model.Session) bool {
	if s.ArchivedAt != nil {
		return false
	}
	return model.UnreadSummaryFromSession(s).IsUnread()
}

// GetSession returns a session with its newest limit runs of messages (nil:
// all). Older runs page in with LoadOlderSessionMessages. Opening a session
// with queued prompts and not deleted starts the queue drain, so prompts
// persisted before a restart resume.
func GetSession(rt *core.Runtime, worktreeID, worktreePath, sessionID string, limit *int) (model.Session, error) {
	sessions, err := store.LoadSessions(rt, worktreeID)
	if err != nil {
		return model.Session{}, err
	}
	found := sessions.FindSession(sessionID)
	if found == nil {
		return model.Session{}, fmt.Errorf("Session not found: %s", sessionID)
	}
	session := *found
	loaded, err := store.LoadSessionMessagesWindow(rt, sessionID, limit, nil)
	if err != nil {
		return model.Session{}, err
	}
	messages := loaded.Messages
	session.LastMessageAt = nil
	for i := range messages {
		if slices.Contains(session.ApprovedPlanMessageIDs, messages[i].ID) {
			messages[i].PlanApproved = true
		}
		if session.LastMessageAt == nil || messages[i].Timestamp > *session.LastMessageAt {
			ts := messages[i].Timestamp
			session.LastMessageAt = &ts
		}
	}
	session.Messages = messages
	session.TotalRuns = loaded.TotalRuns
	session.LoadedRunStartIndex = loaded.LoadedRunStartIndex
	fillContextUsage(rt, &session)

	if len(session.QueuedMessages) > 0 && session.ArchivedAt == nil {
		backend.QueueService().DrainQueue(rt, worktreeID, worktreePath, sessionID)
	}
	repairHistory(rt, sessionID, session.Backend)
	return session, nil
}

// repairHistory lets the backend of a loaded session repair runs that an
// older Jean saved incomplete. It does not delay the load.
func repairHistory(rt *core.Runtime, sessionID string, b model.Backend) {
	if repairer, err := backend.Capability[backend.HistoryRepairer](b); err == nil {
		go repairer.RepairHistory(rt, sessionID)
	}
}

// fillContextUsage reads the context size of a session whose latest usage has
// none, as runs recorded by an older Jean do. Nothing is saved: the next run
// records it.
func fillContextUsage(rt *core.Runtime, session *model.Session) {
	if session.LatestUsage != nil && session.LatestUsage.ContextTokens > 0 {
		return
	}
	metadata, err := store.LoadMetadata(rt, session.ID)
	if err != nil || metadata == nil {
		return
	}
	for i := len(metadata.Runs) - 1; i >= 0; i-- {
		run := &metadata.Runs[i]
		if run.Status == model.RunRunning || run.Status == model.RunResumable {
			continue
		}
		tokens, window := store.RunContext(rt, metadata, run)
		if tokens == 0 {
			return
		}
		usage := model.SessionUsageTotals{}
		if session.LatestUsage != nil {
			usage = *session.LatestUsage
		}
		usage.ContextTokens, usage.ContextWindow = tokens, window
		session.LatestUsage = &usage
		return
	}
}

// GetToolCallOutput returns the output of one tool call of a session, as a
// history load without previews sends it. It searches the runs newest first.
func GetToolCallOutput(rt *core.Runtime, sessionID, toolCallID string) (string, error) {
	if !validSessionID(sessionID) {
		return "", fmt.Errorf("Session not found: %s", sessionID)
	}
	output, found, err := store.FindToolCallOutput(rt, sessionID, toolCallID)
	if err != nil {
		return "", err
	}
	if !found {
		return "", fmt.Errorf("Tool call not found: %s", toolCallID)
	}
	return output, nil
}

// GetSubagentToolCalls returns the calls that a Task/Agent call of a session
// made, with output previews.
func GetSubagentToolCalls(rt *core.Runtime, sessionID, toolCallID string) ([]model.ToolCall, error) {
	if !validSessionID(sessionID) {
		return nil, fmt.Errorf("Session not found: %s", sessionID)
	}
	calls, found, err := store.FindSubagentCalls(rt, sessionID, toolCallID)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("Tool call not found: %s", toolCallID)
	}
	return model.PreviewToolOutputs(calls), nil
}

// LoadOlderSessionMessages loads up to limit runs strictly before
// beforeRunIndex, for scroll-up paging. Pass the returned
// LoadedRunStartIndex to page further.
func LoadOlderSessionMessages(rt *core.Runtime, sessionID string, beforeRunIndex, limit int) (model.LoadedMessages, error) {
	if !validSessionID(sessionID) {
		return model.LoadedMessages{Messages: []model.ChatMessage{}}, nil
	}
	loaded, err := store.LoadSessionMessagesWindow(rt, sessionID, &limit, &beforeRunIndex)
	if err != nil {
		return loaded, err
	}
	if metadata, err := store.LoadMetadata(rt, sessionID); err == nil && metadata != nil {
		for i := range loaded.Messages {
			if slices.Contains(metadata.ApprovedPlanMessageIDs, loaded.Messages[i].ID) {
				loaded.Messages[i].PlanApproved = true
			}
		}
		repairHistory(rt, sessionID, metadata.Backend)
	}
	return loaded, nil
}
