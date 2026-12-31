package claude

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/proc"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
)

// The detached Claude host makes a run steerable mid-turn.
//
// Jean relaunches itself with HostArg. The host owns the
// `claude --print --input-format stream-json --replay-user-messages` child,
// keeps its stdin open, appends its stdout and stderr to the run JSONL, and
// accepts steer requests on a short Unix socket. It survives Jean quitting,
// like the plain `cat | claude` pipeline it replaces.
//
// Finish rule (hostState): on a result line the host closes the child's stdin
// (the CLI then exits) unless a steer was written that the CLI has not echoed
// yet, or a Monitor still runs. With stdin closed the CLI kills its Monitors
// after 10 minutes, and no steer can reach it. When a Monitor ends, the CLI
// starts one more turn, and its result closes stdin. Each steer is written as
// steered_user_message when the host accepts it, so a reload sees it at once
// (the CLI echoes it only at its next turn boundary, which can be minutes
// later). Replayed user text lines (the initial prompt and steer echoes) are
// dropped.

// HostArg is the argv marker of the Claude host mode.
const HostArg = "--jean-claude-host"

// idleGrace: stdin closes when the CLI stays idle this long after a result
// with no Monitor running (safety net; the CLI normally starts the turn of a
// pending steer or an ended Monitor at once).
const idleGrace = 30 * time.Second

// steeredUserMessageLine is the run JSONL line of a steer the host accepted.
func steeredUserMessageLine(text string) string {
	return compactJSON(map[string]any{"type": "steered_user_message", "text": text})
}

// userInputLine is the stream-json stdin line of one user message.
func userInputLine(text string) string {
	return compactJSON(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": text}})
}

// replayedUserText is the text of a replayed (isReplay true) user message;
// false for any other line (tool results, assistant output, ...).
func replayedUserText(v any) (string, bool) {
	if strOr(v, "type", "") != "user" || !isTrue(v, "isReplay") {
		return "", false
	}
	content := field(field(v, "message"), "content")
	switch c := content.(type) {
	case string:
		return c, true
	case []any:
		var text strings.Builder
		for _, block := range c {
			switch strOr(block, "type", "") {
			case "text":
				text.WriteString(strOr(block, "text", ""))
			case "tool_result":
				return "", false
			}
		}
		return text.String(), true
	}
	return "", false
}

// stdoutDecision is what the host does with one child stdout line.
type stdoutDecision struct {
	// write is the line to append to the run JSONL; drop skips it.
	write string
	drop  bool
	// closeStdin: the turn finished with no steer pending.
	closeStdin bool
}

// hostState is the finish rule and echo filter, free of IO.
type hostState struct {
	stdinClosed     bool
	initialEchoSeen bool
	pendingSteers   []string
	monitors        runningMonitors
	// idleSince is set while the CLI is between turns with stdin open.
	idleSince *time.Time
}

// runningMonitors tracks the Monitor tools of a run from its stdout lines.
type runningMonitors struct {
	toolUses map[string]bool // Monitor tool_use ids
	tasks    map[string]bool // running Monitor task ids
}

// onLine applies one line. It reports whether a Monitor ended.
func (m *runningMonitors) onLine(v any) bool {
	switch strOr(v, "type", "") {
	case "assistant":
		for _, block := range array(field(v, "message"), "content") {
			if strOr(block, "type", "") == "tool_use" && strOr(block, "name", "") == "Monitor" {
				if m.toolUses == nil {
					m.toolUses, m.tasks = map[string]bool{}, map[string]bool{}
				}
				m.toolUses[strOr(block, "id", "")] = true
			}
		}
	case "system":
		task := strOr(v, "task_id", "")
		switch strOr(v, "subtype", "") {
		case "task_started":
			if m.toolUses[strOr(v, "tool_use_id", "")] {
				m.tasks[task] = true
			}
		case "task_notification":
			if m.tasks[task] && store.IsFinalTaskStatus(strOr(v, "status", "")) {
				delete(m.tasks, task)
				return true
			}
		}
	}
	return false
}

// startsTurn reports a line the CLI writes only while a turn runs.
func startsTurn(v any) bool {
	switch strOr(v, "type", "") {
	case "assistant", "stream_event":
		return true
	case "system":
		return strOr(v, "subtype", "") == "init"
	}
	return false
}

// acceptSteer returns the stdin line of a steer, or an error once the turn
// finished (stdin closed).
func (s *hostState) acceptSteer(text string) (string, error) {
	if s.stdinClosed {
		return "", fmt.Errorf("Claude turn already finished")
	}
	s.pendingSteers = append(s.pendingSteers, text)
	return userInputLine(text), nil
}

// rejectLastSteer undoes the last accepted steer when writing it failed.
func (s *hostState) rejectLastSteer() {
	if n := len(s.pendingSteers); n > 0 {
		s.pendingSteers = s.pendingSteers[:n-1]
	}
}

func (s *hostState) onStdoutLine(line string) stdoutDecision {
	keep := stdoutDecision{write: line}
	v, ok := parseLine(line)
	if !ok {
		return keep
	}
	if s.monitors.onLine(v) && s.idleSince != nil {
		// The wait for the wake-up turn starts now.
		now := time.Now()
		s.idleSince = &now
	}
	if startsTurn(v) {
		s.idleSince = nil
	}
	if _, ok := replayedUserText(v); ok {
		// The steer line was written on accept; the echo only marks it
		// consumed.
		if s.initialEchoSeen && len(s.pendingSteers) > 0 {
			s.pendingSteers = s.pendingSteers[1:]
		}
		s.initialEchoSeen = true
		s.idleSince = nil
		return stdoutDecision{drop: true}
	}
	if strOr(v, "type", "") == "result" && !s.stdinClosed {
		if len(s.pendingSteers) == 0 && len(s.monitors.tasks) == 0 {
			s.stdinClosed = true
			keep.closeStdin = true
			return keep
		}
		now := time.Now()
		s.idleSince = &now
	}
	return keep
}

// shouldForceClose closes stdin when the CLI starts no further turn after a
// result and no Monitor runs (the CLI would wait forever).
func (s *hostState) shouldForceClose(now time.Time) bool {
	if s.idleSince == nil || s.stdinClosed || len(s.monitors.tasks) > 0 || now.Sub(*s.idleSince) < idleGrace {
		return false
	}
	s.stdinClosed = true
	s.pendingSteers = nil
	s.idleSince = nil
	return true
}

// hostSocketPath is <data>/r/c<8 session chars><8 run chars>.sock.
func hostSocketPath(dataDir, sessionID, runID string) string {
	return backend.HostSocketPath(dataDir, 'c', sessionID, runID)
}

// spawnHost launches the detached Claude host and waits for its socket. It
// returns the host pid; its process group holds the Claude child, so a
// process-tree kill reaps both.
func spawnHost(rt *core.Runtime, sessionID, cliPath string, claudeArgs []string, inputFile, outputFile, workingDir string, env []string) (int, error) {
	runID := backend.RunIDFromOutputFile(outputFile)
	socket := hostSocketPath(rt.DataDir, sessionID, runID)
	if err := os.MkdirAll(filepath.Dir(socket), 0o755); err != nil {
		return 0, fmt.Errorf("Failed to create Claude host socket dir: %v", err)
	}
	_ = os.Remove(socket)
	logDir := filepath.Join(rt.DataDir, "claude-hosts")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		return 0, fmt.Errorf("Failed to create Claude host log dir: %v", err)
	}
	logFile := filepath.Join(logDir, sessionID+"-"+runID+".log")
	exe, err := proc.HostExecutable()
	if err != nil {
		return 0, err
	}
	args := []string{
		HostArg,
		"--socket", socket,
		"--input", inputFile,
		"--output", outputFile,
		"--cwd", workingDir,
		"--claude-cli", cliPath,
	}
	for _, a := range claudeArgs {
		args = append(args, "--claude-arg", a)
	}
	// The env goes to the host and is inherited by the Claude child.
	pid, err := proc.SpawnDetachedProcess(exe, args, logFile, workingDir, env)
	if err != nil {
		return 0, err
	}
	if err := backend.WaitForHostSocket(socket, pid, "Claude host"); err != nil {
		// A fast turn can finish between socket polls. Let the tailer read
		// its result or CLI error if the host already wrote its exit marker.
		if store.ClaudeHostExited(rt, sessionID, runID) {
			return pid, nil
		}
		return 0, err
	}
	return pid, nil
}

