package mcpserver

import (
	"bufio"
	"context"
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
	"github.com/coollabsio/jean/internal/mcpauth"
	"github.com/coollabsio/jean/internal/preferences"
)

// The parent side of the Jean MCP bridge: a local socket that the stdio
// helpers (StdioArg) send one tools/call per connection to. Each request
// carries a token that says who the caller is (authenticate); the socket answers
// anything else with "unauthorized".
//
// Every platform uses an AF_UNIX socket file in the app data dir, Windows
// included (Windows 10 1803+ has AF_UNIX): Go has no named pipes in the
// standard library, and both ends are this binary.

const (
	socketReadTimeout = 30 * time.Second
	// maxRequestBytes bounds one request line.
	maxRequestBytes = 32 << 20
)

type socketServer struct {
	ln    net.Listener
	path  string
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

// SocketStatus reports whether the socket runs, its path, and the token for CLI
// configs.
func SocketStatus(context.Context, *core.Runtime) jeanmcp.SocketStatus {
	socketMu.Lock()
	defer socketMu.Unlock()
	if current == nil {
		return jeanmcp.SocketStatus{}
	}
	path, token := current.path, mcpauth.ClientToken()
	return jeanmcp.SocketStatus{Running: true, SocketPath: &path, Token: &token}
}

// SyncSocket starts, restarts or stops the socket to match prefs: off when
// Jean MCP is disabled, otherwise listening at SocketPath.
func SyncSocket(rt *core.Runtime, prefs preferences.AppPreferences) error {
	running, changed, err := syncSocketLocked(rt, prefs)
	// Emit outside the lock: a listener may read SocketStatus.
	if changed {
		emitSocketStatus(rt, running)
	}
	return err
}

// syncSocketLocked applies prefs; changed is whether the status event is
// due (on every stop and every start, not on a no-op).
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

	path := SocketPath(rt)
	if current != nil {
		if current.path == path {
			return true, false, nil
		}
		current.close()
		current = nil
	}

	if err := mcpauth.LoadKey(rt.DataDir); err != nil {
		return false, false, err
	}
	srv, err := startSocketServer(rt, path)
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

func startSocketServer(rt *core.Runtime, path string) (*socketServer, error) {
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
	s := &socketServer{ln: ln, path: path, rt: rt}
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
		response = handleSocketRequest(context.Background(), s.rt, line)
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
// {"token","source","depth","name","arguments","_meta"}.
func handleSocketRequest(ctx context.Context, rt *core.Runtime, line []byte) any {
	body, err := decodeObject(line)
	if err != nil {
		return map[string]any{"error": "invalid json: " + err.Error()}
	}
	var token, claimed string
	_ = json.Unmarshal(body["token"], &token)
	_ = json.Unmarshal(body["source"], &claimed)
	if claimed == "" {
		claimed = "anon"
	}
	source, ok := authenticate(token, claimed)
	if !ok {
		return map[string]any{"error": "unauthorized"}
	}
	call, terr := extractToolCall(body)
	if terr != nil {
		return jsonrpcError(nil, terr.Code, terr.Message)
	}
	source = callingOpenCodeSession(source, call.openCodeSession)
	var depth uint64
	_ = json.Unmarshal(body["depth"], &depth)

	result, terr := callTool(ctx, rt, call.Name, call.Arguments, source, uint32(depth))
	if terr != nil {
		return jsonrpcError(nil, terr.Code, terr.Message)
	}
	return jsonrpcOK(nil, result)
}
