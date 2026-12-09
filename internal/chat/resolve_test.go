package chat

import (
	"context"
	"github.com/coollabsio/jean/internal/core"
	"slices"
	"testing"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/projects"
)

func optEqual[T comparable](a, b *T) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func show[T any](p *T) any {
	if p == nil {
		return "<nil>"
	}
	return *p
}

// --- resolve_send_* ---

func TestResolveSendProviderUsesDefaultOnlyWhenNothingWasChosen(t *testing.T) {
	def := func() *string { return core.Ptr("OpenRouter") }
	cases := []struct {
		name              string
		explicit, session *string
		backendDefault    func() *string
		want              *string
	}{
		// New session: no explicit or saved choice, so the default applies.
		{"nothing chosen", nil, nil, def, core.Ptr("OpenRouter")},
		{"blank session", nil, core.Ptr("  "), def, core.Ptr("OpenRouter")},
		// Saved built-in choice blocks the default.
		{"saved anthropic", nil, core.Ptr("__anthropic__"), def, nil},
		{"explicit default", core.Ptr("__default__"), nil, def, nil},
		// Explicit value wins over the saved choice.
		{"explicit wins", core.Ptr("MiniMax"), core.Ptr("__anthropic__"), def, core.Ptr("MiniMax")},
		{"saved custom", nil, core.Ptr("MiniMax"), def, core.Ptr("MiniMax")},
		// Default set to the built-in provider.
		{"default anthropic", nil, nil, func() *string { return core.Ptr("__anthropic__") }, nil},
	}
	for _, c := range cases {
		if got := resolveSendProvider(c.explicit, c.session, c.backendDefault); !optEqual(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, show(got), show(c.want))
		}
	}
}

func TestResolveSendReasoningClaudeThinkingSendIgnoresSavedEffort(t *testing.T) {
	thinking, effort := resolveSendReasoning(model.BackendClaude, core.Ptr(model.ThinkingUltrathink), nil, nil, core.Ptr(model.EffortMedium))
	if !optEqual(thinking, core.Ptr(model.ThinkingUltrathink)) || effort != nil {
		t.Errorf("got (%v, %v), want (ultrathink, nil)", show(thinking), show(effort))
	}
}

func TestResolveSendReasoningFallsBackWhenSendHasNoLevels(t *testing.T) {
	thinking, effort := resolveSendReasoning(model.BackendClaude, nil, nil, core.Ptr(model.ThinkingThink), core.Ptr(model.EffortHigh))
	if !optEqual(thinking, core.Ptr(model.ThinkingThink)) || !optEqual(effort, core.Ptr(model.EffortHigh)) {
		t.Errorf("claude: got (%v, %v), want (think, high)", show(thinking), show(effort))
	}
	thinking, effort = resolveSendReasoning(model.BackendCodex, core.Ptr(model.ThinkingOff), nil, nil, core.Ptr(model.EffortHigh))
	if !optEqual(thinking, core.Ptr(model.ThinkingOff)) || !optEqual(effort, core.Ptr(model.EffortHigh)) {
		t.Errorf("codex: got (%v, %v), want (off, high)", show(thinking), show(effort))
	}
}

func TestResolveSendModelPrefersExplicitOverSessionAndPrefs(t *testing.T) {
	got := resolveSendModel(core.Ptr("claude-fable-5"), core.Ptr("claude-opus-4-8[1m]"), core.Ptr("claude-sonnet-4-6[1m]"))
	if !optEqual(got, core.Ptr("claude-fable-5")) {
		t.Errorf("got %v", show(got))
	}
}

func TestResolveSendModelFallsBackToSessionSelectedModel(t *testing.T) {
	// MCP set_session_model then send_chat_message without a model.
	if got := resolveSendModel(nil, core.Ptr("claude-fable-5"), core.Ptr("claude-opus-4-8[1m]")); !optEqual(got, core.Ptr("claude-fable-5")) {
		t.Errorf("omitted: got %v", show(got))
	}
	// A blank explicit model counts as omitted.
	if got := resolveSendModel(core.Ptr("   "), core.Ptr("claude-fable-5"), nil); !optEqual(got, core.Ptr("claude-fable-5")) {
		t.Errorf("blank: got %v", show(got))
	}
}

