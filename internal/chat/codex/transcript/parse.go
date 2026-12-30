package transcript

import (
	"sort"
	"strings"

	"github.com/coollabsio/jean/internal/chat/codex/internal/jv"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/core"
)

// RunLogHasVisibleAssistantArtifacts reports that a cancelled run with no
// assistant message still wrote output worth showing.
func RunLogHasVisibleAssistantArtifacts(lines []string, isPlanMode bool) bool {
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		msg, ok := jv.DecodeString(line)
		if !ok || jv.True(msg, "_run_meta") {
			continue
		}
		switch jv.StrOr(msg, "type", "") {
		case "turn.plan_updated", "item.plan.delta":
			if isPlanMode {
				return true
			}
		case "turn.completed":
			if text, ok := TurnOutputText(jv.Get(msg, "output")); ok && strings.TrimSpace(text) != "" {
				return true
			}
		case "item.started", "item.completed":
			item := jv.Get(msg, "item")
			switch jv.StrOr(item, "type", "") {
			case "agent_message":
				if text, ok := AgentMessageText(item); ok && strings.TrimSpace(text) != "" {
					return true
				}
			case "plan":
				if isPlanMode {
					return true
				}
			case "command_execution", "file_change", "mcp_tool_call", "collab_tool_call",
				"todo_list", "web_search", "image_generation", "image_view",
				"context_compaction", "dynamic_tool_call":
				return true
			}
		}
	}
	return false
}

func toolIDFor(itemID string) string {
	if itemID == "" {
		return core.NewUUID()
	}
	return itemID
}

