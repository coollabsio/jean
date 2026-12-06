package chatops

import (
	"context"
	"log"
	"sync"
	"time"

	"github.com/coollabsio/jean/internal/chat/sessions"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/integrations/github"
	"github.com/coollabsio/jean/internal/projects"
)

// cleanup_deleted_items: the retention purge of closed sessions and legacy
// archived worktrees, then the orphan janitors
// (jean-core/src/projects/commands.rs). Like Rust's initialize_runtime, it
// runs at startup and then daily.

// lcRetentionDays is how long a closed session stays on disk
// (DELETED_ITEM_RETENTION_DAYS).
const lcRetentionDays = 30

func init() {
	core.CommandRequired("cleanup_deleted_items", nil, func(_ context.Context, rt *core.Runtime, _ struct{}) (*CleanupResult, error) {
		return lcCleanupDeletedItems(rt)
	})
	core.OnStart(lcStartPurgeLoop)
	core.OnStop(lcStopPurgeLoop)
}

// CleanupResult is the result of cleanup_deleted_items.
type CleanupResult struct {
	DeletedWorktrees     uint32 `json:"deleted_worktrees"`
	DeletedSessions      uint32 `json:"deleted_sessions"`
	DeletedContexts      uint32 `json:"deleted_contexts"`
	DeletedOrphanIndexes uint32 `json:"deleted_orphan_indexes"`
}

func lcCleanupDeletedItems(rt *core.Runtime) (*CleanupResult, error) {
	cutoff := uint64(0)
	if now := core.NowSecs(); now > lcRetentionDays*86400 {
		cutoff = now - lcRetentionDays*86400
	}
	result := &CleanupResult{}

	// Nothing archives worktrees any more: this drains the ones an older Jean
	// archived (archived_at set) once they pass the cutoff.
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		return nil, err
	}
	for _, w := range data.Worktrees {
		if w.ArchivedAt == nil || *w.ArchivedAt >= cutoff {
			continue
		}
		recordsMu.Lock()
		current, err := projects.LoadProjectsData(rt)
		if err == nil {
			current.RemoveWorktree(w.ID)
			err = projects.SaveProjectsData(rt, current)
		}
		recordsMu.Unlock()
		if err != nil {
			return nil, err
		}
		if p := data.FindProject(w.ProjectID); p != nil && w.SessionType != projects.SessionBase {
			if err := removeWorktree(p.Path, w.Path); err != nil {
				log.Printf("Failed to remove worktree (may be gone): %v", err)
			}
			if err := deleteBranch(p.Path, w.Branch); err != nil {
				log.Printf("Failed to delete branch (may be gone): %v", err)
			}
		}
		lcDeleteSessionFiles(rt, w.ID, lcSessionIDs(rt, w.ID))
		result.DeletedWorktrees++
	}

	// Sessions closed before the cutoff, in active worktrees.
	data, err = projects.LoadProjectsData(rt)
	if err != nil {
		return nil, err
	}
	for _, w := range data.Worktrees {
		if w.ArchivedAt != nil {
			continue
		}
		ws, err := store.LoadSessions(rt, w.ID)
		if err != nil {
			log.Printf("Skipping purge for worktree %s: %v", w.ID, err)
			continue
		}
		for _, s := range ws.Sessions {
			if s.ArchivedAt == nil || *s.ArchivedAt >= cutoff {
				continue
			}
			if err := sessions.PurgeSession(rt, w.ID, s.ID); err != nil {
				log.Printf("Failed to purge session %s: %v", s.ID, err)
				continue
			}
			result.DeletedSessions++
		}
	}

	// Orphaned indexes first, so the data janitor sees their sessions as orphans.
	result.DeletedOrphanIndexes, _ = store.CleanupOrphanedSessionIndexes(rt)
	_, _ = store.CleanupOrphanedSessionData(rt)
	result.DeletedContexts, _ = github.CleanupOrphanedContexts(rt, lcRetentionDays)
	_, _ = store.CleanupOrphanedCombinedContexts(rt)
	return result, nil
}

// The startup-and-daily purge loop of each started runtime.
var lcPurgeLoops sync.Map // *core.Runtime -> chan struct{}

func lcStartPurgeLoop(rt *core.Runtime) {
	stop := make(chan struct{})
	if _, loaded := lcPurgeLoops.LoadOrStore(rt, stop); loaded {
		return
	}
	go func() {
		for {
			if _, err := lcCleanupDeletedItems(rt); err != nil {
				log.Printf("Deleted-item purge failed: %v", err)
			}
			select {
			case <-stop:
				return
			case <-time.After(24 * time.Hour):
			}
		}
	}()
}

func lcStopPurgeLoop(rt *core.Runtime) {
	if stop, ok := lcPurgeLoops.LoadAndDelete(rt); ok {
		close(stop.(chan struct{}))
	}
}
