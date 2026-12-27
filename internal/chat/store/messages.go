package store

import (
	"log"
	"os"
	"strings"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/core"
)

// Which history parser a run uses. The run's backend or model wins; the
// session backend only decides for legacy runs that stored neither.

func runBackendOr(run *model.RunEntry, fallback model.Backend) model.Backend {
	if run.Backend != nil {
		return *run.Backend
	}
	return fallback
}

func runIs(sessionBackend model.Backend, run *model.RunEntry, backend model.Backend, modelMatches func(string) bool) bool {
	return (run.Backend != nil && *run.Backend == backend) ||
		(run.Model != nil && modelMatches(*run.Model)) ||
		(run.Model == nil && sessionBackend == backend)
}

func runUsesCodexHistoryParser(sessionBackend model.Backend, run *model.RunEntry) bool {
	if run.Model != nil {
		return IsCodexModel(*run.Model)
	}
	return sessionBackend == model.BackendCodex
}

func runUsesPiHistoryParser(b model.Backend, run *model.RunEntry) bool {
	return runIs(b, run, model.BackendPi, IsPiModel)
}

func runUsesGrokHistoryParser(b model.Backend, run *model.RunEntry) bool {
	return runIs(b, run, model.BackendGrok, IsGrokModel)
}

func runUsesKimiHistoryParser(b model.Backend, run *model.RunEntry) bool {
	return runIs(b, run, model.BackendKimi, IsKimiModel)
}

func runUsesAntigravityHistoryParser(b model.Backend, run *model.RunEntry) bool {
	return runIs(b, run, model.BackendAntigravity, IsAntigravityModel)
}

func runUsesMuseHistoryParser(b model.Backend, run *model.RunEntry) bool {
	return runIs(b, run, model.BackendMuse, IsMuseModel)
}

func runUsesDevinHistoryParser(sessionBackend model.Backend, run *model.RunEntry) bool {
	if run.Backend != nil {
		return *run.Backend == model.BackendDevin
	}
	if run.Model != nil {
		return IsDevinModel(*run.Model)
	}
	return sessionBackend == model.BackendDevin
}

// runUsesKiroHistoryParser: the run backend, then a kiro/ model, then the
// session backend. A bare model such as "auto" is not Kiro.
func runUsesKiroHistoryParser(sessionBackend model.Backend, run *model.RunEntry) bool {
	if run.Backend != nil {
		return *run.Backend == model.BackendKiro
	}
	if run.Model != nil {
		return IsKiroModel(*run.Model)
	}
	return sessionBackend == model.BackendKiro
}

// runUsesCopilotHistoryParser: the run backend, then a copilot/ model, then
// the session backend.
func runUsesCopilotHistoryParser(sessionBackend model.Backend, run *model.RunEntry) bool {
	if run.Backend != nil {
		return *run.Backend == model.BackendCopilot
	}
	if run.Model != nil {
		return IsCopilotModel(*run.Model)
	}
	return sessionBackend == model.BackendCopilot
}

// runCanResumeProcess: Devin, Kiro and Copilot have an attached ACP process, not a
// host Jean can reconnect to.
func runCanResumeProcess(sessionBackend model.Backend, run *model.RunEntry, processAlive bool) bool {
	return processAlive && !runUsesDevinHistoryParser(sessionBackend, run) && !runUsesKiroHistoryParser(sessionBackend, run) &&
		!runUsesCopilotHistoryParser(sessionBackend, run)
}

// historyBackend is the backend whose parser rebuilds the run.
func historyBackend(sessionBackend model.Backend, run *model.RunEntry) model.Backend {
	switch {
	case runUsesDevinHistoryParser(sessionBackend, run):
		return model.BackendDevin
	case runUsesKiroHistoryParser(sessionBackend, run):
		return model.BackendKiro
	case runUsesCopilotHistoryParser(sessionBackend, run):
		return model.BackendCopilot
	case runUsesCodexHistoryParser(sessionBackend, run):
		return model.BackendCodex
	case runUsesPiHistoryParser(sessionBackend, run):
		return model.BackendPi
	case runUsesGrokHistoryParser(sessionBackend, run):
		return model.BackendGrok
	case runUsesKimiHistoryParser(sessionBackend, run):
		return model.BackendKimi
	case runUsesAntigravityHistoryParser(sessionBackend, run):
		return model.BackendAntigravity
	case runUsesMuseHistoryParser(sessionBackend, run):
		return model.BackendMuse
	}
	return model.BackendClaude
}