// ParseRunToMessage rebuilds the assistant message of a Codex run from its
// JSONL lines (store.BackendLog.Parse).
func ParseRunToMessage(lines []string, run *model.RunEntry) (model.ChatMessage, error) {
	isPlanMode := run.ExecutionMode != nil && *run.ExecutionMode == "plan"
	var content string
	turnCompletedOutput := ""
	hasTurnCompletedOutput := false
	toolCalls := []model.ToolCall{}
	var blocks []model.ContentBlock
	pendingToolIDs := map[string]string{}

	// Crash-recovery snapshots renumber agent_message/reasoning items to
	// synthetic item-N ids while live notifications use real ids. The same
	// (kind, text) under both schemes renders once; two real ids with the
	// same text are kept (repeated model output).
	type textKey struct{ kind, text string }
	seenTextItems := map[textKey]string{}
	isDuplicateTextItem := func(kind, text, itemID string) bool {
		key := textKey{kind, text}
		firstID, seen := seenTextItems[key]
		if !seen {
			seenTextItems[key] = itemID
			return false
		}
		return firstID == itemID || strings.HasPrefix(firstID, "item-") || strings.HasPrefix(itemID, "item-")
	}

	addTool := func(id, name string, input any, output *string) {
		toolCalls = append(toolCalls, model.ToolCall{ID: id, Name: name, Input: jv.ToValue(input), Output: output})
		blocks = append(blocks, model.ToolUseBlock(id))
	}

	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		msg, ok := jv.DecodeString(line)
		if !ok || jv.True(msg, "_run_meta") {
			continue
		}
		turnID := jv.StrOr(msg, "turn_id", "")

		switch jv.StrOr(msg, "type", "") {
		case "steered_user_message":
			// User text injected mid-turn via turn/steer; Codex's own
			// userMessage items are filtered, this line keeps the order.
			if text, ok := jv.Str(msg, "text"); ok {
				blocks = append(blocks, model.UserInputBlock(text))
			}

		case "turn.plan_updated":
			if !isPlanMode {
				continue
			}
			toolID := ResolvePlanToolID(toolCalls, turnID, "")
			var explanation *string
			if s, ok := jv.Str(msg, "explanation"); ok {
				explanation = &s
			}
			steps, hasSteps := jv.AsArr(jv.Get(msg, "plan"))
			input := MergePlanInput(existingInput(toolCalls, toolID), nil, nil, explanation, steps, hasSteps)
			UpsertPlanToolCall(&toolCalls, &blocks, toolID, input)

		case "item.plan.delta":
			if !isPlanMode {
				continue
			}
			toolID := ResolvePlanToolID(toolCalls, turnID, jv.StrOr(msg, "item_id", ""))
			existing := existingInput(toolCalls, toolID)
			existingPlan, _ := jv.AsStr(jv.First(existing, "plan_preview", "plan"))
			preview := existingPlan + jv.StrOr(msg, "delta", "")
			input := MergePlanInput(existing, nil, &preview, nil, nil, false)
			UpsertPlanToolCall(&toolCalls, &blocks, toolID, input)

		case "item.started":
			item := NormalizeItemTypes(jv.Get(msg, "item"))
			itemType := jv.StrOr(item, "type", "")
			itemID := jv.StrOr(item, "id", "")
			switch itemType {
			case "plan":
				if !isPlanMode {
					continue
				}
				toolID := ResolvePlanToolID(toolCalls, turnID, itemID)
				var planText *string
				if s, ok := jv.Str(item, "text"); ok {
					planText = &s
				}
				input := MergePlanInput(existingInput(toolCalls, toolID), planText, nil, nil, nil, false)
				UpsertPlanToolCall(&toolCalls, &blocks, toolID, input)
			case "command_execution":
				toolID := toolIDFor(itemID)
				addTool(toolID, "Bash", map[string]any{"command": jv.StrOr(item, "command", "")}, nil)
				if itemID != "" {
					pendingToolIDs[itemID] = toolID
				}
			case "file_change":
				changes := jv.Get(item, "changes")
				if !jv.Has(item, "changes") {
					changes = []any{}
				}
				UpsertFileChangeToolCall(&toolCalls, &blocks, pendingToolIDs, itemID, changes)
			case "mcp_tool_call":
				server := jv.StrOr(item, "server", "unknown")
				tool := jv.StrOr(item, "tool", "unknown")
				toolID := toolIDFor(itemID)
				addTool(toolID, "mcp:"+server+":"+tool, jv.Get(item, "arguments"), nil)
				if itemID != "" {
					pendingToolIDs[itemID] = toolID
				}
			case "collab_tool_call":
				toolID := toolIDFor(itemID)
				addTool(toolID, NormalizeCollabToolName(jv.StrOr(item, "tool", "unknown")), item, nil)
				if itemID != "" {
					pendingToolIDs[itemID] = toolID
				}
			case "todo_list":
				toolID := toolIDFor(itemID)
				addTool(toolID, "CodexTodoList", item, nil)
				if itemID != "" {
					pendingToolIDs[itemID] = toolID
				}
			case "web_search", "image_generation", "image_view", "context_compaction":
				name := InformationalToolName(itemType)
				toolID := toolIDFor(itemID)
				addTool(toolID, name, InformationalToolInput(itemType, item), nil)
				if itemID != "" {
					pendingToolIDs[itemID] = toolID
				}
			}

		case "item.file_change.patch_updated":
			changes := jv.Get(msg, "changes")
			if !jv.Has(msg, "changes") {
				changes = []any{}
			}
			UpsertFileChangeToolCall(&toolCalls, &blocks, pendingToolIDs, jv.StrOr(msg, "item_id", ""), changes)

		case "item.completed":
			item := NormalizeItemTypes(jv.Get(msg, "item"))
			itemType := jv.StrOr(item, "type", "")
			itemID := jv.StrOr(item, "id", "")
			takePending := func() string {
				id := pendingToolIDs[itemID]
				delete(pendingToolIDs, itemID)
				return id
			}
			switch itemType {
			case "plan":
				if !isPlanMode {
					continue
				}
				toolID := ResolvePlanToolID(toolCalls, turnID, itemID)
				existing := existingInput(toolCalls, toolID)
				var planText *string
				if s, ok := jv.Str(item, "text"); ok {
					planText = &s
				} else if s, ok := jv.Str(existing, "plan_preview"); ok {
					planText = &s
				}
				input := MergePlanInput(existing, planText, nil, nil, nil, false)
				if tc := findTool(toolCalls, toolID); tc != nil {
					tc.Input = jv.ToValue(input)
				} else {
					UpsertPlanToolCall(&toolCalls, &blocks, toolID, input)
				}
			case "agent_message":
				text, ok := AgentMessageText(item)
				if !ok {
					continue
				}
				if run.Cancelled && content == text {
					continue
				}
				if isDuplicateTextItem("agent_message", text, itemID) {
					continue
				}
				content += text
				// In plan mode the final answer goes into the CodexPlan tool
				// instead of a text block, so it renders once.
				mergedIntoPlan := false
				if isPlanMode && jv.StrOr(item, "phase", "") == "final_answer" && text != "" {
					if tc := findPlanTool(toolCalls); tc != nil {
						tc.Input = jv.ToValue(MergePlanInput(Input(tc), &text, nil, nil, nil, false))
						mergedIntoPlan = true
					}
				}
				if !mergedIntoPlan {
					blocks = append(blocks, model.TextBlock(text))
				}
			case "command_execution":
				output := jv.StrOr(item, "aggregated_output", "")
				if toolID := takePending(); toolID != "" {
					if tc := findTool(toolCalls, toolID); tc != nil {
						tc.Output = &output
					}
				}
			case "file_change":
				// The diffs are already in the tool input.
				takePending()
			case "reasoning":
				if text, ok := jv.Str(item, "text"); ok {
					if isDuplicateTextItem("reasoning", text, itemID) {
						continue
					}
					blocks = append(blocks, model.ThinkingBlock(text))
				}
			case "mcp_tool_call":
				output := MCPToolOutput(item)
				if toolID := takePending(); toolID != "" {
					if tc := findTool(toolCalls, toolID); tc != nil {
						tc.Output = &output
					}
				}
			case "collab_tool_call":
				output := CollabToolOutput(item)
				if toolID := takePending(); toolID != "" {
					if tc := findTool(toolCalls, toolID); tc != nil {
						tc.Output = &output
						tc.Input = jv.ToValue(item)
					}
				}
			case "sub_agent_activity":
				if name, input, ok := SubAgentActivityTool(item); ok {
					completed := "completed"
					addTool(toolIDFor(itemID), name, input, &completed)
				}
			case "web_search", "image_generation", "image_view", "context_compaction":
				input := InformationalToolInput(itemType, item)
				output := InformationalToolOutput(itemType, item)
				toolID, ok := pendingToolIDs[itemID]
				delete(pendingToolIDs, itemID)
				if !ok {
					toolID = toolIDFor(itemID)
				}
				if tc := findTool(toolCalls, toolID); tc != nil {
					tc.Input = jv.ToValue(input)
					if output != "" {
						tc.Output = &output
					}
				} else {
					var out *string
					if output != "" {
						out = &output
					}
					addTool(toolID, InformationalToolName(itemType), input, out)
				}
			}

		case "turn.completed":
			if text, ok := TurnOutputText(jv.Get(msg, "output")); ok && text != "" {
				turnCompletedOutput, hasTurnCompletedOutput = text, true
			}

		case "item.updated":
			// Only todo_list items update in history.
			item := jv.Get(msg, "item")
			if jv.StrOr(item, "type", "") == "todo_list" {
				if toolID, ok := pendingToolIDs[jv.StrOr(item, "id", "")]; ok {
					if tc := findTool(toolCalls, toolID); tc != nil {
						tc.Input = jv.ToValue(item)
					}
				}
			}
		}
	}

	if content == "" && hasTurnCompletedOutput {
		content = turnCompletedOutput
		blocks = append(blocks, model.TextBlock(turnCompletedOutput))
	}

	hasExecutedTools := false
	for _, tc := range toolCalls {
		if tc.Name != PlanToolName {
			hasExecutedTools = true
			break
		}
	}
	if isPlanMode {
		if !hasExecutedTools {
			EnsurePlainTextPlanTool(&toolCalls, &blocks, content)
		}
		EnrichThinPlan(&toolCalls, &blocks, content)
	}
	SettleFinishedAgents(toolCalls, run)

	id := core.NewUUID()
	if run.AssistantMessageID != nil {
		id = *run.AssistantMessageID
	}
	timestamp := run.StartedAt
	if run.EndedAt != nil {
		timestamp = *run.EndedAt
	}
	return model.ChatMessage{
		ID:            id,
		Role:          model.RoleAssistant,
		Content:       content,
		Timestamp:     timestamp,
		ToolCalls:     toolCalls,
		ContentBlocks: blocks,
		Cancelled:     run.Cancelled,
		Recovered:     run.Recovered,
		Usage:         run.Usage,
	}, nil
}

