package codex

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/codex/internal/jv"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
)

// startCodexRun creates a running Codex run, as send_chat_message does.
func startCodexRun(t *testing.T, rt *core.Runtime, sessionID, mode string) (*backend.TurnRequest, *store.RunLogWriter) {
	t.Helper()
	codex := model.BackendCodex
	writer, err := store.StartRun(rt, store.StartRunArgs{
		SessionID: sessionID, WorktreeID: "wt-1", SessionName: "Session", UserMessageID: "u1",
		UserMessage: "hi", Backend: &codex, ExecutionMode: &mode,
	})
	if err != nil {
		t.Fatal(err)
	}
	out, err := writer.OutputFilePath()
	if err != nil {
		t.Fatal(err)
	}
	return &backend.TurnRequest{
		SessionID: sessionID, WorktreeID: "wt-1", WorkingDir: t.TempDir(), RunID: writer.RunID(),
		OutputFile: out, ExecutionMode: mode, Model: "gpt-5.4",
	}, writer
}

func runLog(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestTurnAutoApprovesEmbeddedCLIAndStreamsTheReply(t *testing.T) {
	rt, rec := fakeCodex(t)
	req, writer := startCodexRun(t, rt, "s-build", "build")
	defer writer.Close()
	req.Message = "go"
	req.SystemPrompt = "be brief"

	result, err := runTurn(t.Context(), rt, req)
	if err != nil {
		t.Fatal(err)
	}
	if result.Content != "decision=accept" || result.ResumeID != "thr-new" || result.Cancelled || result.ErrorEmitted || result.WaitingForPlan {
		t.Fatalf("result %+v", result)
	}
	if result.Usage == nil || result.Usage.InputTokens != 10 || result.Usage.OutputTokens != 5 || result.Usage.CacheReadInputTokens != 2 {
		t.Fatalf("usage %+v", result.Usage)
	}
	if len(result.ToolCalls) != 1 || result.ToolCalls[0].Name != "Bash" || result.ToolCalls[0].Output == nil || *result.ToolCalls[0].Output != "ok" {
		t.Fatalf("tool calls %+v", result.ToolCalls)
	}
	if got := jv.Marshal(jv.ToValue(result.ContentBlocks)); got != `[{"tool_call_id":"cmd-1","type":"tool_use"},{"text":"decision=accept","type":"text"}]` {
		t.Fatalf("blocks %s", got)
	}
	log := runLog(t, req.OutputFile)
	for _, want := range []string{
		`{"type":"turn.started"}`,
		`"method":"item/commandExecution/requestApproval"`,
		`{"item":{"id":"msg-1","text":"decision=accept","type":"agent_message"},"type":"item.completed"}`,
		`{"type":"turn.completed"}`,
	} {
		if !strings.Contains(log, want) {
			t.Errorf("run log lacks %s:\n%s", want, log)
		}
	}
	if !strings.HasSuffix(log, `{"type":"result"}`+"\n") {
		t.Errorf("run log has no result marker:\n%s", log)
	}
	if chunks := rec.find("chat:chunk"); len(chunks) == 0 || !strings.Contains(strings.Join(chunks, ""), "decision=accept") {
		t.Errorf("chunks %v", chunks)
	}
	if len(rec.find("chat:tool_result")) != 1 || len(rec.find("chat:codex_command_approval_request")) != 0 {
		t.Errorf("events %v", rec.events)
	}
	// The thread id is on the run for crash recovery; the turn id is cleared.
	metadata, _ := store.LoadMetadata(rt, "s-build")
	run := metadata.FindRun(req.RunID)
	if run.CodexThreadID == nil || *run.CodexThreadID != "thr-new" || run.CodexTurnID != nil {
		t.Errorf("run ids thread=%v turn=%v", run.CodexThreadID, run.CodexTurnID)
	}
	if _, _, ok := registry.CodexTurn("s-build"); ok {
		t.Error("turn still registered")
	}
}

func TestPlanModeDeclinesCommandsAndWaitsForPlan(t *testing.T) {
	rt, _ := fakeCodex(t)
	req, writer := startCodexRun(t, rt, "s-plan", "plan")
	defer writer.Close()

	req.Message = "go"
	result, err := runTurn(t.Context(), rt, req)
	if err != nil || result.Content != "decision=decline" {
		t.Fatalf("plan-mode approval: %+v %v", result, err)
	}

	req.Message = "plan"
	result, err = runTurn(t.Context(), rt, req)
	if err != nil {
		t.Fatal(err)
	}
	if !result.WaitingForPlan || len(result.ToolCalls) != 1 || result.ToolCalls[0].Name != "CodexPlan" {
		t.Fatalf("plan result %+v", result)
	}
	if plan := jv.Marshal(jv.Get(jv.FromValue(result.ToolCalls[0].Input), "plan")); plan != `"Plan ready"` {
		t.Fatalf("plan text %s", plan)
	}
}

func TestUserApprovalPromotesTheSessionToYolo(t *testing.T) {
	rt, rec := fakeCodex(t)
	req, writer := startCodexRun(t, rt, "s-ask", "build")
	defer writer.Close()
	req.Message = "ask"
	// Neither the saved mode nor a flag left by an earlier turn approves for
	// a turn that runs in a lower mode.
	registry.SetYoloAutoApprove("s-ask", true)
	if err := store.WithExistingMetadataMut(rt, "s-ask", func(m *model.SessionMetadata) {
		m.SelectedExecutionMode = core.Ptr("yolo")
	}); err != nil {
		t.Fatal(err)
	}

	done := make(chan *backend.TurnResult, 1)
	go func() {
		result, err := runTurn(t.Context(), rt, req)
		if err != nil {
			t.Error(err)
		}
		done <- result
	}()
	var request []string
	for deadline := time.Now().Add(10 * time.Second); len(request) == 0 && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		request = rec.find("chat:codex_command_approval_request")
	}
	if len(request) != 1 {
		t.Fatal("no approval request emitted")
	}
	payload := jv.Get(tree(t, request[0]), "request")
	if jv.StrOr(payload, "command", "") != "rm -rf build" || at(payload, "available_decisions") != `["accept","cancel"]` {
		t.Fatalf("request %s", request[0])
	}
	rpcID, _ := jv.U64(payload, "rpc_id")
	// The request is saved for clients that missed the event.
	savedRequests := func(sessionID string) []model.CodexCommandApprovalRequest {
		m, err := store.LoadMetadata(rt, sessionID)
		if err != nil || m == nil {
			t.Fatal(sessionID, err)
		}
		return m.PendingCodexCommandApprovalRequests
	}
	if got := savedRequests("s-ask"); len(got) != 1 || got[0].RPCID != rpcID {
		t.Fatalf("saved %+v", got)
	}
	// Another session cannot answer it: the app-server is shared.
	seedSession(t, rt, "s-other", model.BackendCodex, nil)
	other, _ := json.Marshal(map[string]any{"session_id": "s-other", "rpcId": rpcID, "response": map[string]any{"decision": "accept"}})
	if _, err := core.Dispatch(t.Context(), rt, "respond_codex_command_approval", other); err == nil || !strings.Contains(err.Error(), "no longer waiting") {
		t.Fatalf("answer from another session: %v", err)
	}
	args, _ := json.Marshal(map[string]any{"session_id": "s-ask", "rpcId": rpcID, "response": map[string]any{"decision": "accept", "promoteToYolo": true}})
	if _, err := core.Dispatch(t.Context(), rt, "respond_codex_command_approval", args); err != nil {
		t.Fatal(err)
	}
	if got := savedRequests("s-ask"); len(got) != 0 {
		t.Fatalf("answered request still saved: %+v", got)
	}
	if _, err := core.Dispatch(t.Context(), rt, "respond_codex_command_approval", args); err == nil {
		t.Fatal("a second answer to the same request was sent")
	}
	result := <-done
	if result == nil || result.Content != "decision=accept" {
		t.Fatalf("result %+v", result)
	}
	if !registry.IsYoloAutoApprove("s-ask") {
		t.Error("promoteToYolo did not enable auto-approve")
	}
}

