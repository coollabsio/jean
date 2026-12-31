package sessions

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"slices"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/integrations/github"
	"github.com/coollabsio/jean/internal/preferences"
	"github.com/coollabsio/jean/internal/projects"
)

// Session CRUD.

// CreateSessionArgs are create_session's arguments. nil means not set.
type CreateSessionArgs struct {
	WorktreeID   string  `json:"worktreeId"`
	WorktreePath string  `json:"worktreePath"`
	Name         *string `json:"name"`
	// Backend is an exact backend name; anything else uses the project
	// default, then the preferences default, then Claude.
	Backend             *string  `json:"backend"`
	PrimarySurface      *string  `json:"primarySurface"`
	TerminalCommand     *string  `json:"terminalCommand"`
	TerminalCommandArgs []string `json:"terminalCommandArgs"`
	TerminalLabel       *string  `json:"terminalLabel"`
	// NativeSessionID binds a terminal session to an existing CLI session.
	NativeSessionID *string `json:"nativeSessionId"`
	// Background keeps the worktree's active tab.
	Background bool `json:"background"`
}

func (a *CreateSessionArgs) terminal() bool {
	return a.PrimarySurface != nil && *a.PrimarySurface == "terminal"
}

// CreateSession adds a session tab to a worktree and makes it active, unless
// it is a background session next to an active one. A chat
// session inherits the backend's default model.
func CreateSession(ctx context.Context, rt *core.Runtime, a CreateSessionArgs) (model.Session, error) {
	if a.NativeSessionID != nil && !a.terminal() {
		return model.Session{}, errors.New("Native session IDs are only valid for terminal sessions")
	}
	if err := EnsureWorktreeNotArchived(a.WorktreeID, WorktreeArchivedAt(rt, a.WorktreeID)); err != nil {
		return model.Session{}, err
	}

	var prefs *preferences.AppPreferences
	if p, err := preferences.Load(rt); err == nil {
		prefs = &p
	}
	backendEnum := resolveCreateBackend(rt, a.WorktreeID, a.Backend, prefs)

	var inheritedModel *string
	if !a.terminal() {
		inheritedModel = backend.ResolveDefaultModelForBackend(ctx, rt, backendEnum, prefs)
	}
	var prefsMode *string
	if prefs != nil {
		prefsMode = &prefs.DefaultExecutionMode
	}

	var created model.Session
	err := store.WithSessionsMut(rt, a.WorktreeID, func(sessions *model.WorktreeSessions) error {
		name := fmt.Sprintf("Session %d", sessions.NextSessionNumber())
		if a.Name != nil {
			name = *a.Name
		}
		session := model.NewSession(name, uint32(len(sessions.Sessions)), backendEnum)
		policy := store.DefaultExecutionPolicy(rt, a.WorktreeID, backendEnum, prefsMode)
		session.SetExecutionPolicy(&policy)
		if session.SelectedPermissionMode == nil {
			yolo := "yolo"
			session.SelectedPermissionMode = &yolo
		}
		session.PrimarySurface = clonePtr(a.PrimarySurface)
		session.TerminalCommand = clonePtr(a.TerminalCommand)
		session.TerminalCommandArgs = slices.Clone(a.TerminalCommandArgs)
		session.TerminalLabel = clonePtr(a.TerminalLabel)
		if a.NativeSessionID != nil {
			setResumeID(&session, backendEnum, *a.NativeSessionID)
		}
		if !a.terminal() {
			session.SelectedModel = clonePtr(inheritedModel)
		}
		sessions.Sessions = append(sessions.Sessions, session)
		if !a.Background || sessions.ActiveSessionID == nil {
			sessions.ActiveSessionID = &session.ID
		}
		created = session
		return nil
	})
	if err != nil {
		return model.Session{}, err
	}
	store.EmitSessionsCacheInvalidation(rt)
	return created, nil
}

