package chat

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/preferences"
)

// Rust: chat/handoff.rs tests.

func handoffMessage(role model.MessageRole, content string, timestamp uint64) model.ChatMessage {
	return model.ChatMessage{
		ID:        fmt.Sprint(timestamp),
		SessionID: "session-1",
		Role:      role,
		Content:   content,
		Timestamp: timestamp,
	}
}

func metadataWithLegacyRun(run model.RunEntry) model.SessionMetadata {
	metadata := model.NewSessionMetadata("session-1", "worktree-1", "Session", 0)
	metadata.Runs = append(metadata.Runs, run)
	return metadata
}

func handoffRunEntry(runID, userMessage string, b model.Backend, status model.RunStatus, providerRejected bool) model.RunEntry {
	return model.RunEntry{
		RunID:            runID,
		UserMessageID:    "user-" + runID,
		UserMessage:      userMessage,
		Model:            core.Ptr("claude-sonnet-4-6"),
		Backend:          core.Ptr(b),
		StartedAt:        1,
		EndedAt:          core.Ptr(uint64(2)),
		Status:           status,
		Cancelled:        status == model.RunCancelled,
		ProviderRejected: providerRejected,
	}
}

func newTestRuntime(t *testing.T) *core.Runtime {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	rt, err := core.NewRuntime(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	return rt
}

func TestDetectsBackendSwitchOnlyAfterPreviousBackendExists(t *testing.T) {
	if shouldInjectHandoff(nil, model.BackendCodex) {
		t.Error("no previous backend must not inject")
	}
	if shouldInjectHandoff(core.Ptr(model.BackendCodex), model.BackendCodex) {
		t.Error("same backend must not inject")
	}
	if !shouldInjectHandoff(core.Ptr(model.BackendCodex), model.BackendClaude) {
		t.Error("backend switch must inject")
	}
}

func TestFormatsBoundedHistoryWithNewestContextPreserved(t *testing.T) {
	messages := []model.ChatMessage{
		handoffMessage(model.RoleUser, "old user context that should drop", 1),
		handoffMessage(model.RoleAssistant, "old assistant context that should drop", 2),
		handoffMessage(model.RoleUser, "new user context", 3),
		handoffMessage(model.RoleAssistant, "new assistant context", 4),
	}

	history := formatHandoffHistory(messages, 100)

	if n := utf8.RuneCountInString(history); n > 100 {
		t.Errorf("history has %d chars, want <= 100", n)
	}
	for _, want := range []string{"[truncated older Jean history]", "User: new user context", "Assistant: new assistant context"} {
		if !strings.Contains(history, want) {
			t.Errorf("history missing %q:\n%s", want, history)
		}
	}
	if strings.Contains(history, "old user context") {
		t.Errorf("history kept old context:\n%s", history)
	}
}

func TestMessageTextForHandoffUsesContentBlocksWhenContentEmpty(t *testing.T) {
	msg := handoffMessage(model.RoleAssistant, "", 1)
	msg.ContentBlocks = []model.ContentBlock{model.TextBlock("  recovered from blocks  ")}

	if got := messageTextForHandoff(&msg); got != "recovered from blocks" {
		t.Errorf("messageTextForHandoff = %q", got)
	}
	history := formatHandoffHistory([]model.ChatMessage{msg}, 200)
	if !strings.Contains(history, "Assistant: recovered from blocks") {
		t.Errorf("history = %q", history)
	}
}

func TestFormatsHandoffHistoryFromRunsIncludesUserTurns(t *testing.T) {
	runs := []model.RunEntry{
		{
			RunID: "run-1", UserMessageID: "user-1", UserMessage: "first user task",
			Model: core.Ptr("claude-opus-4-8"), Backend: core.Ptr(model.BackendClaude),
			StartedAt: 1, EndedAt: core.Ptr(uint64(2)), Status: model.RunCompleted,
			AssistantMessageID: core.Ptr("assistant-1"), ClaudeSessionID: core.Ptr("claude-1"),
		},
		{
			RunID: "run-2", UserMessageID: "user-2", UserMessage: "second user task",
			Model: core.Ptr("opencode/moonshotai/kimi-k2.5"), Backend: core.Ptr(model.BackendOpencode),
			StartedAt: 3, EndedAt: core.Ptr(uint64(4)), Status: model.RunCompleted,
			AssistantMessageID: core.Ptr("assistant-2"),
		},
	}

	history := formatHandoffHistoryFromRuns(runs, 2_000)
	for _, want := range []string{"User: first user task", "User: second user task", "claude", "opencode"} {
		if !strings.Contains(history, want) {
			t.Errorf("history missing %q:\n%s", want, history)
		}
	}
}

func TestBoundsHistoryByCharsAndHandlesMultibyte(t *testing.T) {
	// Single overlong multibyte line.
	messages := []model.ChatMessage{handoffMessage(model.RoleUser, strings.Repeat("é", 200), 1)}
	history := formatHandoffHistory(messages, 50)
	if n := utf8.RuneCountInString(history); n > 50 {
		t.Errorf("history has %d chars, want <= 50", n)
	}
	if !strings.Contains(history, "é") {
		t.Errorf("history lost the multibyte text: %q", history)
	}
	if !utf8.ValidString(history) {
		t.Errorf("history is not valid UTF-8: %q", history)
	}

	// The truncation banner must not push the output past maxChars.
	var many []model.ChatMessage
	for i := range 20 {
		many = append(many, handoffMessage(model.RoleUser, fmt.Sprintf("líne %d with unicode ❤", i), uint64(i)))
	}
	bounded := formatHandoffHistory(many, 60)
	if n := utf8.RuneCountInString(bounded); n > 60 {
		t.Errorf("bounded has %d chars, want <= 60", n)
	}
	if !strings.Contains(bounded, "[truncated older Jean history]") {
		t.Errorf("bounded missing truncation marker: %q", bounded)
	}
}

func TestRendersTemplateAndWrapsHiddenUserMessage(t *testing.T) {
	prompt := buildHandoffPrompt(
		"Previous={previous_backend}\nCurrent={current_backend}\nHistory:\n{history}",
		model.BackendCodex, model.BackendClaude, "User: hello",
	)
	for _, want := range []string{"Previous=codex", "Current=claude", "User: hello"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt missing %q:\n%s", want, prompt)
		}
	}

	wrapped := prependHiddenHandoff("continue please", prompt)
	if !strings.Contains(wrapped, "<jean_provider_switch_handoff>") || !strings.Contains(wrapped, "</jean_provider_switch_handoff>") {
		t.Errorf("wrapped missing tags:\n%s", wrapped)
	}
	if !strings.HasSuffix(wrapped, "continue please") {
		t.Errorf("wrapped does not end with the user message:\n%s", wrapped)
	}
}