func TestResolveSendModelFallsBackToPreferencesDefault(t *testing.T) {
	if got := resolveSendModel(nil, nil, core.Ptr("claude-sonnet-4-6[1m]")); !optEqual(got, core.Ptr("claude-sonnet-4-6[1m]")) {
		t.Errorf("got %v", show(got))
	}
	if got := resolveSendModel(nil, core.Ptr(""), nil); got != nil {
		t.Errorf("got %v, want nil", show(got))
	}
}

func TestResolveSendExecutionModeFallsBackToSession(t *testing.T) {
	cases := []struct {
		explicit, session, def, want *string
	}{
		{core.Ptr("yolo"), core.Ptr("plan"), nil, core.Ptr("yolo")},
		{nil, core.Ptr("build"), nil, core.Ptr("build")},
		{core.Ptr(""), core.Ptr("plan"), nil, core.Ptr("plan")},
		// A session without a selection (e.g. created via MCP) uses the default.
		{nil, nil, core.Ptr("yolo"), core.Ptr("yolo")},
		{nil, core.Ptr("build"), core.Ptr("yolo"), core.Ptr("build")},
	}
	for i, c := range cases {
		if got := resolveSendExecutionMode(c.explicit, c.session, c.def); !optEqual(got, c.want) {
			t.Errorf("case %d: got %v, want %v", i, show(got), show(c.want))
		}
	}
}

// --- turn outcome rules ---

func TestUnavailableAskUserQuestionErrorIsNotPendingInput(t *testing.T) {
	tool := model.ToolCall{
		ID:     "toolu_unavailable_question",
		Name:   "AskUserQuestion",
		Output: core.Ptr("<tool_use_error>Error: No such tool available: AskUserQuestion. AskUserQuestion exists but is not enabled in this context. Use one of the available tools instead.</tool_use_error>"),
	}
	if isPendingBlockingToolCall(&tool) {
		t.Error("an unavailable AskUserQuestion must not wait for input")
	}
}

func TestYoloExitPlanModeIsNotPendingApproval(t *testing.T) {
	tool := model.ToolCall{ID: "toolu_exit_plan", Name: "ExitPlanMode"}
	if isPendingBlockingToolCallForMode(&tool, "yolo") {
		t.Error("yolo: ExitPlanMode must not wait")
	}
	if !isPendingBlockingToolCallForMode(&tool, "build") {
		t.Error("build: ExitPlanMode must wait")
	}
}

func TestNormalCompletionStateDoesNotMarkSessionReviewing(t *testing.T) {
	session := model.NewSession("Normal turn", 0, model.BackendClaude)
	session.WaitingForInput = true
	session.WaitingForInputType = core.Ptr("plan")
	session.IsReviewing = true

	applyNonWaitingCompletionState(&session)

	if session.WaitingForInput || session.WaitingForInputType != nil || session.IsReviewing {
		t.Errorf("waiting %v, type %v, reviewing %v", session.WaitingForInput, show(session.WaitingForInputType), session.IsReviewing)
	}
}

func TestCodexPlanModeContentWaitsForApprovalWithoutPlanTool(t *testing.T) {
	if !planModeContentWaitsForApproval(model.BackendCodex, "plan", true, false) {
		t.Error("Codex plan-mode content without a plan tool must wait")
	}
}

func TestPlanModeContentWaitingDoesNotOverrideExistingPlanToolsOrNonPlanModes(t *testing.T) {
	cases := []struct {
		backend     model.Backend
		mode        string
		hasPlanTool bool
		want        bool
	}{
		{model.BackendCodex, "plan", true, false},
		{model.BackendCodex, "build", false, false},
		{model.BackendClaude, "plan", false, true},
		{model.BackendCursor, "plan", false, false},
		{model.BackendCommandcode, "plan", false, false},
		// Grok research preambles must not auto-wait; only ExitPlanMode tools do.
		{model.BackendGrok, "plan", false, false},
	}
	for _, c := range cases {
		if got := planModeContentWaitsForApproval(c.backend, c.mode, true, c.hasPlanTool); got != c.want {
			t.Errorf("%v %s planTool=%v: got %v, want %v", c.backend, c.mode, c.hasPlanTool, got, c.want)
		}
	}
}

func TestQueuedPromptSkipsPlanWaitButNotQuestions(t *testing.T) {
	cases := []struct{ queued, question, planWait, want bool }{
		{true, false, true, true},
		{false, false, true, false},
		{true, true, true, false},
		{true, false, false, false},
	}
	for _, c := range cases {
		if got := queuedPromptSkipsPlanWait(c.queued, c.question, c.planWait); got != c.want {
			t.Errorf("%+v: got %v", c, got)
		}
	}
}

