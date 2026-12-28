package terminal

// Lifecycle signals for backend CLI sessions running in a Jean terminal.
// Codex reports turn completion through its `notify` config
// hook; Claude Code through UserPromptSubmit / Stop / Notification hooks in an
// inline --settings JSON. Both append one NDJSON line per event to a
// per-terminal signal file, which a tailer turns into terminal:working,
// terminal:attention and terminal:idle events.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/proc"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// freshSignalFile is the grace period before an unregistered terminal's
// signal file is reclaimed.
const freshSignalFile = 60 * time.Second

const signalPollInterval = 200 * time.Millisecond

// permissionPrompts are the Claude notification_types that block the turn on
// a permission decision.
var permissionPrompts = []string{"permission_prompt", "worker_permission_prompt"}

type instrumentedTerminal struct {
	rt        *core.Runtime
	sessionID string
	// reportsPromptSubmit: the CLI reports prompt submits itself (Claude).
	reportsPromptSubmit bool
}

var instrumented = struct {
	sync.Mutex
	m map[string]instrumentedTerminal
}{m: map[string]instrumentedTerminal{}}

// signalKind is a lifecycle transition parsed from a signal file line.
type signalKind int

const (
	turnStart signalKind = iota // the user submitted a prompt
	attention                   // the agent finished or needs input
	idle                        // the CLI exited while the terminal stayed open
)

type lifecycleSignal struct {
	kind        signalKind
	threadID    *string
	firstPrompt *string
}

// signalFilePath is keyed by terminal id, not session id: the tailer that
// deletes the file exits with its terminal, so a session-keyed path would let
// the outgoing tailer of a reopened session unlink the incoming file.
func signalFilePath(rt *core.Runtime, terminalID string) (string, error) {
	dir := filepath.Join(rt.DataDir, "terminal-notifications")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("Failed to create terminal notification dir: %v", err)
	}
	sweepOrphanedSignalFiles(dir)
	return filepath.Join(dir, store.SanitizeFilename(terminalID)+".jsonl"), nil
}

// sweepOrphanedSignalFiles reclaims files whose terminal is gone (the tailer
// dies with the process on a crash). Files younger than freshSignalFile are
// kept: a terminal starting now writes its file before it registers.
func sweepOrphanedSignalFiles(dir string) {
	live := map[string]bool{}
	for _, id := range activeTerminalIDs() {
		live[store.SanitizeFilename(id)] = true
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		stem := strings.TrimSuffix(name, filepath.Ext(name))
		if live[stem] {
			continue
		}
		if info, err := entry.Info(); err == nil && time.Since(info.ModTime()) < freshSignalFile {
			continue
		}
		_ = os.Remove(filepath.Join(dir, name))
	}
}

func commandBasenameIs(command, name string) bool {
	base := filepath.Base(command)
	if command == "" {
		return false
	}
	return base == name || base == name+".exe"
}

func isCodexCommand(command string) bool  { return commandBasenameIs(command, "codex") }
func isClaudeCommand(command string) bool { return commandBasenameIs(command, "claude") }

// marshalCompact encodes compact JSON without HTML escaping.
func marshalCompact(v any) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return strings.TrimSuffix(buf.String(), "\n")
}

func notifyCommand(signalPath string) []string {
	if runtime.GOOS == "windows" {
		path := strings.ReplaceAll(signalPath, "'", "''")
		return []string{"powershell.exe", "-NoProfile", "-Command", "Add-Content -LiteralPath '" + path + "' -Value $args[0]"}
	}
	return []string{"sh", "-c", `printf '%s\n' "$1" >> ` + platform.ShellEscape(signalPath), "jean-codex-notify"}
}

// claudeHookCommand appends the hook's stdin JSON as one NDJSON line, in a
// single printf so hooks do not interleave half lines.
func claudeHookCommand(signalPath string) string {
	if runtime.GOOS == "windows" {
		path := strings.ReplaceAll(signalPath, "'", "''")
		return `powershell.exe -NoProfile -Command "Add-Content -LiteralPath '` + path + `' -Value ([Console]::In.ReadToEnd() -replace '[\r\n]','')"`
	}
	return `printf '%s\n' "$(tr -d '\n')" >> ` + platform.ShellEscape(signalPath)
}

