package model

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestCapToolOutput(t *testing.T) {
	small := strings.Repeat("a", ToolOutputHeadBytes+ToolOutputTailBytes)
	if got := CapToolOutput(small); got != small {
		t.Fatal("an output within the cap changed")
	}

	big := "HEAD" + strings.Repeat("x", 3<<20) + "TAIL"
	got := CapToolOutput(big)
	removed := len(big) - ToolOutputHeadBytes - ToolOutputTailBytes
	marker := fmt.Sprintf("\n… [%d bytes truncated] …\n", removed)
	if len(got) != ToolOutputHeadBytes+ToolOutputTailBytes+len(marker) {
		t.Fatalf("capped length = %d", len(got))
	}
	if !strings.HasPrefix(got, "HEAD") || !strings.HasSuffix(got, "TAIL") || !strings.Contains(got, marker) {
		t.Fatal("capped output lost its head, tail, or marker")
	}
	if again := CapToolOutput(got); again != got {
		t.Fatal("a capped output was cut again")
	}
}

func TestCapToolOutputCutsOnRuneBoundaries(t *testing.T) {
	// Offsets shift the 3-byte runes across both cut points.
	for offset := range 3 {
		big := strings.Repeat("a", offset) + strings.Repeat("€", 1<<20)
		got := CapToolOutput(big)
		if !utf8.ValidString(got) {
			t.Fatalf("offset %d: capped output is not valid UTF-8", offset)
		}
		var removed int
		head, rest, _ := strings.Cut(got, "\n… [")
		if _, err := fmt.Sscanf(rest, "%d bytes truncated]", &removed); err != nil {
			t.Fatalf("offset %d: no marker: %v", offset, err)
		}
		_, tail, _ := strings.Cut(rest, "] …\n")
		if len(head)+removed+len(tail) != len(big) || big != head+big[len(head):len(head)+removed]+tail {
			t.Fatalf("offset %d: head %d + removed %d + tail %d != %d", offset, len(head), removed, len(tail), len(big))
		}
	}
}

func TestCapToolOutputsKeepsSmallAndMissingOutputs(t *testing.T) {
	small, big := "ok", strings.Repeat("x", 1<<20)
	calls := []ToolCall{{ID: "a", Output: &small}, {ID: "b"}, {ID: "c", Output: &big}}
	CapToolOutputs(calls)
	if calls[0].Output != &small || calls[1].Output != nil {
		t.Fatal("small or missing output changed")
	}
	if len(*calls[2].Output) >= 1<<20 || len(big) != 1<<20 {
		t.Fatal("big output not capped, or capped in place")
	}
}

func TestPreviewToolOutputs(t *testing.T) {
	long := "HEAD" + strings.Repeat("x", 50<<10) + "TAIL"
	short := "ok"
	calls := []ToolCall{
		{ID: "bash", Name: "Bash", Output: &long},
		{ID: "agent", Name: "Agent", Output: &long},
		{ID: "mcp", Name: "mcp__srv__tool", Output: &long},
		{ID: "small", Name: "Bash", Output: &short},
	}
	got := PreviewToolOutputs(calls)

	if *calls[0].Output != long || calls[0].FullOutputLength != nil {
		t.Fatal("the input slice changed; it can be a cached parsed run")
	}
	for _, i := range []int{0, 2} {
		out := *got[i].Output
		if len(out) > 3<<10 || !strings.HasPrefix(out, "HEAD") || !strings.HasSuffix(out, "TAIL") {
			t.Fatalf("%s preview = %d bytes", got[i].ID, len(out))
		}
		if got[i].FullOutputLength == nil || *got[i].FullOutputLength != len(long) {
			t.Fatalf("%s full length = %v", got[i].ID, got[i].FullOutputLength)
		}
	}
	if *got[1].Output != long || got[1].FullOutputLength != nil {
		t.Fatal("an agent report was cut; the client parses it")
	}
	if *got[3].Output != short || got[3].FullOutputLength != nil {
		t.Fatal("a short output changed")
	}
	if untouched := []ToolCall{{Name: "Bash", Output: &short}}; &PreviewToolOutputs(untouched)[0] != &untouched[0] {
		t.Fatal("a slice with nothing to cut was copied")
	}
}

func TestHoldBackSubagentCalls(t *testing.T) {
	out, agent, nested := "out", "agent", "nested"
	calls := []ToolCall{
		{ID: "top", Name: "Bash", Output: &out},
		{ID: "agent", Name: "Agent"},
		{ID: "child", Name: "Bash", Output: &out, ParentToolUseID: &agent},
		{ID: "running", Name: "Bash", ParentToolUseID: &agent},
		{ID: "edit", Name: "Edit", Output: &out, ParentToolUseID: &agent},
		{ID: "secret", Name: "mcp__jean__list_secrets", Output: &out, ParentToolUseID: &agent},
		{ID: "nested", Name: "Agent", ParentToolUseID: &agent},
		{ID: "grandchild", Name: "Read", Output: &out, ParentToolUseID: &nested},
		{ID: "orphan", Name: "Bash", Output: &out, ParentToolUseID: &out},
	}
	msg := ChatMessage{ToolCalls: calls}
	for _, c := range calls {
		msg.ContentBlocks = append(msg.ContentBlocks, ToolUseBlock(c.ID))
	}
	HoldBackSubagentCalls(&msg)

	want := []string{"top", "agent", "running", "edit", "secret", "nested", "orphan"}
	var ids, blocks []string
	counts := map[string]int{}
	for _, c := range msg.ToolCalls {
		ids = append(ids, c.ID)
		if c.SubToolCount > 0 {
			counts[c.ID] = c.SubToolCount
		}
	}
	for _, b := range msg.ContentBlocks {
		blocks = append(blocks, b.ToolCallID)
	}
	if !slices.Equal(ids, want) || !slices.Equal(blocks, want) {
		t.Fatalf("calls = %v, blocks = %v", ids, blocks)
	}
	if len(counts) != 2 || counts["agent"] != 5 || counts["nested"] != 1 {
		t.Fatalf("counts = %v", counts)
	}
	if calls[1].SubToolCount != 0 || calls[2].ID != "child" {
		t.Fatal("changed the caller's calls")
	}

	loaded := SubagentCalls(calls, "agent")
	if len(loaded) != 5 || loaded[0].ID != "child" || loaded[4].SubToolCount != 1 {
		t.Fatalf("subagent calls = %+v", loaded)
	}
}