func TestClaudeResumeIDRequiresAssistantPayload(t *testing.T) {
	if got := resumeIDForPersistedClaudeRun(model.BackendClaude, "claude-session-1", false); got != nil {
		t.Errorf("no payload: got %v, want nil", *got)
	}
	if got := resumeIDForPersistedClaudeRun(model.BackendClaude, "claude-session-1", true); !optEqual(got, core.Ptr("claude-session-1")) {
		t.Errorf("payload: got %v", show(got))
	}
}

func TestDevinCancelledTurnDoesNotRemoveReplacementInput(t *testing.T) {
	session := model.NewSession("Devin", 0, model.BackendDevin)
	session.Messages = append(session.Messages, model.ChatMessage{ID: "new-user", Role: model.RoleUser})

	if undoCancelledUserMessage(&session, "old-user") {
		t.Error("undo of an older message must not remove the replacement")
	}
	if session.Messages[0].ID != "new-user" {
		t.Errorf("messages[0] = %q", session.Messages[0].ID)
	}
	if !undoCancelledUserMessage(&session, "new-user") {
		t.Error("undo of the last user message must succeed")
	}
	if len(session.Messages) != 0 {
		t.Errorf("messages = %d, want 0", len(session.Messages))
	}
	if undoCancelledUserMessage(&session, "new-user") {
		t.Error("second undo must report nothing removed")
	}
}

func TestCommandcodeModelImpliesCommandcodeBackend(t *testing.T) {
	if got := inferBackendFromModel("commandcode/deepseek/deepseek-v4-flash", model.BackendClaude); got != model.BackendCommandcode {
		t.Errorf("got %v, want commandcode", got)
	}
}

func TestKiroModelImpliesKiroBackendButBareAutoDoesNot(t *testing.T) {
	if got := inferBackendFromModel("kiro/auto", model.BackendClaude); got != model.BackendKiro {
		t.Errorf("got %v, want kiro", got)
	}
	if got := inferBackendFromModel("auto", model.BackendOpencode); got != model.BackendOpencode {
		t.Errorf("got %v, want opencode", got)
	}
}

// --- ensure_session_can_run ---

func TestEnsureSessionCanRunAllowsActiveSessionAndWorktree(t *testing.T) {
	if err := ensureSessionCanRun("sess-1", nil, "wt-1", nil); err != nil {
		t.Errorf("got %v", err)
	}
}

func TestEnsureSessionCanRunRejectsDeletedSession(t *testing.T) {
	err := ensureSessionCanRun("sess-1", core.Ptr(uint64(123)), "wt-1", nil)
	if err == nil || err.Error() != "Session was deleted and cannot run (sessionId: sess-1)." {
		t.Errorf("got %v", err)
	}
}

func TestEnsureSessionCanRunRejectsInactiveWorktree(t *testing.T) {
	err := ensureSessionCanRun("sess-1", nil, "wt-1", core.Ptr(uint64(456)))
	if err == nil || err.Error() != "Worktree is no longer active and cannot run sessions (worktreeId: wt-1)." {
		t.Errorf("got %v", err)
	}
}

func TestEnsureSessionCanRunPrefersSessionError(t *testing.T) {
	err := ensureSessionCanRun("sess-1", core.Ptr(uint64(1)), "wt-1", core.Ptr(uint64(2)))
	if err == nil || err.Error() != "Session was deleted and cannot run (sessionId: sess-1)." {
		t.Errorf("got %v", err)
	}
}

// --- persist_salvaged_resume_id ---

func TestNativeTerminalResumeIDsAreSavedOnTheBackendSpecificField(t *testing.T) {
	claude := model.NewSession("Claude", 0, model.BackendClaude)
	setResumeID(&claude, model.BackendClaude, "claude-session")
	if !optEqual(claude.ClaudeSessionID, core.Ptr("claude-session")) {
		t.Errorf("claude: got %v", show(claude.ClaudeSessionID))
	}

	codex := model.NewSession("Codex", 0, model.BackendCodex)
	setResumeID(&codex, model.BackendCodex, "codex-thread")
	if !optEqual(codex.CodexThreadID, core.Ptr("codex-thread")) {
		t.Errorf("codex: got %v", show(codex.CodexThreadID))
	}

	opencode := model.NewSession("OpenCode", 0, model.BackendOpencode)
	setResumeID(&opencode, model.BackendOpencode, "opencode-session")
	if !optEqual(opencode.OpencodeSessionID, core.Ptr("opencode-session")) {
		t.Errorf("opencode: got %v", show(opencode.OpencodeSessionID))
	}
}