// claudeHookArgs prepends Claude lifecycle hooks as an inline --settings JSON.
// UserPromptSubmit marks the session working; Stop, StopFailure and
// permission prompts mark it as needing attention; SessionEnd clears both.
func claudeHookArgs(signalPath string, args []string) []string {
	// Two --settings flags means one silently loses: keep the user's.
	if slices.Contains(args, "--settings") {
		log.Printf("terminal notifications: launch args already set --settings, not instrumenting")
		return args
	}
	hooks := []map[string]string{{"type": "command", "command": claudeHookCommand(signalPath)}}
	entry := []map[string]any{{"hooks": hooks}}
	settings := map[string]any{"hooks": map[string]any{
		"UserPromptSubmit": entry,
		"Stop":             entry,
		"StopFailure":      entry,
		// No matcher: every end reason should release the waiting state.
		"SessionEnd": entry,
		// A matcher of plain words is an exact match, so subagent prompts
		// need their own entry. https://code.claude.com/docs/en/hooks
		"Notification": []map[string]any{{"matcher": strings.Join(permissionPrompts, "|"), "hooks": hooks}},
	}}
	return append([]string{"--settings", marshalCompact(settings)}, args...)
}

func codexNotifyArgs(signalPath string, args []string) []string {
	// One of two notify overrides silently wins: keep the user's.
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "-c" && strings.HasPrefix(args[i+1], "notify=") {
			log.Printf("terminal notifications: launch args already set notify=, not instrumenting")
			return args
		}
	}
	return append([]string{"-c", "notify=" + marshalCompact(notifyCommand(signalPath))}, args...)
}

// injectLifecycleHook prepends the backend's lifecycle-hook arguments and
// returns the signal file path, or "" for backends Jean cannot instrument.
func injectLifecycleHook(rt *core.Runtime, terminalID, command string, args []string) ([]string, string) {
	var build func(string, []string) []string
	switch {
	case isCodexCommand(command):
		build = codexNotifyArgs
	case isClaudeCommand(command):
		build = claudeHookArgs
	default:
		return args, ""
	}
	path, err := signalFilePath(rt, terminalID)
	if err != nil {
		log.Printf("terminal notifications: %v", err)
		return args, ""
	}
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		log.Printf("terminal notifications: cannot reset signal file: %v", err)
		return args, ""
	}
	return build(path, args), path
}

// codexJeanMCPSessionArgs adds the config override that gives the global Jean
// MCP entry the real Jean session (Codex starts MCP servers with a fixed env).
// A user override wins.
func codexJeanMCPSessionArgs(key string, value any, ok bool, args []string) []string {
	if !ok {
		return args
	}
	for _, arg := range args {
		if strings.HasPrefix(arg, key+"=") {
			return args
		}
	}
	return append([]string{"-c", key + "=" + marshalCompact(value)}, args...)
}

func nonEmpty(s *string) *string {
	if s == nil || strings.TrimSpace(*s) == "" {
		return nil
	}
	return s
}

func parseCodexNotification(line string) (lifecycleSignal, bool) {
	var n struct {
		Type          *string  `json:"type"`
		ThreadID      *string  `json:"thread-id"`
		InputMessages []string `json:"input-messages"`
	}
	if json.Unmarshal([]byte(line), &n) != nil || n.Type == nil || *n.Type != "agent-turn-complete" {
		return lifecycleSignal{}, false
	}
	sig := lifecycleSignal{kind: attention, threadID: n.ThreadID}
	for _, m := range n.InputMessages {
		if strings.TrimSpace(m) != "" {
			sig.firstPrompt = &m
			break
		}
	}
	return sig, true
}

func parseClaudeHook(line string) (lifecycleSignal, bool) {
	var e struct {
		HookEventName    *string `json:"hook_event_name"`
		Prompt           *string `json:"prompt"`
		NotificationType *string `json:"notification_type"`
	}
	if json.Unmarshal([]byte(line), &e) != nil || e.HookEventName == nil {
		return lifecycleSignal{}, false
	}
	switch *e.HookEventName {
	case "UserPromptSubmit":
		return lifecycleSignal{kind: turnStart, firstPrompt: nonEmpty(e.Prompt)}, true
	case "Stop", "StopFailure":
		return lifecycleSignal{kind: attention}, true
	case "Notification":
		if e.NotificationType != nil && slices.Contains(permissionPrompts, *e.NotificationType) {
			return lifecycleSignal{kind: attention}, true
		}
	case "SessionEnd":
		return lifecycleSignal{kind: idle}, true
	}
	return lifecycleSignal{}, false
}

func parseSignalLine(line string) (lifecycleSignal, bool) {
	if sig, ok := parseCodexNotification(line); ok {
		return sig, true
	}
	return parseClaudeHook(line)
}