func TestInfersPreviousBackendFromLegacyRunResumeFields(t *testing.T) {
	metadata := metadataWithLegacyRun(model.RunEntry{
		RunID: "run-1", UserMessageID: "user-1", UserMessage: "hello",
		StartedAt: 1, EndedAt: core.Ptr(uint64(2)), Status: model.RunCompleted,
		AssistantMessageID: core.Ptr("assistant-1"), ClaudeSessionID: core.Ptr("claude-session"),
	})

	got := latestCompletedBackend(&metadata)
	if got == nil || *got != model.BackendClaude {
		t.Fatalf("latestCompletedBackend = %v, want claude", got)
	}
}

func TestDetectsClaudeCustomProfileSwitch(t *testing.T) {
	claude := core.Ptr(model.BackendClaude)
	if !shouldInjectClaudeProfileHandoff(model.BackendClaude, claude, nil, core.Ptr("OpenRouter")) {
		t.Error("anthropic -> OpenRouter must inject")
	}
	if !shouldInjectClaudeProfileHandoff(model.BackendClaude, claude, core.Ptr("OpenRouter"), nil) {
		t.Error("OpenRouter -> anthropic must inject")
	}
	if shouldInjectClaudeProfileHandoff(model.BackendClaude, claude, core.Ptr("OpenRouter"), core.Ptr("OpenRouter")) {
		t.Error("same profile must not inject")
	}
	if shouldInjectClaudeProfileHandoff(model.BackendCodex, claude, core.Ptr("OpenRouter"), core.Ptr("MiniMax")) {
		t.Error("non-Claude current backend must not inject a profile handoff")
	}
}