// resolveCreateBackend: the explicit name, else the project default
// (non-folder projects), else the preferences default, else Claude. Names
// match exactly, unlike Backend's lenient Deserialize.
func resolveCreateBackend(rt *core.Runtime, worktreeID string, explicit *string, prefs *preferences.AppPreferences) model.Backend {
	if explicit != nil {
		if b, ok := backendByExactName(*explicit); ok {
			return b
		}
	}
	resolved := model.BackendClaude
	if prefs != nil {
		if b, ok := backendByExactName(prefs.DefaultBackend); ok {
			resolved = b
		}
	}
	if data, err := projects.LoadProjectsData(rt); err == nil {
		if project := data.ProjectForWorktree(worktreeID); project != nil && !project.IsFolder && project.DefaultBackend != nil {
			if b, ok := backendByExactName(*project.DefaultBackend); ok {
				resolved = b
			}
		}
	}
	return resolved
}

func backendByExactName(name string) (model.Backend, bool) {
	for _, b := range model.Backends {
		if b.String() == name {
			return b, true
		}
	}
	return model.BackendClaude, false
}

// setResumeID stores a native CLI session id on the backend's resume field.
// Command Code has no native id: the value is a sentinel that makes the next
// run continue the worktree conversation.
func setResumeID(s *model.Session, b model.Backend, id string) {
	field := map[model.Backend]**string{
		model.BackendClaude:      &s.ClaudeSessionID,
		model.BackendCodex:       &s.CodexThreadID,
		model.BackendOpencode:    &s.OpencodeSessionID,
		model.BackendCursor:      &s.CursorChatID,
		model.BackendPi:          &s.PiSessionID,
		model.BackendCommandcode: &s.CommandcodeSessionID,
		model.BackendGrok:        &s.GrokSessionID,
		model.BackendKimi:        &s.KimiSessionID,
		model.BackendDevin:       &s.DevinSessionID,
		model.BackendAntigravity: &s.AntigravitySessionID,
		model.BackendMuse:        &s.MuseSessionID,
		model.BackendKiro:        &s.KiroSessionID,
		model.BackendCopilot:     &s.CopilotSessionID,
	}[b]
	*field = &id
}

// EnsureWorktreeNotArchived rejects mutations of a worktree an older Jean
// archived.
func EnsureWorktreeNotArchived(worktreeID string, archivedAt *uint64) error {
	if archivedAt != nil {
		return fmt.Errorf("Worktree is no longer active (worktreeId: %s).", worktreeID)
	}
	return nil
}

// WorktreeArchivedAt is the worktree's archived_at, nil when it is active or
// unknown.
func WorktreeArchivedAt(rt *core.Runtime, worktreeID string) *uint64 {
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		return nil
	}
	if w := data.FindWorktree(worktreeID); w != nil {
		return w.ArchivedAt
	}
	return nil
}

// sessionNameResult is the session-renamed
// payload (snake_case keys).
type sessionNameResult struct {
	SessionID  string `json:"session_id"`
	WorktreeID string `json:"worktree_id"`
	OldName    string `json:"old_name"`
	NewName    string `json:"new_name"`
}

// RenameSession renames a session and marks naming done, so a manual name
// is never replaced by auto-naming. Emits session-renamed; the caller emits
// the sessions invalidation.
func RenameSession(rt *core.Runtime, worktreeID, sessionID, newName string) error {
	var oldName string
	err := store.WithSessionsMut(rt, worktreeID, func(sessions *model.WorktreeSessions) error {
		session := sessions.FindSession(sessionID)
		if session == nil {
			return errSessionNotFound(sessionID)
		}
		session.SessionNamingCompleted = true
		oldName, session.Name = session.Name, newName
		return nil
	})
	if err != nil {
		return err
	}
	_ = rt.Emit("session-renamed", sessionNameResult{SessionID: sessionID, WorktreeID: worktreeID, OldName: oldName, NewName: newName})
	return nil
}

