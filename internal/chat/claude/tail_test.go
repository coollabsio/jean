package claude

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/proc"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/chat/store"
	claudecli "github.com/coollabsio/jean/internal/cli/claude"
)

func spawnFakeDetached(f *fixture, input, output string) (int, error) {
	return proc.SpawnDetachedClaude(claudecli.BinaryPath(f.rt), nil, input, output, f.work, nil)
}

const hostTurnOne = `{"_run_meta":true}
{"type":"jean_claude_host_start"}
{"type":"system","subtype":"init","session_id":"cs-1"}
{"type":"assistant","message":{"content":[{"type":"text","text":"first"}]},"session_id":"cs-1"}
{"type":"steered_user_message","text":"also echo"}
{"type":"assistant","message":{"content":[{"type":"text","text":" second"}]},"session_id":"cs-1"}
{"type":"result","subtype":"success","result":"first","usage":{"input_tokens":10,"output_tokens":2}}
`

// tailFixture tails a run log as a run of this test process, so the
// process is alive and registered until the log ends it.
func tailFixture(t *testing.T, name, initial, appendLater string) (response, *fixture) {
	t.Helper()
	f := newFixture(t, "reply", nil)
	output := filepath.Join(t.TempDir(), "run-1.jsonl")
	os.WriteFile(output, []byte(initial), 0o644)
	sid := "claude-host-tail-" + name
	pid := os.Getpid()
	if !registry.RegisterDetachedProcess(sid, pid) {
		t.Fatal("register")
	}
	defer registry.UnregisterProcess(sid)
	if appendLater != "" {
		go func() {
			time.Sleep(300 * time.Millisecond)
			fh, _ := os.OpenFile(output, os.O_APPEND|os.O_WRONLY, 0o644)
			fh.WriteString(appendLater)
			fh.Close()
		}()
	}
	resp, err := tailOutput(f.rt, sid, "wt-1", output, pid)
	if err != nil {
		t.Fatal(err)
	}
	return resp, f
}

func TestHostBackedTailEndsAtExitMarkerAndSumsUsage(t *testing.T) {
	resp, _ := tailFixture(t, "sum", hostTurnOne+
		`{"type":"result","subtype":"success","usage":{"input_tokens":5,"output_tokens":3}}`+"\n"+
		`{"type":"jean_claude_host_exit","code":0}`+"\n", "")
	if resp.cancelled || resp.content != "first second" || resp.usage.InputTokens != 15 || resp.usage.OutputTokens != 5 {
		t.Fatalf("%+v %+v", resp, resp.usage)
	}
	if resp.contentBlocks[1] != model.UserInputBlock("also echo") {
		t.Fatalf("%+v", resp.contentBlocks)
	}
}

func TestSteeredRunCostsTheLatestTotal(t *testing.T) {
	run := func(name, version string) *model.UsageData {
		resp, _ := tailFixture(t, name, `{"type":"jean_claude_host_start"}
{"type":"system","subtype":"init","session_id":"cs-1","claude_code_version":"`+version+`"}
{"type":"assistant","message":{"content":[{"type":"text","text":"one"}]}}
{"type":"result","subtype":"success","usage":{"input_tokens":1},"total_cost_usd":0.25}
{"type":"result","subtype":"success","usage":{"input_tokens":1},"total_cost_usd":0.75}
{"type":"jean_claude_host_exit","code":0}
`, "")
		return resp.usage
	}
	if u := run("cost-new", "2.1.277"); u.InputTokens != 2 || *u.CostUSD != 0.75 || u.SessionCostUSD == nil || *u.SessionCostUSD != 0.75 {
		t.Fatalf("%+v", u)
	}
	// An older CLI starts every run at 0: there is no session cost.
	if u := run("cost-old", "2.1.276"); *u.CostUSD != 0.75 || u.SessionCostUSD != nil {
		t.Fatalf("%+v", u)
	}
}

func TestHostBackedTailDoesNotStopAtFirstResult(t *testing.T) {
	resp, _ := tailFixture(t, "multi", hostTurnOne,
		`{"type":"assistant","message":{"content":[{"type":"text","text":" third"}]}}`+"\n"+
			`{"type":"result","subtype":"success","usage":{"input_tokens":1}}`+"\n"+
			`{"type":"jean_claude_host_exit","code":0}`+"\n")
	if resp.cancelled || resp.content != "first second\n\n third" {
		t.Fatalf("%+v", resp)
	}
}

