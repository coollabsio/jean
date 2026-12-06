package mcpserver

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/jeanmcp"
	"github.com/coollabsio/jean/internal/preferences"
)

// The parent side of the Jean MCP bridge: a local socket that the stdio
// helpers (StdioArg) send one tools/call per connection to. Each request
// carries the token; the socket answers anything else with "unauthorized".
// Rust: jean_mcp_socket.rs and sync_jean_mcp_socket_from_preferences.
//
// Rust uses a named pipe on Windows. Go has no named pipes in the standard
// library, and both ends are this binary now, so every platform uses an
// AF_UNIX socket file in the app data dir (Windows 10 1803+ has AF_UNIX).

const (
	socketReadTimeout = 30 * time.Second
	// maxRequestBytes bounds one request line. Rust reads unbounded lines.
	maxRequestBytes = 32 << 20
)

type socketServer struct {
	ln    net.Listener
	path  string
	token string
	rt    *core.Runtime
	conns sync.WaitGroup
}

var (
	// socketMu guards current and serializes syncs.
	socketMu sync.Mutex
	current  *socketServer
)

// SocketPath is where the Jean MCP socket listens: <app data>/jean-mcp.sock.
func SocketPath(rt *core.Runtime) string {
	return filepath.Join(rt.DataDir, "jean-mcp.sock")
}

// SocketStatus reports whether the socket runs, and its path and token.
// Rust: jean_mcp_socket::get_socket_status.
func SocketStatus(context.Context, *core.Runtime) jeanmcp.SocketStatus {
	socketMu.Lock()
	defer socketMu.Unlock()
	if current == nil {
		return jeanmcp.SocketStatus{}
	}
	path, token := current.path, current.token
	return jeanmcp.SocketStatus{Running: true, SocketPath: &path, Token: &token}
}

// SyncSocket starts, restarts or stops the socket to match prefs: off when
// Jean MCP is disabled, otherwise listening at SocketPath with the HTTP
// server token. Rust: sync_jean_mcp_socket_from_preferences.
func SyncSocket(rt *core.Runtime, prefs preferences.AppPreferences) error {
	running, changed, err := syncSocketLocked(rt, prefs)
	// Emit outside the lock: a listener may read SocketStatus.
	if changed {
		emitSocketStatus(rt, running)
	}
	return err
}

// syncSocketLocked applies prefs; changed is whether the status event is
// due (Rust emits on every stop and every start, not on a no-op).
func syncSocketLocked(rt *core.Runtime, prefs preferences.AppPreferences) (running, changed bool, err error) {
	socketMu.Lock()
	defer socketMu.Unlock()

	if !prefs.JeanMCPEnabled {
		if current != nil {
			current.close()
			current = nil
			log.Printf("Jean MCP proxy socket stopped")
		}
		return false, true, nil
	}

	token := ""
	if prefs.HTTPServerToken != nil {
		token = *prefs.HTTPServerToken
	}
	if token == "" && current != nil {
		// Rust generated a fresh token here on every sync, which restarted
		// the socket (and broke installed configs) on each preferences save.
		token = current.token
	}
	if token == "" {
		token = generateToken()
	}
	path := SocketPath(rt)
	if current != nil {
		if current.path == path && current.token == token {
			return true, false, nil
		}
		current.close()
		current = nil
		log.Printf("Jean MCP proxy socket restarting due to preference changes")
	}

	srv, err := startSocketServer(rt, path, token)
	if err != nil {
		return false, false, err
	}
	log.Printf("Jean MCP proxy socket started: %s", path)
	current = srv
	return true, true, nil
}

// stopSocket closes the socket, if any, without an event (process exit).
func stopSocket() {
	socketMu.Lock()
	defer socketMu.Unlock()
	if current != nil {
		current.close()
		current = nil
	}
}

