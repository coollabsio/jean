package mcpserver

// read_session_messages: a session's history for an agent. The tool inputs
// and outputs of a few runs can be far larger than an agent's context, so
// the default leaves them out.

const (
	historyFull = "full"

	compactHistoryRuns = 10
	fullHistoryRuns    = 50
	maxHistoryRuns     = 200
)

// inputTools are the tools whose input is part of the conversation: a
// question to the user, or a plan.
var inputTools = map[string]bool{"AskUserQuestion": true, "question": true, "ExitPlanMode": true, "CodexPlan": true}

func readSessionMessages(c *call) (any, error) {
	sessionID, err := c.args.requireStr("sessionId")
	if err != nil {
		return nil, err
	}
	if err := c.args.validateOptionalEnum("detail", []string{"compact", historyFull}); err != nil {
		return nil, err
	}
	full := c.args.optionalStr("detail") == historyFull
	limit, ok := c.args.u64("limit")
	switch {
	case !ok && full:
		limit = fullHistoryRuns
	case !ok:
		limit = compactHistoryRuns
	}
	limit = min(max(limit, 1), maxHistoryRuns)
	worktreeID, path, err := resolveSessionWorktree(c.rt, sessionID)
	if err != nil {
		return nil, err
	}
	command, payload := "get_session", map[string]any{"sessionId": sessionID, "worktreeId": worktreeID, "worktreePath": path, "limit": limit}
	if _, present := c.args["beforeRunIndex"]; present {
		before, ok := c.args.u64("beforeRunIndex")
		if !ok || before > 1<<32-1 {
			return nil, invalidParams("Invalid beforeRunIndex")
		}
		command, payload = "load_older_session_messages", map[string]any{"sessionId": sessionID, "beforeRunIndex": before, "limit": limit}
	}
	history, err := dispatch(c.ctx, c.rt, command, payload)
	if err != nil || full {
		return history, err
	}
	return compactHistory(history), nil
}

// compactHistory keeps what was said, and counts the tool calls.
func compactHistory(history any) map[string]any {
	out := pick(history, "id", "name", "backend", "last_run_status", "waiting_for_input", "waiting_for_input_type", "total_runs", "loaded_run_start_index")
	messages, _ := field(history, "messages").([]any)
	compact := make([]any, len(messages))
	for i, message := range messages {
		m := pick(message, "id", "role", "timestamp", "content", "model")
		if field(message, "cancelled") == true {
			m["cancelled"] = true
		}
		counts, inputs := map[string]int{}, []any{}
		calls, _ := field(message, "tool_calls").([]any)
		for _, call := range calls {
			// A call of a native subagent belongs to its Agent call.
			if parent, _ := field(call, "parent_tool_use_id").(string); parent != "" {
				continue
			}
			name, _ := field(call, "name").(string)
			counts[name]++
			if inputTools[name] {
				inputs = append(inputs, pick(call, "name", "input"))
			}
		}
		if len(counts) > 0 {
			m["tool_counts"] = counts
		}
		if len(inputs) > 0 {
			m["plans_and_questions"] = inputs
		}
		compact[i] = m
	}
	out["messages"] = compact
	return out
}

// pick copies the keys of v that have a value.
func pick(v any, keys ...string) map[string]any {
	out := map[string]any{}
	for _, key := range keys {
		if value := field(v, key); value != nil {
			out[key] = value
		}
	}
	return out
}