func TestHostExitWithoutResultCountsAsCancelled(t *testing.T) {
	resp, _ := tailFixture(t, "noresult", `{"type":"jean_claude_host_start"}
{"type":"assistant","message":{"content":[{"type":"text","text":"partial"}]}}
{"type":"jean_claude_host_exit","code":1}
`, "")
	if !resp.cancelled {
		t.Fatal("host exit without result must cancel")
	}
}

func TestStderrWarningDoesNotFailSuccessfulTurnWithoutText(t *testing.T) {
	// /compact: no assistant text, a stderr warning, a successful result (#977).
	resp, f := tailFixture(t, "compact-warning", `Warning: claude.ai MCP servers blocked by enterprise policy: claude.ai X
{"type":"system","subtype":"init","session_id":"s1"}
{"type":"result","subtype":"success","is_error":false,"result":"","session_id":"s1"}
`, "")
	if resp.errorEmitted || resp.cancelled || resp.sessionID != "s1" || len(f.named(backend.EventError)) != 0 {
		t.Fatalf("%+v", resp)
	}
}

func TestStderrWithoutResultStillFailsTurn(t *testing.T) {
	resp, f := tailFixture(t, "stderr-noresult", `Error: something broke
{"type":"system","subtype":"init","session_id":"s1"}
{"type":"jean_claude_host_exit","code":1}
`, "")
	errs := f.named(backend.EventError)
	if !resp.errorEmitted || len(errs) != 1 || errs[0]["error"] != "Claude CLI failed: Error: something broke" {
		t.Fatalf("%+v %v", resp, errs)
	}
}

func TestTailRoutesToolsThinkingAndPermissionDenials(t *testing.T) {
	permMu.Lock()
	deniedLive["toolu_live"] = true
	permMu.Unlock()
	resp, f := tailFixture(t, "tools", `{"type":"assistant","message":{"content":[{"type":"thinking","thinking":"hmm"},{"type":"text","text":"(no content)"},{"type":"tool_use","id":"toolu_1","name":"Read","input":{"file_path":"/a"}}]}}
{"type":"assistant","parent_tool_use_id":"toolu_task","message":{"content":[{"type":"text","text":"subagent text"},{"type":"tool_use","id":"toolu_2","name":"Grep","input":{}}]}}
{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"toolu_1","content":[{"type":"text","text":"line"}],"is_error":true}]}}
{"type":"system","subtype":"status","status":"requesting"}
{"type":"system","subtype":"status","status":"compacting","compact_output_chars":0}
{"type":"system","subtype":"status","status":"compacting","compact_output_chars":10305}
{"type":"system","subtype":"status","status":null,"compact_result":"success"}
{"type":"system","subtype":"compact_boundary","compact_metadata":{"trigger":"manual","pre_tokens":5}}
{"type":"system","subtype":"api_retry","attempt":1,"max_retries":3,"retry_delay_ms":500}
{"type":"result","subtype":"success","is_error":false,"result":"done","permission_denials":[{"tool_name":"Bash","tool_use_id":"toolu_3","tool_input":{"command":"rm -rf x"}},{"tool_name":"Bash","tool_use_id":"toolu_4","tool_input":{"command":"rm ~/.claude/plans/p.md"}},{"tool_name":"Write","tool_use_id":"toolu_live","tool_input":{}}]}
`, "")
	if resp.content != "done" {
		t.Fatalf("content %q", resp.content)
	}
	if len(resp.toolCalls) != 2 || resp.toolCalls[1].ParentToolUseID == nil || *resp.toolCalls[1].ParentToolUseID != "toolu_task" {
		t.Fatalf("%+v", resp.toolCalls)
	}
	if out := resp.toolCalls[0].Output; out == nil || *out != "line" || resp.toolCalls[0].IsError == nil {
		t.Fatalf("%+v", resp.toolCalls[0])
	}
	if want := []model.ContentBlock{model.ThinkingBlock("hmm"), model.ToolUseBlock("toolu_1"), model.ToolUseBlock("toolu_2")}; len(resp.contentBlocks) != 3 ||
		resp.contentBlocks[0] != want[0] || resp.contentBlocks[1] != want[1] || resp.contentBlocks[2] != want[2] {
		t.Fatalf("%+v", resp.contentBlocks)
	}
	denials := f.named(backend.EventPermissionDenied)
	if len(denials) != 1 || len(denials[0]["denials"].([]any)) != 1 {
		t.Fatalf("%v", denials)
	}
	if got := denials[0]["denials"].([]any)[0].(map[string]any)["tool_use_id"]; got != "toolu_3" {
		t.Fatal(got)
	}
	compacted := f.named(eventCompacted)
	compacting := f.named(backend.EventCompacting)
	if len(compacting) != 2 || compacting[0]["active"] != true || compacting[1]["active"] != false || len(compacted) != 1 || compacted[0]["metadata"].(map[string]any)["trigger"] != "manual" {
		t.Fatal("compaction events")
	}
	retry := f.named(eventAPIRetry)
	if len(retry) != 1 || retry[0]["attempt"] != float64(1) || retry[0]["error"] != nil {
		t.Fatalf("%v", retry)
	}
	if len(f.named(backend.EventThinking)) != 1 || len(f.named(backend.EventToolUse)) != 2 || len(f.named(backend.EventToolResult)) != 1 {
		t.Fatal("tool events")
	}
}

