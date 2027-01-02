package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"reflect"
	"time"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/preferences"
)

// ClientSession is the Session a client sees: the metadata plus the name of
// the session that delegated to it (one extra metadata read, only for
// delegated sessions).
func ClientSession(rt *core.Runtime, metadata *model.SessionMetadata) model.Session {
	return clientSession(rt, metadata, map[string]*string{})
}

// clientSession keeps the names of the delegating sessions in originNames, so
// that the children of one lead read it once.
func clientSession(rt *core.Runtime, metadata *model.SessionMetadata, originNames map[string]*string) model.Session {
	session := metadata.ToSession()
	if link := session.DelegatedBy; link != nil {
		name, known := originNames[link.OriginSessionID]
		if !known {
			if origin, err := LoadMetadata(rt, link.OriginSessionID); err == nil && origin != nil {
				name = core.Ptr(origin.Name)
			}
			originNames[link.OriginSessionID] = name
		}
		link.OriginName = clonePtr(name)
	}
	return session
}

// sessionFromIndexEntry builds the Session of an index entry that has no
// metadata yet, with the resolved default backend and an explicit execution
// policy (a missing field would reload as legacy Plan).
func sessionFromIndexEntry(rt *core.Runtime, worktreeID string, entry *model.SessionIndexEntry) model.Session {
	backend := ResolveDefaultBackend(rt, &worktreeID)
	var prefsDefault *string
	if prefs, err := preferences.Read(rt); err == nil {
		prefsDefault = &prefs.DefaultExecutionMode
	}
	mode := DefaultExecutionPolicy(rt, worktreeID, backend, prefsDefault)
	now := uint64(time.Now().Unix())
	session := model.Session{
		ID:                     entry.ID,
		Name:                   entry.Name,
		Order:                  entry.Order,
		CreatedAt:              now,
		UpdatedAt:              now,
		Messages:               []model.ChatMessage{},
		MessageCount:           core.Ptr(entry.MessageCount),
		Backend:                backend,
		DevinConfigOverrides:   map[string]string{},
		SelectedPermissionMode: core.Ptr("yolo"),
		ArchivedAt:             clonePtr(entry.ArchivedAt),
	}
	session.SetExecutionPolicy(&mode)
	return session
}

// LoadSessions loads a worktree's sessions: the index plus each session's
// metadata.
func LoadSessions(rt *core.Runtime, worktreeID string) (model.WorktreeSessions, error) {
	return loadSessions(rt, worktreeID, true)
}

// LoadLiveSessions is LoadSessions without deleted sessions. It does not
// read their metadata: old worktrees keep many more deleted sessions than
// live ones, and the sidebar loads this list after every run.
func LoadLiveSessions(rt *core.Runtime, worktreeID string) (model.WorktreeSessions, error) {
	return loadSessions(rt, worktreeID, false)
}

func loadSessions(rt *core.Runtime, worktreeID string, withDeleted bool) (model.WorktreeSessions, error) {
	index, err := LoadIndex(rt, worktreeID)
	if err != nil {
		return model.WorktreeSessions{}, err
	}
	sessions := make([]model.Session, 0, len(index.Sessions))
	originNames := map[string]*string{}
	for i := range index.Sessions {
		entry := &index.Sessions[i]
		if entry.ArchivedAt != nil && !withDeleted {
			continue
		}
		if metadata, err := LoadMetadata(rt, entry.ID); err == nil && metadata != nil {
			sessions = append(sessions, clientSession(rt, metadata, originNames))
		} else {
			sessions = append(sessions, sessionFromIndexEntry(rt, worktreeID, entry))
		}
	}
	return worktreeSessions(&index, sessions), nil
}