// CloseSession soft-deletes a session: it disappears from the UI and its
// history waits on disk (archived_at holds the deletion time) for the
// retention purge. A session without messages is removed at once. The next
// live tab (left, then right) becomes active; when none is left, a new
// session is created. Returns the new active session id.
func CloseSession(ctx context.Context, rt *core.Runtime, worktreeID, worktreePath, sessionID string) (*string, error) {
	if !validSessionID(sessionID) {
		return nil, errSessionNotFound(sessionID)
	}
	// Only a running process is cancelled: an idle session gets no
	// chat:cancelled event.
	_, _ = registry.CancelProcessIfRunning(rt, sessionID, worktreeID)

	hasMessages, _ := store.HasSessionMessages(rt, sessionID)
	removeOutright := !hasMessages

	var newActive *string
	err := store.WithSessionsMut(rt, worktreeID, func(sessions *model.WorktreeSessions) error {
		index := slices.IndexFunc(sessions.Sessions, func(s model.Session) bool { return s.ID == sessionID })
		if index < 0 {
			return errSessionNotFound(sessionID)
		}
		session := &sessions.Sessions[index]
		if session.ArchivedAt != nil {
			return errors.New("Session is already deleted")
		}
		if at, ok := session.ActivityAt(); ok && (sessions.DeletedSessionActivityAt == nil || at > *sessions.DeletedSessionActivityAt) {
			sessions.DeletedSessionActivityAt = &at
		}
		if removeOutright {
			sessions.Sessions = slices.Delete(sessions.Sessions, index, index+1)
		} else {
			now := core.NowSecs()
			session.ArchivedAt = &now
		}

		if sessions.ActiveSessionID != nil && *sessions.ActiveSessionID == sessionID {
			sessions.ActiveSessionID = neighborLiveSessionID(sessions.Sessions, index)
		}
		first := slices.IndexFunc(sessions.Sessions, func(s model.Session) bool { return s.ArchivedAt == nil })
		if first < 0 {
			sessions.ActiveSessionID = nil
		} else if sessions.ActiveSessionID == nil {
			sessions.ActiveSessionID = &sessions.Sessions[first].ID
		}
		newActive = clonePtr(sessions.ActiveSessionID)
		return nil
	})
	if err != nil {
		return nil, err
	}

	if removeOutright {
		purgeSessionFiles(rt, sessionID)
	}
	if newActive == nil {
		session, err := CreateSession(ctx, rt, CreateSessionArgs{WorktreeID: worktreeID, WorktreePath: worktreePath})
		if err != nil {
			return nil, err
		}
		return &session.ID, nil
	}
	store.EmitSessionsCacheInvalidation(rt)
	return newActive, nil
}

// neighborLiveSessionID finds the closest session that is not deleted after
// the one at removed was taken out: left first, then right.
func neighborLiveSessionID(sessions []model.Session, removed int) *string {
	for i := min(removed, len(sessions)) - 1; i >= 0; i-- {
		if sessions[i].ArchivedAt == nil {
			return &sessions[i].ID
		}
	}
	for i := removed; i < len(sessions); i++ {
		if sessions[i].ArchivedAt == nil {
			return &sessions[i].ID
		}
	}
	return nil
}

// RestoreSession brings back a soft-deleted session and selects it.
// Repeating it only selects the session; a session removed outright or
// already purged cannot come back.
func RestoreSession(rt *core.Runtime, worktreeID, sessionID string, keepActive bool) error {
	err := store.WithSessionsMut(rt, worktreeID, func(sessions *model.WorktreeSessions) error {
		active := sessions.ActiveSessionID
		if err := restoreSessionIn(sessions, sessionID); err != nil {
			return err
		}
		if keepActive && active != nil {
			sessions.ActiveSessionID = active
		}
		return nil
	})
	if err != nil {
		return err
	}
	store.EmitSessionsCacheInvalidation(rt)
	return nil
}

func restoreSessionIn(sessions *model.WorktreeSessions, sessionID string) error {
	session := sessions.FindSession(sessionID)
	if session == nil {
		return errors.New("Session can no longer be restored")
	}
	session.ArchivedAt = nil
	sessions.ActiveSessionID = &session.ID
	return nil
}

// PurgeSession removes a session from its worktree index and deletes its
// data. Safe to repeat: a session already gone from the index still has its
// files removed. The retention purge (cleanup_deleted_items) calls it.
func PurgeSession(rt *core.Runtime, worktreeID, sessionID string) error {
	if !validSessionID(sessionID) {
		return fmt.Errorf("Invalid session ID: %s", sessionID)
	}
	err := store.WithSessionsMut(rt, worktreeID, func(sessions *model.WorktreeSessions) error {
		sessions.Sessions = slices.DeleteFunc(sessions.Sessions, func(s model.Session) bool { return s.ID == sessionID })
		return nil
	})
	if err != nil {
		return err
	}
	purgeSessionFiles(rt, sessionID)
	return nil
}