// --- auto naming ---

func namingTestWorktree(branch string, baseBranch *string) *projects.Worktree {
	return &projects.Worktree{
		ID: "worktree-id", ProjectID: "project-id", Name: branch, Path: "/tmp/worktree",
		Branch: branch, BaseBranch: baseBranch, SessionType: projects.SessionWorktree,
	}
}

func TestExistingBranchWorktreeIsNotAutomaticallyRenamed(t *testing.T) {
	if shouldAutoNameBranch(namingTestWorktree("existing-feature", core.Ptr("existing-feature"))) {
		t.Error("an existing-branch worktree must keep its name")
	}
}

func TestCustomWorktreeNameIsNotAutomaticallyRenamed(t *testing.T) {
	if shouldAutoNameBranch(namingTestWorktree("random-workspace", core.Ptr("main"))) {
		t.Error("a custom name must be kept")
	}
}

func TestGeneratedWorkspaceNameCanBeAutomaticallyRenamed(t *testing.T) {
	if !shouldAutoNameBranch(namingTestWorktree("fuzzy-tiger", core.Ptr("main"))) {
		t.Error("a generated name must be renamed")
	}
}

func TestIssueWorktreeNameIsNotAutomaticallyRenamed(t *testing.T) {
	worktree := namingTestWorktree("issue-42-fix-login", core.Ptr("main"))
	worktree.IssueNumber = core.Ptr(uint32(42))
	if shouldAutoNameBranch(worktree) {
		t.Error("an issue worktree must keep its name")
	}
}

func TestSessionHasNoPriorUserMessagesUsesMessageCount(t *testing.T) {
	session := model.NewSession("Session 1", 0, model.BackendClaude)
	session.MessageCount = core.Ptr(uint32(0))
	session.Messages = nil // run-log path: messages are always empty
	if !sessionHasNoPriorUserMessages(&session) {
		t.Error("message_count 0 must count as no prior messages")
	}
	session.MessageCount = core.Ptr(uint32(2))
	if sessionHasNoPriorUserMessages(&session) {
		t.Error("message_count 2 must count as prior messages")
	}
}

func TestSessionHasNoPriorUserMessagesFallsBackToTotalRuns(t *testing.T) {
	session := model.NewSession("Session 1", 0, model.BackendClaude)
	session.MessageCount = nil
	session.TotalRuns = 0
	if !sessionHasNoPriorUserMessages(&session) {
		t.Error("no runs must count as no prior messages")
	}
	session.TotalRuns = 1
	if sessionHasNoPriorUserMessages(&session) {
		t.Error("one run must count as prior messages")
	}
}

func TestSessionHasNoPriorUserMessagesFallsBackToInMemoryMessages(t *testing.T) {
	session := model.NewSession("Session 1", 0, model.BackendClaude)
	session.MessageCount = nil
	session.TotalRuns = 0
	session.Messages = []model.ChatMessage{{ID: "m1", SessionID: session.ID, Role: model.RoleUser, Content: "hello"}}
	if sessionHasNoPriorUserMessages(&session) {
		t.Error("an in-memory user message must count as a prior message")
	}
}

// --- resume ---

func recoveredRun(sessionID string, resumable bool) store.RecoveredRun {
	return store.RecoveredRun{
		SessionID: sessionID, WorktreeID: "wt", RunID: sessionID + "-run",
		UserMessage: "hi", Resumable: resumable, StartedAt: 1,
	}
}

func TestStartupResumeTargetsEachResumableSessionOnce(t *testing.T) {
	recovered := []store.RecoveredRun{
		recoveredRun("a", true),
		recoveredRun("a", true),
		recoveredRun("b", false),
		recoveredRun("c", true),
	}
	var targets []string
	for _, run := range resumableSessions(recovered) {
		targets = append(targets, run.SessionID)
	}
	if !slices.Equal(targets, []string{"a", "c"}) {
		t.Errorf("targets = %v, want [a c]", targets)
	}
}

