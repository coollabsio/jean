package codex

import (
	"encoding/json"
	"fmt"
	"log"
	"strings"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/codex/internal/jv"
	"github.com/coollabsio/jean/internal/chat/codex/transcript"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/proc"
	clicodex "github.com/coollabsio/jean/internal/cli/codex"
	"github.com/coollabsio/jean/internal/core"
)

// turnState is what process_turn_events accumulates while a turn streams:
// the reply, its tool calls and blocks, and the flags that decide how the
// turn ended. Text and thinking deltas are coalesced into fewer, larger
// chat:chunk / chat:thinking events.
type turnState struct {
	rt         *core.Runtime
	sessionID  string
	worktreeID string
	runID      string
	events     backend.Events
	isPlanMode bool

	fullContent    string
	threadID       string
	toolCalls      []model.ToolCall
	blocks         []model.ContentBlock
	pendingToolIDs map[string]string
	usage          *model.UsageData

	completed                     bool
	cancelled                     bool
	serverInterrupted             bool
	errorEmitted                  bool
	receivedCompletedAgentMessage bool

	chunk    *proc.ChunkCoalescer
	thinking *proc.ChunkCoalescer
}

func newTurnState(rt *core.Runtime, sessionID, worktreeID, runID, threadID string, isPlanMode bool) *turnState {
	return &turnState{
		rt: rt, sessionID: sessionID, worktreeID: worktreeID, runID: runID,
		events: backend.NewEvents(rt, sessionID, worktreeID), isPlanMode: isPlanMode,
		threadID: threadID, pendingToolIDs: map[string]string{},
		chunk: proc.NewChunkCoalescer(), thinking: proc.NewChunkCoalescer(),
	}
}

func (s *turnState) flushChunk() {
	if content := s.chunk.Flush(); content != "" {
		s.events.Chunk(content, s.runID)
	}
}

func (s *turnState) flushThinking() {
	if content := s.thinking.Flush(); content != "" {
		s.events.Thinking(content)
	}
}

// flushCoalescers must run before any other event of this session and
// before the terminal events, so event order and content hold.
func (s *turnState) flushCoalescers() {
	s.flushChunk()
	s.flushThinking()
}

func (s *turnState) emitError(message string) {
	s.events.Error(message)
}

func (s *turnState) findTool(id string) *model.ToolCall {
	return transcript.FindTool(s.toolCalls, id)
}

func toolIDOrNew(itemID string) string {
	if itemID == "" {
		return core.NewUUID()
	}
	return itemID
}

// startTool records a started tool item and shows it.
func (s *turnState) startTool(itemID, toolID, name string, input any) {
	value := jv.ToValue(input)
	s.toolCalls = append(s.toolCalls, model.ToolCall{ID: toolID, Name: name, Input: value})
	s.blocks = append(s.blocks, model.ToolUseBlock(toolID))
	if itemID != "" {
		s.pendingToolIDs[itemID] = toolID
	}
	s.events.ToolUse(toolID, name, value, "")
	s.events.ToolBlock(toolID)
}

// finishTool sets the output of a pending tool item and emits its result.
func (s *turnState) finishTool(itemID, output string, input any) {
	toolID := s.pendingToolIDs[itemID]
	delete(s.pendingToolIDs, itemID)
	if toolID == "" {
		return
	}
	if tc := s.findTool(toolID); tc != nil {
		tc.Output = &output
		if input != nil {
			tc.Input = jv.ToValue(input)
		}
	}
	s.events.ToolResult(toolID, output, nil)
}

func (s *turnState) emitPlanToolCall(toolID string, input any) {
	s.events.ToolUse(toolID, transcript.PlanToolName, jv.ToValue(input), "")
	s.events.ToolBlock(toolID)
}

// upsertPlan merges into the plan tool call toolID and shows it.
func (s *turnState) upsertPlan(toolID string, planText, planPreview, explanation *string, steps []any, hasSteps bool) {
	var existing any
	if tc := s.findTool(toolID); tc != nil {
		existing = transcript.Input(tc)
	}
	input := transcript.MergePlanInput(existing, planText, planPreview, explanation, steps, hasSteps)
	transcript.UpsertPlanToolCall(&s.toolCalls, &s.blocks, toolID, input)
	s.emitPlanToolCall(toolID, input)
}