func TestTracksLatestCompletedClaudeCustomProfile(t *testing.T) {
	metadata := metadataWithLegacyRun(model.RunEntry{
		RunID: "run-1", UserMessageID: "user-1", UserMessage: "hi",
		Model: core.Ptr("sonnet"), Backend: core.Ptr(model.BackendClaude), CustomProfileName: core.Ptr("OpenRouter"),
		StartedAt: 1, EndedAt: core.Ptr(uint64(2)), Status: model.RunCompleted, ClaudeSessionID: core.Ptr("claude-1"),
	})
	metadata.Runs = append(metadata.Runs, model.RunEntry{
		RunID: "run-2", UserMessageID: "user-2", UserMessage: "hi",
		Model: core.Ptr("gpt-5.5"), Backend: core.Ptr(model.BackendCodex),
		StartedAt: 3, EndedAt: core.Ptr(uint64(4)), Status: model.RunCompleted, CodexThreadID: core.Ptr("codex-1"),
	})

	got := latestCompletedCustomProfile(&metadata)
	if got == nil || *got != "OpenRouter" {
		t.Fatalf("latestCompletedCustomProfile = %v, want OpenRouter", got)
	}
}

// MCP/API sessions have no composer to restore into. A provider rejection
// before any assistant output must still travel with the next backend, while
// an explicit undo-send from the same session stays omitted.
func TestAPIOriginRejectionIsIncludedOnceOnBackendSwitch(t *testing.T) {
	const (
		original     = "Investigate why the checkout integration test fails."
		withdrawn    = "withdrawn draft that the user undid"
		continuation = "try now"
	)
	rt := newTestRuntime(t)
	metadata := model.NewSessionMetadata("api-session", "worktree-1", "MCP session", 0)
	metadata.Backend = model.BackendClaude
	metadata.Runs = append(metadata.Runs,
		handoffRunEntry("run-undo", withdrawn, model.BackendClaude, model.RunCancelled, false),
		handoffRunEntry("run-rejected", original, model.BackendClaude, model.RunCancelled, true),
	)
	if err := store.SaveMetadata(rt, &metadata); err != nil {
		t.Fatal(err)
	}
	saved, err := store.LoadMetadata(rt, "api-session")
	if err != nil || saved == nil {
		t.Fatalf("LoadMetadata = %v, %v", saved, err)
	}

	if !saved.Runs[1].ProviderRejected {
		t.Error("runs[1].ProviderRejected = false")
	}
	if saved.Runs[0].IsRenderableInChatHistory() {
		t.Error("undone run must not render")
	}
	if !saved.Runs[1].IsRenderableInChatHistory() {
		t.Error("rejected run must render")
	}
	if saved.Runs[1].RendersAssistantMessage() {
		t.Error("rejected run must not render an assistant message")
	}
	if got := latestCompletedBackend(saved); got == nil || *got != model.BackendClaude {
		t.Errorf("latestCompletedBackend = %v, want claude", got)
	}
	if !shouldInjectHandoff(core.Ptr(model.BackendClaude), model.BackendCodex) {
		t.Error("claude -> codex must inject")
	}

	history := buildHandoffHistoryText(rt, "api-session", saved)
	prompt := buildHandoffPrompt(preferences.DefaultProviderSwitchHandoffPrompt, model.BackendClaude, model.BackendCodex, history)
	assembled := prependHiddenHandoff(continuation, prompt)

	if n := strings.Count(assembled, original); n != 1 {
		t.Errorf("original appears %d times, want 1:\n%s", n, assembled)
	}
	if strings.Contains(assembled, withdrawn) {
		t.Errorf("withdrawn text was reintroduced:\n%s", assembled)
	}
	if !strings.HasSuffix(assembled, continuation) {
		t.Errorf("assembled does not end with the continuation:\n%s", assembled)
	}
}

func startHandoffTurn(t *testing.T, rt *core.Runtime, sessionID, userMessageID, userMessage string) *store.RunLogWriter {
	t.Helper()
	w, err := store.StartRun(rt, store.StartRunArgs{
		SessionID: sessionID, WorktreeID: "worktree-1", SessionName: "API session",
		UserMessageID: userMessageID, UserMessage: userMessage,
		Model: core.Ptr("claude-opus-4-8"), ExecutionMode: core.Ptr("build"), Backend: core.Ptr(model.BackendClaude),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = w.Close() })
	return w
}

// backendSwitchPrompt is the assembly the send path uses when the session
// moves to Codex.
func backendSwitchPrompt(t *testing.T, rt *core.Runtime, sessionID, continuation string) string {
	t.Helper()
	metadata, err := store.LoadMetadata(rt, sessionID)
	if err != nil || metadata == nil {
		t.Fatalf("LoadMetadata = %v, %v", metadata, err)
	}
	previous := latestCompletedBackend(metadata)
	if previous == nil {
		t.Fatal("no previous backend")
	}
	if !shouldInjectHandoff(previous, model.BackendCodex) {
		t.Fatal("switch to codex must inject")
	}
	history := buildHandoffHistoryText(rt, sessionID, metadata)
	if strings.TrimSpace(history) == "" {
		return continuation
	}
	handoff := buildHandoffPrompt(preferences.DefaultProviderSwitchHandoffPrompt, *previous, model.BackendCodex, history)
	return prependHiddenHandoff(continuation, handoff)
}

