package pi

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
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
	"github.com/coollabsio/jean/internal/chat/store"
	picli "github.com/coollabsio/jean/internal/cli/pi"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/preferences"
)

// The PI RPC host relaunches the test binary (proc.HostExecutable) with
// --jean-pi-rpc-host, as the app relaunches itself.
func TestMain(m *testing.M) {
	if handled, err := core.RunHostMode(os.Args[1:]); handled {
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// fakeScript is a `pi` that records its args and cwd next to itself.
// `--version` prints the file `version`. JSON mode prints `stream` and
// `stderr` and exits with the code in `exit`. RPC mode logs every stdin line
// to `stdin` and answers get_state, prompt (`stream`), steer (`after_steer`)
// and abort (`after_abort`). A steer answers after a pause, as PI takes it
// after the current step; Jean writes the steer to the run log meanwhile.
const fakeScript = `#!/bin/sh
d=$(dirname "$0")
if [ "$1" = --version ]; then cat "$d/version"; exit 0; fi
for a in "$@"; do printf '%s\n' "$a"; done > "$d/args"
pwd -P > "$d/pwd"
printf 'JEAN_SESSION_ID=%s\nJEAN_WORKTREE_ID=%s\n' "$JEAN_SESSION_ID" "$JEAN_WORKTREE_ID" > "$d/env"
if [ "$2" = json ]; then
  [ -f "$d/stream" ] && cat "$d/stream"
  [ -f "$d/stderr" ] && cat "$d/stderr" >&2
  exit "$(cat "$d/exit" 2>/dev/null || echo 0)"
fi
while IFS= read -r line; do
  printf '%s\n' "$line" >> "$d/stdin"
  case "$line" in
    *'"type":"get_state"'*) echo '{"id":"jean-get-state","type":"response","command":"get_state","success":true,"data":{"sessionId":"pi-sess-1"}}';;
    *'"type":"prompt"'*) cat "$d/stream";;
    *'"type":"steer"'*) sleep 0.3; cat "$d/after_steer";;
    *'"type":"abort"'*) [ -f "$d/after_abort" ] && cat "$d/after_abort";;
  esac
done
`

type fake struct{ dir string }

func newFake(t *testing.T, rt *core.Runtime) fake {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell script CLI")
	}
	dir := filepath.Join(rt.DataDir, picli.CLIDirName, "node_modules", ".bin")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	f := fake{dir: dir}
	if err := os.WriteFile(filepath.Join(dir, picli.CLIBinaryName), []byte(fakeScript), 0o755); err != nil {
		t.Fatal(err)
	}
	f.set(t, "version", "0.81.0\n")
	return f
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

func (f fake) lines(t *testing.T, name string) []string {
	return strings.Split(strings.TrimSuffix(f.read(t, name), "\n"), "\n")
}

type recorder struct {
	mu     sync.Mutex
	events [][2]string
}

func (r *recorder) all() [][2]string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.events)
}

func (r *recorder) names() []string {
	var out []string
	for _, e := range r.all() {
		out = append(out, e[0])
	}
	return out
}

func (r *recorder) payloads(name string) []string {
	var out []string
	for _, e := range r.all() {
		if e[0] == name {
			out = append(out, e[1])
		}
	}
	return out
}

func newRuntime(t *testing.T) (*core.Runtime, *recorder) {
	t.Helper()
	// Short root: the host socket path must fit sun_path.
	root, err := os.MkdirTemp("", "pi")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	rt, err := core.NewRuntime(filepath.Join(root, "d"), "")
	if err != nil {
		t.Fatal(err)
	}
	rec := &recorder{}
	t.Cleanup(rt.Subscribe(func(name string, payload json.RawMessage) {
		rec.mu.Lock()
		rec.events = append(rec.events, [2]string{name, string(payload)})
		rec.mu.Unlock()
	}))
	return rt, rec
}