func (s *turnState) existingPlanString(toolID string, keys ...string) (string, bool) {
	tc := s.findTool(toolID)
	if tc == nil {
		return "", false
	}
	input := transcript.Input(tc)
	for _, key := range keys {
		if jv.Has(input, key) {
			return jv.AsStr(jv.Get(input, key))
		}
	}
	return "", false
}

// completedPlanText is the item text, or the accumulated plan_preview
// promoted to plan on completion.
func (s *turnState) completedPlanText(item any, toolID string) *string {
	if text, ok := jv.Str(item, "text"); ok {
		return &text
	}
	if preview, ok := s.existingPlanString(toolID, "plan_preview"); ok {
		return &preview
	}
	return nil
}

func strPtrOf(v any, key string) *string {
	if s, ok := jv.Str(v, key); ok {
		return &s
	}
	return nil
}

// handleNotification maps one app-server notification to Jean events.
// Rust: process_server_notification.
func (s *turnState) handleNotification(method string, params any) {
	// Text deltas flush only thinking (and vice versa) so same-type deltas
	// keep coalescing; every other notification flushes both.
	switch method {
	case "item/agentMessage/delta":
		s.flushThinking()
	case "item/reasoning/textDelta", "item/reasoning/summaryTextDelta":
		s.flushChunk()
	default:
		s.flushCoalescers()
	}

	switch method {
	case "thread/started":
		if tid, ok := jv.AsStr(jv.Path(params, "thread", "id")); ok {
			s.threadID = tid
		}

	case "item/agentMessage/delta":
		if delta, ok := jv.Str(params, "delta"); ok && delta != "" {
			s.fullContent += delta
			if content := s.chunk.Push(delta); content != "" {
				s.events.Chunk(content, s.runID)
			}
		}

	case "turn/plan/updated":
		if !s.isPlanMode {
			return
		}
		toolID := transcript.ResolvePlanToolID(s.toolCalls, jv.StrOr(params, "turnId", ""), "")
		steps, hasSteps := jv.AsArr(jv.Get(params, "plan"))
		// Keep structured steps apart from the authoritative plan text.
		s.upsertPlan(toolID, nil, nil, strPtrOf(params, "explanation"), steps, hasSteps)

	case "item/plan/delta":
		if !s.isPlanMode {
			return
		}
		toolID := transcript.ResolvePlanToolID(s.toolCalls, jv.StrOr(params, "turnId", ""), jv.StrOr(params, "itemId", ""))
		delta := jv.StrOr(params, "delta", "")
		// Deltas accumulate in plan_preview (falling back to plan).
		existing, _ := s.existingPlanString(toolID, "plan_preview", "plan")
		preview := existing + delta
		s.upsertPlan(toolID, nil, &preview, nil, nil, false)

	case "item/started":
		item := transcript.NormalizeItemTypes(jv.Get(params, "item"))
		if jv.StrOr(item, "type", "") == "plan" {
			if !s.isPlanMode {
				return
			}
			toolID := transcript.ResolvePlanToolID(s.toolCalls, jv.StrOr(params, "turnId", ""), jv.StrOr(item, "id", ""))
			s.upsertPlan(toolID, strPtrOf(item, "text"), nil, nil, nil, false)
			return
		}
		s.itemStarted(item)

	case "item/completed":
		item := transcript.NormalizeItemTypes(jv.Get(params, "item"))
		switch jv.StrOr(item, "type", "") {
		case "plan":
			if !s.isPlanMode {
				return
			}
			toolID := transcript.ResolvePlanToolID(s.toolCalls, jv.StrOr(params, "turnId", ""), jv.StrOr(item, "id", ""))
			s.upsertPlan(toolID, s.completedPlanText(item, toolID), nil, nil, nil, false)
			return
		case "agent_message":
			s.receivedCompletedAgentMessage = true
			// In plan mode the final answer goes into the CodexPlan tool so
			// it renders in the plan view, not as a second text block.
			if s.isPlanMode && jv.StrOr(item, "phase", "") == "final_answer" {
				if text, ok := transcript.AgentMessageText(item); ok && text != "" {
					for i := range s.toolCalls {
						if s.toolCalls[i].Name != transcript.PlanToolName {
							continue
						}
						s.upsertPlan(s.toolCalls[i].ID, &text, nil, nil, nil, false)
						if !strings.Contains(s.fullContent, text) {
							s.fullContent += text
						}
						return
					}
				}
			}
		}
		s.itemCompleted(item)

	case "item/fileChange/patchUpdated":
		changes := jv.Get(params, "changes")
		if !jv.Has(params, "changes") {
			changes = []any{}
		}
		toolID := transcript.UpsertFileChangeToolCall(&s.toolCalls, &s.blocks, s.pendingToolIDs, jv.StrOr(params, "itemId", ""), changes)
		s.events.ToolUse(toolID, "FileChange", jv.ToValue(changes), "")

	case "item/commandExecution/outputDelta", "item/fileChange/outputDelta":
		// item/completed carries the aggregated output.

	case "turn/completed":
		if turn := jv.Get(params, "turn"); jv.Has(params, "turn") {
			switch jv.StrOr(turn, "status", "completed") {
			case "failed":
				message, ok := jv.AsStr(jv.Path(turn, "error", "message"))
				if !ok {
					message = "Unknown Codex error"
				}
				s.emitError(transcript.FormatUserError(message))
				s.errorEmitted = true
			case "interrupted":
				// A user cancel already emitted chat:cancelled; a server
				// interrupt gets the fallback chat:cancelled after the loop.
				s.cancelled = true
				s.serverInterrupted = true
			}
		}
		s.completed = true

	case "thread/goal/updated":
		if err := backend.PersistCodexGoal(s.rt, s.worktreeID, s.sessionID, extractCodexGoalObjective(params)); err != nil {
			log.Printf("Failed to persist codex goal update: %v", err)
		}

	case "thread/goal/cleared":
		if err := backend.PersistCodexGoal(s.rt, s.worktreeID, s.sessionID, nil); err != nil {
			log.Printf("Failed to persist codex goal clear: %v", err)
		}

	case "thread/tokenUsage/updated":
		if usage := jv.Get(params, "tokenUsage"); jv.Has(params, "tokenUsage") {
			s.usage = &model.UsageData{
				InputTokens:          u64Or0(usage, "inputTokens"),
				OutputTokens:         u64Or0(usage, "outputTokens"),
				CacheReadInputTokens: u64Or0(usage, "cachedInputTokens"),
			}
		}

	case "account/rateLimits/updated":
		if _, err := clicodex.UpdateUsageFromAppServerRateLimits(s.rt, json.RawMessage(jv.Marshal(params))); err != nil {
			log.Printf("Failed to update Codex usage from rate limits notification: %v", err)
		}

	case "item/reasoning/textDelta", "item/reasoning/summaryTextDelta":
		if delta, ok := jv.Str(params, "delta"); ok && delta != "" {
			if content := s.thinking.Push(delta); content != "" {
				s.events.Thinking(content)
			}
		}

	case "error":
		message, ok := jv.AsStr(jv.Path(params, "error", "message"))
		if !ok {
			message = "Unknown Codex error"
		}
		if transcript.ErrorWillRetry(params) {
			log.Printf("Codex request failed and will retry: %s", message)
			return
		}
		s.emitError(transcript.FormatUserError(message))
		s.errorEmitted = true
		s.completed = true
	}
}