func TestFailedTurnEmitsTheFormattedError(t *testing.T) {
	rt, rec := fakeCodex(t)
	req, writer := startCodexRun(t, rt, "s-fail", "build")
	defer writer.Close()
	req.Message = "fail"
	result, err := runTurn(t.Context(), rt, req)
	if err != nil {
		t.Fatal(err)
	}
	if !result.ErrorEmitted || result.Content != "partial" {
		t.Fatalf("result %+v", result)
	}
	errs := rec.find("chat:error")
	if len(errs) != 1 || !strings.Contains(errs[0], "Your Codex login session has expired") {
		t.Fatalf("errors %v", errs)
	}
	log := runLog(t, req.OutputFile)
	// The partial text is kept; no result marker.
	if !strings.Contains(log, `{"item":{"text":"partial","type":"agent_message"},"type":"item.completed"}`) || strings.Contains(log, `{"type":"result"}`) {
		t.Fatalf("run log:\n%s", log)
	}
}

func TestCommandsValidateArguments(t *testing.T) {
	rt := testRuntime(t)
	for name, args := range map[string]string{
		"approve_codex_command":             `{"rpcId":1,"decision":"accept"}`,
		"respond_codex_dynamic_tool_call":   `{"sessionId":"s","rpcId":1,"success":true}`,
		"codex_goal_set":                    `{"worktreeId":"w","worktreePath":"/p","sessionId":"s"}`,
		"respond_codex_permissions_request": `{"session_id":"s","rpc_id":1}`,
	} {
		_, err := core.Dispatch(t.Context(), rt, name, json.RawMessage(args))
		want := map[string]string{
			"approve_codex_command": "Missing field: session_id", "respond_codex_dynamic_tool_call": "Missing field: content_items",
			"codex_goal_set": "Missing field: objective", "respond_codex_permissions_request": "Missing field: permissions",
		}[name]
		if err == nil || err.Error() != want {
			t.Errorf("%s: %v, want %s", name, err, want)
		}
	}
	// With no server, a response cannot be sent.
	_, err := core.Dispatch(t.Context(), rt, "respond_codex_file_change_approval", json.RawMessage(`{"session_id":"s","rpc_id":1,"decision":"accept"}`))
	if err == nil || err.Error() != "Codex app-server not running" {
		t.Errorf("no server: %v", err)
	}
}

