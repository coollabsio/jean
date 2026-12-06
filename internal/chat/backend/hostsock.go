package backend

import (
	"fmt"
	"net"
	"path/filepath"
	"strings"
	"time"

	"github.com/coollabsio/jean/internal/platform"
)

// Detached host sockets. PI, Claude, Grok, Kimi and Muse runs go through a
// detached Jean host process (core.RegisterHostMode) that owns the agent's
// stdin and listens on a Unix socket for prompt, steer, abort, and
// permission lines. Detached hosts are Unix only; callers keep that gate.

// RunIDFromOutputFile is the run id of a run log path: the file name without
// its extension, "unknown-run" when there is none.
func RunIDFromOutputFile(outputFile string) string {
	base := filepath.Base(outputFile)
	if base == "." || base == ".." || base == string(filepath.Separator) {
		return "unknown-run"
	}
	// A leading dot is part of the name, not an extension.
	if i := strings.LastIndexByte(base, '.'); i > 0 {
		base = base[:i]
	}
	return base
}

// HostSocketPath is <appDataDir>/r/<prefix><8 session chars><8 run chars>.sock,
// short enough for the ~104-byte macOS sun_path limit. The chars are the
// first eight ASCII letters and digits of each id, "unknown" when there are
// none. PI uses prefix 'p', the Claude host 'c'.
// (Grok, Kimi and Muse lay out their sockets differently and keep their own
// path functions.)
func HostSocketPath(appDataDir string, prefix byte, sessionID, runID string) string {
	return filepath.Join(appDataDir, "r", string(prefix)+shortSocketID(sessionID)+shortSocketID(runID)+".sock")
}

func shortSocketID(value string) string {
	var b strings.Builder
	for _, c := range value {
		if b.Len() == 8 {
			break
		}
		if c < 0x80 && (c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z') {
			b.WriteRune(c)
		}
	}
	if b.Len() == 0 {
		return "unknown"
	}
	return b.String()
}

// HostSocketTimeout is how long WaitForHostSocket waits.
const HostSocketTimeout = 15 * time.Second

// WaitForHostSocket waits until the host accepts connections on socketPath.
// It fails early when the host process pid exits first. label names the
// host in errors ("PI RPC host", "Claude host").
func WaitForHostSocket(socketPath string, pid int, label string) error {
	return waitForHostSocket(socketPath, pid, label, HostSocketTimeout)
}

func waitForHostSocket(socketPath string, pid int, label string, timeout time.Duration) error {
	started := time.Now()
	for {
		if conn, err := net.Dial("unix", socketPath); err == nil {
			conn.Close()
			return nil
		}
		if !platform.IsProcessAlive(pid) {
			return fmt.Errorf("%s exited before socket became ready: %s", label, socketPath)
		}
		if time.Since(started) > timeout {
			return fmt.Errorf("Timed out waiting for %s socket at %s", label, socketPath)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// SendHostLine writes one command line (with its trailing newline) to a
// detached host. label names the host in errors ("PI RPC host", "Grok ACP
// host", "Kimi ACP host", "Muse MSP host").
func SendHostLine(socketPath, line, label string) error {
	conn, err := net.Dial("unix", socketPath)
	if err != nil {
		return fmt.Errorf("Failed to connect to %s: %v", label, err)
	}
	defer conn.Close()
	if _, err := conn.Write([]byte(line)); err != nil {
		return fmt.Errorf("Failed to write %s command: %v", label, err)
	}
	return nil
}
