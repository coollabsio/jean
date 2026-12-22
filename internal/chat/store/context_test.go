package store

import "testing"

func TestClaudeLogContext(t *testing.T) {
	tokens, window := claudeLogContext([]string{
		`{"type":"assistant","message":{"model":"m","usage":{"input_tokens":1,"cache_read_input_tokens":50}}}`,
		`{"type":"assistant","message":{"model":"m","usage":{"input_tokens":2,"cache_read_input_tokens":300,"cache_creation_input_tokens":100}}}`,
		`{"type":"assistant","parent_tool_use_id":"t1","message":{"model":"m","usage":{"input_tokens":999}}}`,
		`not json`,
		`{"type":"result","modelUsage":{"m[1m]":{"contextWindow":1000000}}}`,
	})
	if tokens != 402 || window != 1000000 {
		t.Fatalf("got %d / %d", tokens, window)
	}
}