// Steers Jean already showed (chat:steered at send time), per session. The
// tailer skips its own chat:steered for these when it reads the host's
// steered_user_message line, so the prompt shows once. Empty after a Jean
// restart, so recovered runs still emit from the tailer.
var (
	announcedMu     sync.Mutex
	announcedSteers = map[string][]string{}
)

func markSteerAnnounced(sessionID, text string) {
	announcedMu.Lock()
	announcedSteers[sessionID] = append(announcedSteers[sessionID], text)
	announcedMu.Unlock()
}

// takeAnnouncedSteer removes one announced steer and reports whether it was
// announced.
func takeAnnouncedSteer(sessionID, text string) bool {
	announcedMu.Lock()
	defer announcedMu.Unlock()
	texts := announcedSteers[sessionID]
	for i, t := range texts {
		if t != text {
			continue
		}
		texts = append(texts[:i:i], texts[i+1:]...)
		if len(texts) == 0 {
			delete(announcedSteers, sessionID)
		} else {
			announcedSteers[sessionID] = texts
		}
		return true
	}
	return false
}

// sendHostSteer sends a steer to a running host and waits for its reply.
func sendHostSteer(socket, message string) error {
	conn, err := net.Dial("unix", socket)
	if err != nil {
		return fmt.Errorf("Claude run is not steerable (host not reachable): %v", err)
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	request := compactJSON(map[string]any{"type": "steer", "message": message})
	if _, err := conn.Write([]byte(request + "\n")); err != nil {
		return fmt.Errorf("Failed to send steer to Claude host: %v", err)
	}
	reply, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("No reply from Claude host: %v", err)
	}
	parsed, ok := parseLine(strings.TrimSpace(reply))
	if !ok {
		return fmt.Errorf("Invalid reply from Claude host: %q", strings.TrimSpace(reply))
	}
	if isTrue(parsed, "ok") {
		return nil
	}
	if msg, ok := str(parsed, "error"); ok {
		return fmt.Errorf("%s", msg)
	}
	return fmt.Errorf("Claude host rejected the steer")
}