func u64Or0(v any, key string) uint64 {
	n, _ := jv.U64(v, key)
	return n
}

// jsonOutput is a tool output: a string as is, anything else as JSON.
func jsonOutput(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return jv.Marshal(v)
}

// itemStarted is process_codex_event for "item.started".
func (s *turnState) itemStarted(item any) {
	itemType := jv.StrOr(item, "type", "")
	itemID := jv.StrOr(item, "id", "")
	switch itemType {
	case "command_execution":
		s.startTool(itemID, toolIDOrNew(itemID), "Bash", map[string]any{"command": jv.StrOr(item, "command", "")})
	case "file_change":
		changes := jv.Get(item, "changes")
		if !jv.Has(item, "changes") {
			changes = []any{}
		}
		toolID := transcript.UpsertFileChangeToolCall(&s.toolCalls, &s.blocks, s.pendingToolIDs, itemID, changes)
		s.events.ToolUse(toolID, "FileChange", jv.ToValue(changes), "")
		s.events.ToolBlock(toolID)
	case "mcp_tool_call":
		name := fmt.Sprintf("mcp:%s:%s", jv.StrOr(item, "server", "unknown"), jv.StrOr(item, "tool", "unknown"))
		s.startTool(itemID, toolIDOrNew(itemID), name, jv.Get(item, "arguments"))
	case "collab_tool_call":
		name := transcript.NormalizeCollabToolName(jv.StrOr(item, "tool", "unknown"))
		s.startTool(itemID, toolIDOrNew(itemID), name, item)
	case "todo_list":
		s.startTool(itemID, toolIDOrNew(itemID), "CodexTodoList", item)
	case "dynamic_tool_call":
		s.startTool(itemID, toolIDOrNew(itemID), "DynamicToolCall:"+jv.StrOr(item, "tool", "unknown"), jv.Get(item, "arguments"))
	case "agent_message", "reasoning", "user_message", "hook_prompt", "entered_review_mode", "exited_review_mode":
		// Handled on completion or by their delta events.
	case "plan":
		toolID := transcript.ResolvePlanToolID(s.toolCalls, "", itemID)
		s.upsertPlan(toolID, strPtrOf(item, "text"), nil, nil, nil, false)
	case "web_search", "image_generation", "image_view", "context_compaction":
		// Show the UI-facing fields, not the bare envelope.
		s.startTool(itemID, toolIDOrNew(itemID), informationalName(itemType), transcript.InformationalToolInput(itemType, item))
	}
}

