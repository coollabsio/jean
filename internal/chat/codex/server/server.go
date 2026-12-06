package server

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coollabsio/jean/internal/chat/codex/internal/jv"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/proc"
	"github.com/coollabsio/jean/internal/chat/store"
	clicodex "github.com/coollabsio/jean/internal/cli/codex"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/preferences"
)

// transport is how Jean talks to the app-server: the piped stdio child
// (Windows, JEAN_CODEX_STDIO=1) or the WebSocket over a Unix socket to a
// detached server.
type transport interface {
	// write sends one JSON-RPC message (without a trailing newline).
	write(line string) error
	// close drops the connection without touching the server process (Rust:
	// dropping the transport).
	close()
	// kill stops the server process and removes its socket file.
	kill(serverPID int)
	isSocket() bool
	// socketPath is the socket file of the socket transport, nil for stdio.
	socketPath() *string
}

type rpcResult struct {
	result any
	err    error
}

// pendingRequests maps request ids to the waiter of their response.
type pendingRequests struct {
	mu sync.Mutex
	m  map[uint64]chan rpcResult
}

func newPendingRequests() *pendingRequests {
	return &pendingRequests{m: map[uint64]chan rpcResult{}}
}

func (p *pendingRequests) add(id uint64) chan rpcResult {
	ch := make(chan rpcResult, 1)
	p.mu.Lock()
	p.m[id] = ch
	p.mu.Unlock()
	return ch
}

func (p *pendingRequests) take(id uint64) (chan rpcResult, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	ch, ok := p.m[id]
	delete(p.m, id)
	return ch, ok
}

func (p *pendingRequests) len() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.m)
}

// failAll answers every waiter with "Server died". Rust: fail_pending_requests.
func (p *pendingRequests) failAll() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for id, ch := range p.m {
		ch <- rpcResult{err: errors.New("Server died")}
		delete(p.m, id)
	}
}

// activeSessions maps Codex thread ids to the session consuming their events.
type activeSessions struct {
	mu sync.Mutex
	m  map[string]SessionContext
}

func newActiveSessions() *activeSessions {
	return &activeSessions{m: map[string]SessionContext{}}
}

func (s *activeSessions) put(threadID string, ctx SessionContext) {
	s.mu.Lock()
	old, had := s.m[threadID]
	s.m[threadID] = ctx
	s.mu.Unlock()
	// Rust HashMap::insert drops the replaced sender.
	if had && old.Events != nil && old.Events != ctx.Events {
		old.Events.Close()
	}
}

func (s *activeSessions) remove(threadID string) {
	s.mu.Lock()
	old, had := s.m[threadID]
	delete(s.m, threadID)
	s.mu.Unlock()
	if had && old.Events != nil {
		old.Events.Close()
	}
}

func (s *activeSessions) get(threadID string) (SessionContext, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx, ok := s.m[threadID]
	return ctx, ok
}

func (s *activeSessions) threadIDs() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	ids := make([]string, 0, len(s.m))
	for id := range s.m {
		ids = append(ids, id)
	}
	return ids
}

func (s *activeSessions) isEmpty() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.m) == 0
}

func (s *activeSessions) pushAll(ev Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, ctx := range s.m {
		ctx.Events.Push(ev)
	}
}

func (s *activeSessions) pushTo(threadID string, ev Event) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx, ok := s.m[threadID]
	if ok {
		ctx.Events.Push(ev)
	}
	return ok
}

// conn is the app-server connection. Rust: CodexAppServerInner. dead is the
// connection identity: reconnect code compares pointers (Arc::ptr_eq).
type conn struct {
	transport transport
	serverPID int
	nextID    atomic.Uint64
	pending   *pendingRequests
	sessions  *activeSessions
	dead      *atomic.Bool
}

func newConn(t transport, pid int, pending *pendingRequests, sessions *activeSessions, dead *atomic.Bool) *conn {
	c := &conn{transport: t, serverPID: pid, pending: pending, sessions: sessions, dead: dead}
	c.nextID.Store(1)
	return c
}

