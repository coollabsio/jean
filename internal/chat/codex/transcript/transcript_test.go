package transcript

import (
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/chat/codex/internal/jv"
	"github.com/coollabsio/jean/internal/chat/model"
)

func runEntry(mode string, status model.RunStatus, cancelled bool) *model.RunEntry {
	run := &model.RunEntry{RunID: "run-1", UserMessageID: "u1", UserMessage: "hi", StartedAt: 1, Status: status, Cancelled: cancelled}
	ended := uint64(2)
	run.EndedAt = &ended
	assistant := "assistant-1"
	run.AssistantMessageID = &assistant
	if mode != "" {
		run.ExecutionMode = &mode
	}
	return run
}

func parse(t *testing.T, run *model.RunEntry, lines ...string) model.ChatMessage {
	t.Helper()
	msg, err := ParseRunToMessage(lines, run)
	if err != nil {
		t.Fatal(err)
	}
	return msg
}

func tool(t *testing.T, msg model.ChatMessage, match func(model.ToolCall) bool) model.ToolCall {
	t.Helper()
	for _, tc := range msg.ToolCalls {
		if match(tc) {
			return tc
		}
	}
	t.Fatalf("no matching tool in %+v", msg.ToolCalls)
	return model.ToolCall{}
}

func named(name string) func(model.ToolCall) bool {
	return func(tc model.ToolCall) bool { return tc.Name == name }
}

func withID(id string) func(model.ToolCall) bool {
	return func(tc model.ToolCall) bool { return tc.ID == id }
}

// at reads a nested input field: strings index objects, ints index arrays.
func at(tc model.ToolCall, path ...any) any {
	v := jv.FromValue(tc.Input)
	for _, p := range path {
		switch k := p.(type) {
		case string:
			v = jv.Get(v, k)
		case int:
			v = jv.Index(v, k)
		}
	}
	return v
}

func blocksString(blocks []model.ContentBlock) string {
	var parts []string
	for _, b := range blocks {
		switch b.Type {
		case model.BlockText:
			parts = append(parts, "text:"+b.Text)
		case model.BlockToolUse:
			parts = append(parts, "tool:"+b.ToolCallID)
		case model.BlockThinking:
			parts = append(parts, "thinking:"+b.Thinking)
		case model.BlockUserInput:
			parts = append(parts, "user:"+b.Text)
		}
	}
	return strings.Join(parts, " | ")
}

func TestRetryableCodexErrorsAreNotTerminal(t *testing.T) {
	for in, want := range map[string]bool{`{"willRetry":true}`: true, `{"willRetry":false}`: false, `{}`: false} {
		v, _ := jv.DecodeString(in)
		if ErrorWillRetry(v) != want {
			t.Errorf("ErrorWillRetry(%s) != %v", in, want)
		}
	}
}

func TestParseRunUpdatesFileChangeFromPatchUpdated(t *testing.T) {
	msg := parse(t, runEntry("", model.RunCompleted, false),
		`{"type":"item.started","item":{"id":"fc-1","type":"file_change","changes":[]}}`,
		`{"type":"item.file_change.patch_updated","item_id":"fc-1","changes":[{"path":"src/lib.rs","kind":{"type":"update"},"diff":"@@ -1 +1 @@\n-old\n+new\n"}]}`,
	)
	fc := tool(t, msg, named("FileChange"))
	if at(fc, 0, "path") != "src/lib.rs" || !strings.Contains(at(fc, 0, "diff").(string), "+new") {
		t.Fatalf("file change input = %s", fc.Input)
	}
	if len(msg.ToolCalls) != 1 || blocksString(msg.ContentBlocks) != "tool:fc-1" {
		t.Fatalf("tools %d, blocks %s", len(msg.ToolCalls), blocksString(msg.ContentBlocks))
	}
}

func TestParseRunDedupesSnapshotAndLiveIDsForSameText(t *testing.T) {
	msg := parse(t, runEntry("", model.RunCompleted, false),
		`{"type":"item.completed","item":{"id":"msg_abc","type":"agent_message","text":"Hello"}}`,
		`{"type":"item.completed","item":{"id":"item-2","type":"agent_message","text":"Hello"}}`,
		`{"type":"item.completed","item":{"id":"rs_abc","type":"reasoning","text":"thinking…"}}`,
		`{"type":"item.completed","item":{"id":"item-1","type":"reasoning","text":"thinking…"}}`,
	)
	if msg.Content != "Hello" || blocksString(msg.ContentBlocks) != "text:Hello | thinking:thinking…" {
		t.Fatalf("content %q blocks %s", msg.Content, blocksString(msg.ContentBlocks))
	}
}