func worktreeSessions(index *model.WorktreeIndex, sessions []model.Session) model.WorktreeSessions {
	return model.WorktreeSessions{
		WorktreeID:               index.WorktreeID,
		Sessions:                 sessions,
		ActiveSessionID:          clonePtr(index.ActiveSessionID),
		Version:                  index.Version,
		BranchNamingCompleted:    index.BranchNamingCompleted,
		DeletedSessionActivityAt: clonePtr(index.DeletedSessionActivityAt),
	}
}

// ErrSessionNotFound: the worktree's index does not list the session.
var ErrSessionNotFound = errors.New("Session not found")

// sessionForEntry is the session of one index entry, without the name of its
// delegating session. saved is false when it has no metadata yet.
func sessionForEntry(rt *core.Runtime, worktreeID string, entry *model.SessionIndexEntry) (session model.Session, saved bool, err error) {
	// Read without the metadata lock: files are replaced atomically, and
	// syncSessionMetadata takes the lock for the write-back.
	metadata, err := loadMetadataLocked(rt, entry.ID)
	if err != nil {
		return model.Session{}, false, err
	}
	if metadata == nil {
		return sessionFromIndexEntry(rt, worktreeID, entry), false, nil
	}
	return metadata.ToSession(), true, nil
}

// LoadSession loads one session of a worktree, without the name of its
// delegating session. It fails with ErrSessionNotFound.
func LoadSession(rt *core.Runtime, worktreeID, sessionID string) (model.Session, error) {
	index, err := LoadIndex(rt, worktreeID)
	if err != nil {
		return model.Session{}, err
	}
	entry := index.FindSession(sessionID)
	if entry == nil {
		return model.Session{}, fmt.Errorf("%w: %s", ErrSessionNotFound, sessionID)
	}
	session, _, err := sessionForEntry(rt, worktreeID, entry)
	return session, err
}

// WithSessionMut changes one session of a worktree, in its metadata and its
// index entry. It fails with ErrSessionNotFound. Use it instead of
// WithSessionsMut for one session: its cost does not grow with the number of
// sessions in the worktree.
func WithSessionMut(rt *core.Runtime, worktreeID, sessionID string, f func(*model.Session) error) error {
	lock := indexLock(worktreeID)
	lock.Lock()
	defer lock.Unlock()
	index, err := loadIndexLocked(rt, worktreeID)
	if err != nil {
		return err
	}
	entry := index.FindSession(sessionID)
	if entry == nil {
		return fmt.Errorf("%w: %s", ErrSessionNotFound, sessionID)
	}
	session, saved, err := sessionForEntry(rt, worktreeID, entry)
	if err != nil {
		return err
	}
	before, beforeErr := model.MarshalCompact(session)
	if err := f(&session); err != nil {
		return err
	}
	if updated := model.IndexEntryFromSession(&session); !reflect.DeepEqual(*entry, updated) {
		*entry = updated
		if err := saveIndexLocked(rt, &index); err != nil {
			return err
		}
	}
	if saved && beforeErr == nil {
		if now, err := model.MarshalCompact(session); err == nil && bytes.Equal(now, before) {
			return nil
		}
	}
	return syncSessionMetadata(rt, worktreeID, &session)
}

// AddSession adds the session that build makes to a worktree. build gets the
// index and can change its active session. It does not read the other
// sessions.
func AddSession(rt *core.Runtime, worktreeID string, build func(*model.WorktreeIndex) model.Session) (model.Session, error) {
	lock := indexLock(worktreeID)
	lock.Lock()
	defer lock.Unlock()
	index, err := loadIndexLocked(rt, worktreeID)
	if err != nil {
		return model.Session{}, err
	}
	session := build(&index)
	index.Sessions = append(index.Sessions, model.IndexEntryFromSession(&session))
	if err := saveIndexLocked(rt, &index); err != nil {
		return model.Session{}, err
	}
	return session, syncSessionMetadata(rt, worktreeID, &session)
}