var (
	// mu guards current (Rust: the CODEX_SERVER mutex).
	mu      sync.Mutex
	current *conn

	// appRuntime is the runtime of the first EnsureRunning or cleanup (Rust:
	// APP_HANDLE), for the pid file and preference reads.
	appRuntime atomic.Pointer[core.Runtime]

	// usageCount counts EnsureRunning users; at zero an idle shutdown is
	// scheduled.
	usageCount atomic.Int64
	// serverGeneration changes when a server is spawned or adopted, so an
	// idle timer never stops a newer server.
	serverGeneration atomic.Uint64
	// idleEpoch is bumped by every EnsureRunning: only the latest release
	// can shut the server down.
	idleEpoch atomic.Uint64
	// idleTimeoutMs is the idle grace period (tests shorten it).
	idleTimeoutMs atomic.Int64

	// socketReconnectInProgress is true while a reconnect goroutine owns
	// recovery, so EnsureRunning does not open a second transport.
	socketReconnectInProgress atomic.Bool
)

func init() { idleTimeoutMs.Store(600_000) }

func setRuntime(rt *core.Runtime) { appRuntime.CompareAndSwap(nil, rt) }

// --- PID file ---------------------------------------------------------------

// serverPidRecord is the pid file. Rust: ServerPidRecord.
type serverPidRecord struct {
	JeanPID    uint32  `json:"jean_pid"`
	ServerPID  uint32  `json:"server_pid"`
	ProxyPID   *uint32 `json:"proxy_pid,omitempty"`
	SocketPath *string `json:"socket_path,omitempty"`
}

// pidJSONUsesManagedCodexHome reports a pid file written when Jean ran the
// server on a Jean-managed account home. Those homes are gone; the server is
// stopped so the next spawn uses the CLI's own ~/.codex.
func pidJSONUsesManagedCodexHome(data string) bool {
	v, ok := jv.DecodeString(data)
	if !ok || !jv.Has(v, "codex_home") {
		return false
	}
	switch home := jv.Get(v, "codex_home").(type) {
	case nil:
		return false
	case string:
		return strings.TrimSpace(home) != ""
	default:
		return true
	}
}

func pidFilePath() string {
	rt := appRuntime.Load()
	if rt == nil {
		return ""
	}
	return filepath.Join(rt.DataDir, "codex-app-server.pid")
}

func writePidFile(record serverPidRecord) {
	path := pidFilePath()
	if path == "" {
		return
	}
	data, err := model.MarshalCompact(record)
	if err != nil {
		return
	}
	_ = os.WriteFile(path, data, 0o644)
}

func parsePidRecord(data []byte) (serverPidRecord, bool) {
	v, err := jv.Decode(data)
	if err != nil {
		return serverPidRecord{}, false
	}
	jean, ok1 := jv.U64(v, "jean_pid")
	srv, ok2 := jv.U64(v, "server_pid")
	if !ok1 || !ok2 || jean > 0xffffffff || srv > 0xffffffff {
		return serverPidRecord{}, false
	}
	record := serverPidRecord{JeanPID: uint32(jean), ServerPID: uint32(srv)}
	if raw := jv.Get(v, "proxy_pid"); raw != nil {
		p, ok := jv.AsU64(raw)
		if !ok || p > 0xffffffff {
			return serverPidRecord{}, false
		}
		p32 := uint32(p)
		record.ProxyPID = &p32
	}
	if raw := jv.Get(v, "socket_path"); raw != nil {
		s, ok := jv.AsStr(raw)
		if !ok {
			return serverPidRecord{}, false
		}
		record.SocketPath = &s
	}
	return record, true
}

func readPidFile() (serverPidRecord, bool) {
	path := pidFilePath()
	if path == "" {
		return serverPidRecord{}, false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return serverPidRecord{}, false
	}
	return parsePidRecord(data)
}

func removePidFile() {
	if path := pidFilePath(); path != "" {
		_ = os.Remove(path)
	}
}

func removeSocketFile(path *string) {
	if path != nil {
		_ = os.Remove(*path)
	}
}

