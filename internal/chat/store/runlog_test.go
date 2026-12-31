package store

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/core"
)

func sampleRun() model.RunEntry {
	return model.RunEntry{
		RunID:              "run-123",
		UserMessageID:      "user-123",
		UserMessage:        "continue",
		Model:              core.Ptr("gpt-5.4"),
		ExecutionMode:      core.Ptr("plan"),
		Backend:            core.Ptr(model.BackendCodex),
		StartedAt:          1,
		EndedAt:            core.Ptr(uint64(2)),
		Status:             model.RunCompleted,
		AssistantMessageID: core.Ptr("assistant-123"),
	}
}

func sampleAssistantMessage() model.ChatMessage {
	return model.ChatMessage{
		ID:            "assistant-123",
		SessionID:     "session-123",
		Role:          model.RoleAssistant,
		Content:       "Here is the plan",
		Timestamp:     2,
		ToolCalls:     []model.ToolCall{},
		ContentBlocks: []model.ContentBlock{model.TextBlock("Here is the plan")},
	}
}

func lines(s ...string) []string { return s }

// jsonLine encodes a test value as compact JSON with sorted keys.
func jsonLine(v any) string { return compactLine(v) }

type obj = map[string]any
type arr = []any

func inputField(t *testing.T, tc model.ToolCall, key string) any {
	t.Helper()
	m, _ := tc.Input.Any().(map[string]any)
	return m[key]
}

func TestBackendSessionIDIgnoresRunHeader(t *testing.T) {
	header := `{"_run_meta":true,"session_id":"jean-session","run_id":"r1"}`
	if got := lastBackendSessionID(lines(header)); got != nil {
		t.Fatalf("header only = %v", *got)
	}
	got := lastBackendSessionID(lines(header, `{"type":"result","session_id":"claude-session"}`))
	if got == nil || *got != "claude-session" {
		t.Fatalf("got %v", got)
	}
}

func TestAttachedDevinProcessIsNotResumableAfterRestart(t *testing.T) {
	run := sampleRun()
	run.Backend = core.Ptr(model.BackendDevin)
	if runCanResumeProcess(model.BackendDevin, &run, true) || runCanResumeProcess(model.BackendDevin, &run, false) {
		t.Fatal("devin run resumable")
	}
	run.Backend = core.Ptr(model.BackendCodex)
	if !runCanResumeProcess(model.BackendDevin, &run, true) || runCanResumeProcess(model.BackendDevin, &run, false) {
		t.Fatal("codex run resumability wrong")
	}
}

func TestDevinHistoryParserRespectsRunBackendBeforeModelAndSession(t *testing.T) {
	run := sampleRun()
	run.Backend = core.Ptr(model.BackendDevin)
	check := func(session model.Backend, want bool) {
		t.Helper()
		if got := runUsesDevinHistoryParser(session, &run); got != want {
			t.Fatalf("backend=%v model=%v session=%v: got %v", run.Backend, run.Model, session, got)
		}
	}
	check(model.BackendClaude, true)
	run.Backend = core.Ptr(model.BackendClaude)
	run.Model = core.Ptr("devin/default")
	check(model.BackendDevin, false)
	run.Backend = nil
	check(model.BackendClaude, true)
	run.Model = core.Ptr("sonnet")
	check(model.BackendDevin, false)
	run.Model = nil
	check(model.BackendDevin, true)
}

func TestReconciledDevinRunRestoresDevinNotClaudeSessionID(t *testing.T) {
	m := model.NewSessionMetadata("session", "worktree", "Devin", 0)
	run := sampleRun()
	run.Backend = core.Ptr(model.BackendDevin)
	run.Status = model.RunRunning
	m.Runs = append(m.Runs, run)
	reconcileCompletedRunningRuns(&m, 42, func(string) bool { return true }, func(string) *string { return core.Ptr("devin-session") })
	if m.DevinSessionID == nil || *m.DevinSessionID != "devin-session" || *m.Runs[0].DevinSessionID != "devin-session" || m.ClaudeSessionID != nil {
		t.Fatalf("devin=%v claude=%v", m.DevinSessionID, m.ClaudeSessionID)
	}
}

func TestRestoresDevinPlanApprovalOnlyAfterSuccess(t *testing.T) {
	run := sampleRun()
	msg := sampleAssistantMessage()
	if !shouldInjectSyntheticExitPlan(model.BackendDevin, &run, &msg) {
		t.Fatal("completed plan run should inject")
	}
	run.Status = model.RunCancelled
	if shouldInjectSyntheticExitPlan(model.BackendDevin, &run, &msg) {
		t.Fatal("cancelled run must not inject")
	}
	run.Status = model.RunCompleted
	injectSyntheticExitPlan(model.BackendDevin, run.RunID, &msg)
	if inputField(t, msg.ToolCalls[0], "source") != "devin" || inputField(t, msg.ToolCalls[0], "plan") != msg.Content {
		t.Fatalf("input = %s", msg.ToolCalls[0].Input)
	}
	if shouldInjectSyntheticExitPlan(model.BackendDevin, &run, &msg) {
		t.Fatal("second injection")
	}
}