// WithSessionsMut loads a worktree's sessions, applies f, and writes the
// index and the metadata of every session f changed, all under the index
// lock. Unchanged sessions are not written back: every write fsyncs, and
// rewriting every session of a large worktree made each mutation take about
// a second. It still reads every session: to change one, use WithSessionMut.
func WithSessionsMut(rt *core.Runtime, worktreeID string, f func(*model.WorktreeSessions) error) error {
	ilock := indexLock(worktreeID)
	ilock.Lock()
	defer ilock.Unlock()

	index, err := loadIndexLocked(rt, worktreeID)
	if err != nil {
		return err
	}
	hydrated := make([]model.Session, 0, len(index.Sessions))
	original := map[string][]byte{}
	for i := range index.Sessions {
		entry := &index.Sessions[i]
		session, saved, err := sessionForEntry(rt, worktreeID, entry)
		if err != nil {
			return err
		}
		if saved {
			if data, err := model.MarshalCompact(session); err == nil {
				original[entry.ID] = data
			}
		}
		hydrated = append(hydrated, session)
	}

	sessions := worktreeSessions(&index, hydrated)
	if err := f(&sessions); err != nil {
		return err
	}

	index.ActiveSessionID = clonePtr(sessions.ActiveSessionID)
	index.BranchNamingCompleted = sessions.BranchNamingCompleted
	index.DeletedSessionActivityAt = clonePtr(sessions.DeletedSessionActivityAt)
	inUse := map[string]bool{}
	for i := range sessions.Sessions {
		session := &sessions.Sessions[i]
		inUse[session.ID] = true
		updated := model.IndexEntryFromSession(session)
		if entry := index.FindSession(session.ID); entry != nil {
			*entry = updated
		} else {
			index.Sessions = append(index.Sessions, updated)
		}
	}
	kept := index.Sessions[:0]
	for _, e := range index.Sessions {
		if inUse[e.ID] {
			kept = append(kept, e)
		}
	}
	index.Sessions = kept
	if err := saveIndexLocked(rt, &index); err != nil {
		return err
	}

	for i := range sessions.Sessions {
		session := &sessions.Sessions[i]
		if before, ok := original[session.ID]; ok {
			if now, err := model.MarshalCompact(session); err == nil && bytes.Equal(now, before) {
				continue
			}
		}
		if err := syncSessionMetadata(rt, worktreeID, session); err != nil {
			return err
		}
	}
	return nil
}

func syncSessionMetadata(rt *core.Runtime, worktreeID string, session *model.Session) error {
	lock := metadataLock(session.ID)
	lock.Lock()
	defer lock.Unlock()
	existing, err := loadMetadataLocked(rt, session.ID)
	if err != nil {
		return err
	}
	var prior *model.RunStateStamp
	if existing != nil {
		stamp := existing.RunStateStamp()
		prior = &stamp
	} else {
		m := model.NewSessionMetadata(session.ID, worktreeID, session.Name, session.Order)
		existing = &m
	}
	existing.UpdateFromSession(session)
	return saveMetadataLocked(rt, existing, prior)
}

func moveSessionBetweenIndexes(source, target *model.WorktreeIndex, metadata *model.SessionMetadata, sessionID string) error {
	if source.WorktreeID == target.WorktreeID {
		return errors.New("Source and target worktrees are the same")
	}
	if target.FindSession(sessionID) != nil {
		return fmt.Errorf("Session %s already exists in target worktree", sessionID)
	}
	position := -1
	for i := range source.Sessions {
		if source.Sessions[i].ID == sessionID {
			position = i
			break
		}
	}
	if position < 0 {
		return fmt.Errorf("Session %s not found in source worktree", sessionID)
	}

	entry := source.Sessions[position]
	source.Sessions = append(source.Sessions[:position:position], source.Sessions[position+1:]...)
	entry.Order = uint32(len(target.Sessions))
	metadata.WorktreeID = target.WorktreeID
	metadata.Order = entry.Order
	target.ActiveSessionID = core.Ptr(sessionID)
	target.Sessions = append(target.Sessions, entry)

	if source.ActiveSessionID != nil && *source.ActiveSessionID == sessionID {
		source.ActiveSessionID = nil
		if len(source.Sessions) > 0 {
			source.ActiveSessionID = core.Ptr(source.Sessions[0].ID)
		}
	}
	return nil
}