func informationalName(itemType string) string {
	if name := transcript.InformationalToolName(itemType); name != "" {
		return name
	}
	return "CodexTool"
}

// itemCompleted is process_codex_event for "item.completed".
func (s *turnState) itemCompleted(item any) {
	itemType := jv.StrOr(item, "type", "")
	itemID := jv.StrOr(item, "id", "")
	switch itemType {
	case "agent_message":
		// Deltas already streamed the text; keep the block for the reply,
		// and emit the text when no delta carried it.
		if text, ok := jv.Str(item, "text"); ok && text != "" {
			s.blocks = append(s.blocks, model.TextBlock(text))
			if !strings.Contains(s.fullContent, text) {
				s.fullContent += text
				s.events.Chunk(text, s.runID)
			}
		}
	case "plan":
		toolID := transcript.ResolvePlanToolID(s.toolCalls, "", itemID)
		s.upsertPlan(toolID, s.completedPlanText(item, toolID), nil, nil, nil, false)
	case "command_execution":
		s.finishTool(itemID, jv.StrOr(item, "aggregated_output", ""), nil)
	case "file_change":
		// The diff is already in the tool input; no output.
		delete(s.pendingToolIDs, itemID)
	case "reasoning":
		if text, ok := jv.Str(item, "text"); ok {
			s.blocks = append(s.blocks, model.ThinkingBlock(text))
			s.events.Thinking(text)
		}
	case "mcp_tool_call":
		output := ""
		if jv.Has(item, "output") {
			output = jsonOutput(jv.Get(item, "output"))
		}
		s.finishTool(itemID, output, nil)
	case "collab_tool_call":
		s.finishTool(itemID, transcript.CollabToolOutput(item), item)
	case "sub_agent_activity":
		name, input, ok := transcript.SubAgentActivityTool(item)
		if !ok {
			return
		}
		toolID := toolIDOrNew(itemID)
		value := jv.ToValue(input)
		if tc := s.findTool(toolID); tc != nil {
			tc.Input = value
		} else {
			completed := "completed"
			s.toolCalls = append(s.toolCalls, model.ToolCall{ID: toolID, Name: name, Input: value, Output: &completed})
			s.blocks = append(s.blocks, model.ToolUseBlock(toolID))
		}
		s.events.ToolUse(toolID, name, value, "")
		// Without a tool block the live message falls back to the raw tool list.
		s.events.ToolBlock(toolID)
		s.events.ToolResult(toolID, "completed", nil)
	case "web_search", "image_generation", "image_view", "context_compaction":
		input := jv.ToValue(transcript.InformationalToolInput(itemType, item))
		output := transcript.InformationalToolOutput(itemType, item)
		name := informationalName(itemType)
		toolID, ok := s.pendingToolIDs[itemID]
		delete(s.pendingToolIDs, itemID)
		if !ok {
			toolID = toolIDOrNew(itemID)
		}
		if tc := s.findTool(toolID); tc != nil {
			tc.Input = input
			if output != "" {
				out := output
				tc.Output = &out
			}
		} else {
			// Completion without a start (recovery or a missed start).
			tc := model.ToolCall{ID: toolID, Name: name, Input: input}
			if output != "" {
				out := output
				tc.Output = &out
			}
			s.toolCalls = append(s.toolCalls, tc)
			s.blocks = append(s.blocks, model.ToolUseBlock(toolID))
		}
		// Re-emit so the live UI gets the enriched input.
		s.events.ToolUse(toolID, name, input, "")
		if output != "" {
			s.events.ToolResult(toolID, output, nil)
		}
	case "dynamic_tool_call":
		var output string
		switch {
		case jv.Has(item, "output"):
			output = jsonOutput(jv.Get(item, "output"))
		case jv.Has(item, "contentItems"):
			output = jsonOutput(jv.Get(item, "contentItems"))
		default:
			output = jv.StrOr(item, "status", "completed")
		}
		s.finishTool(itemID, output, nil)
	}
}

