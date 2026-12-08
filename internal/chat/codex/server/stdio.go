package server

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/coollabsio/jean/internal/platform"
)

// stdioTransport is the piped child speaking newline-delimited JSON. Used on
// Windows and with JEAN_CODEX_STDIO=1; the server dies with Jean.
type stdioTransport struct {
	cmd      *exec.Cmd
	mu       sync.Mutex
	stdin    io.WriteCloser
	waitOnce sync.Once
}

func (t *stdioTransport) write(line string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, err := io.WriteString(t.stdin, line+"\n"); err != nil {
		return fmt.Errorf("Stdin write error: %v", err)
	}
	return nil
}

func (t *stdioTransport) close() {}

func (t *stdioTransport) kill(int) {
	if t.cmd.Process != nil {
		_ = t.cmd.Process.Kill()
	}
	t.wait()
}

func (t *stdioTransport) wait() { t.waitOnce.Do(func() { _ = t.cmd.Wait() }) }

func (t *stdioTransport) isSocket() bool      { return false }
func (t *stdioTransport) socketPath() *string { return nil }

// ensureRunningStdio spawns `codex app-server --listen stdio://` and starts
// its reader. mu is held.
func ensureRunningStdio(cliPath string, extraArgs []string) error {
	log.Printf("Starting codex app-server (stdio): %s app-server", cliPath)
	args := append([]string{"app-server"}, extraArgs...)
	args = append(args, "--listen", "stdio://")
	cmd := platform.ResolvedCLICommand(cliPath, "", args...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return errors.New("Failed to take stdin from app-server")
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return errors.New("Failed to take stdout from app-server")
	}
	// Stderr stays nil (the null device): with a pipe, a tool command that
	// inherited it would block Wait after a kill.
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("Failed to spawn codex app-server: %v", err)
	}
	pid := cmd.Process.Pid
	writePidFile(serverPidRecord{JeanPID: uint32(os.Getpid()), ServerPID: uint32(pid)})
	serverGeneration.Add(1)
	log.Printf("Codex app-server spawned with PID: %d", pid)

	t := &stdioTransport{cmd: cmd, stdin: stdin}
	pending := newPendingRequests()
	sessions := newActiveSessions()
	dead := &atomic.Bool{}
	go readerLoop(t, stdout, pending, sessions, dead)
	current = newConn(t, pid, pending, sessions, dead)
	return nil
}

// readerLoop routes stdout lines until EOF, which means the server died
// (for stdio, connection death is process death).
func readerLoop(t *stdioTransport, stdout io.Reader, pending *pendingRequests, sessions *activeSessions, dead *atomic.Bool) {
	reader := bufio.NewReader(stdout)
	for {
		line, err := reader.ReadString('\n')
		if line != "" && (err == nil || err == io.EOF) {
			line = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
			handleServerLine(line, pending, sessions)
		}
		if err != nil {
			if err != io.EOF {
				log.Printf("Codex app-server stdout read error: %v", err)
			}
			break
		}
	}
	log.Printf("Codex app-server stdout EOF — server died")
	failConnection(pending, sessions, dead)
	removePidFile()
	t.wait()
}