func TestTailMonitorKeepsStreamOpenUntilDone(t *testing.T) {
	resp, f := tailFixture(t, "monitor", `{"type":"assistant","message":{"content":[{"type":"text","text":"Watching"},{"type":"tool_use","id":"toolu_mon","name":"Monitor","input":{"timeout_ms":60000}}]}}
{"type":"system","subtype":"task_started","tool_use_id":"toolu_mon","task_id":"task-1"}
{"type":"result","subtype":"success","is_error":false,"result":"Watching"}
`, `{"type":"assistant","message":{"content":[{"type":"text","text":"build passed"}]}}
{"type":"system","subtype":"task_notification","task_id":"task-1","status":"completed"}
`)
	if resp.content != "Watching" {
		t.Fatalf("wake-up text leaked into the reply: %q", resp.content)
	}
	kinds := map[string]int{}
	for _, e := range f.named(eventToolEvent) {
		kinds[e["kind"].(string)]++
	}
	if kinds["monitor_status"] != 2 || kinds["monitor_done"] != 1 || kinds["monitor_event"] != 1 {
		t.Fatalf("%v", kinds)
	}
}

func TestTailUserCancelStopsTail(t *testing.T) {
	f := newFixture(t, "reply", nil)
	output := filepath.Join(t.TempDir(), "run-1.jsonl")
	os.WriteFile(output, []byte(`{"type":"assistant","message":{"content":[{"type":"text","text":"partial"}]}}`+"\n"), 0o644)
	sid := "claude-tail-cancel"
	registry.RegisterDetachedProcess(sid, os.Getpid())
	go func() {
		time.Sleep(200 * time.Millisecond)
		registry.UnregisterProcess(sid)
	}()
	resp, err := tailOutput(f.rt, sid, "w", output, os.Getpid())
	if err != nil || !resp.cancelled || resp.content != "partial" || resp.errorEmitted {
		t.Fatalf("%+v %v", resp, err)
	}
}

func TestTailStartupFailureIsAnError(t *testing.T) {
	old := startupDeathGrace
	startupDeathGrace = 0
	defer func() { startupDeathGrace = old }()
	f := newFixture(t, "reply", nil)
	output := filepath.Join(t.TempDir(), "run-1.jsonl")
	os.WriteFile(output, []byte(`{"_run_meta":true}`+"\n"), 0o644)
	sid := "claude-tail-startup"
	// A pid that is not running.
	dead := deadPID(t)
	registry.RegisterDetachedProcess(sid, dead)
	defer registry.UnregisterProcess(sid)
	_, err := tailOutput(f.rt, sid, "w", output, dead)
	if err == nil || !strings.Contains(err.Error(), "produced no output") {
		t.Fatal(err)
	}
	if len(f.named(backend.EventError)) != 1 {
		t.Fatal("no chat:error")
	}
}

func deadPID(t *testing.T) int {
	t.Helper()
	p, err := os.StartProcess("/bin/sh", []string{"sh", "-c", "exit 0"}, &os.ProcAttr{})
	if err != nil {
		t.Skip("no /bin/sh")
	}
	p.Wait()
	return p.Pid
}