// cancelledCodexRunHasVisibleArtifacts: a cancelled Codex run with no
// assistant id still renders when its log has visible output.
func cancelledCodexRunHasVisibleArtifacts(rt *core.Runtime, sessionID string, sessionBackend model.Backend, run *model.RunEntry) bool {
	if run.Status != model.RunCancelled || run.AssistantMessageID != nil || !runUsesCodexHistoryParser(sessionBackend, run) {
		return false
	}
	return BackendRunLogHasVisibleArtifacts(rt, model.BackendCodex, sessionID, run.RunID, run.ExecutionMode != nil && *run.ExecutionMode == "plan")
}

func userMessageFromRun(sessionID string, run *model.RunEntry) model.ChatMessage {
	return model.ChatMessage{
		ID:                run.UserMessageID,
		SessionID:         sessionID,
		Role:              model.RoleUser,
		Content:           run.UserMessage,
		Timestamp:         run.StartedAt,
		ToolCalls:         []model.ToolCall{},
		Model:             clonePtr(run.Model),
		Backend:           clonePtr(run.Backend),
		ExecutionMode:     clonePtr(run.ExecutionMode),
		ThinkingLevel:     clonePtr(run.ThinkingLevel),
		EffortLevel:       clonePtr(run.EffortLevel),
		CustomProfileName: clonePtr(run.CustomProfileName),
	}
}

// selectRenderableRunWindow picks up to limit renderable runs (nil: all)
// before beforeRunIndex (nil: the end), newest first, and returns their
// indices oldest first with the first one as the window start.
func selectRenderableRunWindow(runs []model.RunEntry, limit, beforeRunIndex *int, isRenderable func(int, *model.RunEntry) bool) (indices []int, start int) {
	end := len(runs)
	if beforeRunIndex != nil && *beforeRunIndex < end {
		end = max(*beforeRunIndex, 0)
	}
	maxRenderable := -1
	if limit != nil {
		maxRenderable = *limit
	}
	if maxRenderable != 0 {
		for i := end - 1; i >= 0; i-- {
			if isRenderable(i, &runs[i]) {
				indices = append(indices, i)
				if maxRenderable > 0 && len(indices) >= maxRenderable {
					break
				}
			}
		}
	}
	for l, r := 0, len(indices)-1; l < r; l, r = l+1, r-1 {
		indices[l], indices[r] = indices[r], indices[l]
	}
	if len(indices) > 0 {
		start = indices[0]
	}
	return indices, start
}

// HasSessionMessages reports whether the session has any message, without
// parsing run logs of renderable runs: each selected run gives a message.
func HasSessionMessages(rt *core.Runtime, sessionID string) (bool, error) {
	metadata, err := LoadMetadata(rt, sessionID)
	if err != nil || metadata == nil {
		return false, err
	}
	one := 1
	indices, _ := selectRenderableRunWindow(metadata.Runs, &one, nil, func(_ int, run *model.RunEntry) bool {
		return run.IsRenderableInChatHistory() || cancelledCodexRunHasVisibleArtifacts(rt, sessionID, metadata.Backend, run)
	})
	return len(indices) > 0, nil
}

// LoadSessionMessages loads every message of a session from its run logs.
func LoadSessionMessages(rt *core.Runtime, sessionID string) ([]model.ChatMessage, error) {
	loaded, err := LoadSessionMessagesWindow(rt, sessionID, nil, nil)
	return loaded.Messages, err
}

