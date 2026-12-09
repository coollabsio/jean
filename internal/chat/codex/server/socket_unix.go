//go:build unix

package server

import (
	"context"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"github.com/coollabsio/jean/internal/chat/proc"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

const socketTransportSupported = true

// socketConnectTimeout bounds the dial and WebSocket handshake. Without a
// bound, a hung handshake would hold the server lock forever.
const socketConnectTimeout = 30 * time.Second

// socketMaxMessageBytes caps one app-server message. A thread snapshot with
// inline images is tens of megabytes; a larger message closes the socket.
const socketMaxMessageBytes = 256 << 20

// socketTransport talks WebSocket over the Unix socket of a detached server.
// Outgoing messages go through an unbounded queue drained by a writer
// goroutine, so a write never blocks under the server lock.
type socketTransport struct {
	path string
	ws   *websocket.Conn

	mu     sync.Mutex
	queue  [][]byte
	closed bool
	wake   chan struct{}
}

func (t *socketTransport) write(line string) error {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return errConnectionClosed
	}
	t.queue = append(t.queue, []byte(line))
	t.mu.Unlock()
	t.signal()
	return nil
}

var errConnectionClosed = fmt.Errorf("Codex app-server connection closed")

func (t *socketTransport) signal() {
	select {
	case t.wake <- struct{}{}:
	default:
	}
}

// close drops the outgoing queue; the writer closes the WebSocket.
func (t *socketTransport) close() {
	t.mu.Lock()
	t.closed = true
	t.mu.Unlock()
	t.signal()
}

func (t *socketTransport) kill(serverPID int) {
	if serverPID > 0 {
		_ = platform.KillProcessTree(serverPID)
		_ = platform.KillProcess(serverPID)
	}
	removeSocketFile(&t.path)
}

func (t *socketTransport) isSocket() bool      { return true }
func (t *socketTransport) socketPath() *string { p := t.path; return &p }

func (t *socketTransport) next() ([]byte, bool) {
	for {
		t.mu.Lock()
		if len(t.queue) > 0 {
			msg := t.queue[0]
			t.queue[0] = nil
			t.queue = t.queue[1:]
			t.mu.Unlock()
			return msg, true
		}
		if t.closed {
			t.mu.Unlock()
			return nil, false
		}
		t.mu.Unlock()
		<-t.wake
	}
}

func (t *socketTransport) writer() {
	for {
		msg, ok := t.next()
		if !ok {
			break
		}
		if err := t.ws.Write(context.Background(), websocket.MessageText, msg); err != nil {
			log.Printf("Codex app-server WebSocket write failed: %v", err)
			t.close()
			break
		}
	}
	_ = t.ws.Close(websocket.StatusNormalClosure, "")
}

// serverSocketPath is <app data>/codex-app-server.sock, or
// <tmp>/jean-codex-<uid>.sock when that is too long for sun_path (104 bytes
// on macOS). Paths are canonical: codex rejects symlinked socket parents.
func serverSocketPath(rt *core.Runtime) (string, error) {
	const socketName = "codex-app-server.sock"
	const maxLen = 100
	appData := canonicalOr(rt.DataDir)
	candidate := filepath.Join(appData, socketName)
	if len(candidate) <= maxLen {
		return candidate, nil
	}
	tmp := canonicalOr(os.TempDir())
	fallback := filepath.Join(tmp, fmt.Sprintf("jean-codex-%d.sock", os.Getuid()))
	if len(fallback) <= maxLen {
		return fallback, nil
	}
	return "", fmt.Errorf("No usable socket path: %s and %s both exceed %d bytes", candidate, fallback, maxLen)
}

func canonicalOr(path string) string {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return path
	}
	if abs, err := filepath.Abs(resolved); err == nil {
		return abs
	}
	return resolved
}

func serverLogPath(rt *core.Runtime) string {
	return filepath.Join(rt.DataDir, "codex-app-server.log")
}