func TestAPIOriginRejectThenBackendSwitchIncludesOriginalRequestOnce(t *testing.T) {
	const (
		original     = "Investigate why the checkout integration test fails."
		continuation = "try now"
		sessionID    = "api-rejected-session"
	)
	rt := newTestRuntime(t)

	// API/MCP sessions persist the request only in run metadata.
	w := startHandoffTurn(t, rt, sessionID, "user-original", original)
	if err := w.RejectWithoutOutput(); err != nil {
		t.Fatal(err)
	}

	metadata, err := store.LoadMetadata(rt, sessionID)
	if err != nil || metadata == nil {
		t.Fatalf("LoadMetadata = %v, %v", metadata, err)
	}
	run := &metadata.Runs[len(metadata.Runs)-1]
	if !run.ProviderRejected || run.AssistantMessageID != nil || run.Status != model.RunCancelled {
		t.Errorf("run = rejected %v, assistant %v, status %v", run.ProviderRejected, run.AssistantMessageID, run.Status)
	}
	if !run.IsRenderableInChatHistory() || run.RendersAssistantMessage() || run.RenderedMessageCount() != 1 {
		t.Errorf("run renders: history %v, assistant %v, count %d",
			run.IsRenderableInChatHistory(), run.RendersAssistantMessage(), run.RenderedMessageCount())
	}

	loaded, err := store.LoadSessionMessagesWindow(rt, sessionID, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Messages) != 1 || loaded.Messages[0].Role != model.RoleUser || loaded.Messages[0].Content != original {
		t.Fatalf("loaded messages = %+v", loaded.Messages)
	}

	fallback := formatHandoffHistoryFromRuns(metadata.Runs, handoffHistoryMaxChars)
	if n := strings.Count(fallback, original); n != 1 {
		t.Errorf("fallback has the original %d times, want 1:\n%s", n, fallback)
	}

	prompt := backendSwitchPrompt(t, rt, sessionID, continuation)
	if n := strings.Count(prompt, original); n != 1 {
		t.Errorf("prompt has the original %d times, want 1:\n%s", n, prompt)
	}
	if n := strings.Count(prompt, continuation); n != 1 {
		t.Errorf("prompt has the continuation %d times, want 1:\n%s", n, prompt)
	}
	if !strings.Contains(prompt, "<jean_provider_switch_handoff>") || !strings.HasSuffix(prompt, continuation) {
		t.Errorf("prompt is not a wrapped handoff:\n%s", prompt)
	}

	// Older cancelled runs without the flag stay withdrawn.
	var legacy model.RunEntry
	if err := json.Unmarshal([]byte(`{"run_id":"r","user_message_id":"u","user_message":"old undone prompt","started_at":1,"status":"cancelled","cancelled":true}`), &legacy); err != nil {
		t.Fatal(err)
	}
	if legacy.ProviderRejected || legacy.IsRenderableInChatHistory() {
		t.Errorf("legacy run: rejected %v, renderable %v", legacy.ProviderRejected, legacy.IsRenderableInChatHistory())
	}
}

func TestExplicitUndoSendIsNotReintroducedOnBackendSwitch(t *testing.T) {
	const (
		withdrawn = "withdrawn prompt the user undid"
		sessionID = "undo-session"
	)
	rt := newTestRuntime(t)
	w := startHandoffTurn(t, rt, sessionID, "user-undo", withdrawn)
	if err := w.Cancel(nil, nil); err != nil {
		t.Fatal(err)
	}

	metadata, err := store.LoadMetadata(rt, sessionID)
	if err != nil || metadata == nil {
		t.Fatalf("LoadMetadata = %v, %v", metadata, err)
	}
	if metadata.Runs[0].ProviderRejected || metadata.Runs[0].IsRenderableInChatHistory() {
		t.Errorf("undone run: rejected %v, renderable %v", metadata.Runs[0].ProviderRejected, metadata.Runs[0].IsRenderableInChatHistory())
	}

	if prompt := backendSwitchPrompt(t, rt, sessionID, "try now"); prompt != "try now" {
		t.Errorf("prompt = %q, want %q", prompt, "try now")
	}
}