func TestKiroHistoryParserRoutingAndAttachedProcess(t *testing.T) {
	run := sampleRun()
	check := func(session model.Backend, want bool) {
		t.Helper()
		if got := runUsesKiroHistoryParser(session, &run); got != want {
			t.Fatalf("backend=%v model=%v session=%v: got %v", run.Backend, run.Model, session, got)
		}
	}
	run.Backend = core.Ptr(model.BackendKiro)
	check(model.BackendClaude, true)
	if historyBackend(model.BackendClaude, &run) != model.BackendKiro {
		t.Fatal("kiro run not parsed by Kiro")
	}
	if runCanResumeProcess(model.BackendKiro, &run, true) {
		t.Fatal("attached kiro run resumable")
	}
	run.Backend = core.Ptr(model.BackendOpencode)
	run.Model = core.Ptr("kiro/auto")
	check(model.BackendKiro, false)
	run.Backend = nil
	check(model.BackendClaude, true)
	// A bare "auto" (OpenCode, Cursor) is not Kiro.
	run.Model = core.Ptr("auto")
	check(model.BackendKiro, false)
	run.Model = nil
	check(model.BackendKiro, true)
}

func TestReconciledKiroRunRestoresKiroSessionID(t *testing.T) {
	m := model.NewSessionMetadata("session", "worktree", "Kiro", 0)
	run := sampleRun()
	run.Backend = core.Ptr(model.BackendKiro)
	run.Status = model.RunRunning
	m.Runs = append(m.Runs, run)
	reconcileCompletedRunningRuns(&m, 42, func(string) bool { return true }, func(string) *string { return core.Ptr("kiro-session") })
	if m.KiroSessionID == nil || *m.KiroSessionID != "kiro-session" || *m.Runs[0].KiroSessionID != "kiro-session" || m.ClaudeSessionID != nil {
		t.Fatalf("kiro=%v claude=%v", m.KiroSessionID, m.ClaudeSessionID)
	}
}

func TestKiroPlanRunGetsSyntheticExitPlan(t *testing.T) {
	run := sampleRun()
	msg := sampleAssistantMessage()
	if !shouldInjectSyntheticExitPlan(model.BackendKiro, &run, &msg) {
		t.Fatal("completed plan run should inject")
	}
	injectSyntheticExitPlan(model.BackendKiro, run.RunID, &msg)
	if inputField(t, msg.ToolCalls[0], "source") != "kiro" || inputField(t, msg.ToolCalls[0], "plan") != msg.Content {
		t.Fatalf("input = %s", msg.ToolCalls[0].Input)
	}
}

func TestCancelledGrokResultIsNotASuccessfulResult(t *testing.T) {
	for line, want := range map[string]bool{
		`{"type":"result","session_id":"s","cancelled":true}`: true,
		`{"type": "result", "cancelled": true}`:               true,
		`{"type":"result","session_id":"s"}`:                  false,
		`{"type":"error","error":"rate limit"}`:               false,
	} {
		if got := JSONLLineIsCancelledResult(line); got != want {
			t.Errorf("%s: got %v", line, got)
		}
	}
}

func TestUserMessageExposesEffectiveProviderMetadata(t *testing.T) {
	run := sampleRun()
	run.CustomProfileName = core.Ptr("OpenRouter")
	msg := userMessageFromRun("session-1", &run)
	if *msg.CustomProfileName != "OpenRouter" || *msg.Backend != model.BackendCodex || *msg.Model != "gpt-5.4" {
		t.Fatalf("msg = %+v", msg)
	}
}

func TestHistoryParserRouting(t *testing.T) {
	run := sampleRun()
	run.Backend = core.Ptr(model.BackendAntigravity)
	run.Model = core.Ptr("antigravity/auto")
	if !runUsesAntigravityHistoryParser(model.BackendAntigravity, &run) || historyBackend(model.BackendAntigravity, &run) != model.BackendAntigravity {
		t.Fatal("antigravity routing")
	}
	run.Backend = core.Ptr(model.BackendMuse)
	run.Model = core.Ptr("muse/default")
	if !runUsesMuseHistoryParser(model.BackendMuse, &run) || historyBackend(model.BackendClaude, &run) != model.BackendMuse {
		t.Fatal("muse routing")
	}
	// The run's model wins over the session backend; legacy runs without a
	// model use the session backend.
	run.Backend, run.Model = nil, core.Ptr("gpt-5.4")
	if historyBackend(model.BackendClaude, &run) != model.BackendCodex {
		t.Fatal("codex model routing")
	}
	run.Model = nil
	if historyBackend(model.BackendPi, &run) != model.BackendPi || historyBackend(model.BackendOpencode, &run) != model.BackendClaude {
		t.Fatal("legacy routing")
	}
}

func TestCompletedJSONLRunDoesNotBlockTheNextRun(t *testing.T) {
	m := model.NewSessionMetadata("session-123", "worktree-123", "Test session", 0)
	run := sampleRun()
	run.Status, run.EndedAt, run.AssistantMessageID = model.RunRunning, nil, nil
	m.Runs = append(m.Runs, run)
	m.IsReviewing = true
	m.StatusOverride = core.Ptr("review")

	if !reconcileCompletedRunningRuns(&m, 42, func(id string) bool { return id == "run-123" }, func(string) *string { return nil }) {
		t.Fatal("not reconciled")
	}
	r := m.FindRun("run-123")
	if r.Status != model.RunCompleted || *r.EndedAt != 42 || !r.Recovered || r.AssistantMessageID == nil || m.IsReviewing || m.StatusOverride != nil {
		t.Fatalf("run = %+v", r)
	}
}