// LoadSessionMessagesWindow parses a window of a session's runs into chat
// messages: up to limit renderable runs (nil: all), strictly before
// beforeRunIndex (nil: up to the end). Pass the returned
// LoadedRunStartIndex as beforeRunIndex to page back. A missing or
// unreadable run log yields a placeholder message, never an error.
func LoadSessionMessagesWindow(rt *core.Runtime, sessionID string, limit, beforeRunIndex *int) (model.LoadedMessages, error) {
	metadata, err := LoadMetadata(rt, sessionID)
	if err != nil {
		return model.LoadedMessages{}, err
	}
	if metadata == nil {
		return model.LoadedMessages{Messages: []model.ChatMessage{}}, nil
	}

	withArtifacts := map[int]bool{}
	indices, start := selectRenderableRunWindow(metadata.Runs, limit, beforeRunIndex, func(i int, run *model.RunEntry) bool {
		if run.IsRenderableInChatHistory() {
			return true
		}
		if cancelledCodexRunHasVisibleArtifacts(rt, sessionID, metadata.Backend, run) {
			withArtifacts[i] = true
			return true
		}
		return false
	})

	messages := []model.ChatMessage{}
	for _, i := range indices {
		run := &metadata.Runs[i]
		messages = append(messages, userMessageFromRun(sessionID, run))
		// Running logs hold partial output that reloads can show.
		if run.RendersAssistantMessage() || withArtifacts[i] {
			messages = append(messages, assistantMessageForRun(rt, sessionID, metadata.Backend, run))
		}
	}
	return model.LoadedMessages{
		Messages:            messages,
		TotalRuns:           uint64(len(metadata.Runs)),
		LoadedRunStartIndex: uint64(start),
	}, nil
}

// FindToolCallOutput returns the output of a tool call.
func FindToolCallOutput(rt *core.Runtime, sessionID, toolCallID string) (string, bool, error) {
	// A run that streams now: some backends write the result to the run log
	// only when the run ends.
	if call, ok := LiveToolCall(sessionID, toolCallID); ok && call.Output != nil {
		return *call.Output, true, nil
	}
	calls, i, err := findToolCall(rt, sessionID, toolCallID)
	if err != nil || i < 0 {
		return "", false, err
	}
	if calls[i].Output == nil {
		return "", true, nil
	}
	return *calls[i].Output, true, nil
}

// FindSubagentCalls returns the calls that a Task/Agent call made.
func FindSubagentCalls(rt *core.Runtime, sessionID, toolCallID string) ([]model.ToolCall, bool, error) {
	calls, i, err := findToolCall(rt, sessionID, toolCallID)
	if err != nil || i < 0 {
		return nil, false, err
	}
	return model.SubagentCalls(calls, toolCallID), true, nil
}

// findToolCall returns the calls of the run that has a tool call, and the
// index of that call (-1: no run has it). It searches the runs newest first.
// Parsed runs come from the parsed-run cache.
func findToolCall(rt *core.Runtime, sessionID, toolCallID string) ([]model.ToolCall, int, error) {
	metadata, err := LoadMetadata(rt, sessionID)
	if err != nil || metadata == nil {
		return nil, -1, err
	}
	for i := len(metadata.Runs) - 1; i >= 0; i-- {
		run := &metadata.Runs[i]
		if !run.RendersAssistantMessage() {
			continue
		}
		calls := assistantMessageForRun(rt, sessionID, metadata.Backend, run).ToolCalls
		for j := range calls {
			if calls[j].ID == toolCallID {
				return calls, j, nil
			}
		}
	}
	return nil, -1, nil
}

func unfinished(run *model.RunEntry) bool {
	return run.Status == model.RunRunning || run.Status == model.RunResumable
}

