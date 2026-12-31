// Package registry tracks the chat runs Jean manages: backend processes by
// session, OpenCode cancel flags, Codex app-server turns, and in-flight sends.
//
// Leaf package: it must not import chat backends, chat storage, or CLI
// packages, because they import it. The cancel paths reach those packages
// through hooks they install from init() (see hooks.go).
package registry

import (
	"context"
	"log"
	"runtime"
	"sort"
	"sync"

	"github.com/coollabsio/jean/internal/platform"
)

// CancelFlag is the cancel signal of a turn without a process to kill
// (OpenCode runs over HTTP). Its identity matters: owned cleanup removes a
// session's flag only while it is still this pointer.
type CancelFlag struct {
	ctx    context.Context
	cancel context.CancelFunc
}

// NewCancelFlag returns a flag whose context ends when the flag is cancelled
// or parent ends.
func NewCancelFlag(parent context.Context) *CancelFlag {
	ctx, cancel := context.WithCancel(parent)
	return &CancelFlag{ctx: ctx, cancel: cancel}
}

// Cancel sets the flag. Safe to call more than once.
func (f *CancelFlag) Cancel() { f.cancel() }

// Cancelled reports whether the flag was set.
func (f *CancelFlag) Cancelled() bool { return f.ctx.Err() != nil }

// Context ends when the flag is set. Pass it to the turn's HTTP requests.
func (f *CancelFlag) Context() context.Context { return f.ctx }

type cancelEntry struct {
	flag              *CancelFlag
	opencodeSessionID string // "" until UpdateCancelFlagContext
	workingDir        string
	// The turn runs on an OpenCode server that outlives Jean.
	survivable bool
}

type codexTurn struct{ threadID, turnID string }

// One mutex guards all registry state. A single lock makes every compound check (claim + started, process + detached)
// atomic and removes lock-order concerns.
var (
	mu sync.Mutex
	// Backend process PID by session id.
	processes = map[string]int{}
	// Sessions in processes whose process survives Jean quitting (Claude CLI,
	// host-backed Pi/Grok/Kimi/Antigravity/Muse runs).
	detached = map[string]struct{}{}
	// Sessions cancelled before their process, flag, or turn was registered.
	// The next registration cancels at once.
	pendingCancels = map[string]struct{}{}
	cancelFlags    = map[string]cancelEntry{}
	codexTurns     = map[string]codexTurn{}
	// Sessions whose Codex and OpenCode approvals are auto-accepted (the
	// turn runs in yolo, or the user chose yolo mid-turn, issue #328).
	yoloSessions = map[string]struct{}{}
	// Monitors a session waits for after its reply is complete.
	monitorWaits = map[string]string{}
	// Sessions with a send_chat_message call in flight, by claim generation.
	// Closes the window before a process is registered in which two sends
	// could both pass the "actively managed" check (#329).
	activeSends = map[string]uint64{}
	// Claim generation of sends that registered a process, flag, or turn.
	startedSends          = map[string]uint64{}
	nextGeneration uint64 = 1
)

// markSendStartedLocked records that the current send of sessionID
// registered something. Caller holds mu.
func markSendStartedLocked(sessionID string) {
	if generation, ok := activeSends[sessionID]; ok {
		startedSends[sessionID] = generation
	}
}

// currentSendStartedLocked reports whether the current send of sessionID
// registered a process, flag, or turn. Caller holds mu.
func currentSendStartedLocked(sessionID string) bool {
	active, ok := activeSends[sessionID]
	if !ok {
		return false
	}
	started, ok := startedSends[sessionID]
	return ok && started == active
}

func takePendingCancelLocked(sessionID string) bool {
	_, ok := pendingCancels[sessionID]
	delete(pendingCancels, sessionID)
	return ok
}

// SendClaim is the in-flight send slot of a session. Release it on every
// return path (defer claim.Release()).
type SendClaim struct {
	sessionID  string
	generation uint64
}

// TryAcquireSendClaim takes the send slot of sessionID. It returns false when
// another send holds it.
func TryAcquireSendClaim(sessionID string) (*SendClaim, bool) {
	mu.Lock()
	defer mu.Unlock()
	if _, held := activeSends[sessionID]; held {
		return nil, false
	}
	generation := nextGeneration
	nextGeneration++
	activeSends[sessionID] = generation
	return &SendClaim{sessionID: sessionID, generation: generation}, true
}