func TestRunningJSONLWithoutResultStillBlocksReconciliation(t *testing.T) {
	m := model.NewSessionMetadata("session-123", "worktree-123", "Test session", 0)
	run := sampleRun()
	run.Status, run.EndedAt = model.RunRunning, nil
	m.Runs = append(m.Runs, run)
	if reconcileCompletedRunningRuns(&m, 42, func(string) bool { return false }, func(string) *string { return nil }) {
		t.Fatal("reconciled")
	}
	if r := m.FindRun("run-123"); r.Status != model.RunRunning || r.EndedAt != nil || r.Recovered {
		t.Fatalf("run = %+v", r)
	}
}

func TestOrphanedRunningRunNoLongerBlocksTheNextRun(t *testing.T) {
	m := model.NewSessionMetadata("session-123", "worktree-123", "Test session", 0)
	dead := sampleRun()
	dead.Status, dead.EndedAt, dead.AssistantMessageID, dead.PID = model.RunRunning, nil, nil, core.Ptr(uint32(111))
	noPID := dead
	noPID.RunID, noPID.PID = "run-no-pid", nil
	alive := dead
	alive.RunID, alive.PID = "run-alive", core.Ptr(uint32(222))
	m.Runs = append(m.Runs, dead, noPID, alive)

	if !markOrphanedRunningRunsCrashed(&m, 42, func(pid uint32) bool { return pid == 222 }) {
		t.Fatal("unchanged")
	}
	for _, id := range []string{"run-123", "run-no-pid"} {
		r := m.FindRun(id)
		if r.Status != model.RunCrashed || *r.EndedAt != 42 || !r.Recovered || r.AssistantMessageID == nil {
			t.Fatalf("%s = %+v", id, r)
		}
	}
	if m.FindRun("run-alive").Status != model.RunRunning {
		t.Fatal("live process must keep blocking")
	}
}

func TestReconciledRunPreservesProviderSessionContext(t *testing.T) {
	m := model.NewSessionMetadata("session-123", "worktree-123", "Test session", 0)
	run := sampleRun()
	run.Status = model.RunRunning
	m.Runs = append(m.Runs, run)
	reconcileCompletedRunningRuns(&m, 42, func(string) bool { return true }, func(string) *string { return core.Ptr("claude-session-123") })
	if m.ClaudeSessionID == nil || *m.ClaudeSessionID != "claude-session-123" {
		t.Fatalf("claude = %v", m.ClaudeSessionID)
	}
}

func TestInjectsSyntheticExitPlanForCompletedPlanRuns(t *testing.T) {
	for _, b := range []model.Backend{model.BackendOpencode, model.BackendClaude, model.BackendCommandcode, model.BackendPi} {
		run := sampleRun()
		msg := sampleAssistantMessage()
		if !shouldInjectSyntheticExitPlan(b, &run, &msg) {
			t.Fatalf("%v: should inject", b)
		}
		injectSyntheticExitPlan(b, run.RunID, &msg)
		if len(msg.ToolCalls) != 1 || msg.ToolCalls[0].Name != "ExitPlanMode" || msg.ToolCalls[0].ID != "synthetic-exit-plan-run-123" || string(msg.ToolCalls[0].Input) != "{}" {
			t.Fatalf("%v: %+v", b, msg.ToolCalls)
		}
	}
	for _, b := range []model.Backend{model.BackendKimi, model.BackendAntigravity, model.BackendMuse} {
		run := sampleRun()
		msg := sampleAssistantMessage()
		if !shouldInjectSyntheticExitPlan(b, &run, &msg) {
			t.Fatalf("%v: should inject", b)
		}
		injectSyntheticExitPlan(b, run.RunID, &msg)
		if msg.ToolCalls[0].Name != "ExitPlanMode" || inputField(t, msg.ToolCalls[0], "source") != b.String() || inputField(t, msg.ToolCalls[0], "plan") != "Here is the plan" {
			t.Fatalf("%v: %s", b, msg.ToolCalls[0].Input)
		}
	}
}

func TestInjectsSyntheticExitPlanForRecoveredGrokPlanRuns(t *testing.T) {
	run := sampleRun()
	plan := "# Server Migration Plan\n\n## Overview\nMove services between instances without downtime.\n\n## Tasks\n1. Start instance a on a free port\n2. Start instance b on a free port\n3. Run transfer and verify both stay healthy\n\n### Testing\n- [ ] Smoke both instances\n- [ ] Confirm transfer logs are clean\n"
	msg := sampleAssistantMessage()
	msg.Content = plan
	if !shouldInjectSyntheticExitPlan(model.BackendGrok, &run, &msg) {
		t.Fatal("grok plan should inject")
	}
	injectSyntheticExitPlan(model.BackendGrok, run.RunID, &msg)
	if inputField(t, msg.ToolCalls[0], "source") != "grok" || inputField(t, msg.ToolCalls[0], "plan") != plan {
		t.Fatalf("input = %s", msg.ToolCalls[0].Input)
	}
}

