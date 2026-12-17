package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"unicode/utf8"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/preferences"
	"github.com/coollabsio/jean/internal/projects"
)

// ============================================================================
// Index operations (WorktreeIndex)
// ============================================================================

// loadIndexLocked reads a worktree index, or returns a new one with a default
// session when the file does not exist. Caller holds the index lock.
func loadIndexLocked(rt *core.Runtime, worktreeID string) (model.WorktreeIndex, error) {
	path, err := IndexPath(rt, worktreeID)
	if err != nil {
		return model.WorktreeIndex{}, err
	}
	if platform.Exists(path) {
		data, err := os.ReadFile(path)
		if err != nil {
			log.Printf("Failed to read index file: %v", err)
			return model.WorktreeIndex{}, fmt.Errorf("Failed to read index: %v", err)
		}
		var index model.WorktreeIndex
		if err := json.Unmarshal(data, &index); err != nil {
			log.Printf("Failed to parse index JSON: %v", err)
			return model.WorktreeIndex{}, fmt.Errorf("Failed to parse index: %v", err)
		}
		return index, nil
	}
	return model.NewWorktreeIndex(worktreeID), nil
}

// saveIndexLocked writes the index atomically. Caller holds the index lock.
func saveIndexLocked(rt *core.Runtime, index *model.WorktreeIndex) error {
	path, err := IndexPath(rt, index.WorktreeID)
	if err != nil {
		return err
	}
	data, err := model.MarshalPretty(index)
	if err != nil {
		log.Printf("Failed to serialize index: %v", err)
		return fmt.Errorf("Failed to serialize index: %v", err)
	}
	if err := platform.WriteFileAtomically(path, data); err != nil {
		log.Printf("Failed to save index file: %v", err)
		return err
	}
	return nil
}

// SaveEmptyIndex writes an index with no session and branch naming done, for
// worktrees created programmatically.
func SaveEmptyIndex(rt *core.Runtime, worktreeID string) error {
	lock := indexLock(worktreeID)
	lock.Lock()
	defer lock.Unlock()
	index := model.NewEmptyWorktreeIndex(worktreeID)
	return saveIndexLocked(rt, &index)
}

// LoadIndex reads a worktree index and writes the default one when the file
// is missing.
func LoadIndex(rt *core.Runtime, worktreeID string) (model.WorktreeIndex, error) {
	lock := indexLock(worktreeID)
	lock.Lock()
	defer lock.Unlock()
	index, err := loadIndexLocked(rt, worktreeID)
	if err != nil {
		return index, err
	}
	path, err := IndexPath(rt, worktreeID)
	if err != nil {
		return index, err
	}
	if !platform.Exists(path) {
		if err := saveIndexLocked(rt, &index); err != nil {
			return index, err
		}
	}
	return index, nil
}

// WithIndexMut loads, changes, and saves a worktree index under its lock. An
// error from f skips the save.
func WithIndexMut(rt *core.Runtime, worktreeID string, f func(*model.WorktreeIndex) error) error {
	lock := indexLock(worktreeID)
	lock.Lock()
	defer lock.Unlock()
	index, err := loadIndexLocked(rt, worktreeID)
	if err != nil {
		return err
	}
	if err := f(&index); err != nil {
		return err
	}
	return saveIndexLocked(rt, &index)
}

// UpdateSessionIndexUnreadSummary copies the metadata's unread summary into
// its existing index entry. A session missing from the index is left alone.
func UpdateSessionIndexUnreadSummary(rt *core.Runtime, metadata *model.SessionMetadata) error {
	summary := metadata.ToUnreadSummary()
	lock := indexLock(metadata.WorktreeID)
	lock.Lock()
	defer lock.Unlock()
	index, err := loadIndexLocked(rt, metadata.WorktreeID)
	if err != nil {
		return err
	}
	entry := index.FindSession(metadata.ID)
	if entry == nil || (entry.UnreadSummary != nil && sameSummary(*entry.UnreadSummary, summary)) {
		return nil
	}
	entry.UnreadSummary = &summary
	return saveIndexLocked(rt, &index)
}

func sameSummary(a, b model.SessionUnreadSummary) bool {
	return a.UpdatedAt == b.UpdatedAt && a.HasUnreadActivity == b.HasUnreadActivity &&
		sameOptU64(a.LastOpenedAt, b.LastOpenedAt)
}

func sameOptU64(a, b *uint64) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// ============================================================================
// Metadata operations (SessionMetadata)
// ============================================================================

// loadMetadataLocked reads a session's metadata; nil when it has none.
// Caller holds the metadata lock.
func loadMetadataLocked(rt *core.Runtime, sessionID string) (*model.SessionMetadata, error) {
	path, err := MetadataPath(rt, sessionID)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("Failed to open metadata file %q: %v", path, err)
	}
	var metadata model.SessionMetadata
	if err := json.Unmarshal(data, &metadata); err != nil {
		return nil, fmt.Errorf("Failed to parse metadata file %q: %v", path, err)
	}
	return &metadata, nil
}