// purgeSessionFiles deletes a session's data directory and every context
// file that references it.
func purgeSessionFiles(rt *core.Runtime, sessionID string) {
	if err := store.DeleteSessionData(rt, sessionID); err != nil {
		log.Printf("Failed to delete session data: %v", err)
	}
	if err := github.CleanupIssueContextsForSession(rt, sessionID); err != nil {
		log.Printf("Failed to cleanup issue/PR contexts for session: %v", err)
	}
	if err := projects.CleanupSavedContextsForSession(rt, sessionID); err != nil {
		log.Printf("Failed to cleanup saved contexts for session: %v", err)
	}
	store.CleanupCombinedContextFiles(rt, sessionID)
}

// ReorderSessions sets each listed session's order to its position and
// sorts the tabs. Unknown ids are skipped.
func ReorderSessions(rt *core.Runtime, worktreeID string, sessionIDs []string) error {
	return store.WithSessionsMut(rt, worktreeID, func(sessions *model.WorktreeSessions) error {
		for i, id := range sessionIDs {
			if session := sessions.FindSession(id); session != nil {
				session.Order = uint32(i)
			}
		}
		slices.SortStableFunc(sessions.Sessions, func(a, b model.Session) int { return cmp.Compare(a.Order, b.Order) })
		return nil
	})
}

// SetActiveSession selects a session tab and stamps its last_opened_at.
func SetActiveSession(rt *core.Runtime, worktreeID, sessionID string) error {
	err := store.WithSessionsMut(rt, worktreeID, func(sessions *model.WorktreeSessions) error {
		id := sessionID
		sessions.ActiveSessionID = &id
		return nil
	})
	if err != nil {
		return err
	}
	if validSessionID(sessionID) {
		if metadata, err := store.LoadMetadata(rt, sessionID); err == nil && metadata != nil {
			now := core.NowSecs()
			_ = store.WithExistingMetadataMut(rt, sessionID, func(m *model.SessionMetadata) { m.LastOpenedAt = &now })
		}
	}
	store.EmitSessionsCacheInvalidation(rt)
	return nil
}

// SetSessionLastOpened marks a session read. Viewing a native terminal
// session also acknowledges its attention signal; a chat session keeps its
// waiting state until the user answers.
func SetSessionLastOpened(rt *core.Runtime, sessionID string) error {
	if !validSessionID(sessionID) {
		return nil
	}
	metadata, err := store.LoadMetadata(rt, sessionID)
	if err != nil || metadata == nil {
		return err
	}
	now := core.NowSecs()
	if err := store.WithExistingMetadataMut(rt, sessionID, func(m *model.SessionMetadata) { acknowledgeSessionOpened(m, now) }); err != nil {
		return err
	}
	store.EmitSessionsCacheInvalidation(rt)
	return nil
}

// SetSessionsLastOpenedBulk marks several sessions read with one
// invalidation. After a failed save the invalidation still goes out for the
// sessions already updated.
func SetSessionsLastOpenedBulk(rt *core.Runtime, sessionIDs []string) error {
	now := core.NowSecs()
	updated := false
	var result error
	for _, id := range sessionIDs {
		if !validSessionID(id) {
			continue
		}
		metadata, err := store.LoadMetadata(rt, id)
		if err != nil {
			return err
		}
		if metadata == nil {
			continue
		}
		if err := store.WithExistingMetadataMut(rt, id, func(m *model.SessionMetadata) { acknowledgeSessionOpened(m, now) }); err != nil {
			result = err
			break
		}
		updated = true
	}
	if updated {
		store.EmitSessionsCacheInvalidation(rt)
	}
	return result
}

// acknowledgeSessionOpened never acknowledges an older moment than the
// latest persisted activity.
func acknowledgeSessionOpened(m *model.SessionMetadata, now uint64) {
	at := max(now, m.UpdatedAt())
	m.LastOpenedAt = &at
	if m.PrimarySurface != nil && *m.PrimarySurface == "terminal" {
		m.WaitingForInput = false
		m.WaitingForInputType = nil
	}
}

func errSessionNotFound(id string) error { return fmt.Errorf("Session not found: %s", id) }

func clonePtr[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}
