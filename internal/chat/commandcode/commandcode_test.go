package commandcode

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/core"
)

func TestPlanDetectionDoesNotWaitForPlainChat(t *testing.T) {
	content, waiting := parsePlanOutput("Doing well, thanks. What are we working on today?")
	if content != "Doing well, thanks. What are we working on today?" || waiting {
		t.Fatalf("%q %v", content, waiting)
	}
	if content, waiting := parsePlanOutput("<jean-plan> unterminated"); waiting || content != "<jean-plan> unterminated" {
		t.Fatalf("unterminated: %q %v", content, waiting)
	}
}

func TestPlanDetectionWaitsForMarkedPlan(t *testing.T) {
	content, waiting := parsePlanOutput("I found the issue.\n\n<jean-plan>\n1. Add regression test\n2. Fix parser\n</jean-plan>")
	if content != "1. Add regression test\n2. Fix parser" || !waiting {
		t.Fatalf("%q %v", content, waiting)
	}
}

func TestSessionIDParsedFromVerboseStderr(t *testing.T) {
	id, ok := parseSessionID("some startup noise\nsession: f2d6faed-4c9e-4f59-bb8d-b45a9a79eb3c\nmore logs")
	if !ok || id != "f2d6faed-4c9e-4f59-bb8d-b45a9a79eb3c" {
		t.Fatalf("%q %v", id, ok)
	}
	if _, ok := parseSessionID("no id here\njust logs\nsession:   "); ok {
		t.Fatal("absent id parsed")
	}
}

func TestPlanPromptGuidanceIsOnlyAddedInPlanMode(t *testing.T) {
	plan := buildPrompt("context", "message", "plan")
	if !strings.Contains(plan, "<commandcode_plan_contract>") || !strings.Contains(plan, "<jean-plan>") || !strings.HasPrefix(plan, "<jean_context>\ncontext\n</jean_context>\n\n") {
		t.Fatal(plan)
	}
	if build := buildPrompt("  ", "message", "build"); build != "message" {
		t.Fatalf("%q", build)
	}
}