// saveMetadataLocked writes the metadata. prior is the stamp of the copy it
// replaces (nil for a new file): the status version advances here, and only
// here, when the run state differs from that copy, so no transition can
// forget the bump and a stale copy can never lower it. Caller holds the
// metadata lock.
func saveMetadataLocked(rt *core.Runtime, metadata *model.SessionMetadata, prior *model.RunStateStamp) error {
	metadata.DropOrphanedRequests()
	pastedFilesMu.Lock()
	defer pastedFilesMu.Unlock()
	version := metadata.NextStatusVersion(prior)
	if version == metadata.StatusVersion {
		return saveMetadataFile(rt, metadata)
	}
	stamped := *metadata
	stamped.StatusVersion = version
	return saveMetadataFile(rt, &stamped)
}

// onDiskRunStateStamp is the stamp of the metadata on disk, for a write that
// did not load it.
func onDiskRunStateStamp(rt *core.Runtime, sessionID string) *model.RunStateStamp {
	metadata, err := loadMetadataLocked(rt, sessionID)
	if err != nil || metadata == nil {
		return nil
	}
	stamp := metadata.RunStateStamp()
	return &stamp
}

func saveMetadataFile(rt *core.Runtime, metadata *model.SessionMetadata) error {
	path, err := MetadataPath(rt, metadata.ID)
	if err != nil {
		return err
	}
	data, err := model.MarshalPretty(metadata)
	if err != nil {
		return fmt.Errorf("Failed to write metadata: %v", err)
	}
	if err := platform.WriteFileAtomically(path, data); err != nil {
		return fmt.Errorf("Failed to save metadata file: %v", err)
	}
	RunStateIndexFor(rt).record(metadata)
	return nil
}

// ScanAllMetadata reads every session's metadata once, records it in the
// run-state index, and hands it to visit. Each read and its index entry share
// the session's metadata lock, so a concurrent write cannot leave an older
// entry behind. An unreadable session is skipped.
func ScanAllMetadata(rt *core.Runtime, visit func(*model.SessionMetadata)) error {
	index := RunStateIndexFor(rt)
	ids, err := ListAllSessionIDs(rt)
	if err != nil {
		return err
	}
	for _, sessionID := range ids {
		metadata := func() *model.SessionMetadata {
			lock := metadataLock(sessionID)
			lock.Lock()
			defer lock.Unlock()
			metadata, err := loadMetadataLocked(rt, sessionID)
			if err != nil {
				log.Printf("Skipping session %s in metadata scan: %v", sessionID, err)
				return nil
			}
			if metadata != nil {
				index.record(metadata)
			}
			return metadata
		}()
		if metadata != nil {
			visit(metadata)
		}
	}
	return nil
}

// LoadMetadata reads a session's metadata under its lock; nil when the
// session has none.
func LoadMetadata(rt *core.Runtime, sessionID string) (*model.SessionMetadata, error) {
	lock := metadataLock(sessionID)
	lock.Lock()
	defer lock.Unlock()
	return loadMetadataLocked(rt, sessionID)
}

// LoadMCPSessionMetadata resolves a Jean MCP session against existing
// worktrees, including index-only sessions (no metadata yet, which it
// creates) and metadata left behind when a base worktree was reopened.
// Preserved indexes of closed base worktrees never make a session runnable.
func LoadMCPSessionMetadata(rt *core.Runtime, sessionID string) (*model.SessionMetadata, error) {
	metadata, err := LoadMetadata(rt, sessionID)
	if err != nil {
		return nil, err
	}
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		return nil, err
	}
	if metadata != nil && data.FindWorktree(metadata.WorktreeID) != nil {
		return metadata, nil
	}
	for i := range data.Worktrees {
		found, done, err := adoptIndexedSession(rt, data.Worktrees[i].ID, sessionID)
		if done || err != nil {
			return found, err
		}
	}
	return metadata, nil
}

