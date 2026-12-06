package registry

import (
	"log"

	"github.com/coollabsio/jean/internal/core"
)

// The cancel paths call into chat storage, the run log, and the backends.
// Those packages sit above this one, so they install hooks from init().
// A missing hook acts as if the call found nothing: no metadata, no sessions,
// no host to abort.

// RunInfo is the part of a run entry (chat/types.rs RunEntry) the registry
// reads.
type RunInfo struct {
	RunID         string
	UserMessageID string
	// Backend is the serialized Backend ("claude", "pi", "grok", ...), "" when
	// the run did not record one.
	Backend string
	// Running is RunStatus::Running.
	Running bool
}

// SessionRuns is the part of session metadata the registry reads.
type SessionRuns struct {
	Runs          []RunInfo // oldest first, as in metadata.runs
	StatusVersion uint64
}

// RunLoader returns the runs of a session, false when it has no metadata.
// Mirrors storage::load_metadata.
type RunLoader func(rt *core.Runtime, sessionID string) (SessionRuns, bool)

// HostAborter asks the detached host of a backend to abort the run before its
// process is killed. It returns true to keep the process alive (the warm Grok
// host stays for the next prompt). Called on Unix only.
type HostAborter func(rt *core.Runtime, sessionID, runID string) (keepProcess bool)

type hostAborter struct {
	backend string
	abort   HostAborter
}

var (
	loadRuns         RunLoader
	markRunCancelled func(rt *core.Runtime, sessionID string) error
	listSessions     func(rt *core.Runtime, worktreeID string) ([]string, error)
	codexInterrupter func(threadID, turnID string) error
	opencodeAborter  func(opencodeSessionID, workingDir string)
	hostAborters     []hostAborter
)

// SetRunLoader installs storage::load_metadata. Chat storage calls it.
func SetRunLoader(fn RunLoader) { loadRuns = fn }

// SetRunCanceller installs run_log::mark_running_run_cancelled. Chat storage
// calls it.
func SetRunCanceller(fn func(rt *core.Runtime, sessionID string) error) { markRunCancelled = fn }

// SetSessionLister installs the session ids of a worktree
// (storage::load_sessions_by_id), used by CancelProcessesForWorktree.
func SetSessionLister(fn func(rt *core.Runtime, worktreeID string) ([]string, error)) {
	listSessions = fn
}

// SetCodexInterrupter installs codex_server::interrupt_turn. The Codex backend
// calls it. The registry runs it on its own goroutine.
func SetCodexInterrupter(fn func(threadID, turnID string) error) { codexInterrupter = fn }

// SetOpenCodeAborter installs the server-side abort of an OpenCode turn
// (1.x POST /session/{id}/abort, 2.x POST /api/session/{id}/interrupt). The
// OpenCode backend calls it. workingDir is "" when unknown. The registry runs
// it on its own goroutine.
func SetOpenCodeAborter(fn func(opencodeSessionID, workingDir string)) { opencodeAborter = fn }

// RegisterHostAborter installs the detached-host abort of a backend (Rust
// try_abort_{pi_rpc,grok_acp,kimi_acp,muse_msp}_host). On cancel the registry
// passes it the session's latest running run of that backend.
func RegisterHostAborter(backend string, fn HostAborter) {
	hostAborters = append(hostAborters, hostAborter{backend: backend, abort: fn})
}

func loadSessionRuns(rt *core.Runtime, sessionID string) (SessionRuns, bool) {
	if loadRuns == nil {
		return SessionRuns{}, false
	}
	return loadRuns(rt, sessionID)
}

func markRunningRunCancelled(rt *core.Runtime, sessionID string) {
	if markRunCancelled == nil {
		return
	}
	if err := markRunCancelled(rt, sessionID); err != nil {
		log.Printf("Failed to mark run as cancelled in manifest: %v", err)
	}
}

func interruptCodexTurn(threadID, turnID string) {
	interrupt := codexInterrupter
	if interrupt == nil {
		log.Printf("Codex: no interrupter installed for turn %s", turnID)
		return
	}
	go func() {
		if err := interrupt(threadID, turnID); err != nil {
			log.Printf("Failed to interrupt Codex turn: %v", err)
		}
	}()
}

// AbortOpenCodeSession sends the server-side abort of an OpenCode turn in the
// background. The local cancel flag still lets the request return promptly
// when the abort is slow or fails.
func AbortOpenCodeSession(opencodeSessionID, workingDir string) {
	abort := opencodeAborter
	if abort == nil {
		log.Printf("OpenCode: no aborter installed for session %s", opencodeSessionID)
		return
	}
	go abort(opencodeSessionID, workingDir)
}