// MoveSession moves a session to another worktree without changing its
// identity or data files.
func MoveSession(rt *core.Runtime, sourceWorktreeID, targetWorktreeID, sessionID string) error {
	if sourceWorktreeID == targetWorktreeID {
		return errors.New("Source and target worktrees are the same")
	}
	first, second := sourceWorktreeID, targetWorktreeID
	if second < first {
		first, second = second, first
	}
	firstLock, secondLock := indexLock(first), indexLock(second)
	firstLock.Lock()
	defer firstLock.Unlock()
	secondLock.Lock()
	defer secondLock.Unlock()
	mlock := metadataLock(sessionID)
	mlock.Lock()
	defer mlock.Unlock()

	source, err := loadIndexLocked(rt, sourceWorktreeID)
	if err != nil {
		return err
	}
	target, err := loadIndexLocked(rt, targetWorktreeID)
	if err != nil {
		return err
	}
	metadata, err := loadMetadataLocked(rt, sessionID)
	if err != nil {
		return err
	}
	if metadata == nil {
		return fmt.Errorf("Session %s not found", sessionID)
	}
	if metadata.WorktreeID != sourceWorktreeID {
		return fmt.Errorf("Session %s belongs to worktree %s, not %s", sessionID, metadata.WorktreeID, sourceWorktreeID)
	}
	prior := metadata.RunStateStamp()
	if err := moveSessionBetweenIndexes(&source, &target, metadata, sessionID); err != nil {
		return err
	}
	if err := saveIndexLocked(rt, &source); err != nil {
		return err
	}
	if err := saveIndexLocked(rt, &target); err != nil {
		return err
	}
	return saveMetadataLocked(rt, metadata, &prior)
}

// RestoreBaseSessions brings back the sessions an older Jean preserved in
// base-{project_id}.json when it closed a base session: the index moves to
// the new worktree, the sessions' metadata follows, and the preserved file is
// deleted. nil when there is nothing to restore.
func RestoreBaseSessions(rt *core.Runtime, projectID, newWorktreeID string) (*model.WorktreeIndex, error) {
	lock := indexLock(newWorktreeID)
	lock.Lock()
	defer lock.Unlock()

	preserved, err := BaseIndexPath(rt, projectID)
	if err != nil {
		return nil, err
	}
	if !platform.Exists(preserved) {
		return nil, nil
	}
	data, err := os.ReadFile(preserved)
	if err != nil {
		return nil, fmt.Errorf("Failed to read preserved index: %v", err)
	}
	var index model.WorktreeIndex
	if err := json.Unmarshal(data, &index); err != nil {
		return nil, fmt.Errorf("Failed to parse preserved index: %v", err)
	}
	index.WorktreeID = newWorktreeID
	if err := saveIndexLocked(rt, &index); err != nil {
		return nil, err
	}
	for i := range index.Sessions {
		if err := moveMetadataOwner(rt, index.Sessions[i].ID, newWorktreeID); err != nil {
			return nil, err
		}
	}
	if err := os.Remove(preserved); err != nil {
		log.Printf("Failed to delete preserved index file: %v", err)
		return nil, fmt.Errorf("Failed to delete preserved index: %v", err)
	}
	return &index, nil
}

func moveMetadataOwner(rt *core.Runtime, sessionID, worktreeID string) error {
	lock := metadataLock(sessionID)
	lock.Lock()
	defer lock.Unlock()
	metadata, err := loadMetadataLocked(rt, sessionID)
	if err != nil || metadata == nil {
		return err
	}
	prior := metadata.RunStateStamp()
	metadata.WorktreeID = worktreeID
	return saveMetadataLocked(rt, metadata, &prior)
}