func recordedServerUsesManagedCodexHome() bool {
	path := pidFilePath()
	if path == "" {
		return false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	return pidJSONUsesManagedCodexHome(string(data))
}

func killRecordedCodexServer(record serverPidRecord) {
	if record.ProxyPID != nil {
		_ = platform.KillProcessTree(int(*record.ProxyPID))
		_ = platform.KillProcess(int(*record.ProxyPID))
	}
	_ = platform.KillProcessTree(int(record.ServerPID))
	_ = platform.KillProcess(int(record.ServerPID))
	removeSocketFile(record.SocketPath)
	removePidFile()
}

// hasIncompleteCodexRuns reports a Codex session with a running or
// resumable run.
func hasIncompleteCodexRuns(rt *core.Runtime) bool {
	ids, err := store.UnfinishedSessionIDs(rt)
	if err != nil {
		return false
	}
	for _, id := range ids {
		metadata, err := store.LoadMetadata(rt, id)
		if err != nil || metadata == nil || metadata.Backend != model.BackendCodex {
			continue
		}
		for _, run := range metadata.Runs {
			if run.Status == model.RunRunning || run.Status == model.RunResumable {
				return true
			}
		}
	}
	return false
}

// --- Lifecycle --------------------------------------------------------------

// CleanupOrphanedServer kills a server left by a previous Jean unless that
// Jean still runs or unfinished Codex runs still need it. Call once at
// startup. Rust: cleanup_orphaned_server.
func CleanupOrphanedServer(rt *core.Runtime) {
	setRuntime(rt)
	path := pidFilePath()
	if path == "" {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	record, ok := parsePidRecord(data)
	if !ok {
		_ = os.Remove(path)
		return
	}
	if record.JeanPID != uint32(os.Getpid()) {
		if platform.IsProcessAlive(int(record.JeanPID)) {
			log.Printf("Preserving codex app-server (pid=%d) owned by live Jean pid=%d", record.ServerPID, record.JeanPID)
			return
		}
		if recordedServerUsesManagedCodexHome() {
			log.Printf("Stopping Codex app-server (pid=%d) that was started with a Jean-managed account home", record.ServerPID)
			killRecordedCodexServer(record)
			return
		}
		// In-flight turns of the previous Jean may still run in the detached
		// server: keep it (and its pid/socket files) so recovery reconnects.
		if hasIncompleteCodexRuns(rt) {
			log.Printf("Preserving orphaned codex app-server (pid=%d, from jean pid=%d) because Codex runs are still incomplete", record.ServerPID, record.JeanPID)
			return
		}
		log.Printf("Cleaning up orphaned codex app-server (pid=%d, from jean pid=%d)", record.ServerPID, record.JeanPID)
		if record.ProxyPID != nil {
			_ = platform.KillProcessTree(int(*record.ProxyPID))
			_ = platform.KillProcess(int(*record.ProxyPID))
		}
		_ = platform.KillProcessTree(int(record.ServerPID))
		_ = platform.KillProcess(int(record.ServerPID))
	}
	removeSocketFile(record.SocketPath)
	_ = os.Remove(path)
}

// ShutdownServer drops the server on Jean exit. A detached server with
// incomplete Codex runs keeps running; only the connection is dropped.
// Rust: shutdown_server.
func ShutdownServer() {
	mu.Lock()
	defer mu.Unlock()
	shutdownServerLocked()
}

func shutdownServerLocked() {
	c := current
	current = nil
	if c == nil {
		return
	}
	if c.transport.isSocket() {
		if rt := appRuntime.Load(); rt != nil && hasIncompleteCodexRuns(rt) {
			log.Printf("Preserving detached codex app-server (pid=%d) — incomplete Codex runs exist", c.serverPID)
			c.transport.close()
			return
		}
	}
	log.Printf("Shutting down codex app-server (pid=%d)", c.serverPID)
	killServer(c)
}

// killServer stops the server process and removes the pid/socket files.
func killServer(c *conn) {
	c.transport.kill(c.serverPID)
	c.transport.close()
	removePidFile()
}

// EnsureRunning spawns, adopts or reconnects the server and initializes it.
// It increments the usage count; the caller must later call
// UnregisterSession, ReleaseUsage or DecrementUsageCount exactly once. The
// server uses the CLI's own Codex home (Jean never sets CODEX_HOME).
func EnsureRunning(rt *core.Runtime) error {
	setRuntime(rt)
	idleEpoch.Add(1)
	usageCount.Add(1)
	if err := ensureRunningInner(rt); err != nil {
		// Roll back so a failed start leaves no phantom user.
		DecrementUsageCount()
		return err
	}
	return nil
}

func useStdioTransport() bool {
	if !socketTransportSupported {
		return true
	}
	return os.Getenv("JEAN_CODEX_STDIO") == "1"
}

func ensureRunningInner(rt *core.Runtime) error {
	mu.Lock()
	locked := true
	unlock := func() {
		if locked {
			locked = false
			mu.Unlock()
		}
	}
	defer unlock()

	if current != nil && !current.dead.Load() {
		return nil
	}

	// A dead socket connection to a live server: a reconnect goroutine may
	// be restoring it. Wait for that instead of opening a second transport.
	if current != nil && current.transport.isSocket() && platform.IsProcessAlive(current.serverPID) {
		pid := current.serverPID
		unlock()
		waitForSocketReconnect(30 * time.Second)
		mu.Lock()
		locked = true
		if current != nil && !current.dead.Load() && current.serverPID == pid {
			return nil
		}
	}

	var reconnectSessions *activeSessions
	if current != nil {
		if !current.dead.Load() {
			return nil
		}
		// For the socket transport a dead connection does not mean a dead
		// server: leave a live process and its files for the adopt path.
		log.Printf("Codex app-server connection died, reconnecting/respawning...")
		old := current
		current = nil
		if old.transport.isSocket() {
			reconnectSessions = old.sessions
			old.transport.close()
			if !platform.IsProcessAlive(old.serverPID) {
				removeSocketFile(old.transport.socketPath())
				removePidFile()
			}
		} else {
			old.transport.kill(old.serverPID)
			removePidFile()
		}
	}

	cliPath := clicodex.ResolveBinary(rt)
	if !platform.ResolvedCLIExists(cliPath) {
		return fmt.Errorf("Codex CLI not found at %s. Please install it in Settings > General.", cliPath)
	}
	// The server is shared and outlives single turns, so a changed value
	// applies from the next server start.
	extraArgs, err := proc.ExtraArgsFor(rt, model.BackendCodex, []string{"app-server", "--listen"})
	if err != nil {
		return err
	}

	if !useStdioTransport() {
		connected := ensureRunningSocket(rt, cliPath, extraArgs, reconnectSessions)
		unlock()
		result := connected
		if result == nil {
			result = doInitialize()
		}
		finishSessionRecovery(result, reconnectSessions)
		return result
	}

	spawned := ensureRunningStdio(cliPath, extraArgs)
	unlock()
	if spawned != nil {
		return spawned
	}
	return doInitialize()
}

// finishSessionRecovery resumes the threads of a restored connection, or
// tells them the server died.
func finishSessionRecovery(result error, sessions *activeSessions) {
	if sessions == nil {
		return
	}
	if result == nil {
		resumeActiveSessions(sessions)
	} else {
		notifySessionsServerDied(sessions)
	}
}

func resumeActiveSessions(sessions *activeSessions) {
	for _, threadID := range sessions.threadIDs() {
		snapshot, err := SendRequest("thread/resume", map[string]any{
			"threadId":               threadID,
			"persistExtendedHistory": true,
		})
		if err != nil {
			log.Printf("Failed to resume Codex thread %s after reconnect: %v", threadID, err)
			notifyThreadServerDied(sessions, threadID)
			continue
		}
		notifyThreadReconnected(sessions, threadID, snapshot)
	}
}

// doInitialize sends initialize and the initialized notification. A failure
// marks the connection failed.
func doInitialize() error {
	if err := doInitializeInner(); err != nil {
		markCurrentConnectionFailed()
		return err
	}
	return nil
}

// initializeTimeout bounds the initialize round trip (Rust: 10 s).
var initializeTimeout = 10 * time.Second

func doInitializeInner() error {
	initParams := map[string]any{
		"clientInfo": map[string]any{
			"name":    "jean",
			"title":   "Jean",
			"version": "1.0.0",
		},
		"capabilities": map[string]any{
			"experimentalApi": true,
		},
	}

	mu.Lock()
	c := current
	if c == nil {
		mu.Unlock()
		return errors.New("Server not running")
	}
	if c.dead.Load() {
		mu.Unlock()
		return errors.New("Codex app-server connection lost")
	}
	id := c.nextID.Add(1) - 1
	// Register before writing: the reader may answer at once.
	ch := c.pending.add(id)
	err := c.transport.write(jv.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"method":  "initialize",
		"id":      id,
		"params":  initParams,
	}))
	connection := c.dead
	mu.Unlock()
	if err != nil {
		return err
	}

	timer := time.NewTimer(initializeTimeout)
	defer timer.Stop()
	select {
	case r := <-ch:
		if r.err != nil {
			return fmt.Errorf("Initialize failed: %v", r.err)
		}
		log.Printf("Codex app-server initialized: %s", jv.Marshal(r.result))
	case <-timer.C:
		clearPendingRequest(id)
		return errors.New("Timed out waiting for Codex app-server initialize")
	}

	mu.Lock()
	defer mu.Unlock()
	c = current
	if c == nil {
		return errors.New("Server not running")
	}
	if c.dead != connection {
		return errors.New("Codex app-server connection changed during initialize")
	}
	if c.dead.Load() {
		return errors.New("Codex app-server connection lost")
	}
	if err := c.transport.write(jv.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"method":  "initialized",
		"params":  map[string]any{},
	})); err != nil {
		return err
	}
	log.Printf("Codex app-server handshake complete")
	return nil
}

