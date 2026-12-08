package muse

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/core"
)

// The test binary plays two extra roles. Launched with HostArg it is the
// detached MSP host (proc.HostExecutable is the test binary). Launched by
// the fake muse launcher with fakeMuseEnv set it is `muse` itself: a
// scripted MSP server for `serve` and a canned `exec`.

const (
	fakeMuseEnv       = "JEAN_TEST_FAKE_MUSE" // scenario
	fakeRecordEnv     = "JEAN_TEST_FAKE_MUSE_RECORD"
	fakeTranscriptEnv = "JEAN_TEST_FAKE_MUSE_TRANSCRIPT"
	fakeExecEnv       = "JEAN_TEST_FAKE_MUSE_EXEC"
)

func TestMain(m *testing.M) {
	if handled, err := core.RunHostMode(os.Args[1:]); handled {
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	if scenario := os.Getenv(fakeMuseEnv); scenario != "" {
		os.Exit(runFakeMuse(scenario, os.Args[1:]))
	}
	os.Exit(m.Run())
}

type fakeRecorder struct {
	mu   sync.Mutex
	file *os.File
}

func (r *fakeRecorder) write(v any) {
	if r.file == nil {
		return
	}
	data, _ := json.Marshal(v)
	r.mu.Lock()
	defer r.mu.Unlock()
	_, _ = r.file.Write(append(data, '\n'))
}

type fakeServer struct {
	scenario string
	out      *bufio.Writer
	rec      *fakeRecorder
	// transcript replay
	transcript []string
	next       int
}

func (s *fakeServer) send(v any) {
	data, _ := json.Marshal(v)
	s.out.Write(append(data, '\n'))
	s.out.Flush()
}

func (s *fakeServer) sendRaw(line string) {
	s.out.WriteString(line + "\n")
	s.out.Flush()
}

func (s *fakeServer) notify(method string, params any) {
	s.send(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
}

func (s *fakeServer) respond(id json.RawMessage, result any) {
	s.send(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
}

// replayUntil writes transcript lines up to the response with id; after the
// last response it writes the rest.
func (s *fakeServer) replayUntil(id json.RawMessage) {
	for s.next < len(s.transcript) {
		line := s.transcript[s.next]
		s.next++
		s.sendRaw(line)
		var msg struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		_ = json.Unmarshal([]byte(line), &msg)
		if msg.Method == "" && string(msg.ID) == string(id) {
			break
		}
	}
	for _, line := range s.transcript[s.next:] {
		if strings.Contains(line, `"result"`) {
			return
		}
	}
	for ; s.next < len(s.transcript); s.next++ {
		s.sendRaw(s.transcript[s.next])
	}
}

func (s *fakeServer) completeEcho(text string) {
	item := func(method string, item map[string]any) {
		s.notify(method, map[string]any{"sessionId": "sess-new", "item": item})
	}
	delta := func(id, field, delta string) {
		s.notify("item/delta", map[string]any{"itemId": id, "field": field, "delta": delta})
	}
	item("item/started", map[string]any{"itemId": "r1", "kind": "reasoning", "status": "inProgress"})
	delta("r1", "summary.0", "thinking")
	item("item/completed", map[string]any{"itemId": "r1", "kind": "reasoning", "status": "completed", "summary": []string{"thinking"}})
	item("item/started", map[string]any{"itemId": "tool-1", "kind": "toolCall", "status": "inProgress", "tool": "read_file", "args": `{"path":"README.md"}`})
	item("item/completed", map[string]any{"itemId": "tool-1", "kind": "toolCall", "status": "completed", "tool": "read_file", "visibleOutput": "# Jean"})
	item("item/started", map[string]any{"itemId": "m1", "kind": "agentMessage", "status": "inProgress", "text": ""})
	delta("m1", "text", "echo: ")
	delta("m1", "text", text)
	item("item/completed", map[string]any{"itemId": "m1", "kind": "agentMessage", "status": "completed", "text": "echo: " + text})
	s.notify("turn/completed", map[string]any{"terminal": "completed", "usage": map[string]any{"inputTokens": 12, "outputTokens": 4, "cachedTokens": 3}})
}

func (s *fakeServer) handle(line string) {
	var msg struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params map[string]any  `json:"params"`
		Result json.RawMessage `json:"result"`
	}
	if json.Unmarshal([]byte(line), &msg) != nil {
		return
	}
	if s.transcript != nil {
		if msg.ID != nil && msg.Method != "" {
			s.replayUntil(msg.ID)
		}
		return
	}
	switch msg.Method {
	case "initialize":
		s.respond(msg.ID, map[string]any{"serverInfo": map[string]any{"name": "muse"}})
	case "session/start":
		s.notify("session/started", map[string]any{"session": map[string]any{"sessionId": "sess-new"}})
		s.respond(msg.ID, map[string]any{"session": map[string]any{"sessionId": "sess-new"}})
	case "session/resume":
		s.respond(msg.ID, map[string]any{"session": map[string]any{"sessionId": msg.Params["sessionId"]}})
	case "model/list":
		s.respond(msg.ID, map[string]any{"models": []any{map[string]any{"modelId": "spark-2", "displayLabel": "Spark 2"}}})
	case "turn/start":
		s.respond(msg.ID, map[string]any{"turnId": "t1"})
		text := ""
		if input, ok := msg.Params["input"].([]any); ok && len(input) > 0 {
			text, _ = input[0].(map[string]any)["text"].(string)
		}
		switch s.scenario {
		case "approval":
			s.send(map[string]any{"jsonrpc": "2.0", "id": "srv-1", "method": "approval/request", "params": map[string]any{
				"sessionId": "sess-new", "approvalId": "a1", "currentRequirementId": map[string]any{"approvalId": "a1", "sourceIndex": 0},
				"availableChoices": []any{
					map[string]any{"choiceId": "allow-once", "decision": "approved"},
					map[string]any{"choiceId": "deny", "decision": "denied"},
				},
			}})
		case "hang":
		case "fail":
			s.notify("turn/completed", map[string]any{"terminal": "failed", "error": map[string]any{"message": "quota exhausted"}})
		default:
			s.completeEcho(text)
		}
	case "approval/decide":
		s.respond(msg.ID, map[string]any{})
		s.completeEcho("approved")
	case "turn/cancel":
		s.notify("turn/completed", map[string]any{"terminal": "cancelled"})
	}
}

func runFakeMuse(scenario string, args []string) int {
	rec := &fakeRecorder{}
	if path := os.Getenv(fakeRecordEnv); path != "" {
		rec.file, _ = os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	}
	env := map[string]string{}
	for _, key := range []string{"JEAN_SESSION_ID", "JEAN_WORKTREE_ID", "AGENT_BROWSER_SESSION", "JEAN_MCP_DEPTH"} {
		env[key] = os.Getenv(key)
	}
	wd, _ := os.Getwd()
	rec.write(map[string]any{"argv": args, "env": env, "cwd": wd})
	if len(args) > 0 && args[0] == "exec" {
		if scenario == "exec-fail" {
			fmt.Fprintln(os.Stderr, "  provider down  ")
			return 3
		}
		data, _ := os.ReadFile(os.Getenv(fakeExecEnv))
		os.Stdout.Write(data)
		return 0
	}
	s := &fakeServer{scenario: scenario, out: bufio.NewWriter(os.Stdout), rec: rec}
	if scenario == "transcript" {
		data, _ := os.ReadFile(os.Getenv(fakeTranscriptEnv))
		s.transcript = strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	}
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(make([]byte, 64*1024), 16*1024*1024)
	for in.Scan() {
		line := in.Text()
		rec.write(map[string]any{"in": json.RawMessage(line)})
		s.handle(line)
	}
	return 0
}

// fakeMuse installs the fake as Jean's managed muse launcher and returns the
// file its records go to.
func fakeMuse(t *testing.T, rt *core.Runtime, scenario string) (recordFile string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell script launcher")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	launcher := filepath.Join(rt.DataDir, "muse-cli", "muse")
	writeFile(t, launcher, fmt.Sprintf("#!/bin/sh\nexec %q \"$@\"\n", exe), 0o755)
	writeFile(t, filepath.Join(rt.DataDir, "preferences.json"), `{"muse_cli_source":"jean"}`, 0o644)
	recordFile = filepath.Join(t.TempDir(), "record.jsonl")
	t.Setenv(fakeMuseEnv, scenario)
	t.Setenv(fakeRecordEnv, recordFile)
	t.Setenv(fakeTranscriptEnv, mustAbs(t, "testdata/muse-msp-echo-transcript.jsonl"))
	t.Setenv(fakeExecEnv, mustAbs(t, "testdata/muse-exec-echo.jsonl"))
	return recordFile
}

type fakeRecord struct {
	Argv []string          `json:"argv"`
	Env  map[string]string `json:"env"`
	Cwd  string            `json:"cwd"`
	In   json.RawMessage   `json:"in"`
}

// readRecords returns the fake's argv/env record and every line it read.
func readRecords(t *testing.T, path string) (start fakeRecord, in []map[string]any) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var r fakeRecord
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatalf("bad record %q: %v", line, err)
		}
		if r.Argv != nil {
			start = r
			continue
		}
		msg, _ := decodeLine(string(r.In))
		object, _ := msg.(map[string]any)
		in = append(in, object)
	}
	return start, in
}