// startTurn creates a running PI run, as send_chat_message does, and returns
// its turn request.
func startTurn(t *testing.T, rt *core.Runtime, mode, message string) *backend.TurnRequest {
	t.Helper()
	sessionID := "s" + strings.NewReplacer("/", "", "_", "").Replace(t.Name())
	pi := model.BackendPi
	writer, err := store.StartRun(rt, store.StartRunArgs{
		SessionID: sessionID, WorktreeID: "wt-1", SessionName: "Session", UserMessageID: "u1",
		UserMessage: message, Backend: &pi,
	})
	if err != nil {
		t.Fatal(err)
	}
	out, err := writer.OutputFilePath()
	if err != nil {
		t.Fatal(err)
	}
	writer.Close()
	wd, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return &backend.TurnRequest{
		SessionID: sessionID, WorktreeID: "wt-1", WorkingDir: wd, RunID: writer.RunID(),
		OutputFile: out, Message: message, ExecutionMode: mode,
	}
}

func runTurn(t *testing.T, rt *core.Runtime, req *backend.TurnRequest) (*backend.TurnResult, error) {
	t.Helper()
	impl, err := backend.Lookup(model.BackendPi)
	if err != nil {
		t.Fatal(err)
	}
	return impl.Run(context.Background(), rt, req)
}