func setWaiting(rt *core.Runtime, sessionID string, waiting bool, codexThreadID *string) {
	now := uint64(time.Now().Unix())
	err := store.WithExistingMetadataMut(rt, sessionID, func(m *model.SessionMetadata) {
		m.WaitingForInput = waiting
		m.WaitingForInputType = nil
		if waiting {
			question := "question"
			m.WaitingForInputType = &question
		}
		if codexThreadID != nil {
			m.CodexThreadID = codexThreadID
		}
		// Both prompt submit and turn-complete count as terminal activity so
		// session ordering stays fresh without Jean run history.
		m.TerminalActivityAt = &now
	})
	if err != nil {
		log.Printf("terminal notifications: cannot update %s: %v", sessionID, err)
		return
	}
	rt.EmitCacheInvalidation("sessions")
}

func emitSessionEvent(rt *core.Runtime, event, sessionID string) {
	_ = rt.Emit(event, map[string]string{"sessionId": sessionID})
}

// spawnSignalTailer follows the terminal's signal file until the terminal
// closes, then settles the session to idle.
func spawnSignalTailer(rt *core.Runtime, sessionID, terminalID, signalPath string, reportsPromptSubmit bool) {
	instrumented.Lock()
	instrumented.m[terminalID] = instrumentedTerminal{rt: rt, sessionID: sessionID, reportsPromptSubmit: reportsPromptSubmit}
	instrumented.Unlock()

	go func() {
		namingAttempted := false
		handleLine := func(line string) {
			sig, ok := parseSignalLine(strings.TrimSpace(line))
			if !ok {
				return
			}
			event, waiting := "terminal:idle", false
			switch sig.kind {
			case turnStart:
				event = "terminal:working"
			case attention:
				event, waiting = "terminal:attention", true
			}
			setWaiting(rt, sessionID, waiting, sig.threadID)
			if !namingAttempted && sig.firstPrompt != nil {
				namingAttempted = true
				if namer := nameSession; namer != nil {
					go namer(rt, sessionID, *sig.firstPrompt)
				}
			}
			emitSessionEvent(rt, event, sessionID)
		}
		tailUntilClosed(signalPath, func() bool { return hasTerminal(terminalID) }, handleLine)

		instrumented.Lock()
		delete(instrumented.m, terminalID)
		instrumented.Unlock()
		// The CLI is gone, whatever ended it. Without this the session keeps
		// its last state, and submitting /exit itself counts as "working".
		setWaiting(rt, sessionID, false, nil)
		emitSessionEvent(rt, "terminal:idle", sessionID)
	}()
}

// tailUntilClosed tails signalPath until isOpen reports false, then deletes
// it. It drains once more after the terminal is gone so a final Stop written
// during teardown is not dropped. The file is removed even when it cannot be
// opened.
func tailUntilClosed(signalPath string, isOpen func() bool, handleLine func(string)) {
	defer os.Remove(signalPath)
	tailer, err := proc.NewTailerFromStart(signalPath)
	if err != nil {
		log.Printf("terminal notifications: cannot tail signal file: %v", err)
		return
	}
	defer tailer.Close()
	drain := func() {
		lines, _ := tailer.Poll()
		for _, line := range lines {
			handleLine(line)
		}
	}
	for {
		drain()
		if !isOpen() {
			drain()
			return
		}
		time.Sleep(signalPollInterval)
	}
}

func inputSubmitsPrompt(data string) bool { return strings.ContainsAny(data, "\r\n") }

// inputEvent is the status event a keystroke implies. Codex has no
// prompt-submit event, so Enter stands in for one. Claude reports real
// submits through UserPromptSubmit, and its Enter also confirms dialogs and
// menus; a lone Esc or Ctrl-C (no hook fires on interrupts) settles it idle.
func inputEvent(data string, reportsPromptSubmit bool) string {
	if reportsPromptSubmit {
		if data == "\x1b" || data == "\x03" {
			return "terminal:idle"
		}
		return ""
	}
	if inputSubmitsPrompt(data) {
		return "terminal:working"
	}
	return ""
}

func clearAttentionOnInput(terminalID, data string) {
	instrumented.Lock()
	term, ok := instrumented.m[terminalID]
	instrumented.Unlock()
	if !ok {
		return
	}
	event := inputEvent(data, term.reportsPromptSubmit)
	if event == "" {
		return
	}
	setWaiting(term.rt, term.sessionID, false, nil)
	emitSessionEvent(term.rt, event, term.sessionID)
}
