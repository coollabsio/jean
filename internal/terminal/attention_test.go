package terminal

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
)

func ptr[T any](v T) *T { return &v }

func sig(kind signalKind, threadID, firstPrompt *string) lifecycleSignal {
	return lifecycleSignal{kind: kind, threadID: threadID, firstPrompt: firstPrompt}
}

func sameSignal(a, b lifecycleSignal) bool {
	eq := func(x, y *string) bool { return (x == nil && y == nil) || (x != nil && y != nil && *x == *y) }
	return a.kind == b.kind && eq(a.threadID, b.threadID) && eq(a.firstPrompt, b.firstPrompt)
}

func TestDetectsCodexAndClaudeCommandsByNameAndPath(t *testing.T) {
	for cmd, want := range map[string]bool{"codex": true, "/opt/Jean/codex-cli/codex": true, "codex.exe": true, "claude": false, "": false} {
		if isCodexCommand(cmd) != want {
			t.Errorf("isCodexCommand(%q) != %v", cmd, want)
		}
	}
	for cmd, want := range map[string]bool{
		"claude": true, "/Users/x/Library/Application Support/jean/claude-cli/claude": true, "claude.exe": true,
		"codex": false, "claude-extra": false, "": false,
	} {
		if isClaudeCommand(cmd) != want {
			t.Errorf("isClaudeCommand(%q) != %v", cmd, want)
		}
	}
}

