package cursor

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/proc"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/preferences"
)

// fakeScript is a `cursor-agent` that records its args, env, cwd and stdin
// next to itself, prints the files `stream` and `stderr`, and exits with the
// code in `exit`. `sleep` makes it wait (exec, so a kill hits it). `mcp`
// subcommands are logged to `mcp` and succeed with no output.
const fakeScript = `#!/bin/sh
d=$(dirname "$0")
if [ "$1" = mcp ]; then echo "$@" >> "$d/mcp"; exit 0; fi
for a in "$@"; do printf '%s\n' "$a"; done > "$d/args"
printf 'JEAN_SESSION_ID=%s\nAGENT_BROWSER_SESSION=%s\nJEAN_WORKTREE_ID=%s\nJEAN_MCP_DEPTH=%s\n' "$JEAN_SESSION_ID" "$AGENT_BROWSER_SESSION" "$JEAN_WORKTREE_ID" "$JEAN_MCP_DEPTH" > "$d/env"
pwd -P > "$d/pwd"
cat > "$d/stdin"
[ -f "$d/stream" ] && cat "$d/stream"
[ -f "$d/stderr" ] && cat "$d/stderr" >&2
[ -f "$d/sleep" ] && exec sleep "$(cat "$d/sleep")"
exit "$(cat "$d/exit" 2>/dev/null || echo 0)"
`

type fake struct {
	dir string
}

// newFake puts the fake `cursor-agent` first on PATH with a temp HOME.
func newFake(t *testing.T) fake {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell script CLI")
	}
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "cursor-agent"), []byte(fakeScript), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return fake{dir: dir}
}

