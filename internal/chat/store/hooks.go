package store

import (
	"context"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/projects"
)

// Hooks into lower packages, and the one pure-storage command.
func init() {
	registry.SetRunLoader(loadRegistryRuns)
	registry.SetRunCanceller(MarkRunningRunCancelled)
	registry.SetSessionLister(func(rt *core.Runtime, worktreeID string) ([]string, error) {
		sessions, err := LoadSessions(rt, worktreeID)
		if err != nil {
			return nil, err
		}
		ids := make([]string, len(sessions.Sessions))
		for i := range sessions.Sessions {
			ids[i] = sessions.Sessions[i].ID
		}
		return ids, nil
	})
	projects.SetBaseSessionRestorer(func(rt *core.Runtime, projectID, worktreeID string) error {
		_, err := RestoreBaseSessions(rt, projectID, worktreeID)
		return err
	})

	// projects/commands.rs cleanup_combined_contexts: storage only, and
	// projects cannot import this package.
	core.Command("cleanup_combined_contexts", func(_ context.Context, rt *core.Runtime, _ struct{}) (uint32, error) {
		return CleanupOrphanedCombinedContexts(rt)
	})
}

func loadRegistryRuns(rt *core.Runtime, sessionID string) (registry.SessionRuns, bool) {
	metadata, err := LoadMetadata(rt, sessionID)
	if err != nil || metadata == nil {
		return registry.SessionRuns{}, false
	}
	runs := make([]registry.RunInfo, len(metadata.Runs))
	for i := range metadata.Runs {
		run := &metadata.Runs[i]
		backend := ""
		if run.Backend != nil {
			backend = run.Backend.String()
		}
		runs[i] = registry.RunInfo{
			RunID:         run.RunID,
			UserMessageID: run.UserMessageID,
			Backend:       backend,
			Running:       run.Status == model.RunRunning,
		}
	}
	return registry.SessionRuns{Runs: runs, StatusVersion: metadata.StatusVersion}, true
}
