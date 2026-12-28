package store

import (
	"os"
	"strings"

	"github.com/coollabsio/jean/internal/chat/model"
)

// AppendSyntheticReply appends a reply as synthetic history lines (an
// assistant line plus one tool result line per tool output), so history
// reload rebuilds it for backends that are not tailed from a JSONL stream.
// A first text block equal to echoedPrompt is dropped (OpenCode echoes the
// prompt). A tool call of a subagent that has no block gets its own line
// with the top-level parent_tool_use_id, as in a Claude run log. keepErrors
// flags the results of failed tool calls. Map keys are written sorted.
func AppendSyntheticReply(outputFile, content string, blocks []model.ContentBlock, toolCalls []model.ToolCall, echoedPrompt string, keepErrors bool) error {
	file, err := os.OpenFile(outputFile, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	var lines []byte
	writeLine := func(v any) {
		if data, lineErr := model.MarshalCompact(v); lineErr != nil {
			err = lineErr
		} else {
			lines = append(append(lines, data...), '\n')
		}
	}
	assistant := func(content []map[string]any) map[string]any {
		return map[string]any{"type": "assistant", "message": map[string]any{"content": content}}
	}
	if len(blocks) == 0 {
		writeLine(assistant([]map[string]any{{"type": "text", "text": content}}))
	} else {
		if blocks[0].Type == model.BlockText && strings.TrimSpace(blocks[0].Text) == echoedPrompt {
			blocks = blocks[1:]
		}
		toolUse := func(call *model.ToolCall) map[string]any {
			return map[string]any{"type": "tool_use", "id": call.ID, "name": call.Name, "input": call.Input}
		}
		inBlock := map[string]bool{}
		out := make([]map[string]any, 0, len(blocks))
		for _, block := range blocks {
			switch block.Type {
			case model.BlockText:
				out = append(out, map[string]any{"type": "text", "text": block.Text})
			case model.BlockToolUse:
				inBlock[block.ToolCallID] = true
				entry := map[string]any{"type": "tool_use", "id": block.ToolCallID, "name": "", "input": nil}
				for i := range toolCalls {
					if toolCalls[i].ID == block.ToolCallID {
						entry = toolUse(&toolCalls[i])
						break
					}
				}
				out = append(out, entry)
			case model.BlockThinking:
				out = append(out, map[string]any{"type": "thinking", "thinking": block.Thinking})
			case model.BlockUserInput:
				out = append(out, map[string]any{"type": "user_input", "text": block.Text})
			}
		}
		writeLine(assistant(out))
		for i := range toolCalls {
			if call := &toolCalls[i]; call.ParentToolUseID != nil && !inBlock[call.ID] {
				line := assistant([]map[string]any{toolUse(call)})
				line["parent_tool_use_id"] = *call.ParentToolUseID
				writeLine(line)
			}
		}
		for i := range toolCalls {
			if output := toolCalls[i].Output; output != nil {
				result := map[string]any{"type": "tool_result", "tool_use_id": toolCalls[i].ID, "content": *output}
				if isError := toolCalls[i].IsError; keepErrors && isError != nil && *isError {
					result["is_error"] = true
				}
				writeLine(map[string]any{"type": "user", "message": map[string]any{"content": []map[string]any{result}}})
			}
		}
	}
	if _, writeErr := file.Write(lines); err == nil {
		err = writeErr
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	return err
}