func clearPendingRequest(id uint64) {
	mu.Lock()
	defer mu.Unlock()
	if current != nil {
		current.pending.take(id)
	}
}

func markCurrentConnectionFailed() {
	mu.Lock()
	defer mu.Unlock()
	if current != nil && !current.dead.Swap(true) {
		current.pending.failAll()
	}
}

// --- JSON-RPC ---------------------------------------------------------------

// SendRequest sends a JSON-RPC request and waits for its result. The error
// text is the Rust Err(String): the JSON-RPC error message, "Codex
// app-server not running", "Codex app-server connection lost", "Server died".
func SendRequest(method string, params any) (any, error) {
	return sendRequestWithRetry(method, params, true)
}

func sendRequestWithRetry(method string, params any, retryOnReconnect bool) (any, error) {
	mu.Lock()
	c := current
	if c == nil {
		mu.Unlock()
		return nil, errors.New("Codex app-server not running")
	}
	if c.dead.Load() {
		if retryOnReconnect && c.transport.isSocket() && platform.IsProcessAlive(c.serverPID) {
			mu.Unlock()
			waitForSocketReconnect(10 * time.Second)
			return sendRequestWithRetry(method, params, false)
		}
		mu.Unlock()
		return nil, errors.New("Codex app-server connection lost")
	}
	id := c.nextID.Add(1) - 1
	ch := c.pending.add(id)
	if err := c.transport.write(jv.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"method":  method,
		"id":      id,
		"params":  params,
	})); err != nil {
		mu.Unlock()
		return nil, err
	}
	mu.Unlock()
	r := <-ch
	return r.result, r.err
}