func TestNormalizesModelForCLI(t *testing.T) {
	for in, want := range map[string]string{"commandcode/deepseek/deepseek-v4-flash": "deepseek/deepseek-v4-flash", " gpt ": "gpt"} {
		if got, ok := cliModel(in); !ok || got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
	for _, in := range []string{"", "  ", "default", "commandcode/default"} {
		if _, ok := cliModel(in); ok {
			t.Errorf("%q passes --model", in)
		}
	}
}

func TestStripANSIAndStatusErrors(t *testing.T) {
	if got := stripANSI("\x1b[31mred\x1b[0m \x1bXplain\x1b["); got != "red Xplain" {
		t.Fatalf("%q", got)
	}
	if got := errorForStatus(3, "\x1b[1m bad token \x1b[0m"); got != "Command Code is not authenticated. Run `cmd login`.\nbad token" {
		t.Fatalf("%q", got)
	}
	if got := errorForStatus(-1, ""); got != "Command Code run failed." {
		t.Fatalf("%q", got)
	}
}

const nativeJSONL = `{"role":"user","content":"you can run it"}
{"role":"assistant","content":[{"type":"text","text":"I'll run the date command."},{"type":"tool-call","toolCallId":"call_1","toolName":"shell_command","input":{"command":"date"}},{"type":"tool-call","toolCallId":"call_2","toolName":"read_file","input":{"absolutePath":"/tmp/package.json","limit":20}},{"type":"tool-call","toolCallId":"call_3","toolName":"write_file","input":{"filePath":"/tmp/demo.md","content":"hello"}},{"type":"tool-call","toolCallId":"call_4","toolName":"read_multiple_files","input":{"targetDirectory":"/tmp","include":["*.md"]}}]}
{"role":"tool","content":[{"type":"tool-result","toolCallId":"call_1","toolName":"shell_command","output":{"type":"text","value":"Fri Jun 26 23:56:08 CEST 2026"}},{"type":"tool-result","toolCallId":"call_2","toolName":"read_file","output":{"type":"text","value":"package contents"}},{"type":"tool-result","toolCallId":"call_3","toolName":"write_file","output":{"type":"text","value":"wrote file"}},{"type":"tool-result","toolCallId":"call_4","toolName":"read_multiple_files","output":{"type":"text","value":"read files"}}]}
{"role":"assistant","content":[{"type":"text","text":"It's Fri Jun 26 23:56:08 CEST 2026."}]}`

func TestNativeTurnParsesToolCallAndResultBlocks(t *testing.T) {
	turn := parseNativeTurn(nativeJSONL)
	if turn == nil || len(turn.toolCalls) != 4 {
		t.Fatalf("turn %+v", turn)
	}
	want := []struct{ id, name, input, output string }{
		{"call_1", "Bash", `{"command":"date"}`, "Fri Jun 26 23:56:08 CEST 2026"},
		{"call_2", "Read", `{"file_path":"/tmp/package.json","limit":20}`, "package contents"},
		{"call_3", "Write", `{"content":"hello","file_path":"/tmp/demo.md"}`, "wrote file"},
		{"call_4", "ReadMultipleFiles", `{"include":["*.md"],"path":"/tmp"}`, "read files"},
	}
	for i, w := range want {
		tool := turn.toolCalls[i]
		if tool.ID != w.id || tool.Name != w.name || string(tool.Input) != w.input || tool.Output == nil || *tool.Output != w.output {
			t.Errorf("tool %d: %+v input %s", i, tool, tool.Input)
		}
	}
	var types []model.ContentBlockType
	for _, block := range turn.blocks {
		types = append(types, block.Type)
	}
	if !slices.Equal(types, []model.ContentBlockType{model.BlockText, model.BlockToolUse, model.BlockToolUse, model.BlockToolUse, model.BlockToolUse, model.BlockText}) || turn.blocks[1].ToolCallID != "call_1" {
		t.Fatalf("blocks %+v", turn.blocks)
	}
	if parseNativeTurn(`{"role":"assistant","content":[{"type":"text","text":"x"}]}`) != nil {
		t.Fatal("a file without a user entry has no turn")
	}
}

func TestOutputString(t *testing.T) {
	for in, want := range map[string]string{`"s"`: "s", `{"text":"t"}`: "t", `{"value":"v","text":"t"}`: "v", `[1,{"b":2,"a":1}]`: `[1,{"a":1,"b":2}]`} {
		var v any
		_ = json.Unmarshal([]byte(in), &v)
		if got := outputString(v); got == nil || *got != want {
			t.Errorf("%s: %v", in, got)
		}
	}
	if outputString(nil) != nil {
		t.Error("null has no output")
	}
}

// fakeCmd puts a Command Code script on PATH that records its args
// (NUL-separated) in $CC_ARGS and stdin in $CC_STDIN, then runs body.
func fakeCmd(t *testing.T, body string) (rt *core.Runtime, dir string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell script fake CLI")
	}
	dir = t.TempDir()
	t.Setenv("HOME", filepath.Join(dir, "home"))
	bin := filepath.Join(dir, "bin")
	_ = os.MkdirAll(bin, 0o755)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+"/usr/bin"+string(os.PathListSeparator)+"/bin")
	t.Setenv("CC_ARGS", filepath.Join(dir, "args"))
	t.Setenv("CC_STDIN", filepath.Join(dir, "stdin"))
	script := "#!/bin/sh\n[ \"$1\" = -p ] || exit 0\nprintf '%s\\0' \"$@\" > \"$CC_ARGS\"\ncat > \"$CC_STDIN\"\n" + body
	if err := os.WriteFile(filepath.Join(bin, "cmd"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	rt, err := core.NewRuntime(filepath.Join(dir, "data"), "")
	if err != nil {
		t.Fatal(err)
	}
	return rt, dir
}

func readArgs(t *testing.T, dir string) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "args"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(data), "\x00"), "\x00")
}

type recorded struct {
	name    string
	payload map[string]any
}

func record(rt *core.Runtime) func() []recorded {
	var mu sync.Mutex
	var events []recorded
	rt.Subscribe(func(event string, payload json.RawMessage) {
		var p map[string]any
		_ = json.Unmarshal(payload, &p)
		mu.Lock()
		events = append(events, recorded{event, p})
		mu.Unlock()
	})
	return func() []recorded {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(events)
	}
}

