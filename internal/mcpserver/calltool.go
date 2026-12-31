package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/preferences"
)

// call is one tool call: who made it and with what arguments.
type call struct {
	ctx context.Context
	rt  *core.Runtime
	// source is the calling session id, or a label ("anon", "manual-dev")
	// for MCP clients outside a Jean session.
	source string
	args   args
}

// toolFunc runs one tool. Its result is re-encoded with sorted keys
// (canonical). A *toolError keeps its code; any other error is internal.
type toolFunc func(c *call) (any, error)

var tools = map[string]toolFunc{}

// registerTools adds tool handlers. Each tools_*.go file calls it from
// init(); TestEveryAdvertisedToolHasAHandler checks it against tools.json.
func registerTools(m map[string]toolFunc) {
	for name, fn := range m {
		if _, dup := tools[name]; dup {
			panic("mcpserver: duplicate tool " + name)
		}
		tools[name] = fn
	}
}

// rateLimitedTools are the mutating tools that count against the depth and
// rate limits.
var rateLimitedTools = map[string]bool{
	"add_project":                          true,
	"cancel_session_run":                   true,
	"clone_project":                        true,
	"create_commit":                        true,
	"create_pull_request":                  true,
	"create_session":                       true,
	"create_worktree":                      true,
	"create_worktree_from_existing_branch": true,
	"delegate_task":                        true,
	"delete_session":                       true,
	"delete_worktree":                      true,
	"import_worktree":                      true,
	"init_project":                         true,
	"link_session_issue":                   true,
	"link_worktree_pr":                     true,
	"merge_pull_request":                   true,
	"move_session":                         true,
	"push_worktree":                        true,
	"remove_project":                       true,
	"reopen_session":                       true,
	"request_coderabbit_review":            true,
	"run_review":                           true,
	"send_chat_message":                    true,
	"set_session_model":                    true,
	"set_session_settings":                 true,
	"set_subagent_limit":                   true,
	"start_run_environment":                true,
	"unlink_worktree_pr":                   true,
}

// callTool runs a tool for an MCP client and wraps the result as MCP text
// content.
func callTool(ctx context.Context, rt *core.Runtime, name string, arguments json.RawMessage, source string, depth uint32) (any, *toolError) {
	prefs, err := preferences.Load(rt)
	if err != nil {
		return nil, internalErr("%s", err.Error())
	}
	if !prefs.JeanMCPEnabled {
		return nil, internalErr("Jean MCP is disabled. Enable it in Preferences > MCP Servers.")
	}
	if rateLimitedTools[name] {
		if depth > prefs.JeanMCPMaxDepth {
			return nil, internalErr("Jean MCP recursion depth %d exceeds limit %d", depth, prefs.JeanMCPMaxDepth)
		}
		if !rateCheck(source, name, prefs.JeanMCPRateLimitPerMinute, time.Now()) {
			return nil, internalErr("Jean MCP rate limit exceeded (%d calls/min for source %s, tool %s)",
				prefs.JeanMCPRateLimitPerMinute, source, name)
		}
	}

	result, terr := runTool(ctx, rt, name, arguments, source)
	if terr != nil {
		return nil, terr
	}
	text, err := canonical(result, "  ")
	if err != nil {
		text = []byte("null")
	}
	return map[string]any{
		"content": []any{map[string]any{"type": "text", "text": string(text)}},
		"isError": false,
	}, nil
}

func runTool(ctx context.Context, rt *core.Runtime, name string, arguments json.RawMessage, source string) (result any, terr *toolError) {
	fn, ok := tools[name]
	if !ok {
		return nil, invalidParams("Unknown tool: %s", name)
	}
	defer func() {
		if p := recover(); p != nil {
			result, terr = nil, internalErr("Tool %s failed: %v", name, p)
		}
	}()
	out, err := fn(&call{ctx: ctx, rt: rt, source: source, args: parseArgs(arguments)})
	if err != nil {
		return nil, asToolError(err)
	}
	return out, nil
}

// dispatchCommand is core.Dispatch; tests swap it to fake the commands that
// other packages own.
var dispatchCommand = core.Dispatch

// dispatch runs a Jean command as the UI would. The result is decoded so
// tools can read fields from it (field, requireValueStr). Errors are plain
// (internal) errors.
func dispatch(ctx context.Context, rt *core.Runtime, command string, payload any) (any, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	out, err := dispatchCommand(ctx, rt, command, raw)
	if err != nil {
		return nil, err
	}
	var v any
	if len(out) == 0 {
		return nil, nil
	}
	if err := decodeJSON(out, &v); err != nil {
		return nil, fmt.Errorf("Failed to decode %s result: %w", command, err)
	}
	return v, nil
}

const rateLimitWindow = 60 * time.Second

var (
	rateMu      sync.Mutex
	rateBuckets = map[string][]time.Time{}
)

// rateCheck allows at most limit calls per minute per (source, tool). A
// limit of 0 turns the check off.
func rateCheck(source, tool string, limit uint32, now time.Time) bool {
	if limit == 0 {
		return true
	}
	rateMu.Lock()
	defer rateMu.Unlock()
	key := source + "::" + tool
	bucket := rateBuckets[key]
	for len(bucket) > 0 && now.Sub(bucket[0]) > rateLimitWindow {
		bucket = bucket[1:]
	}
	if uint32(len(bucket)) >= limit {
		rateBuckets[key] = bucket
		return false
	}
	rateBuckets[key] = append(bucket, now)
	return true
}