// Release frees the slot unless cancel already released it and a newer send
// took it. Safe to call more than once.
func (c *SendClaim) Release() {
	mu.Lock()
	defer mu.Unlock()
	if activeSends[c.sessionID] == c.generation {
		delete(activeSends, c.sessionID)
	}
	if startedSends[c.sessionID] == c.generation {
		delete(startedSends, c.sessionID)
	}
}

// ReleaseActiveSend frees the send slot after cancel, so a follow-up prompt is
// not rejected while the cancelled send tears down (#329).
func ReleaseActiveSend(sessionID string) {
	mu.Lock()
	_, held := activeSends[sessionID]
	delete(activeSends, sessionID)
	mu.Unlock()
	if held {
		log.Printf("[SendChat] released active send claim after cancel session=%s", sessionID)
	}
}

// HasActiveSend reports whether a send holds the slot of sessionID.
func HasActiveSend(sessionID string) bool {
	mu.Lock()
	defer mu.Unlock()
	_, held := activeSends[sessionID]
	return held
}

// RegisterProcess records the backend process of a session. When the session
// was cancelled before this call, it kills the process tree and returns false.
func RegisterProcess(sessionID string, pid int) bool {
	mu.Lock()
	if takePendingCancelLocked(sessionID) {
		mu.Unlock()
		log.Printf("[Registry] Session %s was cancelled before process registered, killing PID %d", sessionID, pid)
		_ = platform.KillProcessTree(pid)
		_ = platform.KillProcess(pid)
		return false
	}
	processes[sessionID] = pid
	markSendStartedLocked(sessionID)
	mu.Unlock()
	return true
}

// RegisterDetachedProcess is RegisterProcess for a process that survives Jean
// quitting (Claude CLI, host-backed runs), so it does not block app exit.
func RegisterDetachedProcess(sessionID string, pid int) bool {
	if !RegisterProcess(sessionID, pid) {
		return false
	}
	mu.Lock()
	detached[sessionID] = struct{}{}
	mu.Unlock()
	return true
}

// UnregisterProcess removes the process entry of a session.
func UnregisterProcess(sessionID string) {
	mu.Lock()
	delete(processes, sessionID)
	delete(detached, sessionID)
	mu.Unlock()
}

// UnregisterProcessIfOwned removes the process entry only while it is still
// pid, so the tailer of a cancelled run cannot remove a newer run's entry.
func UnregisterProcessIfOwned(sessionID string, pid int) {
	mu.Lock()
	defer mu.Unlock()
	if current, ok := processes[sessionID]; !ok || current != pid {
		return
	}
	delete(processes, sessionID)
	delete(detached, sessionID)
}

// IsProcessRegistered reports whether pid is still the session's process:
// false after cancel removed it or a newer run replaced it.
func IsProcessRegistered(sessionID string, pid int) bool {
	mu.Lock()
	defer mu.Unlock()
	current, ok := processes[sessionID]
	return ok && current == pid
}

// RegisterCancelFlag records the cancel flag of an OpenCode turn. When the
// session was cancelled before this call, it sets the flag and returns false.
func RegisterCancelFlag(sessionID string, flag *CancelFlag) bool {
	mu.Lock()
	if takePendingCancelLocked(sessionID) {
		mu.Unlock()
		log.Printf("Session %s was cancelled before cancel flag registered, setting flag", sessionID)
		flag.Cancel()
		return false
	}
	cancelFlags[sessionID] = cancelEntry{flag: flag}
	markSendStartedLocked(sessionID)
	mu.Unlock()
	return true
}

// UpdateCancelFlagContext stores the OpenCode session id and working
// directory of a registered flag, so cancel can interrupt the server turn.
func UpdateCancelFlagContext(sessionID, opencodeSessionID, workingDir string) {
	mu.Lock()
	defer mu.Unlock()
	if entry, ok := cancelFlags[sessionID]; ok {
		entry.opencodeSessionID = opencodeSessionID
		entry.workingDir = workingDir
		cancelFlags[sessionID] = entry
	}
}