// waitForSocketReady waits until the server accepts connections.
func waitForSocketReady(socketPath string, serverPID int, logPath string, timeout time.Duration) error {
	start := time.Now()
	for {
		if c, err := net.Dial("unix", socketPath); err == nil {
			c.Close()
			return nil
		}
		if !platform.IsProcessAlive(serverPID) {
			tail := ""
			if data, err := os.ReadFile(logPath); err == nil {
				lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
				if n := len(lines); n > 0 && lines[n-1] == "" {
					lines = lines[:n-1]
				}
				if len(lines) > 10 {
					lines = lines[len(lines)-10:]
				}
				tail = strings.Join(lines, "\n")
			}
			return fmt.Errorf("Codex app-server (pid=%d) exited before its socket became ready.\n%s", serverPID, tail)
		}
		if time.Since(start) > timeout {
			return fmt.Errorf("Timed out waiting for codex app-server socket at %s", socketPath)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// connectSocketTransport connects to a listening server and starts the
// reader and writer goroutines.
func connectSocketTransport(socketPath string, serverPID int, pending *pendingRequests, sessions *activeSessions, dead *atomic.Bool, adopted *atomic.Bool) (*socketTransport, error) {
	ctx, cancel := context.WithTimeout(context.Background(), socketConnectTimeout)
	defer cancel()
	raw, err := (&net.Dialer{}).DialContext(ctx, "unix", socketPath)
	if err != nil {
		return nil, fmt.Errorf("Failed to connect to codex app-server socket: %v", err)
	}
	used := false
	client := &http.Client{Transport: &http.Transport{
		DialContext: func(context.Context, string, string) (net.Conn, error) {
			if used {
				return nil, fmt.Errorf("codex app-server socket already used")
			}
			used = true
			return raw, nil
		},
	}}
	// The authority only fills the Host header; the server checks the
	// Upgrade handshake.
	ws, _, err := websocket.Dial(ctx, "ws://localhost/", &websocket.DialOptions{HTTPClient: client})
	if err != nil {
		raw.Close()
		return nil, fmt.Errorf("WebSocket handshake with codex app-server failed: %v", err)
	}
	// Thread snapshots and item payloads exceed the 32 KiB default.
	ws.SetReadLimit(socketMaxMessageBytes)

	t := &socketTransport{path: socketPath, ws: ws, wake: make(chan struct{}, 1)}
	go t.writer()
	go socketReader(t, serverPID, pending, sessions, dead, adopted)
	return t, nil
}

func socketReader(t *socketTransport, serverPID int, pending *pendingRequests, sessions *activeSessions, dead *atomic.Bool, adopted *atomic.Bool) {
	for {
		typ, data, err := t.ws.Read(context.Background())
		if err != nil {
			log.Printf("Codex app-server WebSocket closed: %v", err)
			break
		}
		if typ == websocket.MessageText {
			handleServerLine(string(data), pending, sessions)
		}
	}

	// Connection death means process death only when the pid is gone. An
	// unadopted socket (it lost the still-current race) must not reconnect
	// or notify sessions: another owner has the live transport.
	processAlive := platform.IsProcessAlive(serverPID)
	wasAdopted := adopted.Load()
	switch {
	case shouldAutoReconnectSocket(processAlive, wasAdopted):
		if markConnectionDead(pending, dead) {
			startSocketReconnect(serverPID, t.path, sessions, dead)
		}
	case processAlive:
		markConnectionDead(pending, dead)
	case wasAdopted:
		failConnection(pending, sessions, dead)
		log.Printf("Codex app-server process (pid=%d) is dead", serverPID)
		removeSocketFile(&t.path)
		removePidFile()
	default:
		markConnectionDead(pending, dead)
	}
}

func shouldAutoReconnectSocket(processAlive, adopted bool) bool { return processAlive && adopted }

func shouldPreserveUnreachableLiveServer(hasActiveSessions bool) bool { return hasActiveSessions }

func waitForSocketReconnect(timeout time.Duration) {
	start := time.Now()
	for socketReconnectInProgress.Load() && time.Since(start) < timeout {
		time.Sleep(50 * time.Millisecond)
	}
}

func startSocketReconnect(serverPID int, socketPath string, sessions *activeSessions, oldDead *atomic.Bool) {
	if !socketReconnectInProgress.CompareAndSwap(false, true) {
		return
	}
	go reconnectDetachedServer(serverPID, socketPath, sessions, oldDead)
}

// reconnectDetachedServer reconnects to a live server whose connection
// dropped, keeping its runs. It gives up when another connection became
// current.
func reconnectDetachedServer(serverPID int, socketPath string, sessions *activeSessions, oldDead *atomic.Bool) {
	defer socketReconnectInProgress.Store(false)
	log.Printf("Codex app-server connection lost while process %d is alive; reconnecting", serverPID)

	currentConnection := oldDead
	for attempt := 1; attempt <= 8; attempt++ {
		if attempt > 1 {
			time.Sleep(time.Duration(min(attempt*250, 2000)) * time.Millisecond)
		}
		if !platform.IsProcessAlive(serverPID) {
			break
		}
		pending := newPendingRequests()
		dead := &atomic.Bool{}
		adopted := &atomic.Bool{}
		t, err := connectSocketTransport(socketPath, serverPID, pending, sessions, dead, adopted)
		if err != nil {
			log.Printf("Codex app-server reconnect attempt %d failed: %v", attempt, err)
			continue
		}

		mu.Lock()
		if current == nil || current.dead != currentConnection {
			mu.Unlock()
			t.close()
			return
		}
		current = newConn(t, serverPID, pending, sessions, dead)
		adopted.Store(true)
		mu.Unlock()

		if err := doInitialize(); err == nil {
			resumeActiveSessions(sessions)
			log.Printf("Reconnected to live codex app-server (pid=%d) without stopping active runs", serverPID)
			return
		} else {
			log.Printf("Codex app-server reconnect initialization attempt %d failed: %v", attempt, err)
		}
		mu.Lock()
		stillCurrent := current != nil && current.dead == dead
		mu.Unlock()
		if !stillCurrent {
			return
		}
		adopted.Store(false)
		currentConnection = dead
	}
	log.Printf("Could not reconnect to live codex app-server (pid=%d)", serverPID)
	notifySessionsServerDied(sessions)
}

type adoptAttempt int

const (
	adoptMissing adoptAttempt = iota
	adoptAdopted
	adoptLiveUnreachable
)

// tryAdoptExistingServer connects to the live detached server recorded in
// the pid file.
func tryAdoptExistingServer(sessions *activeSessions) (adoptAttempt, *conn) {
	record, ok := readPidFile()
	if !ok || record.SocketPath == nil {
		return adoptMissing, nil
	}
	socketPath := *record.SocketPath
	pid := int(record.ServerPID)
	if !platform.IsProcessAlive(pid) {
		removeSocketFile(&socketPath)
		removePidFile()
		return adoptMissing, nil
	}
	if recordedServerUsesManagedCodexHome() {
		log.Printf("Stopping Codex app-server (pid=%d) that was started with a Jean-managed account home", pid)
		killRecordedCodexServer(record)
		return adoptMissing, nil
	}
	pending := newPendingRequests()
	if sessions == nil {
		sessions = newActiveSessions()
	}
	dead := &atomic.Bool{}
	adopted := &atomic.Bool{}
	t, err := connectSocketTransport(socketPath, pid, pending, sessions, dead, adopted)
	if err != nil {
		if shouldPreserveUnreachableLiveServer(!sessions.isEmpty()) {
			log.Printf("Failed to connect to recorded codex app-server (pid=%d): %v; preserving live process with active runs", pid, err)
			return adoptLiveUnreachable, nil
		}
		log.Printf("Failed to connect to recorded codex app-server (pid=%d): %v; killing and respawning", pid, err)
		_ = platform.KillProcessTree(pid)
		_ = platform.KillProcess(pid)
		removeSocketFile(&socketPath)
		removePidFile()
		return adoptMissing, nil
	}
	log.Printf("Adopted detached codex app-server (pid=%d) at %s", pid, socketPath)
	adopted.Store(true)
	writePidFile(serverPidRecord{JeanPID: uint32(os.Getpid()), ServerPID: record.ServerPID, SocketPath: &socketPath})
	return adoptAdopted, newConn(t, pid, pending, sessions, dead)
}

// ensureRunningSocket adopts a live detached server or spawns one. mu is
// held.
func ensureRunningSocket(rt *core.Runtime, cliPath string, extraArgs []string, sessions *activeSessions) error {
	switch attempt, c := tryAdoptExistingServer(sessions); attempt {
	case adoptAdopted:
		current = c
		serverGeneration.Add(1)
		return nil
	case adoptLiveUnreachable:
		return fmt.Errorf("Failed to reconnect to live Codex app-server while the process is still running")
	}

	socketPath, err := serverSocketPath(rt)
	if err != nil {
		return err
	}
	logPath := serverLogPath(rt)
	_ = os.Remove(socketPath)
	log.Printf("Starting detached codex app-server: %s app-server --listen unix://%s", cliPath, socketPath)
	args := append([]string{"app-server"}, extraArgs...)
	args = append(args, "--listen", "unix://"+socketPath)
	pid, err := proc.SpawnDetachedProcess(cliPath, args, logPath, rt.DataDir, nil)
	if err != nil {
		return err
	}
	writePidFile(serverPidRecord{JeanPID: uint32(os.Getpid()), ServerPID: uint32(pid), SocketPath: &socketPath})
	serverGeneration.Add(1)
	log.Printf("Detached codex app-server spawned with PID: %d", pid)

	if err := waitForSocketReady(socketPath, pid, logPath, 15*time.Second); err != nil {
		return err
	}
	pending := newPendingRequests()
	if sessions == nil {
		sessions = newActiveSessions()
	}
	dead := &atomic.Bool{}
	adopted := &atomic.Bool{}
	t, err := connectSocketTransport(socketPath, pid, pending, sessions, dead, adopted)
	if err != nil {
		return err
	}
	adopted.Store(true)
	current = newConn(t, pid, pending, sessions, dead)
	return nil
}