func TestDoesNotInjectSyntheticExitPlan(t *testing.T) {
	run := sampleRun()
	preamble := sampleAssistantMessage()
	preamble.Content = "I'll draft a full Hermes integration plan with Hermes profiles as a first-class requirement. Gathering Jean's backend patterns first."
	if shouldInjectSyntheticExitPlan(model.BackendGrok, &run, &preamble) {
		t.Fatal("grok research preamble")
	}
	msg := sampleAssistantMessage()
	if shouldInjectSyntheticExitPlan(model.BackendCodex, &run, &msg) {
		t.Fatal("codex has its own parser")
	}
	withPlan := sampleAssistantMessage()
	withPlan.ToolCalls = append(withPlan.ToolCalls, model.ToolCall{ID: "existing-exit", Name: "ExitPlanMode", Input: model.Value(`{"plan":"keep existing"}`)})
	if shouldInjectSyntheticExitPlan(model.BackendOpencode, &run, &withPlan) {
		t.Fatal("existing plan tool")
	}
	cursor := sampleAssistantMessage()
	cursor.Content = "Hi — what would you like me to plan?"
	if shouldInjectSyntheticExitPlan(model.BackendCursor, &run, &cursor) {
		t.Fatal("cursor")
	}
}

func TestCodexSyntheticPlanDropsPlanTextBlocks(t *testing.T) {
	msg := sampleAssistantMessage()
	msg.ContentBlocks = append(msg.ContentBlocks, model.ThinkingBlock("t"))
	injectSyntheticExitPlan(model.BackendCodex, "r", &msg)
	if msg.ToolCalls[0].Name != "CodexPlan" || string(msg.ToolCalls[0].Input) != `{"plan":"Here is the plan","source":"codex"}` {
		t.Fatalf("tool = %+v", msg.ToolCalls[0])
	}
	if len(msg.ContentBlocks) != 2 || msg.ContentBlocks[0].Type != model.BlockThinking {
		t.Fatalf("blocks = %+v", msg.ContentBlocks)
	}
}

func TestRenderableWindowBackfillsPastRecentCancelledRuns(t *testing.T) {
	var runs []model.RunEntry
	for i := 0; i < 3; i++ {
		r := sampleRun()
		r.RunID = "completed"
		runs = append(runs, r)
	}
	for i := 0; i < 10; i++ {
		r := sampleRun()
		r.Status, r.AssistantMessageID, r.Cancelled = model.RunCancelled, nil, true
		runs = append(runs, r)
	}
	indices, start := selectRenderableRunWindow(runs, core.Ptr(10), nil, func(_ int, r *model.RunEntry) bool { return r.IsRenderableInChatHistory() })
	if start != 0 || !reflect.DeepEqual(indices, []int{0, 1, 2}) {
		t.Fatalf("indices=%v start=%d", indices, start)
	}
}

func TestRenderableWindowIncludesCancelledRunsWithAssistantIDOrArtifacts(t *testing.T) {
	r := sampleRun()
	r.Status, r.Cancelled = model.RunCancelled, true
	indices, _ := selectRenderableRunWindow([]model.RunEntry{r}, core.Ptr(10), nil, func(_ int, r *model.RunEntry) bool { return r.IsRenderableInChatHistory() })
	if !reflect.DeepEqual(indices, []int{0}) {
		t.Fatalf("with assistant id: %v", indices)
	}
	r.AssistantMessageID = nil
	indices, _ = selectRenderableRunWindow([]model.RunEntry{r}, core.Ptr(10), nil, func(_ int, r *model.RunEntry) bool { return true })
	if !reflect.DeepEqual(indices, []int{0}) {
		t.Fatalf("with artifacts: %v", indices)
	}
}

func TestRenderableWindowPaging(t *testing.T) {
	runs := make([]model.RunEntry, 5)
	for i := range runs {
		runs[i] = sampleRun()
	}
	all := func(int, *model.RunEntry) bool { return true }
	indices, start := selectRenderableRunWindow(runs, core.Ptr(2), core.Ptr(4), all)
	if !reflect.DeepEqual(indices, []int{2, 3}) || start != 2 {
		t.Fatalf("page = %v start %d", indices, start)
	}
	if indices, start = selectRenderableRunWindow(runs, core.Ptr(0), nil, all); indices != nil || start != 0 {
		t.Fatalf("limit 0 = %v", indices)
	}
	if indices, _ = selectRenderableRunWindow(runs, nil, core.Ptr(99), all); len(indices) != 5 {
		t.Fatalf("all = %v", indices)
	}
}

func userInputs(msg model.ChatMessage) []string {
	var out []string
	for _, b := range msg.ContentBlocks {
		if b.Type == model.BlockUserInput {
			out = append(out, b.Text)
		}
	}
	return out
}