// MarkCancelFlagSurvivable marks the session's OpenCode turn as one that
// survives Jean quitting (a recorded OpenCode turn on Unix).
func MarkCancelFlagSurvivable(sessionID string) {
	mu.Lock()
	defer mu.Unlock()
	if entry, ok := cancelFlags[sessionID]; ok {
		entry.survivable = true
		cancelFlags[sessionID] = entry
	}
}

// SessionOfOpenCodeTurn returns the Jean session whose running turn uses the
// OpenCode session.
func SessionOfOpenCodeTurn(opencodeSessionID string) (sessionID string, ok bool) {
	if opencodeSessionID == "" {
		return "", false
	}
	mu.Lock()
	defer mu.Unlock()
	for id, entry := range cancelFlags {
		if entry.opencodeSessionID == opencodeSessionID {
			return id, true
		}
	}
	return "", false
}

// OpenCodeSessionID returns the OpenCode session id of the running turn, set
// by UpdateCancelFlagContext. Available mid-run, before it is persisted, so
// steering can find the live session.
func OpenCodeSessionID(sessionID string) (string, bool) {
	mu.Lock()
	defer mu.Unlock()
	entry, ok := cancelFlags[sessionID]
	if !ok || entry.opencodeSessionID == "" {
		return "", false
	}
	return entry.opencodeSessionID, true
}

// RegisterCodexTurn records the Codex app-server turn of a session. When the
// session was cancelled before this call, it interrupts the turn and returns
// false.
func RegisterCodexTurn(sessionID, threadID, turnID string) bool {
	mu.Lock()
	if takePendingCancelLocked(sessionID) {
		mu.Unlock()
		log.Printf("Session %s was cancelled before turn registered, interrupting", sessionID)
		interruptCodexTurn(threadID, turnID)
		return false
	}
	codexTurns[sessionID] = codexTurn{threadID: threadID, turnID: turnID}
	markSendStartedLocked(sessionID)
	mu.Unlock()
	return true
}

// UnregisterCodexTurn removes the Codex turn of a session.
func UnregisterCodexTurn(sessionID string) {
	mu.Lock()
	delete(codexTurns, sessionID)
	mu.Unlock()
}

// CodexTurn returns the registered Codex thread and turn of a session. Used by
// turn/steer.
func CodexTurn(sessionID string) (threadID, turnID string, ok bool) {
	mu.Lock()
	defer mu.Unlock()
	turn, ok := codexTurns[sessionID]
	return turn.threadID, turn.turnID, ok
}

// SetYoloAutoApprove turns automatic approvals of the running turn on or off
// (Codex, OpenCode, Claude Supervised, Run environments).
// Every turn sets it from its own mode when it starts or resumes, so a value
// from an earlier turn never carries over.
func SetYoloAutoApprove(sessionID string, enabled bool) {
	mu.Lock()
	defer mu.Unlock()
	if enabled {
		yoloSessions[sessionID] = struct{}{}
	} else {
		delete(yoloSessions, sessionID)
	}
}

// IsYoloAutoApprove reports whether approvals are auto-accepted.
func IsYoloAutoApprove(sessionID string) bool {
	mu.Lock()
	defer mu.Unlock()
	_, ok := yoloSessions[sessionID]
	return ok
}

// SetMonitorWait records which Monitors the session waits for after its reply
// is complete. "" ends the wait.
func SetMonitorWait(sessionID, description string) {
	mu.Lock()
	defer mu.Unlock()
	if description == "" {
		delete(monitorWaits, sessionID)
		return
	}
	monitorWaits[sessionID] = description
}

// MonitorWait returns the Monitors the session waits for, "" for none.
func MonitorWait(sessionID string) string {
	mu.Lock()
	defer mu.Unlock()
	return monitorWaits[sessionID]
}

// CleanupSessionRegistrations removes all registry state of a session after a
// backend crash or panic. It leaves the send claim alone.
func CleanupSessionRegistrations(sessionID string) {
	mu.Lock()
	pid, hadPID := processes[sessionID]
	_, hadFlag := cancelFlags[sessionID]
	_, hadTurn := codexTurns[sessionID]
	hadPending := takePendingCancelLocked(sessionID)
	delete(processes, sessionID)
	delete(detached, sessionID)
	delete(cancelFlags, sessionID)
	delete(codexTurns, sessionID)
	delete(yoloSessions, sessionID)
	mu.Unlock()
	if hadPID || hadPending || hadFlag || hadTurn {
		log.Printf("[Registry] cleaned stale state for session=%s pid=%d pending=%t cancel_flag=%t codex_turn=%t",
			sessionID, pid, hadPending, hadFlag, hadTurn)
	}
}

