package claude

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/chat/store"
	claudecli "github.com/coollabsio/jean/internal/cli/claude"
	"github.com/coollabsio/jean/internal/core"
)

// The test binary plays two extra roles. Launched with HostArg it is the
// detached Claude host (proc.HostExecutable is the test binary). Launched by
// the fake claude script with fakeClaudeEnv set it is the Claude CLI.

const (
	fakeClaudeEnv = "JEAN_TEST_FAKE_CLAUDE" // scenario
	fakeRecordEnv = "JEAN_TEST_FAKE_CLAUDE_RECORD"
)

func TestMain(m *testing.M) {
	if handled, err := core.RunHostMode(os.Args[1:]); handled {
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	if scenario := os.Getenv(fakeClaudeEnv); scenario != "" {
		os.Exit(runFakeClaude(scenario, os.Args[1:]))
	}
	// Short dead-process detection keeps the failure paths fast.
	deadProcessTimeout = 300 * time.Millisecond
	os.Exit(m.Run())
}

// fakeRecord is one fake CLI invocation.
type fakeRecord struct {
	Args  []string          `json:"args"`
	Stdin string            `json:"stdin"`
	Env   map[string]string `json:"env"`
}

func runFakeClaude(scenario string, args []string) int {
	if len(args) == 1 && args[0] == "--help" {
		fmt.Println("  --system-prompt-snapshot <on|off>  Record\n  --replay-user-messages  Replay")
		return 0
	}
	stdin := bufio.NewReader(os.Stdin)
	first, _ := stdin.ReadString('\n')
	first = strings.TrimSuffix(first, "\n")
	if path := os.Getenv(fakeRecordEnv); path != "" {
		env := map[string]string{}
		for _, key := range []string{"JEAN_SESSION_ID", "JEAN_WORKTREE_ID", "JEAN_MODEL", "JEAN_EXECUTION_MODE",
			"JEAN_CLAUDE_SESSION_ID", "CLAUDE_CODE_DISABLE_BACKGROUND_TASKS", "AGENT_BROWSER_SESSION", "JEAN_MCP_DEPTH",
			"CLAUDE_CODE_MAX_CONCURRENT_SUBAGENTS"} {
			if v, ok := os.LookupEnv(key); ok {
				env[key] = v
			}
		}
		data, _ := json.Marshal(fakeRecord{Args: args, Stdin: first, Env: env})
		f, _ := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		f.Write(append(data, '\n'))
		f.Close()
	}
	out := func(line string) { fmt.Println(line) }
	hasResume := false
	for _, a := range args {
		if a == "--resume" {
			hasResume = true
		}
	}
	switch scenario {
	case "reply":
		out(`{"type":"system","subtype":"init","session_id":"cs-new"}`)
		out(`{"type":"assistant","message":{"content":[{"type":"text","text":"Hello"}]},"session_id":"cs-new"}`)
		out(`{"type":"result","subtype":"success","is_error":false,"result":"Hello","session_id":"cs-new","usage":{"input_tokens":7,"output_tokens":3},"total_cost_usd":0.5}`)
	case "notfound":
		if hasResume {
			fmt.Fprintln(os.Stderr, "No conversation found with session ID: stale")
			return 1
		}
		out(`{"type":"system","subtype":"init","session_id":"cs-fresh"}`)
		out(`{"type":"assistant","message":{"content":[{"type":"text","text":"Fresh"}]}}`)
		out(`{"type":"result","subtype":"success","is_error":false,"result":"Fresh","usage":{"input_tokens":1}}`)
	case "ask":
		out(`{"type":"system","subtype":"init","session_id":"cs-ask"}`)
		out(`{"type":"assistant","message":{"content":[{"type":"text","text":"Question:"},{"type":"tool_use","id":"toolu_q","name":"AskUserQuestion","input":{"questions":[]}}]}}`)
		time.Sleep(30 * time.Second)
	case "autherror":
		out(`{"type":"assistant","error":"authentication_failed","message":{"content":[{"type":"text","text":"Not logged in · Please run /login"}]}}`)
		out(`{"type":"result","subtype":"success","is_error":true,"result":"Not logged in · Please run /login"}`)
		return 1
	case "steer":
		// Host mode: echo the prompt, answer, wait for the steer, then a
		// second turn for it. The startup delay outlasts the first
		// WaitForHostSocket poll (50ms); a run that ends before it is
		// reported as a host that never got ready.
		time.Sleep(200 * time.Millisecond)
		out(`{"type":"user","message":{"role":"user","content":"hi"},"isReplay":true}`)
		out(`{"type":"system","subtype":"init","session_id":"cs-steer"}`)
		out(`{"type":"assistant","message":{"content":[{"type":"text","text":"first"}]},"session_id":"cs-steer"}`)
		steer, err := stdin.ReadString('\n')
		if err != nil {
			out(`{"type":"result","subtype":"success","usage":{"input_tokens":10}}`)
			return 0
		}
		var msg struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		}
		json.Unmarshal([]byte(steer), &msg)
		out(`{"type":"result","subtype":"success","usage":{"input_tokens":10,"output_tokens":2}}`)
		echo, _ := json.Marshal(map[string]any{"type": "user", "isReplay": true, "message": map[string]any{"role": "user", "content": msg.Message.Content}})
		out(string(echo))
		out(`{"type":"assistant","message":{"content":[{"type":"text","text":" second"}]}}`)
		out(`{"type":"result","subtype":"success","usage":{"input_tokens":5,"output_tokens":3}}`)
		for {
			if _, err := stdin.ReadString('\n'); err != nil {
				return 0
			}
		}
	case "monitor":
		// Host mode: a Monitor outlives the reply, a message is answered during
		// the wait, then the Monitor ends and the CLI starts one more turn.
		time.Sleep(200 * time.Millisecond)
		out(`{"type":"user","message":{"role":"user","content":"hi"},"isReplay":true}`)
		out(`{"type":"system","subtype":"init","session_id":"cs-mon"}`)
		out(`{"type":"assistant","message":{"content":[{"type":"text","text":"Pushed."},{"type":"tool_use","id":"toolu_m","name":"Monitor","input":{"description":"CI","timeout_ms":60000}}]}}`)
		out(`{"type":"system","subtype":"task_started","task_id":"task-1","tool_use_id":"toolu_m"}`)
		out(`{"type":"result","subtype":"success","usage":{"input_tokens":1}}`)
		if _, err := stdin.ReadString('\n'); err != nil {
			return 0 // stdin closed too early: the real CLI kills the Monitor
		}
		out(`{"type":"user","message":{"role":"user","content":"status?"},"isReplay":true}`)
		out(`{"type":"assistant","message":{"content":[{"type":"text","text":" Still running."}]}}`)
		out(`{"type":"result","subtype":"success","usage":{"input_tokens":1}}`)
		time.Sleep(300 * time.Millisecond)
		out(`{"type":"system","subtype":"task_notification","task_id":"task-1","tool_use_id":"toolu_m","status":"stopped"}`)
		out(`{"type":"system","subtype":"init","session_id":"cs-mon"}`)
		out(`{"type":"assistant","message":{"content":[{"type":"text","text":" CI passed."}]}}`)
		out(`{"type":"result","subtype":"success","usage":{"input_tokens":1}}`)
		_, _ = stdin.ReadString('\n')
	case "delayed":
		out(`{"type":"system","subtype":"init","session_id":"cs-resumed"}`)
		out(`{"type":"assistant","message":{"content":[{"type":"text","text":"resumed"}]}}`)
		time.Sleep(500 * time.Millisecond)
		out(`{"type":"result","subtype":"success","is_error":false,"usage":{"input_tokens":2}}`)
	case "oneshot":
		out(`{"type":"assistant","message":{"content":[{"type":"text","text":"I'll create it"},{"type":"tool_use","id":"t1","name":"StructuredOutput","input":{"title":"draft"}}]}}`)
		out(`{"type":"result","subtype":"success","result":"done","structured_output":{"title":"T","body":"B"}}`)
	case "oneshot-fail":
		fmt.Fprintln(os.Stderr, "boom")
		return 2
	case "hang":
		time.Sleep(30 * time.Second)
	default:
		fmt.Fprintln(os.Stderr, "unknown scenario "+scenario)
		return 3
	}
	return 0
}