func TestParseRunKeepsRepeatedTextFromDistinctRealIDs(t *testing.T) {
	msg := parse(t, runEntry("", model.RunCompleted, false),
		`{"type":"item.completed","item":{"id":"msg_a","type":"agent_message","text":"Done."}}`,
		`{"type":"item.completed","item":{"id":"msg_b","type":"agent_message","text":"Done."}}`,
	)
	if msg.Content != "Done.Done." {
		t.Fatalf("content = %q", msg.Content)
	}
}

func TestNormalizeItemTypesSupportsV2Items(t *testing.T) {
	item, _ := jv.DecodeString(`{"id":"call-1","type":"subAgentActivity","kind":"started","agentThreadId":"agent-1","agentPath":"/root/reviewer"}`)
	got := jv.Marshal(NormalizeItemTypes(item))
	if got != `{"agent_path":"/root/reviewer","agent_thread_id":"agent-1","id":"call-1","kind":"started","type":"sub_agent_activity"}` {
		t.Fatalf("normalized = %s", got)
	}
	if jv.StrOr(item, "type", "") != "subAgentActivity" {
		t.Fatal("NormalizeItemTypes must not modify its input")
	}
	raw, _ := jv.DecodeString(`{"type":"imageGeneration","id":"ig-1","status":"completed","result":"ok","revisedPrompt":"a cat","savedPath":"/tmp/cat.png"}`)
	n := NormalizeItemTypes(raw)
	if jv.StrOr(n, "type", "") != "image_generation" || jv.StrOr(n, "revised_prompt", "") != "a cat" || jv.StrOr(n, "saved_path", "") != "/tmp/cat.png" {
		t.Fatalf("normalized = %s", jv.Marshal(n))
	}
}

func TestParseRunSurfacesSubAgentActivityAndSettlesItByRunState(t *testing.T) {
	line := `{"type":"item.completed","item":{"id":"call-1","type":"subAgentActivity","kind":"started","agentThreadId":"agent-1","agentPath":"/root/reviewer","model":"gpt-5.4","reasoningEffort":"high"}}`

	done := tool(t, parse(t, runEntry("", model.RunCompleted, false), line), named("SpawnAgent"))
	if at(done, "receiver_thread_ids", 0) != "agent-1" || at(done, "prompt") != "/root/reviewer" || at(done, "agent_path") != "/root/reviewer" {
		t.Fatalf("input = %s", done.Input)
	}
	if at(done, "agents_states", "agent-1", "status") != "completed" || *done.Output != "completed" {
		t.Fatalf("a finished parent settles the agent: %s", done.Input)
	}

	live := tool(t, parse(t, runEntry("", model.RunRunning, false), line), named("SpawnAgent"))
	if at(live, "agents_states", "agent-1", "status") != "running" || at(live, "model") != "gpt-5.4" || at(live, "reasoning_effort") != "high" {
		t.Fatalf("live run input = %s", live.Input)
	}
}

func TestParseRunInterruptsUnfinishedSubagentsWhenCancelled(t *testing.T) {
	msg := parse(t, runEntry("", model.RunCancelled, true),
		`{"type":"item.completed","item":{"id":"call-1","type":"subAgentActivity","kind":"started","agentThreadId":"agent-1","agentPath":"/root/reviewer"}}`,
		`{"type":"item.started","item":{"id":"call-2","type":"collabAgentToolCall","tool":"spawnAgent","status":"completed","receiverThreadIds":["agent-2"],"prompt":"Keep this failure","agentsStates":{"agent-2":{"status":"errored","message":"boom"}}}}`,
	)
	started, failed := tool(t, msg, withID("call-1")), tool(t, msg, withID("call-2"))
	if at(started, "agents_states", "agent-1", "status") != "interrupted" ||
		at(started, "agents_states", "agent-1", "message") != "Interrupted before completion" {
		t.Fatalf("started = %s", started.Input)
	}
	if at(failed, "agents_states", "agent-2", "status") != "errored" || at(failed, "agents_states", "agent-2", "message") != "boom" {
		t.Fatalf("failed = %s", failed.Input)
	}
	if failed.Name != "SpawnAgent" {
		t.Fatalf("collab tool name = %s", failed.Name)
	}
}