func emitSocketStatus(rt *core.Runtime, running bool) {
	if err := rt.Emit("jean-mcp-socket-status", map[string]bool{"running": running}); err != nil {
		log.Printf("Failed to emit Jean MCP socket status: %v", err)
	}
}

// generateToken: Rust http_server::auth::generate_token (32 random bytes,
// URL-safe base64 without padding).
func generateToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func startSocketServer(rt *core.Runtime, path, token string) (*socketServer, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("Failed to create Jean MCP socket dir: %w", err)
	}
	_ = os.Remove(path)
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, fmt.Errorf("Failed to bind Jean MCP socket %s: %w", path, err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(path, 0o600); err != nil {
			_ = ln.Close()
			return nil, fmt.Errorf("Failed to lock down Jean MCP socket perms: %w", err)
		}
	}
	s := &socketServer{ln: ln, path: path, token: token, rt: rt}
	log.Printf("Jean MCP proxy socket listening at %s", path)
	go s.acceptLoop()
	return s, nil
}

func (s *socketServer) acceptLoop() {
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			log.Printf("Jean MCP socket accept failed: %v", err)
			time.Sleep(50 * time.Millisecond)
			continue
		}
		s.conns.Add(1)
		go func() {
			defer s.conns.Done()
			s.serveConn(conn)
		}()
	}
}

// serveConn reads one request line and writes one response line.
func (s *socketServer) serveConn(conn net.Conn) {
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(socketReadTimeout))
	line, err := readLine(bufio.NewReader(io.LimitReader(conn, maxRequestBytes)))
	var response any
	switch {
	case err == nil && len(line) == 0:
		response = map[string]any{"error": "empty request"}
	case isTimeout(err):
		response = map[string]any{"error": "read timeout"}
	case err != nil:
		response = map[string]any{"error": "read failed: " + err.Error()}
	default:
		_ = conn.SetReadDeadline(time.Time{})
		response = handleSocketRequest(context.Background(), s.rt, s.token, line)
	}
	encoded, err := canonical(response, "")
	if err != nil {
		return
	}
	_, _ = conn.Write(append(encoded, '\n'))
}

// readLine reads up to and including '\n', like BufRead::read_line. A
// line cut off by EOF counts; an empty read is "".
func readLine(r *bufio.Reader) ([]byte, error) {
	line, err := r.ReadBytes('\n')
	if err == io.EOF {
		return line, nil
	}
	return line, err
}

func isTimeout(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

func (s *socketServer) close() {
	_ = s.ln.Close()
	_ = os.Remove(s.path)
	log.Printf("Jean MCP proxy socket shutting down")
}

// handleSocketRequest checks the token and runs the tool call in line:
// {"token","source","depth","name","arguments"}. Rust:
// handle_socket_request.
func handleSocketRequest(ctx context.Context, rt *core.Runtime, expectedToken string, line []byte) any {
	body, err := decodeObject(line)
	if err != nil {
		return map[string]any{"error": "invalid json: " + err.Error()}
	}
	var provided string
	_ = json.Unmarshal(body["token"], &provided)
	if !validateToken(provided, expectedToken) {
		return map[string]any{"error": "unauthorized"}
	}

	source := "anon"
	var s any
	if json.Unmarshal(body["source"], &s) == nil {
		if str, ok := s.(string); ok {
			source = str
		}
	}
	call, terr := extractToolCall(body)
	if terr != nil {
		return jsonrpcError(nil, terr.Code, terr.Message)
	}
	var depth uint64
	_ = json.Unmarshal(body["depth"], &depth)

	result, terr := callTool(ctx, rt, call.Name, call.Arguments, source, uint32(depth))
	if terr != nil {
		return jsonrpcError(nil, terr.Code, terr.Message)
	}
	return jsonrpcOK(nil, result)
}

// validateToken compares in constant time. An empty expected token never
// matches. Rust: http_server::auth::validate_token.
func validateToken(provided, expected string) bool {
	if expected == "" || len(provided) != len(expected) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(provided), []byte(expected)) == 1
}