// AnyProcess makes CleanupOwnedSessionRegistrations remove the process entry
// whatever its pid.
const AnyProcess = -1

// CleanupOwnedSessionRegistrations removes the state a finished send owns.
// After cancel released the claim, a newer send may own the session's
// entries, so it only removes what still matches this run (#329):
//
//   - pid: AnyProcess removes any process entry, 0 skips process cleanup
//     (OpenCode has no process), any other value removes the entry only while
//     it is that pid.
//   - flag: nil removes any cancel flag, otherwise only this flag.
//
// It never removes a Codex turn; the Codex path unregisters its own.
func CleanupOwnedSessionRegistrations(sessionID string, pid int, flag *CancelFlag) {
	mu.Lock()
	removedPID := false
	if current, ok := processes[sessionID]; ok && pid != 0 && (pid == AnyProcess || current == pid) {
		delete(processes, sessionID)
		delete(detached, sessionID)
		removedPID = true
	}
	removedFlag := false
	if entry, ok := cancelFlags[sessionID]; ok && (flag == nil || entry.flag == flag) {
		delete(cancelFlags, sessionID)
		removedFlag = true
	}
	// Clear a pre-registration cancel only when nothing else manages the
	// session: a newer send may be mid-registration.
	removedPending := false
	if !isActivelyManagedLocked(sessionID) {
		removedPending = takePendingCancelLocked(sessionID)
	}
	mu.Unlock()
	if removedPID || removedPending || removedFlag {
		log.Printf("[Registry] cleaned owned state for session=%s pid_removed=%t pending=%t cancel_flag=%t",
			sessionID, removedPID, removedPending, removedFlag)
	}
}

// ClearPendingCancel drops a queued pre-registration cancel, so a stale cancel
// from an idle-cancel race cannot stop the next run.
func ClearPendingCancel(sessionID string) bool {
	mu.Lock()
	defer mu.Unlock()
	return takePendingCancelLocked(sessionID)
}

// RunningSessions returns the actively managed session ids, sorted.
func RunningSessions() []string {
	managed := ActivelyManagedSessions()
	ids := make([]string, 0, len(managed))
	for id := range managed {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// ActivelyManagedSessions returns the sessions with a process, cancel flag,
// Codex turn, or in-flight send. recover_incomplete_runs skips them.
func ActivelyManagedSessions() map[string]bool {
	mu.Lock()
	defer mu.Unlock()
	sessions := make(map[string]bool, len(processes)+len(cancelFlags)+len(codexTurns)+len(activeSends))
	for id := range processes {
		sessions[id] = true
	}
	for id := range cancelFlags {
		sessions[id] = true
	}
	for id := range codexTurns {
		sessions[id] = true
	}
	for id := range activeSends {
		sessions[id] = true
	}
	return sessions
}

// IsSessionActivelyManaged reports whether a session has a process, cancel
// flag, Codex turn, or in-flight send. resume_session uses it to avoid a
// duplicate tail.
func IsSessionActivelyManaged(sessionID string) bool {
	mu.Lock()
	defer mu.Unlock()
	return isActivelyManagedLocked(sessionID)
}

func isActivelyManagedLocked(sessionID string) bool {
	_, process := processes[sessionID]
	_, flag := cancelFlags[sessionID]
	_, turn := codexTurns[sessionID]
	_, send := activeSends[sessionID]
	return process || flag || turn || send
}

// HasNonsurvivableRunningSessions reports whether a running session would die
// with Jean: OpenCode turns not marked survivable (recorded turns live on),
// non-detached processes, and Codex turns on Windows.
func HasNonsurvivableRunningSessions() bool {
	mu.Lock()
	defer mu.Unlock()
	for _, entry := range cancelFlags {
		if !entry.survivable {
			return true
		}
	}
	if runtime.GOOS == "windows" && len(codexTurns) > 0 {
		return true
	}
	for id := range processes {
		if _, ok := detached[id]; !ok {
			return true
		}
	}
	return false
}