// placeholderMessage stands in for a run whose log could not be read or
// parsed: one bad log must not fail the whole history load.
func placeholderMessage(sessionID string, run *model.RunEntry, idPrefix, content string) model.ChatMessage {
	id := idPrefix + run.RunID
	if run.AssistantMessageID != nil {
		id = *run.AssistantMessageID
	}
	timestamp := run.StartedAt
	if run.EndedAt != nil {
		timestamp = *run.EndedAt
	}
	return model.ChatMessage{
		ID:            id,
		SessionID:     sessionID,
		Role:          model.RoleAssistant,
		Content:       content,
		Timestamp:     timestamp,
		ToolCalls:     []model.ToolCall{},
		Cancelled:     run.Cancelled,
		Model:         clonePtr(run.Model),
		ExecutionMode: clonePtr(run.ExecutionMode),
		ThinkingLevel: clonePtr(run.ThinkingLevel),
		EffortLevel:   clonePtr(run.EffortLevel),
		Recovered:     run.Recovered,
		Usage:         clonePtr(run.Usage),
	}
}

// assistantMessageForRun parses a run's assistant message. A finished run's
// message comes from parsedRuns while its log and run entry are unchanged.
func assistantMessageForRun(rt *core.Runtime, sessionID string, sessionBackend model.Backend, run *model.RunEntry) model.ChatMessage {
	if unfinished(run) {
		msg := parseAssistantMessage(rt, sessionID, sessionBackend, run)
		fillFromLiveReply(sessionID, run.RunID, &msg)
		return msg
	}
	path, err := RunLogPath(rt, sessionID, run.RunID)
	var info os.FileInfo
	if err == nil {
		// Stat before the read: a log that changes after it fails the next check.
		info, err = os.Stat(path)
	}
	fingerprint := runFingerprint(sessionBackend, run)
	if err != nil || fingerprint == "" {
		return parseAssistantMessage(rt, sessionID, sessionBackend, run)
	}
	if msg, ok := parsedRuns.get(path, info, fingerprint); ok {
		return msg
	}
	msg := parseAssistantMessage(rt, sessionID, sessionBackend, run)
	parsedRuns.put(path, info, fingerprint, msg)
	return msg
}

// readRunMessage reads and parses a run log. A run with the built-in Claude
// parser continues the parse of its last load.
func readRunMessage(rt *core.Runtime, sessionID string, backend model.Backend, run *model.RunEntry) (msg model.ChatMessage, readErr, parseErr error) {
	if entry, ok := backendLog(backend); backend == model.BackendClaude && (!ok || entry.Parse == nil) {
		path, err := RunLogPath(rt, sessionID, run.RunID)
		if err != nil {
			return msg, err, nil
		}
		msg, err = parseClaudeRunLog(path, run)
		return msg, err, nil
	}
	lines, err := ReadRunLog(rt, sessionID, run.RunID)
	if err != nil {
		return msg, err, nil
	}
	msg, err = parseWith(backend, lines, run)
	return msg, nil, err
}

func parseAssistantMessage(rt *core.Runtime, sessionID string, sessionBackend model.Backend, run *model.RunEntry) model.ChatMessage {
	msg, err, parseErr := readRunMessage(rt, sessionID, historyBackend(sessionBackend, run), run)
	if err != nil {
		log.Printf("[LoadMessages] session=%s run=%s failed to read log: %v", sessionID, run.RunID, err)
		msg := placeholderMessage(sessionID, run, "missing-", "*Assistant response unavailable (run log missing or unreadable).*")
		if unfinished(run) {
			msg.ID = "running-" + run.RunID
		}
		return msg
	}

	if parseErr != nil {
		log.Printf("[LoadMessages] session=%s run=%s failed to parse log: %v", sessionID, run.RunID, parseErr)
		msg = placeholderMessage(sessionID, run, "unparsed-", "*Assistant response unavailable (run log parse failed).*")
	}
	// The log keeps full tool outputs; clients and the parsed-run cache do not.
	model.CapToolOutputs(msg.ToolCalls)

	isCursorRun := sessionBackend == model.BackendCursor
	if run.Model != nil {
		isCursorRun = IsCursorModel(*run.Model)
	}
	if isCursorRun {
		original := msg.Content
		if normalized := NormalizeCursorContent(original); normalized != original {
			msg.Content = normalized
			for i := range msg.ContentBlocks {
				if b := &msg.ContentBlocks[i]; b.Type == model.BlockText && b.Text == original {
					b.Text = normalized
					break
				}
			}
		}
	}

	backend := runBackendOr(run, sessionBackend)
	msg.SessionID = sessionID
	resolveScreenshots(rt, run.RunID, &msg, false)
	if unfinished(run) {
		msg.ID = "running-" + run.RunID
	} else if run.Status == model.RunCancelled && run.AssistantMessageID == nil {
		msg.ID = "cancelled-" + run.RunID
	}
	// Plan-mode runs that completed without a native plan tool get a
	// synthetic one, so recovered sessions show the same approval UI.
	if shouldInjectSyntheticExitPlan(backend, run, &msg) {
		injectSyntheticExitPlan(backend, run.RunID, &msg)
	}
	if msg.Content == "" && len(msg.ToolCalls) == 0 {
		switch run.Status {
		case model.RunCrashed:
			msg.Content = "*Response lost - the run ended before Jean received a response.*"
		case model.RunCompleted:
			// An invisible empty message would hide the run (#188).
			log.Printf("Completed run %s for session %s has empty JSONL content", run.RunID, sessionID)
			msg.Content = "*Response content was not captured for this completed run.*"
		}
	}
	return msg
}

