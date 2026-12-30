package model

import (
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Tool output sent to clients keeps this much of its start and of its end.
// An output is cut only when that saves more than toolOutputSlack, so a
// capped output is never cut again.
const (
	ToolOutputHeadBytes = 128 << 10
	ToolOutputTailBytes = 128 << 10
	toolOutputSlack     = 4 << 10
)

// CapToolOutput bounds a tool output for clients: a long one keeps its head
// and tail around a marker line that says how many bytes are gone. Cuts fall
// on rune boundaries. The run log on disk keeps the full output.
func CapToolOutput(output string) string {
	return cutToolOutput(output, ToolOutputHeadBytes, ToolOutputTailBytes, toolOutputSlack)
}

func cutToolOutput(output string, headBytes, tailBytes, slack int) string {
	if len(output) <= headBytes+tailBytes+slack {
		return output
	}
	head := headBytes
	for head > 0 && !utf8.RuneStart(output[head]) {
		head--
	}
	tail := len(output) - tailBytes
	for tail < len(output) && !utf8.RuneStart(output[tail]) {
		tail++
	}
	return output[:head] + "\n… [" + strconv.Itoa(tail-head) + " bytes truncated] …\n" + output[tail:]
}

// CapToolOutputs applies CapToolOutput to every call. It replaces the Output
// pointer of a call it cuts and never writes through the old one.
func CapToolOutputs(calls []ToolCall) {
	for i := range calls {
		if out := calls[i].Output; out != nil {
			if capped := CapToolOutput(*out); len(capped) != len(*out) {
				calls[i].Output = &capped
			}
		}
	}
}

// A history load with previews sends this much of the start and of the end
// (where errors are) of a long output. The client loads the rest on demand
// (`get_tool_call_output`). A long autonomous run can hold thousands of
// shell outputs of 2-20 KB each, so the preview stays small.
const (
	toolOutputPreviewHeadBytes = 512
	toolOutputPreviewTailBytes = 1 << 10
	toolOutputPreviewSlack     = 512
)

// previewedTools only show their output as text, so a cut output still
// renders. Tools whose output the client parses (agent reports, questions,
// file changes, todos) always send it in full.
func previewedTool(name string) bool {
	switch name {
	case "Bash", "Read", "read", "Grep", "Glob", "WebFetch":
		return true
	}
	// Claude names MCP tools mcp__server__tool, Codex mcp:server:tool.
	return strings.HasPrefix(name, "mcp__") || strings.HasPrefix(name, "mcp:")
}

// PreviewToolOutput returns the preview of one output of tool name, and the
// full length when it cut the output (nil: the output is complete). Live
// tool results and history loads use the same cut, so a row looks the same
// while it streams and after a reload.
func PreviewToolOutput(name, output string) (string, *int) {
	if !previewedTool(name) {
		return output, nil
	}
	preview := cutToolOutput(output, toolOutputPreviewHeadBytes, toolOutputPreviewTailBytes, toolOutputPreviewSlack)
	if len(preview) == len(output) {
		return output, nil
	}
	full := len(output)
	return preview, &full
}

// PreviewToolOutputs returns calls with each long text output cut to a short
// head and tail, and FullOutputLength set to the length it had. It copies
// the slice before it changes it: calls can be a cached parsed run.
func PreviewToolOutputs(calls []ToolCall) []ToolCall {
	out := calls
	for i := range calls {
		if calls[i].Output == nil {
			continue
		}
		preview, full := PreviewToolOutput(calls[i].Name, *calls[i].Output)
		if full == nil {
			continue
		}
		if &out[0] == &calls[0] {
			out = slices.Clone(calls)
		}
		out[i].Output = &preview
		out[i].FullOutputLength = full
	}
	return out
}

// heldBackTool reports a subagent call that a client only lists under its
// agent. Calls that a client reads elsewhere (file changes, questions,
// todos, nested agents, Jean's own MCP tools) stay in the message.
func heldBackTool(name string) bool {
	return previewedTool(name) && !strings.HasPrefix(name, "mcp__jean") && !strings.HasPrefix(name, "mcp:jean")
}

// HoldBackSubagentCalls removes the calls that a subagent made from msg and
// sets SubToolCount on its Task/Agent call. A call without a result stays:
// its live result needs it. One turn that runs many subagents
// can hold 10,000 calls (35 MB with previews) under a few collapsed rows. It
// copies the slices before it changes them: msg can be a cached parsed run.
func HoldBackSubagentCalls(msg *ChatMessage) {
	agents := map[string]int{} // Task/Agent call id -> its calls
	for i := range msg.ToolCalls {
		if call := &msg.ToolCalls[i]; call.Name == "Task" || call.Name == "Agent" {
			agents[call.ID] = 0
		}
	}
	held := map[string]bool{}
	for i := range msg.ToolCalls {
		call := &msg.ToolCalls[i]
		if call.ParentToolUseID == nil {
			continue
		}
		if _, ok := agents[*call.ParentToolUseID]; !ok {
			continue
		}
		agents[*call.ParentToolUseID]++
		if heldBackTool(call.Name) && call.Output != nil {
			held[call.ID] = true
		}
	}
	if len(held) == 0 {
		return
	}
	calls := make([]ToolCall, 0, len(msg.ToolCalls)-len(held))
	for _, call := range msg.ToolCalls {
		if !held[call.ID] {
			call.SubToolCount = agents[call.ID]
			calls = append(calls, call)
		}
	}
	blocks := make([]ContentBlock, 0, len(msg.ContentBlocks))
	for _, block := range msg.ContentBlocks {
		if block.Type != BlockToolUse || !held[block.ToolCallID] {
			blocks = append(blocks, block)
		}
	}
	msg.ToolCalls, msg.ContentBlocks = calls, blocks
}

// SubagentCalls returns the calls that the Task/Agent call agentID made. A
// nested agent has its SubToolCount.
func SubagentCalls(calls []ToolCall, agentID string) []ToolCall {
	counts := map[string]int{}
	out := []ToolCall{}
	for _, call := range calls {
		if call.ParentToolUseID == nil {
			continue
		}
		counts[*call.ParentToolUseID]++
		if *call.ParentToolUseID == agentID {
			out = append(out, call)
		}
	}
	for i := range out {
		out[i].SubToolCount = counts[out[i].ID]
	}
	return out
}
