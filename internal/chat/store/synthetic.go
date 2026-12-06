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
// prompt). Rust: append_synthetic_reply. Maps keep serde_json's sorted keys.
func AppendSyntheticReply(outputFile, content string, blocks []model.ContentBlock, toolCalls []model.ToolCall, echoedPrompt string) {
	file, err := os.OpenFile(outputFile, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		return
	}
	defer file.Close()
	writeLine := func(v any) {
		if data, err := model.MarshalCompact(v); err == nil {
			_, _ = file.Write(append(data, '\n'))
		}
	}
	assistant := func(content []map[string]any) map[string]any {
		return map[string]any{"type": "assistant", "message": map[string]any{"content": content}}
	}
	if len(blocks) == 0 {
		writeLine(assistant([]map[string]any{{"type": "text", "text": content}}))
		return
	}
	if blocks[0].Type == model.BlockText && strings.TrimSpace(blocks[0].Text) == echoedPrompt {
		blocks = blocks[1:]
	}
	out := make([]map[string]any, 0, len(blocks))
	for _, block := range blocks {
		switch block.Type {
		case model.BlockText:
			out = append(out, map[string]any{"type": "text", "text": block.Text})
		case model.BlockToolUse:
			entry := map[string]any{"type": "tool_use", "id": block.ToolCallID, "name": "", "input": nil}
			for i := range toolCalls {
				if toolCalls[i].ID == block.ToolCallID {
					entry["name"] = toolCalls[i].Name
					entry["input"] = toolCalls[i].Input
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
		if output := toolCalls[i].Output; output != nil {
			writeLine(map[string]any{
				"type": "user",
				"message": map[string]any{"content": []map[string]any{{
					"type": "tool_result", "tool_use_id": toolCalls[i].ID, "content": *output,
				}}},
			})
		}
	}
}