func shouldInjectSyntheticExitPlan(backend model.Backend, run *model.RunEntry, msg *model.ChatMessage) bool {
	// Codex recovers plans in its own history parser.
	base := run.Status == model.RunCompleted &&
		run.ExecutionMode != nil && *run.ExecutionMode == "plan" &&
		!msg.Cancelled &&
		strings.TrimSpace(msg.Content) != ""
	if base {
		for _, tc := range msg.ToolCalls {
			if tc.Name == "ExitPlanMode" || tc.Name == "CodexPlan" {
				base = false
				break
			}
		}
	}
	switch backend {
	case model.BackendClaude, model.BackendOpencode, model.BackendPi, model.BackendCommandcode,
		model.BackendKimi, model.BackendDevin, model.BackendAntigravity, model.BackendMuse, model.BackendKiro, model.BackendCopilot:
		return base
	case model.BackendGrok:
		// Grok injects live; on reload only text that reads like a plan, not
		// a research preamble.
		return base && LooksLikePlanContent(msg.Content)
	}
	// Cursor approves plans only on its real plan tool calls.
	return false
}

func injectSyntheticExitPlan(backend model.Backend, runID string, msg *model.ChatMessage) {
	id := "synthetic-exit-plan-" + runID
	name := "ExitPlanMode"
	input := model.Value("{}")
	switch backend {
	case model.BackendCodex:
		// Drop the text blocks that are part of the plan text.
		plan := msg.Content
		kept := msg.ContentBlocks[:0]
		for _, b := range msg.ContentBlocks {
			if b.Type != model.BlockText || !strings.Contains(plan, b.Text) {
				kept = append(kept, b)
			}
		}
		msg.ContentBlocks = kept
		name = "CodexPlan"
		input = toValue(map[string]any{"plan": msg.Content, "source": "codex"})
	case model.BackendDevin, model.BackendKimi, model.BackendAntigravity, model.BackendMuse, model.BackendGrok, model.BackendKiro, model.BackendCopilot:
		input = toValue(map[string]any{"plan": msg.Content, "source": backend.String()})
	}
	msg.ToolCalls = append(msg.ToolCalls, model.ToolCall{ID: id, Name: name, Input: input})
	msg.ContentBlocks = append(msg.ContentBlocks, model.ToolUseBlock(id))
}

// BackendRunLogHasVisibleArtifacts reports whether the run log of a reply-less
// run of backend still holds visible output (plan, tool output). False when
// the backend registered no check.
func BackendRunLogHasVisibleArtifacts(rt *core.Runtime, b model.Backend, sessionID, runID string, planMode bool) bool {
	entry, ok := backendLog(b)
	if !ok || entry.HasVisibleArtifacts == nil {
		return false
	}
	lines, err := ReadRunLog(rt, sessionID, runID)
	if err != nil {
		return false
	}
	return entry.HasVisibleArtifacts(lines, planMode)
}