func TestRunEmitsOneFinalChunkAndReadsNativeTurn(t *testing.T) {
	rt, dir := fakeCmd(t, `echo 'session: sess-1' >&2
printf '\033[1mDone.\033[0m\n\n<jean-plan>\n1. step\n</jean-plan>\n'
`)
	if err := os.WriteFile(filepath.Join(rt.DataDir, "preferences.json"), []byte(`{"commandcode_max_turns":500}`), 0o644); err != nil {
		t.Fatal(err)
	}
	native := filepath.Join(dir, "home", ".commandcode", "projects", "proj")
	_ = os.MkdirAll(native, 0o755)
	_ = os.WriteFile(filepath.Join(native, "sess-1.jsonl"), []byte(nativeJSONL), 0o644)
	events := record(rt)
	var gotPID int
	req := &backend.TurnRequest{
		SessionID: "s1", WorktreeID: "w1", RunID: "r1", WorkingDir: t.TempDir(),
		ResumeID: "sess-0", Message: "go", SystemPrompt: "ctx", Model: "commandcode/gpt", ExecutionMode: "plan",
		OnPID: func(pid int) { gotPID = pid },
	}
	result, err := commandcode{}.Run(context.Background(), rt, req)
	if err != nil {
		t.Fatal(err)
	}
	if got := readArgs(t, dir); !slices.Equal(got, []string{"-p", "--verbose", "--trust", "--skip-onboarding", "--max-turns", "200", "--resume", "sess-0", "--model", "gpt", "--permission-mode", "plan"}) {
		t.Errorf("args %q", got)
	}
	stdin, _ := os.ReadFile(filepath.Join(dir, "stdin"))
	if want := buildPrompt("ctx", "go", "plan"); string(stdin) != want {
		t.Errorf("stdin %q", stdin)
	}
	if gotPID <= 0 {
		t.Error("OnPID not called")
	}
	if result.Content != "1. step" || !result.WaitingForPlan || result.ResumeID != "sess-1" || len(result.ToolCalls) != 4 || len(result.ContentBlocks) != 6 || result.Cancelled {
		t.Fatalf("result %+v", result)
	}
	got := events()
	if len(got) != 2 || got[0].name != backend.EventChunk || got[1].name != backend.EventDone {
		t.Fatalf("events %+v", got)
	}
	if got[0].payload["content"] != "1. step" || got[0].payload["run_id"] != "r1" || got[1].payload["waiting_for_plan"] != true {
		t.Fatalf("payloads %+v", got)
	}
}

func TestRunBuildModeWithoutNativeFile(t *testing.T) {
	rt, dir := fakeCmd(t, "echo '<jean-plan>x</jean-plan>'\n")
	result, err := commandcode{}.Run(context.Background(), rt, &backend.TurnRequest{SessionID: "s", WorktreeID: "w", WorkingDir: t.TempDir(), Message: "m"})
	if err != nil {
		t.Fatal(err)
	}
	if args := readArgs(t, dir); !slices.Contains(args, "--auto-accept") || !slices.Contains(args, "30") || slices.Contains(args, "--resume") || slices.Contains(args, "--model") {
		t.Errorf("args %q", args)
	}
	// Plan tags only wait for approval in plan mode; no session id, no resume id.
	if result.WaitingForPlan || result.Content != "x" || result.ResumeID != "" || len(result.ContentBlocks) != 1 || result.ToolCalls != nil {
		t.Fatalf("result %+v", result)
	}
}

func TestRunExitStatuses(t *testing.T) {
	rt, _ := fakeCmd(t, "echo 'login required' >&2; exit 3\n")
	events := record(rt)
	_, err := commandcode{}.Run(context.Background(), rt, &backend.TurnRequest{SessionID: "s", WorkingDir: t.TempDir(), ExecutionMode: "yolo"})
	if err == nil || err.Error() != "Command Code is not authenticated. Run `cmd login`.\nlogin required" {
		t.Fatalf("err %v", err)
	}
	if len(events()) != 0 {
		t.Fatalf("events %+v", events())
	}

	rt, _ = fakeCmd(t, "echo 'session: s-9' >&2; exit 130\n")
	events = record(rt)
	result, err := commandcode{}.Run(context.Background(), rt, &backend.TurnRequest{SessionID: "s", WorkingDir: t.TempDir()})
	if err != nil || !result.Cancelled || result.ResumeID != "s-9" {
		t.Fatalf("interrupted: %+v %v", result, err)
	}
	if got := events(); len(got) != 1 || got[0].name != backend.EventDone || got[0].payload["waiting_for_plan"] != false {
		t.Fatalf("events %+v", got)
	}
}