// fixture is a runtime with the fake Claude CLI installed as the
// Jean-managed binary.
type fixture struct {
	rt     *core.Runtime
	record string
	work   string

	mu     sync.Mutex
	events []event
}

type event struct {
	name    string
	payload map[string]any
}

func newFixture(t *testing.T, scenario string, prefs map[string]any) *fixture {
	t.Helper()
	root := t.TempDir()
	t.Setenv("HOME", filepath.Join(root, "home"))
	// Tests may run inside a Jean session: do not inherit its env.
	for _, key := range []string{"JEAN_MCP_DEPTH", "JEAN_CLAUDE_SESSION_ID", "JEAN_SESSION_ID", "JEAN_WORKTREE_ID", "JEAN_MODEL", "JEAN_EXECUTION_MODE", "AGENT_BROWSER_SESSION"} {
		t.Setenv(key, "")
		os.Unsetenv(key)
	}
	rt, err := core.NewRuntime(filepath.Join(root, "data"), filepath.Join(root, "res"))
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{rt: rt, record: filepath.Join(root, "record.jsonl"), work: filepath.Join(root, "work")}
	os.MkdirAll(f.work, 0o755)
	if prefs == nil {
		prefs = map[string]any{}
	}
	prefs["claude_cli_source"] = "jean"
	data, _ := json.Marshal(prefs)
	os.MkdirAll(rt.DataDir, 0o755)
	os.WriteFile(filepath.Join(rt.DataDir, "preferences.json"), data, 0o644)
	f.install(t, scenario)
	rt.Subscribe(func(name string, payload json.RawMessage) {
		var p map[string]any
		json.Unmarshal(payload, &p)
		f.mu.Lock()
		f.events = append(f.events, event{name, p})
		f.mu.Unlock()
	})
	return f
}