func TestResumeSessionIsSkippedWhileAnotherResumeHoldsTheSession(t *testing.T) {
	rt := newTestRuntime(t)
	metadata := model.NewSessionMetadata("guarded", "wt", "Session", 0)
	metadata.Runs = append(metadata.Runs, model.RunEntry{
		RunID: "guarded-run", UserMessageID: "guarded-user", UserMessage: "hi",
		ExecutionMode: core.Ptr("build"), StartedAt: 10, Status: model.RunResumable, CodexThreadID: core.Ptr("thread-1"),
	})
	if err := store.SaveMetadata(rt, &metadata); err != nil {
		t.Fatal(err)
	}

	release, ok := acquireResumeGuard("guarded")
	if !ok {
		t.Fatal("first guard must be acquired")
	}
	response, err := resumeSession(context.Background(), rt, "guarded", "wt")
	if err != nil {
		t.Fatal(err)
	}
	if response.Resumed {
		t.Error("resume must be skipped while another resume holds the session")
	}
	saved, err := store.LoadMetadata(rt, "guarded")
	if err != nil || saved == nil {
		t.Fatalf("LoadMetadata = %v, %v", saved, err)
	}
	if saved.Runs[0].Status != model.RunResumable {
		t.Errorf("status = %v, want resumable", saved.Runs[0].Status)
	}
	release()
	release2, ok := acquireResumeGuard("guarded")
	if !ok {
		t.Fatal("guard must be free after release")
	}
	release2()
}

// --- send_chat_message arguments ---

func TestSendArgsRequestMapsThinkingLevel(t *testing.T) {
	thinking := func(level model.ThinkingLevel) *model.ThinkingLevel { return &level }
	effort := func(level model.EffortLevel) *model.EffortLevel { return &level }
	cases := []struct {
		raw          *string
		effort       *model.EffortLevel
		wantThinking *model.ThinkingLevel
		wantEffort   *model.EffortLevel
	}{
		{nil, nil, nil, nil},
		{nil, effort(model.EffortHigh), nil, effort(model.EffortHigh)},
		{core.Ptr("off"), nil, thinking(model.ThinkingOff), nil},
		// Adaptive also means adaptive effort when none was given.
		{core.Ptr("adaptive"), nil, thinking(model.ThinkingAdaptive), effort(model.EffortAdaptive)},
		{core.Ptr("adaptive"), effort(model.EffortHigh), thinking(model.ThinkingAdaptive), effort(model.EffortHigh)},
		{core.Ptr("think"), nil, thinking(model.ThinkingThink), nil},
		{core.Ptr("megathink"), nil, thinking(model.ThinkingMegathink), nil},
		{core.Ptr("ultrathink"), effort(model.EffortLow), thinking(model.ThinkingUltrathink), effort(model.EffortLow)},
		// Older frontends send Codex effort values as the thinking level.
		{core.Ptr("low"), nil, thinking(model.ThinkingOff), effort(model.EffortLow)},
		{core.Ptr("minimal"), nil, thinking(model.ThinkingOff), effort(model.EffortMinimal)},
		{core.Ptr("medium"), nil, thinking(model.ThinkingOff), effort(model.EffortMedium)},
		{core.Ptr("high"), nil, thinking(model.ThinkingOff), effort(model.EffortHigh)},
		{core.Ptr("xhigh"), nil, thinking(model.ThinkingOff), effort(model.EffortXhigh)},
		{core.Ptr("max"), nil, thinking(model.ThinkingOff), effort(model.EffortMax)},
		{core.Ptr("ultracode"), nil, thinking(model.ThinkingOff), effort(model.EffortUltracode)},
		// An explicit effort wins over the one in the thinking level.
		{core.Ptr("high"), effort(model.EffortMax), thinking(model.ThinkingOff), effort(model.EffortMax)},
		// Unknown values are kept as written.
		{core.Ptr("16000"), nil, thinking(model.ThinkingLevel("16000")), nil},
	}
	for _, c := range cases {
		args := sendArgs{
			SessionID: "s1", WorktreeID: "wt", WorktreePath: "/tmp/wt", Message: "hi",
			ThinkingLevel: c.raw, EffortLevel: c.effort,
		}
		req := args.request()
		if !optEqual(req.ThinkingLevel, c.wantThinking) || !optEqual(req.EffortLevel, c.wantEffort) {
			t.Errorf("thinking %v effort %v: got (%v, %v), want (%v, %v)",
				show(c.raw), show(c.effort), show(req.ThinkingLevel), show(req.EffortLevel), show(c.wantThinking), show(c.wantEffort))
		}
		if req.SessionID != "s1" || req.WorktreeID != "wt" || req.WorktreePath != "/tmp/wt" || req.Message != "hi" {
			t.Errorf("identity fields not passed through: %+v", req)
		}
	}
}