func TestCancelledContentKeepsUnconsumedSteerWithoutDuplicates(t *testing.T) {
	run := sampleRun()
	// Codex writes its steer on accept; the Claude host only when the CLI
	// consumes it, so "pending" is not on disk at cancel.
	existing := lines(
		`{"_run_meta":true}`,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"working"}]}}`,
		`{"type":"steered_user_message","text":"on disk"}`,
	)
	blocks := []model.ContentBlock{model.TextBlock("working"), model.UserInputBlock("on disk"), model.UserInputBlock("pending")}
	missing := missingCancelledContentLines(existing, "working", nil, blocks)
	if !reflect.DeepEqual(missing, []string{`{"text":"pending","type":"steered_user_message"}`}) {
		t.Fatalf("missing = %v", missing)
	}
	existing = append(existing, missing...)
	msg, err := ParseRunToMessage(existing, &run)
	must(t, err)
	if got := userInputs(msg); !reflect.DeepEqual(got, []string{"on disk", "pending"}) {
		t.Fatalf("steers = %v", got)
	}
	if again := missingCancelledContentLines(existing, "working", nil, blocks); len(again) != 0 {
		t.Fatalf("second persist = %v", again)
	}
}

func TestMissingCancelledContentAddsToolsTextAndResults(t *testing.T) {
	calls := []model.ToolCall{
		{ID: "t1", Name: "Read", Input: model.Value(`{"file_path":"a"}`), Output: core.Ptr("body")},
		{ID: "t2", Name: "Bash", Input: model.Value(`{}`)},
	}
	blocks := []model.ContentBlock{model.ThinkingBlock("hm"), model.ToolUseBlock("t1")}
	got := missingCancelledContentLines(nil, "partial", calls, blocks)
	want := []string{
		`{"message":{"content":[{"thinking":"hm","type":"thinking"},{"id":"t1","input":{"file_path":"a"},"name":"Read","type":"tool_use"},{"id":"t2","input":{},"name":"Bash","type":"tool_use"},{"text":"partial","type":"text"}]},"type":"assistant"}`,
		`{"message":{"content":[{"content":"body","tool_use_id":"t1","type":"tool_result"}]},"type":"user"}`,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got\n%s", strings.Join(got, "\n"))
	}
	// Only thinking is missing: nothing to write.
	if got := missingCancelledContentLines(append(got, `{}`), "partial", calls, blocks); len(got) != 0 {
		t.Fatalf("resync = %v", got)
	}
}

func TestParseRunPreservesSteeredUserMessages(t *testing.T) {
	run := sampleRun()
	msg, err := ParseRunToMessage(lines(
		`{"_run_meta":true}`,
		`{"type":"steered_user_message","text":"2"}`,
		`{"type":"steered_user_message","text":"3"}`,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"done"}]}}`,
	), &run)
	must(t, err)
	want := []model.ContentBlock{model.UserInputBlock("2"), model.UserInputBlock("3"), model.TextBlock("done")}
	if !reflect.DeepEqual(msg.ContentBlocks, want) {
		t.Fatalf("blocks = %+v", msg.ContentBlocks)
	}
}

func TestJSONLTailCompletionRequiresHostExitForHostBackedRuns(t *testing.T) {
	result := `{"type":"result","subtype":"success"}`
	exit := `{"type":"jean_claude_host_exit","code":0}`
	if !jsonlTailShowsCompletion(lines(result), false) {
		t.Fatal("plain run: a result is enough")
	}
	if jsonlTailShowsCompletion(lines(result), true) {
		t.Fatal("host-backed: result with pending steer is not done")
	}
	if !jsonlTailShowsCompletion(lines(result, exit), true) {
		t.Fatal("host-backed with exit")
	}
	if jsonlTailShowsCompletion(lines(exit), true) {
		t.Fatal("exit without result")
	}
	if jsonlTailShowsCompletion(lines(result, `{"type":"error","error":"x"}`), false) {
		t.Fatal("error wins over result")
	}
}

func TestParseRunHandlesClaudeHostLogWithoutDuplicatePrompt(t *testing.T) {
	run := sampleRun()
	msg, err := ParseRunToMessage(lines(
		`{"_run_meta":true}`,
		`{"type":"jean_claude_host_start"}`,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"working"}]}}`,
		`{"type":"steered_user_message","text":"also echo"}`,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"done"}]}}`,
		`{"type":"result","subtype":"success","usage":{"input_tokens":1}}`,
		`{"type":"jean_claude_host_exit","code":0}`,
	), &run)
	must(t, err)
	if got := userInputs(msg); !reflect.DeepEqual(got, []string{"also echo"}) {
		t.Fatalf("steers = %v", got)
	}
	if strings.Contains(msg.Content, run.UserMessage) || !strings.Contains(msg.Content, "working") || !strings.Contains(msg.Content, "done") {
		t.Fatalf("content = %q", msg.Content)
	}
}

func TestParseRunExtractsTaskToolResultFromContentBlocks(t *testing.T) {
	run := sampleRun()
	msg, err := ParseRunToMessage(lines(
		jsonLine(obj{"type": "assistant", "message": obj{"content": arr{obj{"type": "tool_use", "id": "toolu_task_report", "name": "Task", "input": obj{"description": "Explore auth", "prompt": "Find how auth works", "subagent_type": "Explore"}}}}}),
		jsonLine(obj{"type": "user", "message": obj{"content": arr{obj{"type": "tool_result", "tool_use_id": "toolu_task_report", "content": arr{
			obj{"type": "text", "text": "Findings: auth uses JWT middleware."},
			obj{"type": "text", "text": "Entry point is `src/auth.rs`."},
		}}}}}),
	), &run)
	must(t, err)
	if len(msg.ToolCalls) != 1 || msg.ToolCalls[0].Name != "Task" || *msg.ToolCalls[0].Output != "Findings: auth uses JWT middleware.\nEntry point is `src/auth.rs`." {
		t.Fatalf("tool calls = %+v", msg.ToolCalls)
	}
}

