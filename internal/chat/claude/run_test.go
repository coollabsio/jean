//go:build unix

package claude

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

func TestRunStreamsReplyWithClaudeArgsAndEnv(t *testing.T) {
	f := newFixture(t, "reply", map[string]any{"claude_max_concurrent_subagents": 40})
	input, output := f.newRun(t, "s-reply", "run-1", "hi there")
	var gotPID int
	req := &backend.TurnRequest{
		SessionID: "s-reply", WorktreeID: "w1", WorkingDir: f.work, RunID: "run-1",
		InputFile: input, OutputFile: output, Message: "hi there",
		Model: "opus-fast", ExecutionMode: "plan", SystemPrompt: "# Instructions\n\nBe brief.\n",
		AllowedTools: []string{"Read"}, OnPID: func(pid int) { gotPID = pid },
	}
	res, err := claudeBackend{}.Run(context.Background(), f.rt, req)
	if err != nil {
		t.Fatal(err)
	}
	if res.Content != "Hello" || res.ResumeID != "cs-new" || res.Cancelled || res.ErrorEmitted {
		t.Fatalf("%+v", res)
	}
	if !res.WaitingForPlan {
		t.Fatal("plan-mode content must wait for approval")
	}
	if res.Usage == nil || res.Usage.InputTokens != 7 || res.Usage.CostUSD == nil || *res.Usage.CostUSD != 0.5 {
		t.Fatalf("%+v", res.Usage)
	}
	if res.PID == 0 || gotPID != res.PID {
		t.Fatalf("pid %d, OnPID %d", res.PID, gotPID)
	}
	if registry.IsSessionActivelyManaged("s-reply") {
		t.Fatal("process still registered after the turn")
	}

	recs := f.records(t)
	if len(recs) != 1 {
		t.Fatalf("%d runs", len(recs))
	}
	args := recs[0].Args
	inputLine, _ := os.ReadFile(input)
	if recs[0].Stdin != strings.TrimSpace(string(inputLine)) {
		t.Fatalf("stdin %q", recs[0].Stdin)
	}
	for flag, want := range map[string]string{
		"--model":                     "opus",
		"--permission-mode":           "plan",
		"--output-format":             "stream-json",
		"--input-format":              "stream-json",
		"--tools":                     "default",
		"--settings":                  `{"fastMode":true}`,
		"--system-prompt-snapshot":    "off",
		"--append-system-prompt-file": filepath.Join(f.rt.DataDir, "combined-contexts", "s-reply-combined.md"),
	} {
		if got, _ := argValue(args, flag); got != want {
			t.Errorf("%s = %q, want %q", flag, got, want)
		}
	}
	allowed := argValues(args, "--allowedTools")
	for _, want := range []string{"Read", "WebFetch", "WebSearch", "Bash(*claude-cli/claude*)"} {
		if !slices.Contains(allowed, want) {
			t.Errorf("--allowedTools %s missing: %v", want, allowed)
		}
	}
	if slices.Contains(args, "--disallowedTools") || slices.Contains(args, "--resume") {
		t.Fatalf("plan run without resume: %v", args)
	}
	if prompt, _ := os.ReadFile(filepath.Join(f.rt.DataDir, "combined-contexts", "s-reply-combined.md")); string(prompt) != req.SystemPrompt {
		t.Fatalf("system prompt file %q", prompt)
	}
	env := recs[0].Env
	for key, want := range map[string]string{
		"JEAN_SESSION_ID": "s-reply", "JEAN_WORKTREE_ID": "w1", "JEAN_MODEL": "opus-fast",
		"JEAN_EXECUTION_MODE": "plan", "CLAUDE_CODE_DISABLE_BACKGROUND_TASKS": "1",
		"AGENT_BROWSER_SESSION": "jean-s-reply", "JEAN_MCP_DEPTH": "1",
		"CLAUDE_CODE_MAX_CONCURRENT_SUBAGENTS": "40",
	} {
		if env[key] != want {
			t.Errorf("env %s = %q, want %q", key, env[key], want)
		}
	}
	if _, ok := env["JEAN_CLAUDE_SESSION_ID"]; ok {
		t.Error("JEAN_CLAUDE_SESSION_ID without resume")
	}

	var text string
	for _, c := range f.named(backend.EventChunk) {
		text += c["content"].(string)
		if c["run_id"] != "run-1" {
			t.Errorf("chunk run_id %v", c["run_id"])
		}
	}
	if text != "Hello" {
		t.Fatalf("chunks %q", text)
	}
}

