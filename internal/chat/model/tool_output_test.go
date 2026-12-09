package model

import (
	"fmt"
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
