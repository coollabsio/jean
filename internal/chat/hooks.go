package chat

import (
	"context"
	"log"
	"time"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/queue"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/chat/sessions"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/projects"
	"github.com/coollabsio/jean/internal/server"
	"github.com/coollabsio/jean/internal/terminal"
)

// The hooks the chat orchestrator installs in lower packages, and the
// startup pass.

func init() {
	terminal.SetTerminalContextBuilder(terminalContextContent)
	projects.CancelWorktreeProcesses = registry.CancelProcessesForWorktree
	server.SetInitChat(initChat{})
	core.OnStart(func(rt *core.Runtime) {
		startStartupScan(rt)
		startAuthFailureListener(rt)
		if err := ensureAgentTempRoot(agentTempRoot); err != nil {
			log.Printf("[chat] agent temp folder not ready: %v", err)
		}
	})
}

// startStartupScan runs one background pass over session metadata: restore
// wakeups, recover and resume runs, report delegated runs. Run-state readers
// wait for it; the claim is taken here, before the pass starts, so they
// never read an unloaded index.
func startStartupScan(rt *core.Runtime) {
	claim := store.RunStateIndexFor(rt).ClaimLoad()
	go runStartupScan(rt, claim)
}

func runStartupScan(rt *core.Runtime, claim *store.LoadClaim) {
	if claim != nil {
		defer claim.Release()
	}
	started := time.Now()
	var wakeups []queue.PersistedWakeup
	var delegations []queue.DelegationLink
	err := store.ScanAllMetadata(rt, func(m *model.SessionMetadata) {
		if m.ScheduledWakeup != nil {
			wakeups = append(wakeups, queue.PersistedWakeup{SessionID: m.ID, WorktreeID: m.WorktreeID, Wakeup: *m.ScheduledWakeup})
		}
		if m.DelegatedBy != nil {
			delegations = append(delegations, queue.DelegationLink{SessionID: m.ID, Link: *m.DelegatedBy})
		}
	})
	if err != nil {
		log.Printf("Startup session scan failed: %v", err)
		return
	}
	scanned := time.Since(started)
	queue.RestoreWakeups(wakeups)
	unfinished := store.RunStateIndexFor(rt).UnfinishedSessionIDs()
	resumeRecoveredRuns(rt, store.RecoverIncompleteRunsFor(rt, unfinished))
	queue.ReportArmedLinksOnStartup(rt, delegations)
	if claim != nil {
		claim.Finish()
	}
	log.Printf("Startup session pass took %v (metadata scan %v)", time.Since(started), scanned)
}

// initChat is the chat side of /api/init, built on the session reads.
type initChat struct{}

// StartupScanFinished waits for the startup pass.
func (initChat) StartupScanFinished(ctx context.Context, rt *core.Runtime) error {
	done := make(chan error, 1)
	go func() {
		_, err := store.LoadedRunStateIndex(rt)
		done <- err
	}()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (initChat) WorktreeSessions(_ context.Context, rt *core.Runtime, worktreeID, _ string) (model.WorktreeSessions, error) {
	return sessions.GetSessions(rt, worktreeID, true)
}

func (initChat) Session(_ context.Context, rt *core.Runtime, worktreeID, worktreePath, sessionID string, messageLimit uint32) (model.Session, error) {
	limit := int(messageLimit)
	session, err := sessions.GetSession(rt, worktreeID, worktreePath, sessionID, &limit)
	sessions.TrimHistory(session.Messages)
	return session, err
}

func (initChat) RunStates(_ context.Context, rt *core.Runtime) ([]model.RunState, error) {
	return sessions.GetRunStates(rt, nil)
}
