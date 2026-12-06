package store

import (
	"sync"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/core"
)

// RunStateIndex is the in-memory copy of every session's persisted run state
// (run_state_index.rs). Storage records each metadata write and delete here
// under the session's metadata lock, so an entry always matches the file. The
// one disk scan that fills it is the startup pass (ClaimLoad), or the first
// reader when no startup pass ran.
type RunStateIndex struct {
	mu       sync.Mutex
	sessions map[string]model.PersistedRunState

	loadMu      sync.Mutex
	load        loadState
	loadChanged *sync.Cond
}

type loadState uint8

const (
	loadNotStarted loadState = iota
	loadRunning
	loadDone
)

var (
	runStateIndexesMu sync.Mutex
	runStateIndexes   = map[*core.Runtime]*RunStateIndex{}
)

// RunStateIndexFor returns the runtime's index, creating it empty. Rust:
// RunStateIndex::for_app (Tauri app state).
func RunStateIndexFor(rt *core.Runtime) *RunStateIndex {
	runStateIndexesMu.Lock()
	defer runStateIndexesMu.Unlock()
	index, ok := runStateIndexes[rt]
	if !ok {
		index = &RunStateIndex{sessions: map[string]model.PersistedRunState{}}
		index.loadChanged = sync.NewCond(&index.loadMu)
		runStateIndexes[rt] = index
	}
	return index
}

// record stores what is now on disk. Call with the session's metadata lock.
func (x *RunStateIndex) record(metadata *model.SessionMetadata) {
	state := metadata.PersistedRunState()
	x.mu.Lock()
	x.sessions[metadata.ID] = state
	x.mu.Unlock()
}

// forget drops a session whose file is gone. Call with its metadata lock.
func (x *RunStateIndex) forget(sessionID string) {
	x.mu.Lock()
	delete(x.sessions, sessionID)
	x.mu.Unlock()
}

// IsLoaded reports whether the index holds every session on disk.
func (x *RunStateIndex) IsLoaded() bool {
	x.loadMu.Lock()
	defer x.loadMu.Unlock()
	return x.load == loadDone
}

// LoadClaim is the exclusive right to fill the index. Readers wait until it
// is released. Call Finish after a complete scan, and always Release (defer
// it): released unfinished (a failed scan), the next reader scans.
type LoadClaim struct {
	index    *RunStateIndex
	finished bool
	released bool
}

// Finish marks the scan complete; Release then publishes the loaded index.
func (c *LoadClaim) Finish() { c.finished = true }

// Release ends the claim and wakes the waiting readers. Idempotent.
func (c *LoadClaim) Release() {
	if c.released {
		return
	}
	c.released = true
	x := c.index
	x.loadMu.Lock()
	if c.finished {
		x.load = loadDone
	} else {
		x.load = loadNotStarted
	}
	x.loadMu.Unlock()
	x.loadChanged.Broadcast()
}

// ClaimLoad takes the load for the startup pass. nil when a scan already ran
// or is running.
func (x *RunStateIndex) ClaimLoad() *LoadClaim {
	x.loadMu.Lock()
	defer x.loadMu.Unlock()
	if x.load != loadNotStarted {
		return nil
	}
	x.load = loadRunning
	return &LoadClaim{index: x}
}

// EnsureLoaded blocks until the index holds every session on disk, scanning
// here when no one else has.
func (x *RunStateIndex) EnsureLoaded(rt *core.Runtime) error {
	x.loadMu.Lock()
	for x.load == loadRunning {
		x.loadChanged.Wait()
	}
	if x.load == loadDone {
		x.loadMu.Unlock()
		return nil
	}
	x.load = loadRunning
	x.loadMu.Unlock()

	claim := &LoadClaim{index: x}
	defer claim.Release()
	if err := ScanAllMetadata(rt, func(*model.SessionMetadata) {}); err != nil {
		return err
	}
	claim.Finish()
	return nil
}

// Snapshot returns the entries of sessionIDs in that order, skipping unknown
// sessions. Rust: snapshot(Some(ids)).
func (x *RunStateIndex) Snapshot(sessionIDs []string) []model.PersistedRunState {
	x.mu.Lock()
	defer x.mu.Unlock()
	out := make([]model.PersistedRunState, 0, len(sessionIDs))
	for _, id := range sessionIDs {
		if state, ok := x.sessions[id]; ok {
			out = append(out, state)
		}
	}
	return out
}

// SnapshotAll returns every entry, in no particular order. Rust:
// snapshot(None).
func (x *RunStateIndex) SnapshotAll() []model.PersistedRunState {
	x.mu.Lock()
	defer x.mu.Unlock()
	out := make([]model.PersistedRunState, 0, len(x.sessions))
	for _, state := range x.sessions {
		out = append(out, state)
	}
	return out
}

// UnfinishedSessionIDs are the sessions with a Running or Resumable run on
// disk: the only ones run recovery can change.
func (x *RunStateIndex) UnfinishedSessionIDs() []string {
	x.mu.Lock()
	defer x.mu.Unlock()
	var ids []string
	for _, state := range x.sessions {
		if state.HasUnfinishedRun {
			ids = append(ids, state.SessionID)
		}
	}
	return ids
}

// UnfinishedSessionIDs waits for the runtime's index and returns its
// unfinished sessions. Blocking. Rust: run_state_index::unfinished_session_ids.
func UnfinishedSessionIDs(rt *core.Runtime) ([]string, error) {
	index := RunStateIndexFor(rt)
	if err := index.EnsureLoaded(rt); err != nil {
		return nil, err
	}
	return index.UnfinishedSessionIDs(), nil
}

// LoadedRunStateIndex waits for the runtime's index. Blocking; Go callers
// need no spawn_blocking. Rust: run_state_index::loaded_index.
func LoadedRunStateIndex(rt *core.Runtime) (*RunStateIndex, error) {
	index := RunStateIndexFor(rt)
	if err := index.EnsureLoaded(rt); err != nil {
		return nil, err
	}
	return index, nil
}