// adoptIndexedSession moves or creates the metadata of a session listed in
// the worktree's index. done is false when the index does not list it.
func adoptIndexedSession(rt *core.Runtime, worktreeID, sessionID string) (*model.SessionMetadata, bool, error) {
	ilock := indexLock(worktreeID)
	ilock.Lock()
	defer ilock.Unlock()
	path, err := IndexPath(rt, worktreeID)
	if err != nil {
		return nil, true, err
	}
	if !platform.Exists(path) {
		return nil, false, nil
	}
	index, err := loadIndexLocked(rt, worktreeID)
	if err != nil {
		return nil, true, err
	}
	entry := index.FindSession(sessionID)
	if entry == nil {
		return nil, false, nil
	}

	mlock := metadataLock(sessionID)
	mlock.Lock()
	defer mlock.Unlock()
	metadata, err := loadMetadataLocked(rt, sessionID)
	if err != nil {
		return nil, true, err
	}
	if metadata == nil {
		m := model.NewSessionMetadata(entry.ID, worktreeID, entry.Name, entry.Order)
		m.Backend = ResolveDefaultBackend(rt, &worktreeID)
		var prefsDefault *string
		if prefs, err := preferences.Read(rt); err == nil {
			prefsDefault = &prefs.DefaultExecutionMode
		}
		policy := DefaultExecutionPolicy(rt, worktreeID, m.Backend, prefsDefault)
		permission := policy
		if policy == "plan" {
			permission = "yolo"
		}
		m.SelectedPermissionMode = &permission
		m.SelectedExecutionMode = &policy
		m.ArchivedAt = clonePtr(entry.ArchivedAt)
		metadata = &m
	}
	metadata.WorktreeID = worktreeID
	prior := metadata.RunStateStamp()
	if err := saveMetadataLocked(rt, metadata, &prior); err != nil {
		return nil, true, err
	}
	return metadata, true, nil
}

// SaveMetadata writes a whole metadata copy, then syncs the index's unread
// summary. Prefer WithExistingMetadataMut, which cannot lose a concurrent
// write.
func SaveMetadata(rt *core.Runtime, metadata *model.SessionMetadata) error {
	err := func() error {
		lock := metadataLock(metadata.ID)
		lock.Lock()
		defer lock.Unlock()
		return saveMetadataLocked(rt, metadata, onDiskRunStateStamp(rt, metadata.ID))
	}()
	if err != nil {
		return err
	}
	return UpdateSessionIndexUnreadSummary(rt, metadata)
}

// UpdatePendingRequests changes the saved live requests of a session
// (model.DropOrphanedRequests). A failure is only logged: live clients still
// get the request event.
func UpdatePendingRequests(rt *core.Runtime, sessionID string, f func(*model.SessionMetadata)) {
	if err := WithExistingMetadataMut(rt, sessionID, f); err != nil {
		log.Printf("Failed to save pending requests of session %s: %v", sessionID, err)
	}
}

// WithExistingMetadataMut loads, changes, and saves an existing session's
// metadata under its lock. It fails with "Session {id} not found" when the
// session has no metadata.
func WithExistingMetadataMut(rt *core.Runtime, sessionID string, f func(*model.SessionMetadata)) error {
	var previous model.SessionUnreadSummary
	var metadata *model.SessionMetadata
	err := func() error {
		lock := metadataLock(sessionID)
		lock.Lock()
		defer lock.Unlock()
		m, err := loadMetadataLocked(rt, sessionID)
		if err != nil {
			return err
		}
		if m == nil {
			return fmt.Errorf("Session %s not found", sessionID)
		}
		previous = m.ToUnreadSummary()
		prior := m.RunStateStamp()
		f(m)
		metadata = m
		return saveMetadataLocked(rt, m, &prior)
	}()
	if err != nil {
		return err
	}
	if !sameSummary(previous, metadata.ToUnreadSummary()) {
		return UpdateSessionIndexUnreadSummary(rt, metadata)
	}
	return nil
}

// WithMetadataMut is WithExistingMetadataMut that creates the metadata when
// the session has none. An error from f skips the save.
func WithMetadataMut(rt *core.Runtime, sessionID, worktreeID, sessionName string, order uint32, f func(*model.SessionMetadata) error) error {
	var previous *model.SessionUnreadSummary
	var metadata *model.SessionMetadata
	err := func() error {
		lock := metadataLock(sessionID)
		lock.Lock()
		defer lock.Unlock()
		existing, err := loadMetadataLocked(rt, sessionID)
		if err != nil {
			return err
		}
		var prior *model.RunStateStamp
		if existing != nil {
			summary := existing.ToUnreadSummary()
			stamp := existing.RunStateStamp()
			previous, prior = &summary, &stamp
		} else {
			m := model.NewSessionMetadata(sessionID, worktreeID, sessionName, order)
			existing = &m
		}
		if err := f(existing); err != nil {
			return err
		}
		metadata = existing
		return saveMetadataLocked(rt, existing, prior)
	}()
	if err != nil {
		return err
	}
	if previous == nil || !sameSummary(*previous, metadata.ToUnreadSummary()) {
		return UpdateSessionIndexUnreadSummary(rt, metadata)
	}
	return nil
}

// ListAllSessionIDs lists the session directories that hold a metadata.json.
func ListAllSessionIDs(rt *core.Runtime) ([]string, error) {
	dir, err := DataDir(rt)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("Failed to read data directory: %v", err)
	}
	var ids []string
	for _, e := range entries {
		path := filepath.Join(dir, e.Name())
		if info, err := os.Stat(path); err == nil && info.IsDir() && platform.Exists(filepath.Join(path, "metadata.json")) && utf8.ValidString(e.Name()) {
			ids = append(ids, e.Name())
		}
	}
	return ids, nil
}

func clonePtr[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}