func TestParseCancelledRunIgnoresDuplicateCompletedAgentMessage(t *testing.T) {
	msg := parse(t, runEntry("plan", model.RunCancelled, true),
		`{"type":"item.completed","item":{"type":"agent_message","text":"Same text"}}`,
		`{"type":"item.completed","item":{"type":"agent_message","text":"Same text"}}`,
	)
	if msg.Content != "Same text" || blocksString(msg.ContentBlocks) != "text:Same text" {
		t.Fatalf("content %q blocks %s", msg.Content, blocksString(msg.ContentBlocks))
	}
	if msg.ID != "assistant-1" || msg.Timestamp != 2 || !msg.Cancelled || msg.Role != model.RoleAssistant {
		t.Fatalf("message metadata = %+v", msg)
	}
}

func TestParseRunOrdersSteeredUserMessageBetweenItems(t *testing.T) {
	msg := parse(t, runEntry("build", model.RunCompleted, false),
		`{"type":"item.completed","item":{"type":"agent_message","text":"Before steer"}}`,
		`{"type":"steered_user_message","text":"also check tests"}`,
		`{"type":"item.completed","item":{"type":"agent_message","text":"After steer"}}`,
	)
	if got := blocksString(msg.ContentBlocks); got != "text:Before steer | user:also check tests | text:After steer" {
		t.Fatalf("blocks = %s", got)
	}
	if strings.Contains(msg.Content, "also check tests") {
		t.Fatal("steered text leaked into the assistant content")
	}
}

func TestParsePlanRunPreservesAgentMessageTextBlocks(t *testing.T) {
	msg := parse(t, runEntry("plan", model.RunCompleted, false),
		`{"type":"item.plan.delta","item_id":"plan-1","delta":"Partial plan"}`,
		`{"type":"item.completed","item":{"id":"plan-1","type":"plan","text":"Final plan"}}`,
		`{"type":"item.completed","item":{"type":"agent_message","text":"Text between commands"}}`,
	)
	if msg.Content != "Text between commands" {
		t.Fatalf("content = %q", msg.Content)
	}
	if got := blocksString(msg.ContentBlocks); got != "tool:codex-plan-plan-1 | text:Text between commands" {
		t.Fatalf("blocks = %s", got)
	}
	if plan := tool(t, msg, named(PlanToolName)); at(plan, "plan") != "Final plan" || at(plan, "plan_preview") != nil {
		t.Fatalf("plan = %s", plan.Input)
	}
}

func TestParsePlanRunMergesSplitPlanToolsAndEnrichesThinBody(t *testing.T) {
	body := `Goal: fix thin Codex plans.\n\n1. Unify tool ids.\n2. Prefer richest plan body.\n3. Require detailed plan prompts.\n4. Cover with unit tests.`
	msg := parse(t, runEntry("plan", model.RunCompleted, false),
		`{"type":"turn.plan_updated","turn_id":"turn-1","explanation":"Plan created and ready for approval.","plan":[{"step":"Touch parser","status":"pending"}]}`,
		`{"type":"item.completed","item":{"id":"plan-1","type":"plan","text":"`+body+`"}}`,
		`{"type":"item.completed","item":{"type":"agent_message","text":"`+body+`"}}`,
	)
	var plans []model.ToolCall
	for _, tc := range msg.ToolCalls {
		if tc.Name == PlanToolName {
			plans = append(plans, tc)
		}
	}
	if len(plans) != 1 {
		t.Fatalf("plan tools = %d, want 1", len(plans))
	}
	want := strings.ReplaceAll(body, `\n`, "\n")
	if at(plans[0], "plan") != want {
		t.Fatalf("plan = %q", at(plans[0], "plan"))
	}
	if steps, _ := jv.AsArr(at(plans[0], "steps")); len(steps) == 0 {
		t.Fatal("checklist steps must survive the merge")
	}
}

func TestParsePlanRunEnrichesStatusOnlyPlanFromAssistantText(t *testing.T) {
	msg := parse(t, runEntry("plan", model.RunCompleted, false),
		`{"type":"turn.plan_updated","turn_id":"turn-1","explanation":"Plan created and ready for approval.","plan":[{"step":"Implement fix","status":"pending"}]}`,
		`{"type":"item.completed","item":{"type":"agent_message","text":"Goal: hand off a usable plan.\n\nFiles: jean-core/src/chat/codex.rs, tool-call-utils.ts.\nSteps: unify ids, pick richest body, strengthen prompt, add tests.\nVerify: unit tests + manual YOLO handoff."}}`,
	)
	plan, _ := at(tool(t, msg, named(PlanToolName)), "plan").(string)
	if !strings.Contains(plan, "hand off a usable plan") || !strings.Contains(plan, "tool-call-utils.ts") || strings.Contains(plan, "ready for approval") {
		t.Fatalf("plan = %q", plan)
	}
}