func TestContextUsage(t *testing.T) {
	var r response
	r.noteContext(map[string]any{"model": "claude-opus-5-6", "usage": map[string]any{
		"input_tokens": json.Number("2"), "cache_read_input_tokens": json.Number("300"), "cache_creation_input_tokens": json.Number("100"),
	}})
	r.noteContext(map[string]any{"model": "other"}) // no usage: ignored
	if r.contextTokens != 402 || r.contextModel != "claude-opus-5-6" {
		t.Fatalf("got %d %q", r.contextTokens, r.contextModel)
	}

	for key, want := range map[string]uint64{"claude-opus-5-6": 200000, "claude-opus-5-6[1m]": 200000, "claude-haiku-5-5": 0} {
		modelUsage := map[string]any{key: map[string]any{"contextWindow": json.Number("200000")}}
		if got := store.ClaudeContextWindow(modelUsage, r.contextModel); got != want {
			t.Errorf("%s: got %d, want %d", key, got, want)
		}
	}
}

func textStart() string {
	return `{"type":"stream_event","event":{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}},"parent_tool_use_id":null}` + "\n"
}

func textDelta(text string) string {
	raw, _ := json.Marshal(text)
	return `{"type":"stream_event","event":{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":` + string(raw) + `}},"parent_tool_use_id":null}` + "\n"
}

func fullText(text string) string {
	raw, _ := json.Marshal(text)
	return `{"type":"assistant","message":{"content":[{"type":"text","text":` + string(raw) + `}]}}` + "\n"
}

func chunkText(f *fixture) string {
	var b strings.Builder
	for _, e := range f.named(backend.EventChunk) {
		b.WriteString(e["content"].(string))
	}
	return b.String()
}

const (
	hostStart = `{"type":"jean_claude_host_start"}` + "\n"
	hostExit  = `{"type":"jean_claude_host_exit","code":0}` + "\n"
	okResult  = `{"type":"result","subtype":"success","usage":{"input_tokens":1}}` + "\n"
)

func TestTailStreamsTextOnceBeforeTheFullMessage(t *testing.T) {
	subagentTool := `{"type":"assistant","parent_tool_use_id":"toolu_task","message":{"content":[{"type":"tool_use","id":"toolu_sub","name":"Grep","input":{}}]}}` + "\n"
	resp, f := tailFixture(t, "deltas", hostStart+
		textStart()+textDelta("Hel")+subagentTool+textDelta("lo")+fullText("Hello")+okResult+
		// A later turn gets a separator, and a lost delta is filled in.
		textStart()+textDelta("Wor")+fullText("World")+okResult+
		// The placeholder never shows.
		textStart()+textDelta("(no con")+textDelta("tent)")+fullText("(no content)")+
		hostExit, "")
	if got := chunkText(f); got != "Hello\n\nWorld" || resp.content != got {
		t.Fatalf("chunks %q, content %q", got, resp.content)
	}
	if blocks := f.named(backend.EventToolBlock); len(blocks) != 1 || blocks[0]["tool_call_id"] != "toolu_sub" {
		t.Fatalf("tool blocks %v", blocks)
	}
}

func TestTailEmitsTextWhileItStreams(t *testing.T) {
	f := newFixture(t, "reply", nil)
	tl := newTail(f.rt, "s-live", "wt-1", filepath.Join(t.TempDir(), "run-1.jsonl"), os.Getpid())
	tl.handleLine(strings.TrimSpace(textStart()))
	tl.handleLine(strings.TrimSpace(textDelta("Hello")))
	tl.flushChunks()
	if got := chunkText(f); got != "Hello" {
		t.Fatalf("chunks %q", got)
	}
}

func TestCutOffTextStaysInReplyAndHistory(t *testing.T) {
	log := hostStart + fullText("One.") + textStart() + textDelta("Half a") + textDelta(" sentence") + hostExit
	resp, _ := tailFixture(t, "cutoff", log, "")
	msg, err := store.ParseRunToMessage(strings.Split(log, "\n"), &model.RunEntry{RunID: "r1"})
	if err != nil {
		t.Fatal(err)
	}
	if want := "One.Half a sentence"; !resp.cancelled || resp.content != want || msg.Content != want || len(msg.ContentBlocks) != 2 {
		t.Fatalf("live %q, history %+v", resp.content, msg)
	}
}

func TestTailKeepsMonitorTextOutOfTheStream(t *testing.T) {
	_, f := tailFixture(t, "monitor-deltas", hostStart+
		`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"toolu_m","name":"Monitor","input":{"timeout_ms":60000}}]}}`+"\n"+okResult+
		textStart()+textDelta("wake-up note")+fullText("wake-up note")+okResult+hostExit, "")
	if got := chunkText(f); got != "" {
		t.Fatalf("chunks %q", got)
	}
}