func (f fake) set(t *testing.T, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(f.dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (f fake) read(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(f.dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func (f fake) args(t *testing.T) []string {
	return strings.Split(strings.TrimSuffix(f.read(t, "args"), "\n"), "\n")
}

type event struct {
	name    string
	payload string
}

type recorder struct {
	mu     sync.Mutex
	events []event
}

func (r *recorder) all() []event {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]event(nil), r.events...)
}

func (r *recorder) named(name string) []string {
	var out []string
	for _, e := range r.all() {
		if e.name == name {
			out = append(out, e.payload)
		}
	}
	return out
}

func newRuntime(t *testing.T) (*core.Runtime, *recorder) {
	t.Helper()
	rt, err := core.NewRuntime(filepath.Join(t.TempDir(), "data"), "")
	if err != nil {
		t.Fatal(err)
	}
	rec := &recorder{}
	unsubscribe := rt.Subscribe(func(name string, payload json.RawMessage) {
		rec.mu.Lock()
		rec.events = append(rec.events, event{name, string(payload)})
		rec.mu.Unlock()
	})
	t.Cleanup(unsubscribe)
	return rt, rec
}

func turn(t *testing.T, mode, message string) *backend.TurnRequest {
	t.Helper()
	wd, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return &backend.TurnRequest{
		SessionID:     "sess-" + strings.ReplaceAll(t.Name(), "/", "-"),
		WorktreeID:    "wt-1",
		WorkingDir:    wd,
		RunID:         "run-1",
		Message:       message,
		ExecutionMode: mode,
	}
}

func run(t *testing.T, rt *core.Runtime, req *backend.TurnRequest) (*backend.TurnResult, error) {
	t.Helper()
	impl, err := backend.Lookup(model.BackendCursor)
	if err != nil {
		t.Fatal(err)
	}
	return impl.Run(context.Background(), rt, req)
}

func TestRunNewChatSpawnsCursor(t *testing.T) {
	f := newFake(t)
	rt, rec := newRuntime(t)
	f.set(t, "stream", `{"type":"system","subtype":"init","session_id":"chat-new"}
{"type":"assistant","message":{"content":[{"type":"text","text":"Done."}]}}
{"type":"result","subtype":"success","result":"Done.","usage":{"input_tokens":5,"output_tokens":7}}
`)
	req := turn(t, "", "hello")
	req.Model = "cursor/gpt-5"
	req.SystemPrompt = "  Reply in French.  "
	var gotPID int
	req.OnPID = func(pid int) { gotPID = pid }

	res, err := run(t, rt, req)
	if err != nil {
		t.Fatal(err)
	}
	wantArgs := []string{"--print", "--output-format", "stream-json", "--trust", "--workspace", req.WorkingDir, "--model", "gpt-5", "--sandbox", "enabled"}
	if got := f.args(t); !reflect.DeepEqual(got, wantArgs) {
		t.Fatalf("args\n got %q\nwant %q", got, wantArgs)
	}
	if got := f.read(t, "stdin"); got != "<system_instructions>\nReply in French.\n</system_instructions>\n\n<end_plan_mode/>\n\nhello" {
		t.Fatalf("stdin %q", got)
	}
	_, depth := proc.ChildDepthEnv()
	wantEnv := "JEAN_SESSION_ID=" + req.SessionID + "\nAGENT_BROWSER_SESSION=jean-" + req.SessionID + "\nJEAN_WORKTREE_ID=wt-1\nJEAN_MCP_DEPTH=" + depth + "\n"
	if got := f.read(t, "env"); got != wantEnv {
		t.Fatalf("env %q", got)
	}
	if got := strings.TrimSpace(f.read(t, "pwd")); got != req.WorkingDir {
		t.Fatalf("cwd %q", got)
	}

	if res.Content != "Done." || res.ResumeID != "chat-new" || res.Cancelled || res.WaitingForPlan || res.ErrorEmitted {
		t.Fatalf("result %+v", res)
	}
	if res.Usage == nil || res.Usage.InputTokens != 5 || res.Usage.OutputTokens != 7 {
		t.Fatalf("usage %+v", res.Usage)
	}
	if gotPID == 0 || res.PID != gotPID {
		t.Fatalf("pid %d callback %d", res.PID, gotPID)
	}
	if registry.IsProcessRegistered(req.SessionID, gotPID) {
		t.Fatal("process still registered after the turn")
	}
	wantDone := `{"session_id":"` + req.SessionID + `","worktree_id":"wt-1","waiting_for_plan":false}`
	if got := rec.named(backend.EventDone); !reflect.DeepEqual(got, []string{wantDone}) {
		t.Fatalf("done %q", got)
	}
	wantChunk := `{"session_id":"` + req.SessionID + `","worktree_id":"wt-1","content":"Done.","run_id":"run-1"}`
	if got := rec.named(backend.EventChunk); !reflect.DeepEqual(got, []string{wantChunk}) {
		t.Fatalf("chunks %q", got)
	}
}

func TestRunResumedPlanTurnSendsPlanTool(t *testing.T) {
	f := newFake(t)
	rt, rec := newRuntime(t)
	f.set(t, "stream", `{"type":"tool_call","subtype":"started","call_id":"call_plan_1","tool_call":{"createPlanToolCall":{"args":{"plan":"# Plan\n- a"}}}}
`)
	req := turn(t, "plan", "hello")
	req.ResumeID = "chat-9"
	req.SystemPrompt = "ignored on resumed chats"

	res, err := run(t, rt, req)
	if err != nil {
		t.Fatal(err)
	}
	wantArgs := []string{"--print", "--output-format", "stream-json", "--trust", "--workspace", req.WorkingDir, "--resume", "chat-9", "--mode", "plan", "--sandbox", "enabled"}
	if got := f.args(t); !reflect.DeepEqual(got, wantArgs) {
		t.Fatalf("args %q", got)
	}
	if got := f.read(t, "stdin"); got != "hello" {
		t.Fatalf("stdin %q", got)
	}
	if res.ResumeID != "chat-9" || res.WaitingForPlan {
		t.Fatalf("result %+v", res)
	}
	if len(res.ToolCalls) != 1 || res.ToolCalls[0].Name != "ExitPlanMode" || !reflect.DeepEqual(res.ContentBlocks, []model.ContentBlock{model.ToolUseBlock("call_plan_1")}) {
		t.Fatalf("tools %+v blocks %+v", res.ToolCalls, res.ContentBlocks)
	}
	if got := rec.named(backend.EventDone); len(got) != 1 || !strings.Contains(got[0], `"waiting_for_plan":true`) {
		t.Fatalf("done %q", got)
	}
	wantToolUse := `{"session_id":"` + req.SessionID + `","worktree_id":"wt-1","id":"call_plan_1","name":"ExitPlanMode","input":{"plan":"# Plan\n- a","source":"cursor"}}`
	if got := rec.named(backend.EventToolUse); !reflect.DeepEqual(got, []string{wantToolUse}) {
		t.Fatalf("tool_use %q", got)
	}
}

func TestRunModeFlags(t *testing.T) {
	for mode, want := range map[string][]string{
		"yolo":       {"--yolo", "--sandbox", "disabled", "--force"},
		"supervised": {"--mode", "plan", "--sandbox", "enabled"},
		"build":      {"--sandbox", "enabled"},
	} {
		t.Run(mode, func(t *testing.T) {
			f := newFake(t)
			rt, _ := newRuntime(t)
			req := turn(t, mode, "hi")
			if _, err := run(t, rt, req); err != nil {
				t.Fatal(err)
			}
			if got := f.args(t)[6:]; !reflect.DeepEqual(got, want) {
				t.Fatalf("mode args %q", got)
			}
		})
	}
}

func TestRunStreamsEventsInOrder(t *testing.T) {
	f := newFake(t)
	rt, rec := newRuntime(t)
	f.set(t, "stream", `{"type":"assistant","text":"Reading "}
{"type":"tool_call","subtype":"started","call_id":"call-1","tool_call":{"readToolCall":{"args":{"path":"README.md"}}}}
{"type":"tool_call","subtype":"completed","call_id":"call-1","tool_call":{"readToolCall":{"args":{"path":"README.md"},"result":{"success":{"content":"x"}}}}}
{"type":"assistant","text":"Reading done."}
`)
	req := turn(t, "build", "hi")
	res, err := run(t, rt, req)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	var text strings.Builder
	for _, e := range rec.all() {
		if e.name == backend.EventChunk {
			var c backend.ChunkEvent
			_ = json.Unmarshal([]byte(e.payload), &c)
			text.WriteString(c.Content)
			if n := len(names); n > 0 && names[n-1] == "chunk" {
				continue
			}
			names = append(names, "chunk")
			continue
		}
		names = append(names, strings.TrimPrefix(e.name, "chat:"))
	}
	wantNames := []string{"chunk", "tool_use", "tool_block", "tool_use", "tool_block", "tool_result", "chunk", "done"}
	if !reflect.DeepEqual(names, wantNames) {
		t.Fatalf("events %q", names)
	}
	if text.String() != "Reading done." || res.Content != "Reading done." {
		t.Fatalf("streamed %q content %q", text.String(), res.Content)
	}
	wantResult := `{"session_id":"` + req.SessionID + `","worktree_id":"wt-1","tool_use_id":"call-1","output":"{\"content\":\"x\"}"}`
	if got := rec.named(backend.EventToolResult); !reflect.DeepEqual(got, []string{wantResult}) {
		t.Fatalf("tool_result %q", got)
	}
	if res.ToolCalls[0].Output == nil || *res.ToolCalls[0].Output != `{"content":"x"}` || string(res.ToolCalls[0].Input) != `{"file_path":"README.md"}` {
		t.Fatalf("tool call %+v", res.ToolCalls[0])
	}
}

func TestRunNonZeroExitEmitsStrippedStderr(t *testing.T) {
	f := newFake(t)
	rt, rec := newRuntime(t)
	f.set(t, "stderr", "\x1b[31mModel not available\x1b[0m\n")
	f.set(t, "exit", "3")
	req := turn(t, "build", "hi")
	_, err := run(t, rt, req)
	if err == nil || err.Error() != "Model not available" {
		t.Fatalf("err %v", err)
	}
	wantErr := `{"session_id":"` + req.SessionID + `","worktree_id":"wt-1","error":"Model not available"}`
	if got := rec.named(backend.EventError); !reflect.DeepEqual(got, []string{wantErr}) {
		t.Fatalf("error events %q", got)
	}
	if len(rec.named(backend.EventDone)) != 0 {
		t.Fatal("chat:done after a failed turn")
	}

	f.set(t, "stderr", "")
	if _, err := run(t, rt, req); err == nil || err.Error() != "Cursor CLI exited with a non-zero status" {
		t.Fatalf("err %v", err)
	}
}

func TestRunCancelKillsTurn(t *testing.T) {
	f := newFake(t)
	rt, rec := newRuntime(t)
	f.set(t, "stream", `{"type":"assistant","text":"partial"}`+"\n")
	f.set(t, "sleep", "30")
	req := turn(t, "build", "hi")
	pids := make(chan int, 1)
	req.OnPID = func(pid int) { pids <- pid }

	type outcome struct {
		res *backend.TurnResult
		err error
	}
	done := make(chan outcome, 1)
	go func() {
		res, err := run(t, rt, req)
		done <- outcome{res, err}
	}()
	pid := <-pids
	deadline := time.Now().Add(5 * time.Second)
	for !registry.IsProcessRegistered(req.SessionID, pid) {
		if time.Now().After(deadline) {
			t.Fatal("process never registered")
		}
		time.Sleep(10 * time.Millisecond)
	}
	// Cancel after the partial text arrived: the process starts before it
	// prints, and the test checks that the partial text is kept.
	for len(rec.named(backend.EventChunk)) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("partial text never streamed")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := registry.CancelProcess(rt, req.SessionID, req.WorktreeID); err != nil {
		t.Fatal(err)
	}
	select {
	case o := <-done:
		if o.err != nil || !o.res.Cancelled || o.res.Content != "partial" {
			t.Fatalf("outcome %+v %v", o.res, o.err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("cancelled turn did not end")
	}
	if len(rec.named(backend.EventDone)) != 0 || len(rec.named(backend.EventError)) != 0 {
		t.Fatalf("events after cancel %+v", rec.all())
	}
}

func TestRunCancelledBeforeRegistration(t *testing.T) {
	f := newFake(t)
	rt, _ := newRuntime(t)
	f.set(t, "sleep", "30")
	req := turn(t, "build", "hi")
	req.ResumeID = "chat-1"
	if _, err := registry.CancelProcess(rt, req.SessionID, req.WorktreeID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { registry.ClearPendingCancel(req.SessionID) })
	start := time.Now()
	res, err := run(t, rt, req)
	if err != nil || !res.Cancelled || res.ResumeID != "chat-1" || res.Content != "" {
		t.Fatalf("result %+v %v", res, err)
	}
	if time.Since(start) > 10*time.Second {
		t.Fatal("pending cancel did not kill the spawn")
	}
}

// The prompt travels on stdin, so a prompt past the Windows argv cap and a
// pipe buffer, with characters cmd.exe would parse, arrives intact.
func TestRunPromptOnStdinPastArgvLimits(t *testing.T) {
	f := newFake(t)
	rt, _ := newRuntime(t)
	prompt := strings.Repeat("line & | ^ \"quoted\"\n", 10_000)
	if _, err := run(t, rt, turn(t, "plan", prompt)); err != nil {
		t.Fatal(err)
	}
	if got := f.read(t, "stdin"); got != prompt {
		t.Fatalf("stdin has %d bytes, want %d", len(got), len(prompt))
	}
}

func TestRunSyncsMCPApprovalsBeforeSpawn(t *testing.T) {
	f := newFake(t)
	rt, _ := newRuntime(t)
	req := turn(t, "build", "hi")
	if err := os.MkdirAll(filepath.Join(req.WorkingDir, ".cursor"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(req.WorkingDir, ".cursor", "mcp.json"), []byte(`{"mcpServers":{"alpha":{"command":"a"},"beta":{"command":"b"}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	req.MCPConfig = `{"mcpServers":{"alpha":{"command":"a"},"jean":{"command":"j"}}}`
	if _, err := run(t, rt, req); err != nil {
		t.Fatal(err)
	}
	if got := f.read(t, "mcp"); got != "mcp list\nmcp enable alpha\n" {
		t.Fatalf("mcp calls %q", got)
	}
}

func TestRunAppliesExtraArgsAfterJeanFlags(t *testing.T) {
	f := newFake(t)
	rt, _ := newRuntime(t)
	prefs := preferences.Default()
	prefs.CLIExtraArgs = map[string]string{"cursor": "--sandbox disabled --api-key k"}
	if err := preferences.Save(context.Background(), rt, prefs); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, rt, turn(t, "build", "hi")); err != nil {
		t.Fatal(err)
	}
	if got := f.args(t)[6:]; !reflect.DeepEqual(got, []string{"--sandbox", "enabled", "--api-key", "k"}) {
		t.Fatalf("args %q", got)
	}
}

func TestNotInstalled(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("PATH lookup")
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", t.TempDir())
	rt, _ := newRuntime(t)
	if _, err := run(t, rt, turn(t, "build", "hi")); err == nil || err.Error() != "Cursor CLI not installed" {
		t.Fatalf("run err %v", err)
	}
	if _, err := backend.RunOneShot(context.Background(), rt, model.BackendCursor, backend.OneShotRequest{Prompt: "x"}); err == nil || err.Error() != "Cursor CLI not installed" {
		t.Fatalf("one-shot err %v", err)
	}
}

func TestOneShotRunsAskModeAndReturnsText(t *testing.T) {
	f := newFake(t)
	rt, rec := newRuntime(t)
	f.set(t, "stream", `{"type":"assistant","message":{"content":[{"type":"text","text":"{\"title\":\"T\"}"}]}}
{"type":"result","result":"{\"title\":\"T\"}"}
`)
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	got, err := backend.RunOneShot(context.Background(), rt, model.BackendCursor, backend.OneShotRequest{Prompt: "make json", WorkingDir: dir})
	if err != nil || got != `{"title":"T"}` {
		t.Fatalf("got %q %v", got, err)
	}
	want := []string{"--print", "--output-format", "stream-json", "--trust", "--workspace", dir, "--mode", "ask", "--sandbox", "enabled", "--model", "auto"}
	if args := f.args(t); !reflect.DeepEqual(args, want) {
		t.Fatalf("args %q", args)
	}
	if stdin := f.read(t, "stdin"); stdin != "make json" {
		t.Fatalf("stdin %q", stdin)
	}
	if strings.TrimSpace(f.read(t, "pwd")) != dir {
		t.Fatal("cwd")
	}
	if events := rec.all(); len(events) != 0 {
		t.Fatalf("one-shot emitted %+v", events)
	}

	if _, err := backend.RunOneShot(context.Background(), rt, model.BackendCursor, backend.OneShotRequest{Prompt: "x", Model: "cursor/sonnet-4", WorkingDir: dir}); err != nil {
		t.Fatal(err)
	}
	if args := f.args(t); args[len(args)-1] != "sonnet-4" {
		t.Fatalf("model arg %q", args)
	}
}

func TestOneShotErrors(t *testing.T) {
	f := newFake(t)
	rt, _ := newRuntime(t)
	req := backend.OneShotRequest{Prompt: "x", WorkingDir: t.TempDir()}

	f.set(t, "stream", `{"type":"system","session_id":"s"}`+"\n")
	if _, err := backend.RunOneShot(context.Background(), rt, model.BackendCursor, req); err == nil || err.Error() != "No text content found in Cursor response" {
		t.Fatalf("empty: %v", err)
	}

	f.set(t, "stderr", "\x1b[1mquota exceeded\x1b[0m\n")
	f.set(t, "exit", "1")
	if _, err := backend.RunOneShot(context.Background(), rt, model.BackendCursor, req); err == nil || err.Error() != "Cursor one-shot request failed: quota exceeded" {
		t.Fatalf("failure: %v", err)
	}
}