func TestParsePlanRunMovesPlanBlockToLatestUpdatePosition(t *testing.T) {
	msg := parse(t, runEntry("plan", model.RunCompleted, false),
		`{"type":"turn.plan_updated","turn_id":"turn-1","explanation":"First pass","plan":[{"step":"Inspect repo","status":"in_progress"}]}`,
		`{"type":"item.started","item":{"id":"cmd-1","type":"command_execution","command":"rtk git status"}}`,
		`{"type":"turn.plan_updated","turn_id":"turn-1","explanation":"Refined","plan":[{"step":"Inspect repo","status":"completed"},{"step":"Patch order","status":"inProgress"}]}`,
	)
	if len(msg.ToolCalls) != 2 || blocksString(msg.ContentBlocks) != "tool:cmd-1 | tool:codex-plan-turn-1" {
		t.Fatalf("tools %d blocks %s", len(msg.ToolCalls), blocksString(msg.ContentBlocks))
	}
	plan := tool(t, msg, withID("codex-plan-turn-1"))
	if at(plan, "explanation") != "Refined" || at(plan, "steps", 1, "status") != "in_progress" || at(plan, "source") != "codex" {
		t.Fatalf("plan = %s", plan.Input)
	}
}

func TestVisibleArtifactsOfCancelledRuns(t *testing.T) {
	withTool := []string{`{"_run_meta":true}`, `{"type":"turn.started"}`,
		`{"item":{"aggregated_output":null,"command":"rtk test","id":"call-1","status":"inProgress","type":"command_execution"},"type":"item.started"}`}
	if !RunLogHasVisibleAssistantArtifacts(withTool, false) {
		t.Fatal("a started command is a visible artifact")
	}
	userOnly := []string{`{"_run_meta":true}`, `{"type":"turn.started"}`,
		`{"item":{"content":[{"text":"continue","type":"text"}],"id":"user-1","type":"user_message"},"type":"item.completed"}`}
	if RunLogHasVisibleAssistantArtifacts(userOnly, false) {
		t.Fatal("a user message alone is not an artifact")
	}
	planDelta := []string{`{"type":"item.plan.delta","delta":"x"}`}
	if RunLogHasVisibleAssistantArtifacts(planDelta, false) || !RunLogHasVisibleAssistantArtifacts(planDelta, true) {
		t.Fatal("plan deltas count only in plan mode")
	}
}

func TestPlanSectionExtraction(t *testing.T) {
	before, plan, ok := extractProposedPlanSections("Repo inspected.\n\n<proposed_plan>\n# Fix login\n\n- Add test\n- Patch handler\n</proposed_plan>\n")
	if !ok || before != "Repo inspected." || plan != "# Fix login\n\n- Add test\n- Patch handler" {
		t.Fatalf("proposed_plan = %q, %q, %v", before, plan, ok)
	}
	before, plan, ok = ExtractPlainTextPlanSections("Intro\n\n<proposed_plan>\n- Step A\n- Step B\n</proposed_plan>\n\nPlan:\n- ignored")
	if !ok || before != "Intro" || plan != "- Step A\n- Step B" {
		t.Fatalf("tags first = %q, %q, %v", before, plan, ok)
	}
	before, plan, ok = ExtractPlainTextPlanSections("Repo inspected.\n\nPlan:\n- Implement changes\n- Add tests")
	if !ok || before != "Repo inspected." || plan != "Plan:\n- Implement changes\n- Add tests" {
		t.Fatalf("Plan: section = %q, %q, %v", before, plan, ok)
	}
	if _, _, ok := ExtractPlainTextPlanSections("Plan:\nJust prose with no list."); ok {
		t.Fatal("an unstructured plan section is not a plan")
	}
}