func findMethod(in []map[string]any, method string) map[string]any {
	for _, msg := range in {
		if msg["method"] == method {
			return msg
		}
	}
	return nil
}

func mustAbs(t *testing.T, path string) string {
	t.Helper()
	abs, err := filepath.Abs(path)
	if err != nil {
		t.Fatal(err)
	}
	return abs
}

func writeFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

// newRuntime isolates HOME, XDG_CONFIG_HOME and PATH so no real muse or
// credentials are found.
func newRuntime(t *testing.T) *core.Runtime {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("META_API_KEY", "")
	t.Setenv("JEAN_MUSE_PROVIDER", "")
	t.Setenv("PATH", "/usr/bin"+string(os.PathListSeparator)+"/bin")
	rt, err := core.NewRuntime(filepath.Join(t.TempDir(), "data"), "")
	if err != nil {
		t.Fatal(err)
	}
	return rt
}

type capturedEvent struct {
	name    string
	payload map[string]any
}

type eventLog struct {
	mu     sync.Mutex
	events []capturedEvent
}

func captureEvents(t *testing.T, rt *core.Runtime) *eventLog {
	log := &eventLog{}
	unsubscribe := rt.Subscribe(func(event string, payload json.RawMessage) {
		var p map[string]any
		_ = json.Unmarshal(payload, &p)
		log.mu.Lock()
		log.events = append(log.events, capturedEvent{event, p})
		log.mu.Unlock()
	})
	t.Cleanup(unsubscribe)
	return log
}

func (l *eventLog) named(name string) []map[string]any {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []map[string]any
	for _, e := range l.events {
		if e.name == name {
			out = append(out, e.payload)
		}
	}
	return out
}

func (l *eventLog) names() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []string
	for _, e := range l.events {
		out = append(out, e.name)
	}
	return out
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