func existingInput(toolCalls []model.ToolCall, toolID string) any {
	if tc := findTool(toolCalls, toolID); tc != nil {
		return Input(tc)
	}
	return nil
}

// MCPToolOutput is the text of an MCP tool result. The app-server sends
// result.content blocks or an error; old run logs have a plain output.
// Image data is replaced by "[image]".
func MCPToolOutput(item any) string {
	if jv.Has(item, "output") {
		value := jv.Get(item, "output")
		if s, ok := value.(string); ok {
			return s
		}
		return jv.Marshal(value)
	}
	if msg, ok := jv.Str(jv.Get(item, "error"), "message"); ok && msg != "" {
		return msg
	}
	content, _ := jv.Get(jv.Get(item, "result"), "content").([]any)
	parts := make([]string, 0, len(content))
	for _, block := range content {
		if text, ok := jv.Str(block, "text"); ok {
			parts = append(parts, text)
		} else if kind := jv.StrOr(block, "type", ""); kind != "" {
			parts = append(parts, "["+kind+"]")
		}
	}
	return strings.Join(parts, "\n")
}

// CollabToolOutput summarizes agents_states as "<thread>: <status> — <msg>"
// lines sorted by thread id, else "completed".
func CollabToolOutput(item any) string {
	states, ok := jv.AsObj(jv.Get(item, "agents_states"))
	if !ok {
		return "completed"
	}
	ids := make([]string, 0, len(states))
	for id := range states {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	parts := make([]string, 0, len(ids))
	for _, id := range ids {
		state := states[id]
		status := jv.StrOr(state, "status", "unknown")
		msg := jv.StrOr(state, "message", "")
		if msg == "" {
			parts = append(parts, id+": "+status)
		} else {
			parts = append(parts, id+": "+status+" — "+msg)
		}
	}
	if len(parts) == 0 {
		return "completed"
	}
	return strings.Join(parts, "\n")
}