func TestTerminalSignalFilenameCannotEscapeNotificationDirectory(t *testing.T) {
	rt, _ := newRuntime(t)
	got, err := signalFilePath(rt, "../../session/1")
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(rt.DataDir, "terminal-notifications", "------session-1.jsonl"); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestNotifyOverrideIsInsertedBeforeResumeSubcommand(t *testing.T) {
	got := codexNotifyArgs("/tmp/session.log", []string{"resume", "thread-123"})
	if got[0] != "-c" || !strings.HasPrefix(got[1], "notify=") || !slices.Equal(got[2:], []string{"resume", "thread-123"}) {
		t.Fatalf("got %q", got)
	}
	if !strings.Contains(got[1], "session.log") {
		t.Fatalf("notify %q lacks the signal path", got[1])
	}
	// The value is a TOML array that runs the notify command.
	var argv []string
	if err := json.Unmarshal([]byte(strings.TrimPrefix(got[1], "notify=")), &argv); err != nil || argv[len(argv)-1] != "jean-codex-notify" {
		t.Fatalf("notify argv %q (%v)", argv, err)
	}
	// A user notify override wins.
	user := []string{"-c", "notify=[\"x\"]"}
	if got := codexNotifyArgs("/tmp/s.log", user); !slices.Equal(got, user) {
		t.Fatalf("user override replaced: %q", got)
	}
}

func TestCodexTerminalGetsJeanMCPSessionOverrideOnce(t *testing.T) {
	key := "mcp_servers.jean.env.JEAN_MCP_SESSION"
	args := codexJeanMCPSessionArgs(key, "sess-1", true, []string{"resume", "thread"})
	want := []string{"-c", `mcp_servers.jean.env.JEAN_MCP_SESSION="sess-1"`, "resume", "thread"}
	if !slices.Equal(args, want) {
		t.Fatalf("got %q", args)
	}
	// A user override wins; no Jean MCP entry means no change.
	if got := codexJeanMCPSessionArgs(key, "x", true, args); !slices.Equal(got, args) {
		t.Fatalf("got %q", got)
	}
	if got := codexJeanMCPSessionArgs("", nil, false, []string{"a"}); !slices.Equal(got, []string{"a"}) {
		t.Fatalf("got %q", got)
	}
}

func TestClaudeSettingsHookIsInsertedBeforeResumeArgs(t *testing.T) {
	got := claudeHookArgs("/tmp/session.jsonl", []string{"--resume", "abc"})
	if got[0] != "--settings" || !slices.Equal(got[2:], []string{"--resume", "abc"}) {
		t.Fatalf("got %q", got)
	}
	var settings struct {
		Hooks map[string][]struct {
			Matcher string `json:"matcher"`
			Hooks   []struct {
				Type, Command string
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal([]byte(got[1]), &settings); err != nil {
		t.Fatal(err)
	}
	for _, event := range []string{"UserPromptSubmit", "Stop", "StopFailure", "SessionEnd", "Notification"} {
		hook := settings.Hooks[event][0].Hooks[0]
		if !strings.Contains(hook.Command, "session.jsonl") || hook.Type != "command" {
			t.Errorf("%s: %+v", event, hook)
		}
	}
	// Plain-word matchers are exact matches, so each type is listed.
	if m := settings.Hooks["Notification"][0].Matcher; m != "permission_prompt|worker_permission_prompt" {
		t.Errorf("matcher %q", m)
	}
	// serde_json writes keys sorted and does not escape '>'.
	if !strings.HasPrefix(got[1], `{"hooks":{"Notification":[{"hooks":[{"command":"printf '%s\\n' \"$(tr -d '\\n')\" >> '/tmp/session.jsonl'","type":"command"}],"matcher":"permission_prompt|worker_permission_prompt"}],"SessionEnd":`) {
		t.Errorf("settings JSON %s", got[1])
	}
	// The user's own --settings wins.
	if got := claudeHookArgs("/tmp/s.jsonl", []string{"--settings", "{}"}); !slices.Equal(got, []string{"--settings", "{}"}) {
		t.Fatalf("got %q", got)
	}
}

func TestParsesSignalLines(t *testing.T) {
	attentionSig := sig(attention, nil, nil)
	for line, want := range map[string]lifecycleSignal{
		`{"type":"agent-turn-complete","thread-id":"thread-1","input-messages":["Fix the terminal state"],"last-assistant-message":"Done"}`: sig(attention, ptr("thread-1"), ptr("Fix the terminal state")),
		`{"hook_event_name":"Stop","session_id":"s1"}`:                                      attentionSig,
		`{"hook_event_name":"StopFailure","error":"rate_limit"}`:                            attentionSig,
		`{"hook_event_name":"Notification","notification_type":"permission_prompt"}`:        attentionSig,
		`{"hook_event_name":"Notification","notification_type":"worker_permission_prompt"}`: attentionSig,
		`{"hook_event_name":"UserPromptSubmit","prompt":"Fix the terminal state"}`:          sig(turnStart, nil, ptr("Fix the terminal state")),
		`{"hook_event_name":"UserPromptSubmit","prompt":"   "}`:                             sig(turnStart, nil, nil),
		`{"hook_event_name":"SessionEnd","session_id":"s1"}`:                                sig(idle, nil, nil),
	} {
		got, ok := parseSignalLine(line)
		if !ok || !sameSignal(got, want) {
			t.Errorf("%s: got %+v (%v)", line, got, ok)
		}
	}
	for _, line := range []string{
		`{"type":"other"}`, "not-json", `{"hook_event_name":"PreToolUse"}`,
		`{"hook_event_name":"Notification","notification_type":"idle_prompt"}`,
	} {
		if _, ok := parseSignalLine(line); ok {
			t.Errorf("%s: parsed, want ignored", line)
		}
	}
}

func TestTailerDrainsTeardownWritesThenDeletesTheSignalFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "signal.jsonl")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	fmt.Fprintln(f, `{"hook_event_name":"UserPromptSubmit","prompt":"hi"}`)
	// Half a line stays buffered until its newline arrives.
	fmt.Fprint(f, `{"hook_event_name":`)

	// Closes after the first poll, and writes the rest of the final line
	// during teardown: the extra drain has to pick it up.
	open := true
	var seen []lifecycleSignal
	tailUntilClosed(path, func() bool {
		if open {
			open = false
			fmt.Fprintln(f, `"Stop"}`)
			return true
		}
		return false
	}, func(line string) {
		s, _ := parseSignalLine(strings.TrimSpace(line))
		seen = append(seen, s)
	})

	if len(seen) != 2 || !sameSignal(seen[0], sig(turnStart, nil, ptr("hi"))) || !sameSignal(seen[1], sig(attention, nil, nil)) {
		t.Fatalf("seen %+v", seen)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("signal file must not outlive its terminal")
	}
}

// isOpen never goes false here: an unopenable signal file has to bail out
// instead of spinning forever.
func TestTailerGivesUpWhenTheSignalFileCannotBeOpened(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing.jsonl")
	tailUntilClosed(path, func() bool { return true }, func(string) { t.Fatal("no lines expected") })
}

func TestInputEvents(t *testing.T) {
	for _, c := range []struct {
		data          string
		reportsSubmit bool
		want          string
	}{
		// Codex: Enter stands in for a prompt-submit event.
		{"hello\r", false, "terminal:working"},
		{"hello\n", false, "terminal:working"},
		{"\x1b", false, ""},
		{"hello", false, ""},
		{"\x1b[A", false, ""},
		// Claude: Enter may confirm a dialog; only UserPromptSubmit marks
		// it working. Interrupt keys settle it idle.
		{"\r", true, ""},
		{"/model\r", true, ""},
		{"\x1b", true, "terminal:idle"},
		{"\x03", true, "terminal:idle"},
		{"\x1b[A", true, ""},
		{"\x1bb", true, ""},
	} {
		if got := inputEvent(c.data, c.reportsSubmit); got != c.want {
			t.Errorf("inputEvent(%q, %v) = %q, want %q", c.data, c.reportsSubmit, got, c.want)
		}
	}
}

func TestInstrumentedTerminalSignalsReachSessionMetadataAndEvents(t *testing.T) {
	rt, ev := newRuntime(t)
	if err := store.WithMetadataMut(rt, "sess-1", "wt-1", "Session 1", 0, func(*model.SessionMetadata) error { return nil }); err != nil {
		t.Fatal(err)
	}
	invalidationsBefore := ev.count("cache:invalidate")
	loadSession := func() *model.SessionMetadata {
		t.Helper()
		m, err := store.LoadMetadata(rt, "sess-1")
		if err != nil || m == nil {
			t.Fatalf("load metadata: %v, %v", m, err)
		}
		return m
	}
	var named []string
	namedCh := make(chan struct{}, 1)
	SetSessionNamer(func(_ *core.Runtime, sessionID, prompt string) {
		named = append(named, sessionID+":"+prompt)
		namedCh <- struct{}{}
	})
	t.Cleanup(func() { SetSessionNamer(nil) })

	args, path := injectLifecycleHook(rt, "term/1", "/usr/bin/claude", nil)
	if path != filepath.Join(rt.DataDir, "terminal-notifications", "term-1.jsonl") || args[0] != "--settings" {
		t.Fatalf("path %q args %q", path, args)
	}
	// Register a fake live terminal so the tailer keeps following the file.
	registry.Lock()
	registry.m["term/1"] = &session{id: "term/1"}
	registry.Unlock()
	spawnSignalTailer(rt, "sess-1", "term/1", path, true)

	appendLine(t, path, `{"hook_event_name":"UserPromptSubmit","prompt":"Name me"}`)
	<-namedCh
	appendLine(t, path, `{"hook_event_name":"Stop"}`)
	waitFor(t, "attention event", func() bool { return ev.count("terminal:attention") == 1 })
	if m := loadSession(); !m.WaitingForInput || m.WaitingForInputType == nil || *m.WaitingForInputType != "question" || m.TerminalActivityAt == nil {
		t.Fatalf("after Stop: waiting %v type %v activity %v", m.WaitingForInput, m.WaitingForInputType, m.TerminalActivityAt)
	}
	clearAttentionOnInput("term/1", "\x03")
	unregister("term/1")
	waitFor(t, "final idle", func() bool { return ev.count("terminal:idle") == 2 })

	if want := []string{"sess-1:Name me"}; !slices.Equal(named, want) {
		t.Fatalf("named %q", named)
	}
	if m := loadSession(); m.WaitingForInput || m.WaitingForInputType != nil {
		t.Fatalf("after close: waiting %v type %v", m.WaitingForInput, m.WaitingForInputType)
	}
	// One sessions invalidation per update: prompt, Stop, input, close.
	if ev.count("terminal:working") != 1 || ev.count("cache:invalidate")-invalidationsBefore != 4 {
		t.Fatalf("events %v", ev.names())
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("signal file left behind")
	}
}

func appendLine(t *testing.T, path, line string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	fmt.Fprintln(f, line)
}