func seedSession(t *testing.T, rt *core.Runtime, worktreeID, sessionID, claudeSessionID string) {
	t.Helper()
	err := store.WithSessionsMut(rt, worktreeID, func(s *model.WorktreeSessions) error {
		session := model.NewSession("Session 1", 0, model.BackendClaude)
		session.ID = sessionID
		session.ClaudeSessionID = &claudeSessionID
		s.Sessions = append(s.Sessions, session)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestRunRetriesWithoutStaleResumeID(t *testing.T) {
	f := newFixture(t, "notfound", nil)
	seedSession(t, f.rt, "w1", "s-stale", "stale")
	input, output := f.newRun(t, "s-stale", "run-1", "hi")
	res, err := claudeBackend{}.Run(context.Background(), f.rt, &backend.TurnRequest{
		SessionID: "s-stale", WorktreeID: "w1", WorkingDir: f.work, RunID: "run-1",
		InputFile: input, OutputFile: output, ResumeID: "stale",
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Content != "Fresh" || res.ResumeID != "cs-fresh" || res.ErrorEmitted {
		t.Fatalf("%+v", res)
	}
	recs := f.records(t)
	if len(recs) != 2 {
		t.Fatalf("%d attempts", len(recs))
	}
	if got, _ := argValue(recs[0].Args, "--resume"); got != "stale" || recs[0].Env["JEAN_CLAUDE_SESSION_ID"] != "stale" {
		t.Fatalf("first attempt %v", recs[0].Args)
	}
	if slices.Contains(recs[1].Args, "--resume") {
		t.Fatal("retry still resumes")
	}
	sessions, err := store.LoadSessions(f.rt, "w1")
	if err != nil {
		t.Fatal(err)
	}
	if s := sessions.FindSession("s-stale"); s == nil || s.ClaudeSessionID != nil {
		t.Fatalf("stale id kept: %+v", s)
	}
	// The failed attempt is gone from the run log.
	log, _ := os.ReadFile(output)
	if strings.Contains(string(log), "No conversation found") {
		t.Fatalf("run log kept the failed attempt:\n%s", log)
	}
	if len(f.named(backend.EventError)) != 0 {
		t.Fatal("chat:error for a retried stale id")
	}
}

func TestRunStopsAndKillsCLIAtBlockingTool(t *testing.T) {
	f := newFixture(t, "ask", nil)
	input, output := f.newRun(t, "s-ask", "run-1", "hi")
	start := time.Now()
	res, err := claudeBackend{}.Run(context.Background(), f.rt, &backend.TurnRequest{
		SessionID: "s-ask", WorktreeID: "w1", WorkingDir: f.work, RunID: "run-1",
		InputFile: input, OutputFile: output,
	})
	if err != nil {
		t.Fatal(err)
	}
	if time.Since(start) > 10*time.Second {
		t.Fatal("waited for the CLI instead of stopping at the blocking tool")
	}
	if len(res.ToolCalls) != 1 || res.ToolCalls[0].Name != "AskUserQuestion" || res.Content != "Question:" || res.Cancelled {
		t.Fatalf("%+v", res)
	}
	if string(res.ToolCalls[0].Input) != `{"questions":[]}` {
		t.Fatal(string(res.ToolCalls[0].Input))
	}
	waitFor(t, "the CLI to die", func() bool { return !platform.IsProcessAlive(res.PID) })
	if blocks := f.named(backend.EventToolBlock); len(blocks) != 1 || blocks[0]["tool_call_id"] != "toolu_q" {
		t.Fatalf("%v", blocks)
	}
}

func TestRunReportsAPIErrorOutOfTranscript(t *testing.T) {
	f := newFixture(t, "autherror", nil)
	input, output := f.newRun(t, "s-auth", "run-1", "hi")
	res, err := claudeBackend{}.Run(context.Background(), f.rt, &backend.TurnRequest{
		SessionID: "s-auth", WorktreeID: "w1", WorkingDir: f.work, RunID: "run-1",
		InputFile: input, OutputFile: output,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.ErrorEmitted || res.Content != "" {
		t.Fatalf("%+v", res)
	}
	errs := f.named(backend.EventError)
	if len(errs) != 1 || errs[0]["error"] != "Not logged in · Please run /login" {
		t.Fatalf("%v", errs)
	}
}

func TestRunFailsWhenCLIMissing(t *testing.T) {
	f := newFixture(t, "reply", nil)
	os.Remove(f.rt.DataDir + "/claude-cli/claude")
	t.Setenv("PATH", t.TempDir())
	input, output := f.newRun(t, "s-missing", "run-1", "hi")
	_, err := claudeBackend{}.Run(context.Background(), f.rt, &backend.TurnRequest{
		SessionID: "s-missing", WorktreeID: "w1", WorkingDir: f.work, InputFile: input, OutputFile: output,
	})
	if err == nil || !strings.Contains(err.Error(), "Please complete setup in Settings > Advanced.") {
		t.Fatal(err)
	}
	if len(f.named(backend.EventError)) != 1 {
		t.Fatal("no chat:error")
	}
}

func TestHostRunAcceptsSteerMidTurn(t *testing.T) {
	f := newFixture(t, "steer", nil)
	sid := "s-steer"
	input, output := f.newRun(t, sid, "run-1", "hi")
	claude := model.BackendClaude
	if err := store.WithMetadataMut(f.rt, sid, "w1", "S", 0, func(m *model.SessionMetadata) error {
		m.Runs = append(m.Runs, model.RunEntry{RunID: "run-1", Status: model.RunRunning, Backend: &claude})
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	type result struct {
		res *backend.TurnResult
		err error
	}
	done := make(chan result, 1)
	go func() {
		res, err := claudeBackend{}.Run(context.Background(), f.rt, &backend.TurnRequest{
			SessionID: sid, WorktreeID: "w1", WorkingDir: f.work, RunID: "run-1",
			InputFile: input, OutputFile: output,
		})
		done <- result{res, err}
	}()
	waitFor(t, "the first answer", func() bool {
		data, _ := os.ReadFile(output)
		return strings.Contains(string(data), `"first"`)
	})
	if err := (claudeBackend{}).Steer(context.Background(), f.rt, backend.SteerRequest{WorktreeID: "w1", SessionID: sid, Text: "also echo"}); err != nil {
		t.Fatal(err)
	}
	var r result
	select {
	case r = <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("host run did not end")
	}
	if r.err != nil {
		t.Fatal(r.err)
	}
	if r.res.Content != "first second" || r.res.Cancelled || r.res.ResumeID != "cs-steer" {
		t.Fatalf("%+v", r.res)
	}
	if r.res.Usage == nil || r.res.Usage.InputTokens != 15 || r.res.Usage.OutputTokens != 5 {
		t.Fatalf("usage %+v", r.res.Usage)
	}
	if len(r.res.ContentBlocks) != 3 || r.res.ContentBlocks[1] != model.UserInputBlock("also echo") {
		t.Fatalf("%+v", r.res.ContentBlocks)
	}
	if steered := f.named(backend.EventSteered); len(steered) != 1 || steered[0]["text"] != "also echo" {
		t.Fatalf("chat:steered %v", steered)
	}

	data, _ := os.ReadFile(output)
	log := string(data)
	for _, want := range []string{store.ClaudeHostStartType, `{"text":"also echo","type":"steered_user_message"}`, `{"code":0,"type":"jean_claude_host_exit"}`} {
		if !strings.Contains(log, want) {
			t.Errorf("run log lacks %s:\n%s", want, log)
		}
	}
	if strings.Contains(log, "isReplay") {
		t.Errorf("run log kept replayed user lines:\n%s", log)
	}
	args := f.records(t)[0].Args
	if !slices.Contains(args, replayUserMessagesFlag) {
		t.Fatalf("host run without %s: %v", replayUserMessagesFlag, args)
	}
	// The steer after the turn ended is refused.
	if err := (claudeBackend{}).Steer(context.Background(), f.rt, backend.SteerRequest{WorktreeID: "w1", SessionID: sid, Text: "late"}); err == nil {
		t.Fatal("steer into a finished run")
	}
	if takeAnnouncedSteer(sid, "late") {
		t.Fatal("refused steer stayed announced")
	}
}

func TestSteerNeedsRunningClaudeRun(t *testing.T) {
	f := newFixture(t, "reply", nil)
	err := (claudeBackend{}).Steer(context.Background(), f.rt, backend.SteerRequest{SessionID: "nope", Text: "x"})
	if err == nil || err.Error() != "No metadata found for session: nope" {
		t.Fatal(err)
	}
	if err := store.WithMetadataMut(f.rt, "s1", "w1", "S", 0, func(m *model.SessionMetadata) error {
		m.Runs = append(m.Runs, model.RunEntry{RunID: "r", Status: model.RunRunning})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	err = (claudeBackend{}).Steer(context.Background(), f.rt, backend.SteerRequest{SessionID: "s1", Text: "x"})
	if err == nil || err.Error() != "No running Claude run for session: s1" {
		t.Fatal(err)
	}
}

func TestResumeTailsSurvivingRunAndFinishesIt(t *testing.T) {
	f := newFixture(t, "delayed", nil)
	sid := "s-resume"
	input, output := f.newRun(t, sid, "run-1", "hi")
	pid, err := spawnFakeDetached(f, input, output)
	if err != nil {
		t.Fatal(err)
	}
	upid := uint32(pid)
	mode := "plan"
	claude := model.BackendClaude
	if err := store.WithMetadataMut(f.rt, sid, "w1", "S", 0, func(m *model.SessionMetadata) error {
		m.Runs = append(m.Runs, model.RunEntry{RunID: "run-1", UserMessageID: "u1", UserMessage: "hi", Status: model.RunResumable, PID: &upid, ExecutionMode: &mode, Backend: &claude})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	meta, _ := store.LoadMetadata(f.rt, sid)
	ended := make(chan struct{})
	outcome, err := claudeBackend{}.Resume(context.Background(), f.rt, backend.ResumeRequest{
		SessionID: sid, WorktreeID: "w1", Run: meta.Runs[0], OutputFile: output, Done: func() { close(ended) },
	})
	if err != nil || outcome != backend.ResumeStarted {
		t.Fatal(outcome, err)
	}
	select {
	case <-ended:
	case <-time.After(15 * time.Second):
		t.Fatal("resumed run did not end")
	}
	meta, _ = store.LoadMetadata(f.rt, sid)
	run := meta.Runs[0]
	if run.Status != model.RunCompleted || run.AssistantMessageID == nil || run.ClaudeSessionID == nil || *run.ClaudeSessionID != "cs-resumed" {
		t.Fatalf("%+v", run)
	}
	dones := f.named(backend.EventDone)
	if len(dones) != 1 || dones[0]["waiting_for_plan"] != true {
		t.Fatalf("chat:done %v", dones)
	}
	if _, err := os.Stat(input); !os.IsNotExist(err) {
		t.Fatal("input file kept")
	}
	if registry.IsSessionActivelyManaged(sid) {
		t.Fatal("pid still registered")
	}
}

func TestResumeSkipsRunWithoutPID(t *testing.T) {
	f := newFixture(t, "reply", nil)
	outcome, err := claudeBackend{}.Resume(context.Background(), f.rt, backend.ResumeRequest{
		SessionID: "s", Run: model.RunEntry{RunID: "r"}, Done: func() { t.Error("Done for a skipped run") },
	})
	if err != nil || outcome != backend.ResumeSkipped {
		t.Fatal(outcome, err)
	}
}

func TestOneShotReturnsStructuredOutput(t *testing.T) {
	f := newFixture(t, "oneshot", nil)
	none := ""
	reply, err := claudeBackend{}.OneShot(context.Background(), f.rt, backend.OneShotRequest{
		Prompt: "Write a PR", Model: "sonnet", JSONSchema: `{"type":"object"}`, WorkingDir: f.work,
		ExecutionMode: "plan",
		Claude:        backend.ClaudeOneShotOptions{Tools: &none},
	})
	if err != nil {
		t.Fatal(err)
	}
	if reply != `{"body":"B","title":"T"}` {
		t.Fatal(reply)
	}
	rec := f.records(t)[0]
	want := []string{"--print", "--verbose", "--input-format", "stream-json", "--output-format", "stream-json",
		"--model", "sonnet", "--no-session-persistence", "--tools", "", "--max-turns", "3", "--json-schema", `{"type":"object"}`,
		"--permission-mode", "plan"}
	if !slices.Equal(rec.Args, want) {
		t.Fatalf("args %q", rec.Args)
	}
	if rec.Stdin != `{"message":{"content":"Write a PR","role":"user"},"type":"user"}` {
		t.Fatal(rec.Stdin)
	}
}

func TestOneShotOptionsAndFailure(t *testing.T) {
	f := newFixture(t, "oneshot-fail", nil)
	tools := "default"
	_, err := claudeBackend{}.OneShot(context.Background(), f.rt, backend.OneShotRequest{
		Prompt: "Summarize", Model: "opus",
		Claude: backend.ClaudeOneShotOptions{Tools: &tools, AllowedTools: []string{"Read"}, AddDirs: []string{"/x"}, MaxTurns: 2, PermissionMode: "plan"},
	})
	if err == nil || err.Error() != "Claude CLI failed: boom" {
		t.Fatal(err)
	}
	args := f.records(t)[0].Args
	for flag, want := range map[string]string{"--tools": "default", "--allowedTools": "Read", "--add-dir": "/x", "--max-turns": "2", "--permission-mode": "plan"} {
		if got, _ := argValue(args, flag); got != want {
			t.Errorf("%s = %q", flag, got)
		}
	}
	if slices.Contains(args, "--json-schema") {
		t.Fatal("schema without JSONSchema")
	}
}

func TestOneShotCancelKillsCLI(t *testing.T) {
	f := newFixture(t, "hang", nil)
	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() {
		_, err := claudeBackend{}.OneShot(ctx, f.rt, backend.OneShotRequest{Prompt: "x"})
		errc <- err
	}()
	waitFor(t, "the CLI to start", func() bool { return len(f.records(t)) == 1 })
	cancel()
	select {
	case err := <-errc:
		if err == nil || !strings.Contains(err.Error(), "cancelled") {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("cancel did not stop the CLI")
	}
}

func TestAskPermissionWaitsForAnswer(t *testing.T) {
	f := newFixture(t, "reply", nil)
	sid := "s-perm"
	mode := "supervised"
	if err := store.WithMetadataMut(f.rt, sid, "w1", "S", 0, func(m *model.SessionMetadata) error {
		m.Runs = append(m.Runs, model.RunEntry{RunID: "r", Status: model.RunRunning, ExecutionMode: &mode})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	approved := make(chan bool, 1)
	go func() {
		approved <- claudeBackend{}.AskPermission(context.Background(), f.rt, sid, "w1", "Bash", "toolu_1", json.RawMessage(`{"command":"ls"}`))
	}()
	waitFor(t, "the approval card", func() bool { return len(f.named(backend.EventPermissionDenied)) == 1 })
	card := f.named(backend.EventPermissionDenied)[0]
	denial := card["denials"].([]any)[0].(map[string]any)
	if denial["tool_name"] != "Bash" || denial["tool_use_id"] != "toolu_1" || denial["rpc_id"] == nil {
		t.Fatalf("%v", card)
	}
	// A client that missed the event loads the request from the session.
	saved := func() []model.PermissionDenial {
		m, err := store.LoadMetadata(f.rt, sid)
		if err != nil {
			t.Fatal(err)
		}
		return m.PendingPermissionDenials
	}
	if got := saved(); len(got) != 1 || got[0].RPCID == nil || got[0].ToolUseID != "toolu_1" {
		t.Fatalf("saved request: %+v", got)
	}
	if _, err := core.Dispatch(context.Background(), f.rt, "respond_claude_permission", json.RawMessage(`{"sessionId":"s-perm"}`)); err == nil || err.Error() != "Missing field: rpc_id" {
		t.Fatal(err)
	}
	args, _ := json.Marshal(map[string]any{"session_id": sid, "rpc_id": denial["rpc_id"], "approved": true})
	if _, err := core.Dispatch(context.Background(), f.rt, "respond_claude_permission", args); err != nil {
		t.Fatal(err)
	}
	if !<-approved {
		t.Fatal("approval lost")
	}
	if got := saved(); len(got) != 0 {
		t.Fatalf("answered request still saved: %+v", got)
	}
	if takeDeniedLive("toolu_1") {
		t.Fatal("approved tool marked denied")
	}
}

func TestFullAccessApprovesParallelRequest(t *testing.T) {
	f := newFixture(t, "reply", nil)
	old := runCheckInterval
	runCheckInterval = 20 * time.Millisecond
	defer func() { runCheckInterval = old }()
	sid, mode := "s-parallel", "supervised"
	if err := store.WithMetadataMut(f.rt, sid, "w1", "S", 0, func(m *model.SessionMetadata) error {
		m.Runs = append(m.Runs, model.RunEntry{RunID: "r", Status: model.RunRunning, ExecutionMode: &mode})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	defer registry.SetYoloAutoApprove(sid, false)
	approved := make(chan bool, 2)
	for _, id := range []string{"toolu_a", "toolu_b"} {
		go func() {
			approved <- claudeBackend{}.AskPermission(context.Background(), f.rt, sid, "w1", "Bash", id, nil)
		}()
	}
	waitFor(t, "both approval cards", func() bool { return len(f.named(backend.EventPermissionDenied)) == 2 })
	denial := f.named(backend.EventPermissionDenied)[0]["denials"].([]any)[0].(map[string]any)
	args, _ := json.Marshal(map[string]any{"session_id": sid, "rpc_id": denial["rpc_id"], "approved": true, "promote_to_yolo": true})
	if _, err := core.Dispatch(context.Background(), f.rt, "respond_claude_permission", args); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		select {
		case ok := <-approved:
			if !ok {
				t.Fatal("request denied")
			}
		case <-time.After(5 * time.Second):
			t.Fatal("a request still waits after Full access")
		}
	}
}

func TestAskPermissionExpiresWhenRunStops(t *testing.T) {
	f := newFixture(t, "reply", nil)
	old := runCheckInterval
	runCheckInterval = 20 * time.Millisecond
	defer func() { runCheckInterval = old }()
	if (claudeBackend{}).AskPermission(context.Background(), f.rt, "s-gone", "w1", "Bash", "toolu_gone", nil) {
		t.Fatal("approved without a run")
	}
	if !takeDeniedLive("toolu_gone") {
		t.Fatal("expired ask must count as a live denial")
	}
}

func TestHostRunWaitsForMonitorAndAnswersMeanwhile(t *testing.T) {
	f := newFixture(t, "monitor", nil)
	sid := "s-monitor"
	input, output := f.newRun(t, sid, "run-1", "hi")
	claude := model.BackendClaude
	if err := store.WithMetadataMut(f.rt, sid, "w1", "S", 0, func(m *model.SessionMetadata) error {
		m.Runs = append(m.Runs, model.RunEntry{RunID: "run-1", Status: model.RunRunning, Backend: &claude})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	type result struct {
		res *backend.TurnResult
		err error
	}
	done := make(chan result, 1)
	go func() {
		res, err := claudeBackend{}.Run(context.Background(), f.rt, &backend.TurnRequest{
			SessionID: sid, WorktreeID: "w1", WorkingDir: f.work, RunID: "run-1",
			InputFile: input, OutputFile: output,
		})
		done <- result{res, err}
	}()
	waitFor(t, "the monitor wait", func() bool { return registry.MonitorWait(sid) == "CI" })
	if err := (claudeBackend{}).Steer(context.Background(), f.rt, backend.SteerRequest{WorktreeID: "w1", SessionID: sid, Text: "status?"}); err != nil {
		t.Fatal(err)
	}
	var r result
	select {
	case r = <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("host run did not end after the monitor")
	}
	if r.err != nil {
		t.Fatal(r.err)
	}
	const want = "Pushed. Still running.\n\n CI passed."
	if r.res.Content != want || r.res.Cancelled {
		t.Fatalf("%+v", r.res)
	}
	if registry.MonitorWait(sid) != "" {
		t.Fatal("monitor wait left after the run")
	}
	var waits []string
	for _, e := range f.named(eventMonitorWait) {
		waits = append(waits, e["description"].(string))
	}
	if len(waits) < 2 || waits[0] != "CI" || waits[len(waits)-1] != "" {
		t.Fatalf("chat:monitor_wait %q", waits)
	}
	// History shows the same reply after a reload.
	data, _ := os.ReadFile(output)
	msg, err := store.ParseRunToMessage(strings.Split(string(data), "\n"), &model.RunEntry{UserMessage: "hi"})
	if err != nil || msg.Content != want {
		t.Fatalf("history %q %v", msg.Content, err)
	}
}