// notificationToHistoryLine converts a notification to the exec-format JSONL
// line the run log keeps ("" for none). Rust: notification_to_history_line.
func notificationToHistoryLine(method string, params any) string {
	withTurnID := func(line map[string]any) string {
		// turnId lets plan items merge with turn.plan_updated on reload.
		if jv.Has(params, "turnId") {
			line["turn_id"] = jv.Get(params, "turnId")
		}
		return jv.Marshal(line)
	}
	orDefault := func(key string, def any) any {
		if jv.Has(params, key) {
			return jv.Get(params, key)
		}
		return def
	}
	switch method {
	case "thread/started":
		tid, ok := jv.AsStr(jv.Path(params, "thread", "id"))
		if !ok {
			return ""
		}
		return jv.Marshal(map[string]any{"type": "thread.started", "thread_id": tid})
	case "turn/started":
		return jv.Marshal(map[string]any{"type": "turn.started"})
	case "turn/completed":
		if !jv.Has(params, "turn") {
			return ""
		}
		turn := jv.Get(params, "turn")
		if jv.StrOr(turn, "status", "completed") == "failed" {
			return jv.Marshal(map[string]any{"type": "turn.failed", "error": jv.Get(turn, "error")})
		}
		return jv.Marshal(map[string]any{"type": "turn.completed"})
	case "turn/plan/updated":
		var turnID any
		if id, ok := jv.Str(params, "turnId"); ok {
			turnID = id
		}
		return jv.Marshal(map[string]any{
			"type":        "turn.plan_updated",
			"turn_id":     turnID,
			"explanation": jv.Get(params, "explanation"),
			"plan":        orDefault("plan", []any{}),
		})
	case "item/started", "item/completed":
		if !jv.Has(params, "item") {
			return ""
		}
		lineType := "item.started"
		if method == "item/completed" {
			lineType = "item.completed"
		}
		return withTurnID(map[string]any{"type": lineType, "item": transcript.NormalizeItemTypes(jv.Get(params, "item"))})
	case "item/fileChange/patchUpdated":
		return jv.Marshal(map[string]any{
			"type":    "item.file_change.patch_updated",
			"item_id": jv.Get(params, "itemId"),
			"changes": orDefault("changes", []any{}),
		})
	case "item/plan/delta":
		return jv.Marshal(map[string]any{
			"type":    "item.plan.delta",
			"item_id": jv.Get(params, "itemId"),
			"turn_id": jv.Get(params, "turnId"),
			"delta":   orDefault("delta", ""),
		})
	}
	return ""
}