func TestParseRunTracksSubagentUsageFromProgressAndResult(t *testing.T) {
	run := sampleRun()
	id := "toolu_agent"
	taskUse := jsonLine(obj{"type": "assistant", "message": obj{"content": arr{obj{"type": "tool_use", "id": id, "name": "Agent", "input": obj{"description": "Research", "prompt": "Look it up"}}}}})
	subTurn := jsonLine(obj{"type": "assistant", "parent_tool_use_id": id, "message": obj{"model": "claude-sonnet-5-5", "content": arr{obj{"type": "text", "text": "ok"}}}})
	progress := jsonLine(obj{"type": "system", "subtype": "task_progress", "tool_use_id": id, "usage": obj{"total_tokens": 29316, "tool_uses": 1, "duration_ms": 4832}})
	result := jsonLine(obj{"type": "user", "message": obj{"content": arr{obj{"type": "tool_result", "tool_use_id": id, "content": "done"}}},
		"tool_use_result": obj{"status": "completed", "totalTokens": 48804, "totalToolUseCount": 8, "totalDurationMs": 61421, "resolvedModel": "claude-opus-5-5"}})

	live, err := ParseRunToMessage(lines(taskUse, subTurn, progress), &run)
	must(t, err)
	want := model.SubagentUsage{TotalTokens: 29316, ToolUses: 1, DurationMs: 4832, Model: core.Ptr("claude-sonnet-5-5")}
	if got := live.ToolCalls[0].SubagentUsage; got == nil || !sameSubagentUsage(*got, want) {
		t.Fatalf("live = %+v", got)
	}
	done, err := ParseRunToMessage(lines(taskUse, subTurn, progress, result), &run)
	must(t, err)
	want = model.SubagentUsage{TotalTokens: 48804, ToolUses: 8, DurationMs: 61421, Model: core.Ptr("claude-opus-5-5")}
	if got := done.ToolCalls[0].SubagentUsage; got == nil || !sameSubagentUsage(*got, want) {
		t.Fatalf("done = %+v", got)
	}
}

func TestParseRunDedupesRepeatedToolUseIDs(t *testing.T) {
	run := sampleRun()
	q := jsonLine(obj{"type": "assistant", "message": obj{"content": arr{obj{"type": "tool_use", "id": "toolu_question", "name": "AskUserQuestion", "input": obj{"questions": arr{obj{"question": "Which DB?", "options": arr{}}}}}}}})
	msg, err := ParseRunToMessage(lines(q, q), &run)
	must(t, err)
	if len(msg.ToolCalls) != 1 || len(msg.ContentBlocks) != 1 {
		t.Fatalf("calls=%d blocks=%d", len(msg.ToolCalls), len(msg.ContentBlocks))
	}
}

func TestParseRunSkipsEmptyThinkingBlocks(t *testing.T) {
	run := sampleRun()
	msg, err := ParseRunToMessage(lines(
		jsonLine(obj{"type": "assistant", "message": obj{"content": arr{obj{"type": "thinking", "thinking": ""}}}}),
		jsonLine(obj{"type": "assistant", "message": obj{"content": arr{obj{"type": "text", "text": "Hello"}}}}),
	), &run)
	must(t, err)
	if !reflect.DeepEqual(msg.ContentBlocks, []model.ContentBlock{model.TextBlock("Hello")}) {
		t.Fatalf("blocks = %+v", msg.ContentBlocks)
	}
}

func TestParseRunExtractsToolResultFromStringContent(t *testing.T) {
	run := sampleRun()
	msg, err := ParseRunToMessage(lines(
		jsonLine(obj{"type": "assistant", "message": obj{"content": arr{obj{"type": "tool_use", "id": "toolu_read_file", "name": "Read", "input": obj{"file_path": "README.md"}}}}}),
		jsonLine(obj{"type": "user", "message": obj{"content": arr{obj{"type": "tool_result", "tool_use_id": "toolu_read_file", "content": "# Hello\n\nWorld"}}}}),
	), &run)
	must(t, err)
	if *msg.ToolCalls[0].Output != "# Hello\n\nWorld" || string(msg.ToolCalls[0].Input) != `{"file_path":"README.md"}` {
		t.Fatalf("tool = %+v", msg.ToolCalls[0])
	}
}

func TestToolResultContentToStringHandlesShapes(t *testing.T) {
	cases := map[string]string{
		`"plain"`: "plain",
		`[{"type":"text","text":"a"},{"type":"image","source":{}},{"type":"text","text":"b"}]`: "a\n[image]\nb",
		`[{"type":"image","source":{}}]`: "[image]",
		`{"unexpected":true}`:            "",
	}
	for in, want := range cases {
		v, _ := decodeJSONValue([]byte(in))
		if got := ToolResultContentToString(v); got != want {
			t.Errorf("%s: %q", in, got)
		}
	}
}

func TestToolResultIsErrorOnlyFlagsTrue(t *testing.T) {
	for in, want := range map[string]bool{`{"is_error":true}`: true, `{"is_error":false}`: false, `{}`: false} {
		v, _ := decodeJSONValue([]byte(in))
		if got := ToolResultIsError(v); (got != nil) != want {
			t.Errorf("%s: %v", in, got)
		}
	}
}