func TestParsePlanRunSynthesizesPlanFromPlainTextFinalAnswer(t *testing.T) {
	msg := parse(t, runEntry("plan", model.RunCompleted, false),
		`{"type":"item.completed","item":{"type":"agent_message","text":"Repo inspected.\n\nPlan:\n- Implement changes\n- Add tests"}}`,
	)
	if msg.Content != "Repo inspected.\n\nPlan:\n- Implement changes\n- Add tests" {
		t.Fatalf("content = %q", msg.Content)
	}
	plan := tool(t, msg, named(PlanToolName))
	if at(plan, "plan") != "Plan:\n- Implement changes\n- Add tests" {
		t.Fatalf("plan = %s", plan.Input)
	}
	if !strings.Contains(blocksString(msg.ContentBlocks), "tool:codex-plan-plain-text-final-answer") {
		t.Fatalf("blocks = %s", blocksString(msg.ContentBlocks))
	}
}

func TestParseNonPlanRunIgnoresPlanEvents(t *testing.T) {
	msg := parse(t, runEntry("yolo", model.RunCompleted, false),
		`{"type":"turn.plan_updated","turn_id":"turn-1","explanation":"Investigating","plan":[{"step":"Inspect repo","status":"in_progress"}]}`,
		`{"type":"item.plan.delta","item_id":"plan-1","turn_id":"turn-1","delta":"Partial plan"}`,
		`{"type":"item.started","item":{"id":"cmd-1","type":"command_execution","command":"rtk git status"}}`,
		`{"type":"item.completed","item":{"id":"cmd-1","type":"command_execution","aggregated_output":"clean"}}`,
		`{"type":"item.completed","item":{"id":"plan-1","type":"plan","text":"Final plan"}}`,
		`{"type":"item.completed","item":{"type":"agent_message","text":"Implemented fix."}}`,
	)
	if msg.Content != "Implemented fix." || len(msg.ToolCalls) != 1 || msg.ToolCalls[0].Name != "Bash" {
		t.Fatalf("message = %+v", msg)
	}
	if at(msg.ToolCalls[0], "command") != "rtk git status" || *msg.ToolCalls[0].Output != "clean" {
		t.Fatalf("bash = %s / %v", msg.ToolCalls[0].Input, msg.ToolCalls[0].Output)
	}
	if got := blocksString(msg.ContentBlocks); got != "tool:cmd-1 | text:Implemented fix." {
		t.Fatalf("blocks = %s", got)
	}
}

func TestParseRunTextFallbacks(t *testing.T) {
	msg := parse(t, runEntry("plan", model.RunCompleted, false),
		`{"type":"item.started","item":{"id":"msg-1","type":"agent_message","text":""}}`,
		`{"type":"item.completed","item":{"id":"msg-1","type":"agent_message","content":[{"type":"text","text":"Final answer"}]}}`,
	)
	if msg.Content != "Final answer" || !strings.Contains(blocksString(msg.ContentBlocks), "text:Final answer") {
		t.Fatalf("content blocks fallback: %q %s", msg.Content, blocksString(msg.ContentBlocks))
	}
	msg = parse(t, runEntry("plan", model.RunCompleted, false),
		`{"type":"item.started","item":{"id":"msg-1","type":"agent_message","text":""}}`,
		`{"type":"turn.completed","output":[{"type":"output_text","text":"Recovered from turn output"}]}`,
	)
	if msg.Content != "Recovered from turn output" || !strings.Contains(blocksString(msg.ContentBlocks), "text:Recovered from turn output") {
		t.Fatalf("turn output fallback: %q %s", msg.Content, blocksString(msg.ContentBlocks))
	}
}

func TestInformationalTools(t *testing.T) {
	item, _ := jv.DecodeString(`{"id":"ws-1","type":"web_search","query":"tauri v2 plugins","action":{"type":"search","query":"tauri v2 plugins"},"results":[{"title":"Tauri docs","url":"https://v2.tauri.app"}]}`)
	input := InformationalToolInput("web_search", item)
	if jv.Marshal(input) != `{"action":{"query":"tauri v2 plugins","type":"search"},"query":"tauri v2 plugins","results":[{"title":"Tauri docs","url":"https://v2.tauri.app"}]}` {
		t.Fatalf("web search input = %s", jv.Marshal(input))
	}
	if out := InformationalToolOutput("web_search", item); !strings.Contains(out, "v2.tauri.app") || !strings.HasPrefix(out, "[\n  {") {
		t.Fatalf("web search output = %q", out)
	}
	view, _ := jv.DecodeString(`{"id":"img-1","type":"image_view","path":"/tmp/screenshot.png"}`)
	if jv.Marshal(InformationalToolInput("image_view", view)) != `{"path":"/tmp/screenshot.png"}` || InformationalToolOutput("image_view", view) != "/tmp/screenshot.png" {
		t.Fatal("image view")
	}
	open, _ := jv.DecodeString(`{"id":"ws-2","type":"web_search","query":"","action":{"type":"openPage","url":"https://example.com/docs"}}`)
	if out := InformationalToolOutput("web_search", open); out != "Opened https://example.com/docs" {
		t.Fatalf("open page output = %q", out)
	}
	compaction, _ := jv.DecodeString(`{"type":"context_compaction"}`)
	if InformationalToolOutput("context_compaction", compaction) != "Context compacted" {
		t.Fatal("compaction fallback")
	}
}