func (f *fixture) install(t *testing.T, scenario string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bin := claudecli.BinaryPath(f.rt)
	os.MkdirAll(filepath.Dir(bin), 0o755)
	script := fmt.Sprintf("#!/bin/sh\n%s=%s %s=%s exec %s \"$@\"\n", fakeClaudeEnv, scenario, fakeRecordEnv, f.record, exe)
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	// The flag probe caches per binary mtime; a rewritten script is a new
	// binary.
	flagProbeMu.Lock()
	flagProbeCache = map[flagProbeKey]bool{}
	flagProbeMu.Unlock()
}

func (f *fixture) records(t *testing.T) []fakeRecord {
	t.Helper()
	data, _ := os.ReadFile(f.record)
	var out []fakeRecord
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if line == "" {
			continue
		}
		var r fakeRecord
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	return out
}

func (f *fixture) named(name string) []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []map[string]any
	for _, e := range f.events {
		if e.name == name {
			out = append(out, e.payload)
		}
	}
	return out
}

// newRun writes the input file and the run log header of a run.
func (f *fixture) newRun(t *testing.T, sessionID, runID, message string) (input, output string) {
	t.Helper()
	input, err := store.WriteInputFile(f.rt, sessionID, runID, message)
	if err != nil {
		t.Fatal(err)
	}
	output, err = store.RunLogPath(f.rt, sessionID, runID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(output, []byte(`{"_run_meta":true,"run_id":"`+runID+`"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return input, output
}

func argValue(args []string, flag string) (string, bool) {
	for i, a := range args {
		if a == flag && i+1 < len(args) {
			return args[i+1], true
		}
	}
	return "", false
}

func argValues(args []string, flag string) []string {
	var out []string
	for i, a := range args {
		if a == flag && i+1 < len(args) {
			out = append(out, args[i+1])
		}
	}
	return out
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