func TestParseRunSkipsSubagentTextAndThinkingButKeepsItsTools(t *testing.T) {
	run := sampleRun()
	msg, err := ParseRunToMessage(lines(
		jsonLine(obj{"type": "assistant", "parent_tool_use_id": nil, "message": obj{"content": arr{
			obj{"type": "text", "text": "Main reply"}, obj{"type": "tool_use", "id": "toolu_task", "name": "Task", "input": obj{}}}}}),
		jsonLine(obj{"type": "assistant", "parent_tool_use_id": "toolu_task", "message": obj{"content": arr{
			obj{"type": "thinking", "thinking": "subagent thinking"}, obj{"type": "text", "text": "subagent text"},
			obj{"type": "tool_use", "id": "toolu_sub_read", "name": "Read", "input": obj{}}}}}),
	), &run)
	must(t, err)
	if msg.Content != "Main reply" || len(msg.ToolCalls) != 2 || *msg.ToolCalls[1].ParentToolUseID != "toolu_task" {
		t.Fatalf("msg = %+v", msg)
	}
	for _, b := range msg.ContentBlocks {
		if b.Type == model.BlockThinking {
			t.Fatal("subagent thinking kept")
		}
	}
}

func TestParseRunMarksErroredToolResults(t *testing.T) {
	run := sampleRun()
	msg, err := ParseRunToMessage(lines(
		jsonLine(obj{"type": "assistant", "message": obj{"content": arr{
			obj{"type": "tool_use", "id": "toolu_ok", "name": "Bash", "input": obj{}},
			obj{"type": "tool_use", "id": "toolu_bad", "name": "Bash", "input": obj{}}}}}),
		jsonLine(obj{"type": "user", "message": obj{"content": arr{
			obj{"type": "tool_result", "tool_use_id": "toolu_ok", "content": "fine"},
			obj{"type": "tool_result", "tool_use_id": "toolu_bad", "is_error": true, "content": "exit 1"}}}}),
	), &run)
	must(t, err)
	if msg.ToolCalls[0].IsError != nil || msg.ToolCalls[1].IsError == nil || *msg.ToolCalls[1].Output != "exit 1" {
		t.Fatalf("calls = %+v", msg.ToolCalls)
	}
}

func TestParseRunDoesNotUseErrorResultsOrAPIErrorsAsContent(t *testing.T) {
	run := sampleRun()
	content := func(ls ...string) string {
		msg, err := ParseRunToMessage(ls, &run)
		must(t, err)
		return msg.Content
	}
	if got := content(jsonLine(obj{"type": "result", "subtype": "error_max_turns", "is_error": true, "result": "Reached max turns"})); got != "" {
		t.Fatalf("error result = %q", got)
	}
	if got := content(
		jsonLine(obj{"type": "assistant", "message": obj{"content": arr{obj{"type": "text", "text": "Partial"}}}}),
		jsonLine(obj{"type": "assistant", "error": "overloaded_error", "parent_tool_use_id": nil, "message": obj{"content": arr{obj{"type": "text", "text": "API Error: Overloaded"}}}}),
		jsonLine(obj{"type": "result", "subtype": "success", "is_error": true, "result": "API Error: Overloaded"}),
	); got != "Partial" {
		t.Fatalf("api error = %q", got)
	}
	if got := content(jsonLine(obj{"type": "result", "subtype": "success", "is_error": false, "result": "Done"})); got != "Done" {
		t.Fatalf("success = %q", got)
	}
}

func TestTruncateRunOutputKeepsOnlyMetaHeader(t *testing.T) {
	path := filepath.Join(t.TempDir(), "run.jsonl")
	must(t, os.WriteFile(path, []byte("{\"_run_meta\":true,\"run_id\":\"r1\"}\nNo conversation found with session ID: abc\n"), 0o644))
	must(t, TruncateRunOutputToHeader(path))
	if got, _ := os.ReadFile(path); string(got) != "{\"_run_meta\":true,\"run_id\":\"r1\"}\n" {
		t.Fatalf("got %q", got)
	}
}

func TestParseRunDropsUnavailableAskUserQuestionErrors(t *testing.T) {
	run := sampleRun()
	msg, err := ParseRunToMessage(lines(
		jsonLine(obj{"type": "assistant", "message": obj{"content": arr{obj{"type": "tool_use", "id": "q", "name": "AskUserQuestion", "input": obj{"questions": "[]"}}}}}),
		jsonLine(obj{"type": "user", "message": obj{"content": arr{obj{"type": "tool_result", "tool_use_id": "q", "is_error": true,
			"content": "<tool_use_error>Error: No such tool available: AskUserQuestion. AskUserQuestion exists but is not enabled in this context. Use one of the available tools instead.</tool_use_error>"}}}}),
	), &run)
	must(t, err)
	if len(msg.ToolCalls) != 0 || len(msg.ContentBlocks) != 0 {
		t.Fatalf("msg = %+v", msg)
	}
}

func TestParseRunKeepsLastErroredBlockingTool(t *testing.T) {
	run := sampleRun()
	ask := func(id string) string {
		return jsonLine(obj{"type": "assistant", "message": obj{"content": arr{obj{"type": "tool_use", "id": id, "name": "AskUserQuestion", "input": obj{}}}}})
	}
	denied := func(id string) string {
		return jsonLine(obj{"type": "user", "message": obj{"content": arr{obj{"type": "tool_result", "tool_use_id": id, "is_error": true, "content": "denied"}}}})
	}
	msg, err := ParseRunToMessage(lines(ask("a"), denied("a")), &run)
	must(t, err)
	if len(msg.ToolCalls) != 1 {
		t.Fatal("the only blocking tool must stay")
	}
	msg, err = ParseRunToMessage(lines(ask("a"), denied("a"), ask("b")), &run)
	must(t, err)
	if len(msg.ToolCalls) != 1 || msg.ToolCalls[0].ID != "b" || len(msg.ContentBlocks) != 1 {
		t.Fatalf("retry: %+v", msg.ToolCalls)
	}
}

