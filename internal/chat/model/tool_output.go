package model

import (
	"strconv"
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
	if len(output) <= ToolOutputHeadBytes+ToolOutputTailBytes+toolOutputSlack {
		return output
	}
	head := ToolOutputHeadBytes
	for head > 0 && !utf8.RuneStart(output[head]) {
		head--
	}
	tail := len(output) - ToolOutputTailBytes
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