func TestParseRunSurfacesWebSearchQueryAndResults(t *testing.T) {
	msg := parse(t, runEntry("", model.RunCompleted, false),
		`{"type":"item.started","item":{"id":"ws-1","type":"webSearch","query":"tauri plugins"}}`,
		`{"type":"item.completed","item":{"id":"ws-1","type":"webSearch","query":"tauri plugins","results":[{"title":"Docs","url":"https://v2.tauri.app"}]}}`,
		`{"type":"item.completed","item":{"id":"msg-1","type":"agentMessage","text":"Found docs."}}`,
		`{"type":"turn.completed"}`,
	)
	web := tool(t, msg, named("CodexWebSearch"))
	if at(web, "query") != "tauri plugins" || web.Output == nil || !strings.Contains(*web.Output, "Docs") {
		t.Fatalf("web = %s / %v", web.Input, web.Output)
	}
	if got := blocksString(msg.ContentBlocks); got != "tool:ws-1 | text:Found docs." {
		t.Fatalf("blocks = %s", got)
	}
}

func TestParseRunMapsCollabAndMCPTools(t *testing.T) {
	msg := parse(t, runEntry("", model.RunCompleted, false),
		`{"type":"item.started","item":{"id":"mcp-1","type":"mcpToolCall","server":"jean","tool":"get_usage","arguments":{"x":1}}}`,
		`{"type":"item.completed","item":{"id":"mcp-1","type":"mcpToolCall","output":{"ok":true}}}`,
		`{"type":"item.started","item":{"id":"c-1","type":"collabAgentToolCall","tool":"wait"}}`,
		`{"type":"item.completed","item":{"id":"c-1","type":"collabAgentToolCall","tool":"wait","agentsStates":{"b":{"status":"completed","message":"done"},"a":{"status":"running"}}}}`,
	)
	mcp := tool(t, msg, withID("mcp-1"))
	if mcp.Name != "mcp:jean:get_usage" || string(mcp.Input) != `{"x":1}` || *mcp.Output != `{"ok":true}` {
		t.Fatalf("mcp = %s %s %v", mcp.Name, mcp.Input, *mcp.Output)
	}
	collab := tool(t, msg, withID("c-1"))
	if collab.Name != "WaitForAgents" || *collab.Output != "a: running\nb: completed — done" {
		t.Fatalf("collab = %s %q", collab.Name, *collab.Output)
	}
}

func TestMCPToolOutput(t *testing.T) {
	for in, want := range map[string]string{
		`{"result":{"content":[{"type":"text","text":"/tmp/a.png"},{"type":"image","data":"aGk="}]},"error":null}`: "/tmp/a.png\n[image]",
		`{"result":null,"error":{"message":"no browser"}}`:                                                         "no browser",
		`{"output":"old"}`: "old",
		`{}`:               "",
	} {
		v, _ := jv.DecodeString(in)
		if got := MCPToolOutput(v); got != want {
			t.Errorf("%s = %q, want %q", in, got, want)
		}
	}
}

func TestErrorHelpers(t *testing.T) {
	for in, want := range map[string]string{
		`{"error":"plain"}`:              "plain",
		`{"error":{"message":"nested"}}`: "nested",
		`{"error":{"code":5}}`:           `{"code":5}`,
		`{"error":null}`:                 "null",
	} {
		v, _ := jv.DecodeString(in)
		if got, ok := ErrorMessage(v); !ok || got != want {
			t.Errorf("ErrorMessage(%s) = %q, %v", in, got, ok)
		}
	}
	if _, ok := ErrorMessage(map[string]any{}); ok {
		t.Error("no error field")
	}
	if FormatUserError("x refresh_token_invalidated") != "Your Codex login session has expired. Please sign in again in Settings > General." ||
		FormatUserError("HTTP 401 Unauthorized") != "Codex authentication failed. Please sign in again in Settings > General." ||
		FormatUserError("boom") != "Codex error: boom" {
		t.Fatal("FormatUserError")
	}
}