func TestRunWithoutCLI(t *testing.T) {
	rt, _ := fakeCmd(t, "")
	t.Setenv("PATH", t.TempDir())
	_, err := commandcode{}.Run(context.Background(), rt, &backend.TurnRequest{})
	if err == nil || err.Error() != "Command Code CLI not found. Install it with `npm install -g command-code` and run `cmd login`." {
		t.Fatalf("err %v", err)
	}
	_, err = commandcode{}.OneShot(context.Background(), rt, backend.OneShotRequest{})
	if err == nil || err.Error() != "Command Code CLI not found. Install it with `npm install -g command-code`." {
		t.Fatalf("one-shot err %v", err)
	}
}

func TestOneShot(t *testing.T) {
	rt, dir := fakeCmd(t, "printf '  {\"title\":\"t\"}\\n'\n")
	got, err := commandcode{}.OneShot(context.Background(), rt, backend.OneShotRequest{Prompt: "name it", Model: "commandcode/m", ExecutionMode: "plan"})
	if err != nil || got != `{"title":"t"}` {
		t.Fatalf("%q %v", got, err)
	}
	if args := readArgs(t, dir); !slices.Equal(args, []string{"-p", "--trust", "--skip-onboarding", "--max-turns", "30", "--model", "m", "--permission-mode", "plan"}) {
		t.Errorf("args %q", args)
	}
	if stdin, _ := os.ReadFile(filepath.Join(dir, "stdin")); string(stdin) != "name it" {
		t.Errorf("stdin %q", stdin)
	}
	rt, _ = fakeCmd(t, "exit 5\n")
	if _, err := (commandcode{}).OneShot(context.Background(), rt, backend.OneShotRequest{}); err == nil || err.Error() != "Command Code rate limit exceeded." {
		t.Fatalf("err %v", err)
	}
}

func TestNativeSessionFileStaysInProjectsDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	projects := filepath.Join(home, ".commandcode", "projects", "p")
	_ = os.MkdirAll(projects, 0o755)
	_ = os.WriteFile(filepath.Join(home, ".commandcode", "secret.jsonl"), []byte(nativeJSONL), 0o644)
	_ = os.WriteFile(filepath.Join(projects, "ok.jsonl"), []byte(nativeJSONL), 0o644)
	if readNativeTurn("../../secret") != nil || readNativeTurn("..") != nil {
		t.Fatal("session id escaped the projects dir")
	}
	if readNativeTurn("ok") == nil {
		t.Fatal("valid session file not read")
	}
}

func TestCancelStopsTheRun(t *testing.T) {
	rt, _ := fakeCmd(t, "echo 'session: s-1' >&2; exec sleep 30\n")
	events := record(rt)
	started := make(chan struct{})
	cancelled := make(chan struct{})
	go func() {
		defer close(cancelled)
		<-started
		if _, err := registry.CancelProcess(rt, "cancel-me", "w"); err != nil {
			t.Error(err)
		}
	}()
	done := make(chan struct{})
	var result *backend.TurnResult
	var err error
	go func() {
		defer close(done)
		result, err = commandcode{}.Run(context.Background(), rt, &backend.TurnRequest{
			SessionID: "cancel-me", WorktreeID: "w", WorkingDir: t.TempDir(),
			OnPID: func(int) { close(started) },
		})
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("cancel did not stop Command Code")
	}
	if err != nil || !result.Cancelled {
		t.Fatalf("%+v %v", result, err)
	}
	// chat:cancelled (from the cancel) and chat:done (from the run) race, as
	// in Rust; the run must still finish with chat:done.
	<-cancelled
	if got := events(); !slices.ContainsFunc(got, func(e recorded) bool { return e.name == backend.EventDone }) {
		t.Fatalf("events %+v", got)
	}
}