func seedSession(t *testing.T, rt *core.Runtime, sessionID string, b model.Backend, threadID *string) {
	t.Helper()
	_, writer := startCodexRun(t, rt, sessionID, "build")
	writer.Close()
	err := store.WithIndexMut(rt, "wt-1", func(index *model.WorktreeIndex) error {
		index.Sessions = append(index.Sessions, model.SessionIndexEntry{ID: sessionID, Name: "Session"})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	err = store.WithSessionsMut(rt, "wt-1", func(sessions *model.WorktreeSessions) error {
		session := sessions.FindSession(sessionID)
		if session == nil {
			t.Fatalf("session %s not in worktree", sessionID)
		}
		session.Backend = b
		session.CodexThreadID = threadID
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func goal(t *testing.T, rt *core.Runtime, sessionID string) *string {
	t.Helper()
	sessions, err := store.LoadSessions(rt, "wt-1")
	if err != nil {
		t.Fatal(err)
	}
	return sessions.FindSession(sessionID).CodexGoal
}

func TestGoalCommands(t *testing.T) {
	rt, rec := fakeCodex(t)
	thread := "thr-1"
	seedSession(t, rt, "s-goal", model.BackendCodex, &thread)
	seedSession(t, rt, "s-claude", model.BackendClaude, nil)
	seedSession(t, rt, "s-pi", model.BackendPi, nil)
	call := func(name, sessionID, objective string) (json.RawMessage, error) {
		args, _ := json.Marshal(map[string]any{"worktreeId": "wt-1", "worktreePath": "/repo", "sessionId": sessionID, "objective": objective})
		return core.Dispatch(t.Context(), rt, name, args)
	}

	if _, err := call("codex_goal_set", "s-goal", "  "); err == nil || err.Error() != "Goal objective cannot be empty" {
		t.Fatalf("empty goal: %v", err)
	}
	if _, err := call("codex_goal_set", "s-goal", "  ship it  "); err != nil {
		t.Fatal(err)
	}
	if g := goal(t, rt, "s-goal"); g == nil || *g != "ship it" {
		t.Fatalf("goal after set = %v", g)
	}
	if out, err := call("codex_goal_get", "s-goal", ""); err != nil || string(out) != `"from server"` {
		t.Fatalf("get = %s, %v", out, err)
	}
	if _, err := call("codex_goal_clear", "s-goal", ""); err != nil {
		t.Fatal(err)
	}
	if g := goal(t, rt, "s-goal"); g != nil {
		t.Fatalf("goal after clear = %v", *g)
	}
	if n := len(rec.find("chat:codex_goal")); n != 3 {
		t.Fatalf("%d chat:codex_goal events", n)
	}

	// Claude keeps only the banner.
	if _, err := call("codex_goal_set", "s-claude", "banner"); err != nil {
		t.Fatal(err)
	}
	if out, err := call("codex_goal_get", "s-claude", ""); err != nil || string(out) != `"banner"` {
		t.Fatalf("claude get = %s, %v", out, err)
	}
	if _, err := call("codex_goal_get", "s-pi", ""); err == nil || err.Error() != "/goal is only available on Codex and Claude sessions" {
		t.Fatalf("pi goal: %v", err)
	}
	if _, err := call("codex_goal_get", "missing", ""); err == nil || err.Error() != "Session not found: missing" {
		t.Fatalf("missing session: %v", err)
	}
}

func TestSkillsListAndSteerRequireTheServer(t *testing.T) {
	rt := testRuntime(t)
	raw, err := codexSkillsList(rt, "/repo")
	if err != nil {
		t.Fatal(err)
	}
	if got := string(raw); got != `{"data":[{"cwd":"/repo","skills":[{"enabled":true,"name":"review","path":"/s/review/SKILL.md"}]}]}` {
		t.Fatalf("skills/list = %s", got)
	}
	err = steerTurn(t.Context(), rt, backend.SteerRequest{SessionID: "nobody", Text: "x"})
	if err == nil || err.Error() != "No active Codex turn for session: nobody" {
		t.Fatalf("steer without turn: %v", err)
	}
	registry.RegisterCodexTurn("early", "thr", "")
	defer registry.UnregisterCodexTurn("early")
	if err := steerTurn(t.Context(), rt, backend.SteerRequest{SessionID: "early", Text: "x"}); err == nil || err.Error() != "Codex turn not started yet" {
		t.Fatalf("steer before turn/started: %v", err)
	}
}

func TestSteerWritesTheRunLogAndAnnounces(t *testing.T) {
	rt, rec := fakeCodex(t)
	req, writer := startCodexRun(t, rt, "s-steer", "build")
	writer.Close()
	if err := ensureRunningForTest(rt); err != nil {
		t.Fatal(err)
	}
	registry.RegisterCodexTurn("s-steer", "thr", "turn-1")
	defer registry.UnregisterCodexTurn("s-steer")
	if err := steerTurn(t.Context(), rt, backend.SteerRequest{SessionID: "s-steer", WorktreeID: "wt-1", Text: "also this"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(runLog(t, req.OutputFile), `{"text":"also this","type":"steered_user_message"}`) {
		t.Fatalf("run log:\n%s", runLog(t, req.OutputFile))
	}
	if got := rec.find("chat:steered"); len(got) != 1 || !strings.Contains(got[0], `"text":"also this"`) {
		t.Fatalf("steered events %v", got)
	}
}

func TestResumeRecoversACompletedTurnAndCrashesAGoneThread(t *testing.T) {
	rt, rec := fakeCodex(t)
	for _, c := range []struct {
		session, thread string
		want            model.RunStatus
	}{
		{"s-recover", "thr-1", model.RunCompleted},
		{"s-gone", "thr-gone", model.RunCrashed},
	} {
		req, writer := startCodexRun(t, rt, c.session, "build")
		writer.Close()
		turn := "turn-1"
		thread := c.thread
		if err := store.WithExistingMetadataMut(rt, c.session, func(m *model.SessionMetadata) {
			run := m.FindRun(req.RunID)
			run.CodexThreadID, run.CodexTurnID, run.Status = &thread, &turn, model.RunResumable
		}); err != nil {
			t.Fatal(err)
		}
		metadata, _ := store.LoadMetadata(rt, c.session)
		finished := make(chan struct{})
		outcome, err := resumeRun(t.Context(), rt, backend.ResumeRequest{
			SessionID: c.session, WorktreeID: "wt-1", Run: *metadata.FindRun(req.RunID), OutputFile: req.OutputFile,
			Done: func() { close(finished) },
		})
		if err != nil || outcome != backend.ResumeStarted {
			t.Fatalf("%s: outcome %v, %v", c.session, outcome, err)
		}
		select {
		case <-finished:
		case <-time.After(15 * time.Second):
			t.Fatalf("%s: resume never finished", c.session)
		}
		metadata, _ = store.LoadMetadata(rt, c.session)
		if got := metadata.FindRun(req.RunID).Status; got != c.want {
			t.Errorf("%s: status %s, want %s", c.session, got, c.want)
		}
		if c.want == model.RunCompleted && !strings.Contains(runLog(t, req.OutputFile), "recovered answer") {
			t.Errorf("snapshot not backfilled:\n%s", runLog(t, req.OutputFile))
		}
	}
	if n := len(rec.find("chat:done")); n != 2 {
		t.Errorf("%d chat:done events", n)
	}
	outcome, err := resumeRun(t.Context(), rt, backend.ResumeRequest{SessionID: "x", Run: model.RunEntry{RunID: "r"}, Done: func() { t.Error("Done called") }})
	if err != nil || outcome != backend.ResumeSkipped {
		t.Errorf("run without thread: %v %v", outcome, err)
	}
}

func TestOneShotRunsCodexExec(t *testing.T) {
	rt := testRuntime(t)
	out, err := oneShot(t.Context(), rt, backend.OneShotRequest{Prompt: "name it", Model: "gpt-5.4-fast", JSONSchema: `{"type":"object"}`})
	if err != nil {
		t.Fatal(err)
	}
	answer := tree(t, out)
	if jv.StrOr(answer, "prompt", "") != "name it" || jv.StrOr(answer, "schema", "") != `{"type":"object"}` {
		t.Fatalf("answer %s", out)
	}
	args := jv.StrOr(answer, "args", "")
	if !strings.HasPrefix(args, "exec --json --model gpt-5.4 ") || !strings.Contains(args, `service_tier="fast"`) || !strings.HasSuffix(args, "--skip-git-repo-check -") {
		t.Fatalf("args %s", args)
	}
	_, err = oneShot(t.Context(), rt, backend.OneShotRequest{Prompt: "fail", Model: "gpt-5.4"})
	if err == nil || err.Error() != "Codex CLI failed (exit exit status: 1): Model is not available" {
		t.Fatalf("failure = %v", err)
	}
	os.Remove(clicodexBinary(rt))
	t.Setenv("PATH", t.TempDir()) // never fall back to a real codex
	if _, err := oneShot(t.Context(), rt, backend.OneShotRequest{Prompt: "x"}); err == nil || err.Error() != "Codex CLI not installed" {
		t.Fatalf("missing CLI = %v", err)
	}
}
