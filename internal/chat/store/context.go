package store

import (
	"strings"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/core"
)

// RunContext reads the context size of a run from what its backend left on
// disk. Zeros when unknown.
func RunContext(rt *core.Runtime, metadata *model.SessionMetadata, run *model.RunEntry) (tokens, window uint64) {
	backend := metadata.Backend
	if run.Backend != nil {
		backend = *run.Backend
	}
	if entry, ok := backendLog(backend); ok && entry.Context != nil {
		return entry.Context(metadata, run)
	}
	if backend != model.BackendClaude {
		return 0, 0
	}
	lines, err := ReadRunLog(rt, metadata.ID, run.RunID)
	if err != nil {
		return 0, 0
	}
	return claudeLogContext(lines)
}

func claudeLogContext(lines []string) (tokens, window uint64) {
	var callModel string
	for _, line := range lines {
		msg, err := decodeJSONValue([]byte(line))
		if err != nil {
			continue
		}
		switch jsonStrOr(msg, "type", "") {
		case "assistant":
			// Subagent calls fill their own context, not the session's.
			if jsonField(msg, "parent_tool_use_id") != nil {
				continue
			}
			if t, m := ClaudeCallContext(jsonField(msg, "message")); t > 0 {
				tokens, callModel = t, m
			}
		case "result":
			if w := ClaudeContextWindow(jsonField(msg, "modelUsage"), callModel); w > 0 {
				window = w
			}
		}
	}
	return tokens, window
}

// ClaudeCallContext is the prompt size of one Claude API call (fresh input
// plus cache reads and writes) and its model, from an assistant message.
func ClaudeCallContext(message any) (tokens uint64, model string) {
	usage := jsonField(message, "usage")
	for _, key := range []string{"input_tokens", "cache_read_input_tokens", "cache_creation_input_tokens"} {
		n, _ := jsonU64(usage, key)
		tokens += n
	}
	return tokens, jsonStrOr(message, "model", "")
}

// ClaudeContextWindow is the window of model in a result's modelUsage, which is
// keyed by model id, sometimes with a suffix such as "[1m]". 0 when unknown.
func ClaudeContextWindow(modelUsage any, model string) uint64 {
	if model == "" {
		return 0
	}
	if window, _ := jsonU64(jsonField(modelUsage, model), "contextWindow"); window > 0 {
		return window
	}
	entries, _ := modelUsage.(map[string]any)
	var window uint64
	for id, entry := range entries {
		if strings.HasPrefix(id, model+"[") {
			w, _ := jsonU64(entry, "contextWindow")
			window = max(window, w)
		}
	}
	return window
}