func setPreferences(t *testing.T, rt *core.Runtime, edit func(*preferences.AppPreferences)) {
	t.Helper()
	prefs := preferences.Default()
	edit(&prefs)
	if err := preferences.Save(context.Background(), rt, prefs); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

const turnStream = `{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"Looking."}}
{"type":"tool_execution_start","toolCallId":"call_1","toolName":"bash","args":{"command":"ls"}}
{"type":"tool_execution_end","toolCallId":"call_1","toolName":"bash","result":"README.md\n"}
{"type":"message_update","delta":{"type":"thinking_delta","text":"hmm"}}
{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"Done."}}
{"type":"agent_end","messages":[],"usage":{"input":7,"output":3}}
{"type":"agent_settled","aborted":false}
`

func TestRunHostTurnArgs(t *testing.T) {
	rt, rec := newRuntime(t)
	f := newFake(t, rt)
	f.set(t, "stream", turnStream)
	off := false
	setPreferences(t, rt, func(p *preferences.AppPreferences) { p.PiAutoCompact = &off })
	req := startTurn(t, rt, "plan", "hello\nworld")
	req.Model = "pi/anthropic/sonnet"
	req.Effort = effort(model.EffortMax)
	req.SystemPrompt = " Be brief. "
	var gotPID int
	req.OnPID = func(pid int) { gotPID = pid }

	res, err := runTurn(t, rt, req)
	if err != nil {
		t.Fatal(err)
	}
	if res.Content != "Looking.Done." || res.ResumeID != "pi-sess-1" || res.Cancelled || len(res.ToolCalls) != 1 ||
		*res.ToolCalls[0].Output != "README.md\n" || res.Usage == nil || res.Usage.InputTokens != 7 || res.PID != 0 {
		t.Fatalf("result = %+v", res)
	}
	if gotPID == 0 || registry.IsSessionActivelyManaged(req.SessionID) {
		t.Fatalf("pid %d, still registered %v", gotPID, registry.IsSessionActivelyManaged(req.SessionID))
	}

	wantArgs := []string{"--mode", "rpc", "--model", "anthropic/sonnet", "--thinking", "xhigh", "--tools", "read,grep,find,ls", "--append-system-prompt", "Be brief."}
	if got := f.lines(t, "args"); !slices.Equal(got, wantArgs) {
		t.Fatalf("args\n got %q\nwant %q", got, wantArgs)
	}
	if got := strings.TrimSpace(f.read(t, "pwd")); got != req.WorkingDir {
		t.Fatalf("cwd %q", got)
	}
	runID := req.RunID
	wantStdin := []string{
		`{"id":"jean-get-state","type":"get_state"}`,
		`{"enabled":false,"type":"set_auto_compaction"}`,
		`{"id":"prompt-` + runID + `","message":"hello\nworld","type":"prompt"}`,
	}
	if got := f.lines(t, "stdin"); !slices.Equal(got, wantStdin) {
		t.Fatalf("stdin\n got %q\nwant %q", got, wantStdin)
	}

	// The run log holds PI's lines and ends with the host's result marker.
	log := strings.Split(strings.TrimSuffix(readFile(t, req.OutputFile), "\n"), "\n")
	if last := log[len(log)-1]; last != `{"session_id":"pi-sess-1","type":"result"}` {
		t.Fatalf("last run log line %q", last)
	}
	if !strings.Contains(log[0], `"_run_meta"`) || !strings.Contains(log[1], "jean-get-state") {
		t.Fatalf("run log %q", log)
	}

	wantNames := []string{"chat:chunk", "chat:tool_use", "chat:tool_block", "chat:tool_result", "chat:thinking", "chat:chunk", "chat:done"}
	if got := rec.names(); !slices.Equal(got, wantNames) {
		t.Fatalf("events\n got %q\nwant %q", got, wantNames)
	}
	sid := req.SessionID
	if got := rec.payloads("chat:chunk")[0]; got != `{"session_id":"`+sid+`","worktree_id":"wt-1","content":"Looking.","run_id":"`+runID+`"}` {
		t.Fatalf("chunk %s", got)
	}
	if got := rec.payloads("chat:tool_use")[0]; got != `{"session_id":"`+sid+`","worktree_id":"wt-1","id":"call_1","name":"Bash","input":{"command":"ls"}}` {
		t.Fatalf("tool_use %s", got)
	}
	if got := rec.payloads("chat:tool_result")[0]; got != `{"session_id":"`+sid+`","worktree_id":"wt-1","tool_use_id":"call_1","output":"README.md\n"}` {
		t.Fatalf("tool_result %s", got)
	}
	if got := rec.payloads("chat:done")[0]; got != `{"session_id":"`+sid+`","worktree_id":"wt-1","waiting_for_plan":false}` {
		t.Fatalf("done %s", got)
	}

	// The host is gone and removed its socket.
	if _, err := os.Stat(socketPath(rt.DataDir, sid, runID)); !os.IsNotExist(err) {
		t.Fatalf("socket left behind: %v", err)
	}
	if _, err := os.Stat(filepath.Join(rt.DataDir, "pi-rpc-hosts", sid+"-"+runID+".log")); err != nil {
		t.Fatalf("host log: %v", err)
	}
}

// Issue #966: PI 0.80.4+ retries after agent_end; the run ends at
// agent_settled. Older PI ends at agent_end unless willRetry.
func TestHostRunEndRule(t *testing.T) {
	stream := `{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"first "}}
{"type":"agent_end","messages":[],"willRetry":true}
{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"retry "}}
{"type":"agent_end","messages":[]}
{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"follow-up"}}
{"type":"agent_settled","aborted":false}
`
	for _, tc := range []struct{ version, want string }{
		{"0.81.0", "first retry follow-up"},
		{"v0.80.3", "first retry "},
		{"garbage", "first retry "},
	} {
		t.Run(tc.version, func(t *testing.T) {
			rt, _ := newRuntime(t)
			f := newFake(t, rt)
			f.set(t, "stream", stream)
			f.set(t, "version", tc.version+"\n")
			res, err := runTurn(t, rt, startTurn(t, rt, "build", "go"))
			if err != nil {
				t.Fatal(err)
			}
			if res.Content != tc.want || res.Cancelled {
				t.Fatalf("content %q cancelled %v", res.Content, res.Cancelled)
			}
		})
	}
}

func TestSteerReachesRunningTurn(t *testing.T) {
	rt, rec := newRuntime(t)
	f := newFake(t, rt)
	f.set(t, "stream", `{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"Working"}}`+"\n")
	f.set(t, "after_steer", `{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"Done"}}
{"type":"agent_settled","aborted":false}
`)
	req := startTurn(t, rt, "build", "go")
	type outcome struct {
		res *backend.TurnResult
		err error
	}
	done := make(chan outcome, 1)
	go func() {
		res, err := runTurn(t, rt, req)
		done <- outcome{res, err}
	}()
	waitFor(t, func() bool { return len(rec.payloads("chat:chunk")) > 0 })

	steerer, err := backend.Capability[backend.Steerer](model.BackendPi)
	if err != nil {
		t.Fatal(err)
	}
	if err := steerer.Steer(context.Background(), rt, backend.SteerRequest{WorktreeID: "wt-1", SessionID: req.SessionID, Text: "also <run> tests"}); err != nil {
		t.Fatal(err)
	}
	out := <-done
	if out.err != nil {
		t.Fatal(out.err)
	}
	wantBlocks(t, &response{contentBlocks: out.res.ContentBlocks},
		`{"type":"text","text":"Working"}`, `{"type":"user_input","text":"also <run> tests"}`, `{"type":"text","text":"Done"}`)
	// rt.Emit escapes HTML characters, so compare the decoded payload.
	got := rec.payloads("chat:steered")
	var steered map[string]string
	if len(got) != 1 || json.Unmarshal([]byte(got[0]), &steered) != nil ||
		!maps.Equal(steered, map[string]string{"session_id": req.SessionID, "text": "also <run> tests", "worktree_id": "wt-1"}) {
		t.Fatalf("steered %q", got)
	}
	if !slices.Contains(f.lines(t, "stdin"), `{"id":"steer-`+req.RunID+`","message":"also <run> tests","type":"steer"}`) {
		t.Fatalf("stdin %q", f.lines(t, "stdin"))
	}
	if !strings.Contains(readFile(t, req.OutputFile), `{"text":"also <run> tests","type":"steered_user_message"}`+"\n") {
		t.Fatal("steer not persisted in the run log")
	}
}

func TestSteerErrors(t *testing.T) {
	rt, _ := newRuntime(t)
	steerer, _ := backend.Capability[backend.Steerer](model.BackendPi)
	err := steerer.Steer(context.Background(), rt, backend.SteerRequest{SessionID: "missing", Text: "x"})
	if err == nil || err.Error() != "No metadata found for session: missing" {
		t.Fatalf("err = %v", err)
	}
	req := startTurn(t, rt, "build", "go")
	// The run is running, but no host listens.
	err = steerer.Steer(context.Background(), rt, backend.SteerRequest{SessionID: req.SessionID, Text: "x"})
	if err == nil || !strings.HasPrefix(err.Error(), "Failed to connect to PI RPC host: ") {
		t.Fatalf("err = %v", err)
	}
	if err := store.WithExistingMetadataMut(rt, req.SessionID, func(m *model.SessionMetadata) { m.Runs[0].Status = model.RunCompleted }); err != nil {
		t.Fatal(err)
	}
	err = steerer.Steer(context.Background(), rt, backend.SteerRequest{SessionID: req.SessionID, Text: "x"})
	if err == nil || err.Error() != "No running Pi run for session: "+req.SessionID {
		t.Fatalf("err = %v", err)
	}
}

func TestCancelAbortsThroughHostThenKills(t *testing.T) {
	rt, rec := newRuntime(t)
	f := newFake(t, rt)
	f.set(t, "stream", `{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"Working"}}`+"\n")
	defer func(d time.Duration) { tailDeadProcessTimeout = d }(tailDeadProcessTimeout)
	tailDeadProcessTimeout = 100 * time.Millisecond

	req := startTurn(t, rt, "build", "go")
	done := make(chan *backend.TurnResult, 1)
	go func() {
		res, err := runTurn(t, rt, req)
		if err != nil {
			t.Error(err)
		}
		done <- res
	}()
	waitFor(t, func() bool { return len(rec.payloads("chat:chunk")) > 0 })
	if _, err := registry.CancelProcess(rt, req.SessionID, req.WorktreeID); err != nil {
		t.Fatal(err)
	}
	res := <-done
	if res == nil || !res.Cancelled || res.Content != "Working" || res.ResumeID != "pi-sess-1" {
		t.Fatalf("result = %+v", res)
	}
	if slices.Contains(rec.names(), "chat:done") {
		t.Fatal("cancelled turn emitted chat:done")
	}
	waitFor(t, func() bool {
		return slices.Contains(f.lines(t, "stdin"), `{"id":"abort-`+req.RunID+`","type":"abort"}`)
	})
}

func TestRunNotInstalled(t *testing.T) {
	rt, _ := newRuntime(t)
	_, err := runTurn(t, rt, &backend.TurnRequest{SessionID: "s", OutputFile: filepath.Join(rt.DataDir, "r.jsonl")})
	if err == nil || err.Error() != "PI CLI not installed" {
		t.Fatalf("err = %v", err)
	}
	shot, _ := backend.Capability[backend.OneShotter](model.BackendPi)
	if _, err := shot.OneShot(context.Background(), rt, backend.OneShotRequest{Prompt: "x"}); err == nil || err.Error() != "PI CLI not installed" {
		t.Fatalf("err = %v", err)
	}
}

func TestResumeTailsSurvivingRun(t *testing.T) {
	rt, rec := newRuntime(t)
	req := startTurn(t, rt, "build", "go")
	appendLines(t, req.OutputFile,
		`{"id":"jean-get-state","type":"response","command":"get_state","success":true,"data":{"sessionId":"pi-resumed"}}`,
		`{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"Recovered"}}`,
		`{"type":"agent_end","messages":[],"usage":{"input":4,"output":2}}`,
	)
	metadata, err := store.LoadMetadata(rt, req.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	run := metadata.Runs[0]
	pid := uint32(os.Getpid()) // alive: the host is still running
	run.PID = &pid

	resumer, _ := backend.Capability[backend.Resumer](model.BackendPi)
	ended := make(chan struct{})
	outcome, err := resumer.Resume(context.Background(), rt, backend.ResumeRequest{
		SessionID: req.SessionID, WorktreeID: "wt-1", Run: run, OutputFile: req.OutputFile,
		Done: func() { close(ended) },
	})
	if err != nil || outcome != backend.ResumeStarted {
		t.Fatalf("outcome %v err %v", outcome, err)
	}
	waitFor(t, func() bool { return len(rec.payloads("chat:chunk")) > 0 })
	appendLines(t, req.OutputFile, `{"session_id":"pi-resumed","type":"result"}`)
	<-ended

	metadata, err = store.LoadMetadata(rt, req.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	got := metadata.Runs[0]
	if got.Status != model.RunCompleted || got.AssistantMessageID == nil || got.Usage == nil || got.Usage.InputTokens != 4 ||
		metadata.PiSessionID == nil || *metadata.PiSessionID != "pi-resumed" {
		t.Fatalf("run %+v pi session %v", got, metadata.PiSessionID)
	}
	if done := rec.payloads("chat:done"); len(done) != 1 {
		t.Fatalf("chat:done %q", done)
	}
	if registry.IsSessionActivelyManaged(req.SessionID) {
		t.Fatal("still registered")
	}

	// A run without a pid is skipped.
	run.PID = nil
	if outcome, err := resumer.Resume(context.Background(), rt, backend.ResumeRequest{Run: run, Done: func() { t.Error("done called") }}); err != nil || outcome != backend.ResumeSkipped {
		t.Fatalf("outcome %v err %v", outcome, err)
	}
}

func TestResumeMarksDeadHostCancelled(t *testing.T) {
	rt, rec := newRuntime(t)
	defer func(d time.Duration) { tailDeadProcessTimeout = d }(tailDeadProcessTimeout)
	tailDeadProcessTimeout = 50 * time.Millisecond
	req := startTurn(t, rt, "build", "go")
	appendLines(t, req.OutputFile, `{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"partial"}}`)
	metadata, _ := store.LoadMetadata(rt, req.SessionID)
	run := metadata.Runs[0]
	dead := uint32(deadPID(t))
	run.PID = &dead

	resumer, _ := backend.Capability[backend.Resumer](model.BackendPi)
	ended := make(chan struct{})
	if _, err := resumer.Resume(context.Background(), rt, backend.ResumeRequest{
		SessionID: req.SessionID, WorktreeID: "wt-1", Run: run, OutputFile: req.OutputFile, Done: func() { close(ended) },
	}); err != nil {
		t.Fatal(err)
	}
	<-ended
	// The run completes and emits chat:done for the cancelled tail too.
	metadata, _ = store.LoadMetadata(rt, req.SessionID)
	if metadata.Runs[0].Status != model.RunCompleted || len(rec.payloads("chat:done")) != 1 {
		t.Fatalf("run %+v events %q", metadata.Runs[0], rec.names())
	}
}

func TestOneShotRunsJSONModeAndReturnsText(t *testing.T) {
	rt, _ := newRuntime(t)
	f := newFake(t, rt)
	f.set(t, "stream", `{"type":"session","id":"x"}
{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"  {\"title\":\"t\"}  "}}
`)
	setPreferences(t, rt, func(p *preferences.AppPreferences) {
		p.CLIExtraArgs = map[string]string{"pi": "--no-extensions --mode rpc"}
		p.PiAgentOwnsPolicy = true // one-shots stay read-only
	})
	wd, _ := filepath.EvalSymlinks(t.TempDir())
	shot, _ := backend.Capability[backend.OneShotter](model.BackendPi)
	text, err := shot.OneShot(context.Background(), rt, backend.OneShotRequest{Prompt: "--write a title", Model: "pi/openai/gpt-5", Effort: "low", WorkingDir: wd})
	if err != nil {
		t.Fatal(err)
	}
	if text != `{"title":"t"}` {
		t.Fatalf("text %q", text)
	}
	want := []string{"--mode", "json", "--no-session", "--tools", "read,grep,find,ls", "--model", "openai/gpt-5", "--thinking", "low", "--no-extensions", "--write a title"}
	if got := f.lines(t, "args"); !slices.Equal(got, want) {
		t.Fatalf("args\n got %q\nwant %q", got, want)
	}
	if got := strings.TrimSpace(f.read(t, "pwd")); got != wd {
		t.Fatalf("cwd %q", got)
	}

	f.set(t, "stream", `{"type":"agent_end"}`+"\n")
	if _, err := shot.OneShot(context.Background(), rt, backend.OneShotRequest{Prompt: "x", Model: "m"}); err == nil || err.Error() != "No text content found in PI response" {
		t.Fatalf("err = %v", err)
	}
	f.set(t, "stderr", "  bad model \n")
	f.set(t, "exit", "3")
	if _, err := shot.OneShot(context.Background(), rt, backend.OneShotRequest{Prompt: "x", Model: "m"}); err == nil || err.Error() != "PI one-shot request failed: bad model" {
		t.Fatalf("err = %v", err)
	}
}

// executeDirect is the Windows path; it only needs a process, so it runs
// here too.
func TestDirectTurnWindowsPath(t *testing.T) {
	rt, rec := newRuntime(t)
	f := newFake(t, rt)
	f.set(t, "stream", `{"type":"session","id":"pi-direct"}
{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"Plan ready"}}
{"type":"tool_call","id":"p1","name":"ExitPlanMode","input":{}}
`)
	req := startTurn(t, rt, "", "do it")
	req.ResumeID = "pi-old"
	cli := filepath.Join(f.dir, picli.CLIBinaryName)
	r, err := executeDirect(rt, req, cli, false)
	if err != nil {
		t.Fatal(err)
	}
	if r.content != "Plan ready" || r.sessionID != "pi-direct" || r.cancelled {
		t.Fatalf("response %+v", r)
	}
	want := []string{"--mode", "json", "--session", "pi-old", "--tools", "read,grep,find,ls,bash,edit,write", "do it"}
	if got := f.lines(t, "args"); !slices.Equal(got, want) {
		t.Fatalf("args\n got %q\nwant %q", got, want)
	}
	if got := f.read(t, "env"); got != "JEAN_SESSION_ID="+req.SessionID+"\nJEAN_WORKTREE_ID=wt-1\n" {
		t.Fatalf("env %q", got)
	}
	if done := rec.payloads("chat:done"); len(done) != 1 || !strings.Contains(done[0], `"waiting_for_plan":true`) {
		t.Fatalf("done %q", done)
	}

	f.set(t, "stderr", "boom\n")
	f.set(t, "exit", "1")
	if _, err := executeDirect(rt, req, cli, false); err == nil || err.Error() != "boom" {
		t.Fatalf("err = %v", err)
	}
	if errs := rec.payloads("chat:error"); len(errs) != 1 || !strings.Contains(errs[0], `"error":"boom"`) {
		t.Fatalf("errors %q", errs)
	}
}

func TestHistoryUsesPIParser(t *testing.T) {
	rt, _ := newRuntime(t)
	req := startTurn(t, rt, "build", "go")
	appendLines(t, req.OutputFile,
		`{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"From PI"}}`,
		`{"session_id":"p","type":"result"}`,
	)
	writer, err := store.ResumeRunLogWriter(rt, req.SessionID, req.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if err := writer.Complete("a1", nil, nil); err != nil {
		t.Fatal(err)
	}
	writer.Close()
	messages, err := store.LoadSessionMessages(rt, req.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if len(messages) != 2 || messages[1].Content != "From PI" || messages[1].ID != "a1" {
		t.Fatalf("messages %+v", messages)
	}
}

func appendLines(t *testing.T, path string, lines ...string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(strings.Join(lines, "\n") + "\n"); err != nil {
		t.Fatal(err)
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// deadPID is the pid of a process that has exited and been reaped.
func deadPID(t *testing.T) int {
	t.Helper()
	p, err := os.StartProcess("/bin/sh", []string{"sh", "-c", "exit 0"}, &os.ProcAttr{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Wait(); err != nil {
		t.Fatal(err)
	}
	return p.Pid
}