func TestParseRunSkipsClaudeCompactionSummaryText(t *testing.T) {
	run := model.RunEntry{RunID: "run-compact", UserMessage: "continue", StartedAt: 1, EndedAt: core.Ptr(uint64(2)), Status: model.RunCancelled, AssistantMessageID: core.Ptr("assistant-compact"), Cancelled: true}
	msg, err := ParseRunToMessage(lines(
		`{"type":"system","subtype":"compact_boundary","compact_metadata":{"trigger":"auto","pre_tokens":170298}}`,
		jsonLine(obj{"type": "assistant", "message": obj{"content": arr{obj{"type": "text", "text": model.ClaudeCompactionSummaryPrefix + "\n\nSummary:\n- old compacted work"}}}}),
		jsonLine(obj{"type": "assistant", "message": obj{"content": arr{obj{"type": "text", "text": "Actual partial response."}}}}),
	), &run)
	must(t, err)
	if msg.Content != "Actual partial response." || !reflect.DeepEqual(msg.ContentBlocks, []model.ContentBlock{model.TextBlock("Actual partial response.")}) {
		t.Fatalf("msg = %+v", msg)
	}
	if msg.ID != "assistant-compact" || msg.Timestamp != 2 || !msg.Cancelled {
		t.Fatalf("msg identity = %+v", msg)
	}
}

func TestParseRunRoutesMonitorTextToEventLog(t *testing.T) {
	run := model.RunEntry{UserMessage: "watch", StartedAt: 10, Status: model.RunCompleted}
	msg, err := ParseRunToMessage(lines(
		jsonLine(obj{"type": "assistant", "message": obj{"content": arr{obj{"type": "text", "text": "Arming."}, obj{"type": "tool_use", "id": "m1", "name": "Monitor", "input": obj{}}}}}),
		jsonLine(obj{"type": "system", "subtype": "task_started", "tool_use_id": "m1", "description": "tail log"}),
		jsonLine(obj{"type": "user", "message": obj{"content": arr{obj{"type": "tool_result", "tool_use_id": "m1", "content": "armed"}}}}),
		jsonLine(obj{"type": "assistant", "message": obj{"content": arr{obj{"type": "text", "text": "Watching.\n[Monitor notification] line 1\n"}}}}),
		jsonLine(obj{"type": "result", "duration_ms": 5}),
		jsonLine(obj{"type": "assistant", "message": obj{"content": arr{obj{"type": "text", "text": "tick text"}}}}),
		jsonLine(obj{"type": "system", "subtype": "task_notification", "tool_use_id": "m1", "status": "completed", "summary": "done"}),
		jsonLine(obj{"type": "assistant", "message": obj{"content": arr{obj{"type": "text", "text": "Final."}}}}),
	), &run)
	must(t, err)
	if msg.Content != "Arming.Watching.\n\n\nFinal." {
		t.Fatalf("content = %q", msg.Content)
	}
	want := "10000|task started — tail log\n10000|armed\n10000|[Monitor notification] line 1\n10005|tick text\n10005|completed — done"
	if got := msg.ToolCalls[0].Output; got == nil || *got != want {
		t.Fatalf("monitor output = %q", deref(got))
	}
}

func deref(p *string) string {
	if p == nil {
		return "<nil>"
	}
	return *p
}

func TestParseISO8601Ms(t *testing.T) {
	for in, want := range map[string]uint64{
		"1970-01-01T00:00:00Z":      0,
		"2024-02-29T12:34:56.789Z":  1709210096789,
		"2024-02-29T12:34:56.7Z":    1709210096700,
		"2024-02-29T12:34:56.1234Z": 1709210096123,
	} {
		if got, ok := parseISO8601Ms(in); !ok || got != want {
			t.Errorf("%s = %d %v", in, got, ok)
		}
	}
	if _, ok := parseISO8601Ms("not a date at all!!"); ok {
		t.Error("garbage parsed")
	}
}

func TestLooksLikePlanContentAndNormalizeCursorContent(t *testing.T) {
	steps := strings.Repeat("filler text to pass the minimum length. ", 8) + "\n1. one\n2. two\n3. three\n- four\n"
	if !LooksLikePlanContent(steps) || LooksLikePlanContent("1. a\n2. b\n3. c\n4. d") {
		t.Fatal("LooksLikePlanContent")
	}
	text := "In this session, I can see three user questions from you:\n\n1. Broken intro\n\nThat’s the full conversational content we’ve exchanged so farIn this session, I can see three user questions from you:\n\n1. Clean intro\n\nThat’s the full conversational content we’ve exchanged so far."
	want := "In this session, I can see three user questions from you:\n\n1. Clean intro\n\nThat’s the full conversational content we’ve exchanged so far."
	if got := NormalizeCursorContent(text); got != want {
		t.Fatalf("normalize = %q", got)
	}
}