func writeCurrent(msg map[string]any) error {
	mu.Lock()
	defer mu.Unlock()
	if current == nil {
		return errors.New("Codex app-server not running")
	}
	return current.transport.write(jv.Marshal(msg))
}

// SendResponse answers a server request (approvals, auth refresh).
func SendResponse(id uint64, result any) error {
	return writeCurrent(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
}

// SendErrorResponse answers a server request with a JSON-RPC error.
func SendErrorResponse(id uint64, code int64, message string) error {
	return writeCurrent(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"error":   map[string]any{"code": code, "message": message},
	})
}

// SendNotification sends a notification (no id, no response).
func SendNotification(method string, params any) error {
	return writeCurrent(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
}

// --- Sessions and usage -----------------------------------------------------

// RegisterSession routes the thread's events to ctx.Events. With no server
// the context is dropped, which disconnects its mailbox (as in Rust).
func RegisterSession(threadID string, ctx SessionContext) {
	mu.Lock()
	c := current
	mu.Unlock()
	if c == nil {
		ctx.Events.Close()
		return
	}
	c.sessions.put(threadID, ctx)
}

// UnregisterSession stops routing the thread's events (closing its mailbox)
// and releases one usage.
func UnregisterSession(threadID string) {
	mu.Lock()
	c := current
	mu.Unlock()
	if c != nil {
		c.sessions.remove(threadID)
	}
	ReleaseUsage()
}

// DecrementUsageCount undoes EnsureRunning's increment when no session was
// registered. It still arms the idle timer when it was the last user: the
// EnsureRunning epoch bump disarmed the earlier timers.
func DecrementUsageCount() {
	if usageCount.Add(-1) == 0 {
		scheduleIdleShutdown()
	}
}

// ReleaseUsage releases one EnsureRunning usage. The last release stops the
// server at once when keep_ai_servers_warm is off, else arms the idle timer.
func ReleaseUsage() {
	if usageCount.Add(-1) != 0 {
		return
	}
	keepWarm := true
	if rt := appRuntime.Load(); rt != nil {
		if prefs, err := preferences.Read(rt); err == nil {
			keepWarm = prefs.KeepAIServersWarm
		}
	}
	if !keepWarm {
		epoch, gen := idleEpoch.Load(), serverGeneration.Load()
		if shutdownIfIdle(epoch, gen, idleWarmingDisabled) != idleToolsRunning {
			return
		}
	}
	scheduleIdleShutdown()
}

type idleShutdownKind int

const (
	// idleTimer: the grace period elapsed; keep the server if Codex runs are
	// incomplete.
	idleTimer idleShutdownKind = iota
	// idleWarmingDisabled: stop even if the just-finished run is still in
	// the incomplete-run manifest.
	idleWarmingDisabled
)

type idleShutdownOutcome int

const (
	idleSuperseded idleShutdownOutcome = iota
	idleToolsRunning
	idleStopped
)

func idleTimeout() time.Duration { return time.Duration(idleTimeoutMs.Load()) * time.Millisecond }

// scheduleIdleShutdown arms a timer for the current epoch. While tool
// commands keep running it re-checks every grace period.
func scheduleIdleShutdown() {
	epoch, gen := idleEpoch.Load(), serverGeneration.Load()
	go func() {
		for {
			time.Sleep(idleTimeout())
			if shutdownIfIdle(epoch, gen, idleTimer) != idleToolsRunning {
				return
			}
		}
	}()
}

// shutdownIfIdle stops the server when nothing used it since epoch and no
// tool command still runs. The check and the kill hold mu, which
// ensureRunningInner also takes, so a concurrent request either supersedes
// this or respawns after it.
func shutdownIfIdle(epoch, gen uint64, kind idleShutdownKind) idleShutdownOutcome {
	mu.Lock()
	defer mu.Unlock()
	if usageCount.Load() != 0 || idleEpoch.Load() != epoch || serverGeneration.Load() != gen {
		return idleSuperseded
	}
	if current == nil {
		return idleStopped
	}
	pid := current.serverPID
	// Codex starts tool commands with setsid(); MCP servers and the CLI's
	// node wrapper stay in the server's session. A descendant in another
	// session is a command a turn left running (a dev server): keep the
	// server rather than kill it.
	if platform.HasDescendantInOtherSession(pid) {
		log.Printf("Codex app-server (pid=%d) is idle but tool commands are still running — keeping it", pid)
		return idleToolsRunning
	}
	switch kind {
	case idleTimer:
		log.Printf("No active codex sessions — shutting down app-server")
		shutdownServerLocked()
	case idleWarmingDisabled:
		c := current
		current = nil
		log.Printf("AI server warming disabled — shutting down codex app-server")
		killServer(c)
	}
	return idleStopped
}

// InterruptTurn sends turn/interrupt to cancel an in-progress turn.
func InterruptTurn(threadID, turnID string) error {
	_, err := SendRequest("turn/interrupt", map[string]any{"threadId": threadID, "turnId": turnID})
	return err
}

// IsServerAlive reports whether the connection is up.
func IsServerAlive() bool {
	mu.Lock()
	defer mu.Unlock()
	return current != nil && !current.dead.Load()
}

// --- Incoming messages ------------------------------------------------------

// handleServerLine parses and routes one JSON-RPC message from the server.
func handleServerLine(line string, pending *pendingRequests, sessions *activeSessions) {
	if strings.TrimSpace(line) == "" {
		return
	}
	msg, err := jv.Decode([]byte(line))
	if err != nil {
		log.Printf("Failed to parse app-server message: %v: %s", err, line)
		return
	}
	method, hasMethod := jv.Str(msg, "method")
	hasID := jv.Has(msg, "id")
	hasResult := jv.Has(msg, "result")
	hasError := jv.Has(msg, "error")
	params := jv.Get(msg, "params")

	switch {
	case !hasMethod && hasID && (hasResult || hasError):
		id, _ := jv.U64(msg, "id")
		ch, ok := pending.take(id)
		if !ok {
			return
		}
		if hasError {
			ch <- rpcResult{err: errors.New(jv.StrOr(jv.Get(msg, "error"), "message", "Unknown error"))}
		} else {
			ch <- rpcResult{result: jv.Get(msg, "result")}
		}
	case hasMethod && !hasID:
		routeNotification(sessions, method, params)
	case hasMethod && hasID:
		id, _ := jv.U64(msg, "id")
		routeServerRequest(sessions, id, method, params)
	}
}

// routeNotification sends a notification to the session of its thread, or
// to every session when it names none.
func routeNotification(sessions *activeSessions, method string, params any) {
	threadIDValue := jv.Get(params, "threadId")
	if !jv.Has(params, "threadId") {
		// thread/started nests it: params.thread.id
		threadIDValue = jv.Path(params, "thread", "id")
	}
	ev := Event{Kind: Notification, Method: method, Params: params}
	if threadID, ok := jv.AsStr(threadIDValue); ok {
		sessions.pushTo(threadID, ev)
		return
	}
	sessions.pushAll(ev)
}

// routeServerRequest sends an approval or other server request to the
// session of its thread.
func routeServerRequest(sessions *activeSessions, id uint64, method string, params any) {
	threadID, ok := jv.Str(params, "threadId")
	if !ok {
		log.Printf("Approval request without threadId: %s", method)
		return
	}
	if !sessions.pushTo(threadID, Event{Kind: ServerRequest, ID: id, Method: method, Params: params}) {
		log.Printf("No active session for approval request on thread %s", threadID)
	}
}

// failConnection marks the connection dead, fails pending requests, and
// tells every session the server died (once).
func failConnection(pending *pendingRequests, sessions *activeSessions, dead *atomic.Bool) {
	if !markConnectionDead(pending, dead) {
		return
	}
	notifySessionsServerDied(sessions)
}

func markConnectionDead(pending *pendingRequests, dead *atomic.Bool) bool {
	if dead.Swap(true) {
		return false
	}
	pending.failAll()
	return true
}

func notifySessionsServerDied(sessions *activeSessions) {
	sessions.pushAll(Event{Kind: ServerDied})
}

func notifyThreadServerDied(sessions *activeSessions, threadID string) {
	sessions.pushTo(threadID, Event{Kind: ServerDied})
}

func notifyThreadReconnected(sessions *activeSessions, threadID string, snapshot any) {
	sessions.pushTo(threadID, Event{Kind: Reconnected, Snapshot: snapshot})
}
