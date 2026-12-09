package model

import (
	"encoding/json"
	"strings"
	"testing"
)

// Nested types write into the enclosing encoder, so its escaping applies at
// every depth: Jean's encoders write <, & and U+2028 raw, json.Marshal
// escapes them.
func TestNestedEncodingFollowsTheEnclosingEncoder(t *testing.T) {
	text := "a<b>&c\u2028d\u2029"
	input, err := NewValue(map[string]any{"cmd": text})
	if err != nil {
		t.Fatal(err)
	}
	session := Session{Messages: []ChatMessage{{
		ID: "m1", Role: RoleAssistant, Content: text,
		ToolCalls:     []ToolCall{{ID: "t1", Name: "Bash", Input: input, Output: &text}},
		ContentBlocks: []ContentBlock{TextBlock(text), ToolUseBlock("t1")},
	}}}
	raw, escaped := `"a<b>&c`+"\u2028d\u2029"+`"`, `"a\u003cb\u003e\u0026c\u2028d\u2029"`
	for name, tc := range map[string]struct {
		encode func(any) ([]byte, error)
		want   string
	}{
		"compact": {MarshalCompact, raw},
		"pretty":  {MarshalPretty, raw},
		"json":    {json.Marshal, escaped},
	} {
		out, err := tc.encode(session)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		// content, tool input, tool output, text block
		if n := strings.Count(string(out), tc.want); n != 4 {
			t.Errorf("%s: %d of 4 strings encoded as %s:\n%s", name, n, tc.want, out)
		}
	}
	// The tool input Value is indented like the fields around it.
	pretty, _ := MarshalPretty(session)
	lines := strings.Split(string(pretty), "\n")
	indent := func(l string) int { return len(l) - len(strings.TrimLeft(l, " ")) }
	for i, l := range lines {
		if strings.HasSuffix(l, `"input": {`) && (i+1 == len(lines) || indent(lines[i+1]) != indent(l)+2) {
			t.Errorf("pretty tool input is not indented:\n%s", pretty)
		}
	}
}
