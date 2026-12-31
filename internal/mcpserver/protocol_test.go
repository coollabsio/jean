package mcpserver

import (
	"encoding/json"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"
)

func findTool(t *testing.T, name string) map[string]any {
	t.Helper()
	for _, item := range toolRegistry() {
		if tool := item.(map[string]any); tool["name"] == name {
			return tool
		}
	}
	t.Fatalf("%s tool exists", name)
	return nil
}

// path walks nested objects ("inputSchema", "properties", "x").
func path(v any, keys ...string) any {
	for _, k := range keys {
		m, _ := v.(map[string]any)
		v = m[k]
	}
	return v
}

func strs(v any) []string {
	items, _ := v.([]any)
	out := []string{}
	for _, item := range items {
		out = append(out, item.(string))
	}
	return out
}

func TestEveryAdvertisedToolHasAHandler(t *testing.T) {
	var advertised []string
	for _, item := range toolRegistry() {
		advertised = append(advertised, item.(map[string]any)["name"].(string))
	}
	var handled []string
	for name := range tools {
		handled = append(handled, name)
	}
	sort.Strings(advertised)
	sort.Strings(handled)
	if !reflect.DeepEqual(advertised, handled) {
		t.Fatalf("advertised tools %v\nhandled tools %v", advertised, handled)
	}
	if len(advertised) != 56 {
		t.Fatalf("want 56 advertised tools, got %d", len(advertised))
	}
	for name := range rateLimitedTools {
		if _, ok := tools[name]; !ok {
			t.Errorf("rate-limited tool %s has no handler", name)
		}
	}
}

func TestToolRegistrySchemas(t *testing.T) {
	required := map[string][]string{
		"add_project":                          {"path"},
		"clone_project":                        {"url", "path"},
		"init_project":                         {"path"},
		"remove_project":                       {"projectId"},
		"create_worktree_from_existing_branch": {"projectId", "branchName"},
		"rename_worktree":                      {"worktreeId", "newName"},
		"delete_session":                       {"sessionId"},
		"reopen_session":                       {"sessionId"},
		"move_session":                         {"sessionId", "targetWorktreeId"},
		"start_run_environment":                {"worktreeId"},
		"set_session_model":                    {"sessionId", "model"},
		"set_session_settings":                 {"sessionId"},
		"set_subagent_limit":                   {"backend", "maxSubagents"},
		"get_session_capabilities":             {"backend"},
		"create_commit":                        {"worktreeId"},
		"create_pull_request":                  {"worktreeId"},
		"link_worktree_pr":                     {"worktreeId", "prNumber"},
		"unlink_worktree_pr":                   {"worktreeId"},
		"request_coderabbit_review":            {"worktreeId"},
		"update_worktree_labels":               {"worktreeId", "action"},
		"list_security_issues":                 {"projectId"},
		"list_security_advisories":             {"projectId"},
		"list_linear_issues":                   {"projectId"},
	}
	for name, want := range required {
		if got := strs(path(findTool(t, name), "inputSchema", "required")); !reflect.DeepEqual(got, want) {
			t.Errorf("%s required = %v, want %v", name, got, want)
		}
	}
	if got := strs(path(findTool(t, "get_run_environments"), "inputSchema", "required")); len(got) != 0 {
		t.Errorf("get_run_environments should not require filters: %v", got)
	}

	cw := findTool(t, "create_worktree")
	if path(cw, "inputSchema", "properties", "openInJean") != nil || strings.Contains(cw["description"].(string), "openInJean") {
		t.Error("create_worktree must not expose or document an auto-open option")
	}
	if path(findTool(t, "create_worktree_from_existing_branch"), "inputSchema", "properties", "autoOpenInJean") != nil {
		t.Error("create_worktree_from_existing_branch must not expose auto-open")
	}
	for prop, typ := range map[string]string{"prNumber": "integer", "linearIssueIdentifier": "string", "ghsaId": "string", "planeWorkItemIdentifier": "string"} {
		if got := path(cw, "inputSchema", "properties", prop, "type"); got != typ {
			t.Errorf("create_worktree %s type = %v", prop, got)
		}
	}
	if got := strs(path(cw, "inputSchema", "properties", "action", "enum")); !reflect.DeepEqual(got, []string{"start_autoinvestigating"}) {
		t.Errorf("create_worktree action enum = %v", got)
	}
	if d := cw["description"].(string); !strings.Contains(d, "ghsaId") || !strings.Contains(d, "security advisor") {
		t.Error("create_worktree description must document ghsaId and security advisories")
	}

	enums := map[[2]string][]string{
		{"get_usage", "backend"}:                     {"claude", "codex", "grok", "opencode", "all"},
		{"set_session_model", "backend"}:             {"claude", "codex", "cursor", "opencode", "pi", "commandcode", "grok", "kimi", "antigravity", "muse"},
		{"update_worktree_labels", "action"}:         {"add", "remove", "set", "clear"},
		{"list_security_issues", "state"}:            {"open", "dismissed", "fixed", "auto_dismissed", "all"},
		{"send_chat_message", "executionMode"}:       executionModes,
		{"send_chat_message", "thinkingLevel"}:       thinkingLevels,
		{"send_chat_message", "effortLevel"}:         effortLevels,
		{"delegate_task", "executionMode"}:           executionModes,
		{"delegate_task", "isolation"}:               {"shared", "worktree"},
		{"list_security_advisories", "state"}:        {"draft", "published", "triage", "closed", "all"},
		{"set_session_settings", "executionMode"}:    executionModes,
		{"get_session_capabilities", "backend"}:      {"claude", "codex", "cursor", "opencode", "pi", "commandcode", "grok", "kimi", "antigravity", "muse"},
		{"list_github_prs", "state"}:                 {"open", "closed", "merged", "all"},
		{"list_github_issues", "state"}:              {"open", "closed", "all"},
		{"send_chat_message", "backend"}:             {"claude", "codex", "cursor", "opencode", "pi", "commandcode", "grok", "kimi", "antigravity", "muse"},
		{"get_worktree_diff", "diffType"}:            nil,
		{"set_session_settings", "backend"}:          {"claude", "codex", "cursor", "opencode", "pi", "commandcode", "grok", "kimi", "antigravity", "muse"},
		{"set_session_settings", "thinkingLevel"}:    thinkingLevels,
		{"set_session_settings", "effortLevel"}:      effortLevels,
		{"list_security_issues", "projectId"}:        nil,
		{"list_linear_issues", "projectId"}:          nil,
		{"list_security_advisories", "projectId"}:    nil,
		{"create_worktree", "linearIssueIdentifier"}: nil,
	}
	for key, want := range enums {
		prop := path(findTool(t, key[0]), "inputSchema", "properties", key[1])
		if prop == nil {
			t.Errorf("%s has no property %s", key[0], key[1])
			continue
		}
		if want == nil {
			continue
		}
		if got := strs(path(prop, "enum")); !reflect.DeepEqual(got, want) {
			t.Errorf("%s.%s enum = %v, want %v", key[0], key[1], got, want)
		}
	}
	if path(findTool(t, "list_security_issues"), "inputSchema", "properties", "state", "default") != "open" {
		t.Error("list_security_issues state must default to open")
	}
	for _, prop := range []string{"backend", "provider", "model", "fastMode", "effortLevel", "thinkingLevel", "executionMode"} {
		if path(findTool(t, "set_session_settings"), "inputSchema", "properties", prop) == nil {
			t.Errorf("set_session_settings misses %s", prop)
		}
	}
	diff := path(findTool(t, "get_worktree_diff"), "inputSchema", "properties", "maxBytes")
	if path(diff, "maximum") != json.Number("200000") || path(diff, "default") != json.Number("60000") {
		t.Errorf("get_worktree_diff maxBytes must be bounded: %v", diff)
	}

	descriptions := map[string][]string{
		"delete_session":       {"30 days"},
		"reopen_session":       {"closed", "active"},
		"send_chat_message":    {"Deleted sessions are rejected", "inherit"},
		"get_run_environments": {"running"},
		"delete_worktree":      {"background", "started", "not completion"},
		"remove_project":       {"kept"},
	}
	for name, parts := range descriptions {
		d := findTool(t, name)["description"].(string)
		for _, p := range parts {
			if !strings.Contains(d, p) {
				t.Errorf("%s description misses %q", name, p)
			}
		}
	}
	for _, removed := range []string{"archive_worktree", "unarchive_worktree", "list_archived_worktrees", "permanently_delete_worktree", "archive_session", "unarchive_session"} {
		if _, ok := tools[removed]; ok {
			t.Errorf("archive tool %s must be gone", removed)
		}
	}
}

func TestRateLimitedTools(t *testing.T) {
	for _, name := range []string{"add_project", "clone_project", "init_project", "remove_project", "delete_worktree", "import_worktree",
		"create_worktree_from_existing_branch", "delete_session", "reopen_session", "move_session", "start_run_environment", "set_session_model",
		"set_session_settings", "create_commit", "create_pull_request", "link_worktree_pr", "merge_pull_request", "push_worktree",
		"request_coderabbit_review", "run_review", "unlink_worktree_pr", "send_chat_message", "delegate_task", "set_subagent_limit"} {
		if !rateLimitedTools[name] {
			t.Errorf("%s must be rate-limited", name)
		}
	}
	for _, name := range []string{"get_run_environments", "get_usage", "get_session_capabilities", "get_subagent_limits", "list_models", "list_projects", ClaudePermissionPromptTool} {
		if rateLimitedTools[name] {
			t.Errorf("%s is read-only and must not be rate-limited", name)
		}
	}
	if len(rateLimitedTools) != 28 {
		t.Fatalf("want 28 rate-limited tools, got %d", len(rateLimitedTools))
	}
}

func TestRateCheckWindow(t *testing.T) {
	resetRateLimits()
	now := time.Unix(1000, 0)
	for i := 0; i < 2; i++ {
		if !rateCheck("src-window", "tool", 2, now) {
			t.Fatalf("call %d should pass", i)
		}
	}
	if rateCheck("src-window", "tool", 2, now.Add(time.Second)) {
		t.Fatal("third call within a minute must be limited")
	}
	if !rateCheck("src-window", "other", 2, now) {
		t.Fatal("buckets are per tool")
	}
	if !rateCheck("src-window", "tool", 2, now.Add(61*time.Second)) {
		t.Fatal("calls older than the window must expire")
	}
	if !rateCheck("src-window", "tool", 0, now) {
		t.Fatal("limit 0 turns the check off")
	}
}

func TestRequireNonEmptyStrRejectsBlankValues(t *testing.T) {
	_, err := args{"path": "   "}.requireNonEmptyStr("path")
	te := asToolError(err)
	if te.Code != -32602 || !strings.Contains(te.Message, "path") {
		t.Fatalf("got %+v", te)
	}
	v, err := args{"path": " /tmp/repo "}.requireNonEmptyStr("path")
	if err != nil || v != "/tmp/repo" {
		t.Fatalf("got %q %v", v, err)
	}
}

func TestClaudePermissionDecisionFollowsAnswerButKeepsBlockingToolsDenied(t *testing.T) {
	findTool(t, ClaudePermissionPromptTool)
	allow := claudePermissionDecision(parseArgs(json.RawMessage(`{"tool_name":"mcp__claude-in-chrome__navigate","input":{"url":"https://example.com","tabId":1}}`)), true)
	if allow["behavior"] != "allow" || path(allow["updatedInput"], "url") != "https://example.com" {
		t.Fatalf("allow = %v", allow)
	}
	for _, name := range []string{"WebSearch", "WebFetch", "Bash"} {
		a := args{"tool_name": name}
		if claudePermissionDecision(a, true)["behavior"] != "allow" || claudePermissionDecision(a, false)["behavior"] != "deny" {
			t.Errorf("%s does not follow the answer", name)
		}
	}
	for _, name := range []string{"AskUserQuestion", "ExitPlanMode"} {
		deny := claudePermissionDecision(args{"tool_name": name}, true)
		if deny["behavior"] != "deny" || deny["message"] != "Permission to use "+name+" was not granted." {
			t.Errorf("%s must stay denied: %v", name, deny)
		}
	}
}

func protocol(t *testing.T, line string, proxy func(toolCallRequest) (any, error)) string {
	t.Helper()
	resp := handleStdioMessage([]byte(line), proxy)
	if resp == nil {
		return ""
	}
	out, err := canonical(resp, "")
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func TestHandleProtocolMessage(t *testing.T) {
	noProxy := func(toolCallRequest) (any, error) { t.Fatal("unexpected tool call"); return nil, nil }
	if got := protocol(t, `{"jsonrpc":"2.0","id":7,"method":"ping"}`, noProxy); got != `{"id":7,"jsonrpc":"2.0","result":{}}` {
		t.Errorf("ping: %s", got)
	}
	if got := protocol(t, `{"jsonrpc":"2.0","method":"notifications/initialized"}`, noProxy); got != "" {
		t.Errorf("notification must not be answered: %s", got)
	}
	if got := protocol(t, `{"jsonrpc":"2.0","id":"a","method":"nope"}`, noProxy); got != `{"error":{"code":-32601,"message":"Method not found: nope"},"id":"a","jsonrpc":"2.0"}` {
		t.Errorf("unknown: %s", got)
	}
	if got := protocol(t, `not json`, noProxy); !strings.HasPrefix(got, `{"error":{"code":-32700,"message":"Parse error: `) || !strings.HasSuffix(got, `"id":null,"jsonrpc":"2.0"}`) {
		t.Errorf("parse error: %s", got)
	}
	if got := protocol(t, `[1]`, noProxy); got != `{"error":{"code":-32601,"message":"Method not found: "},"id":null,"jsonrpc":"2.0"}` {
		t.Errorf("non-object message: %s", got)
	}
	init := protocol(t, `{"jsonrpc":"2.0","id":1,"method":"initialize"}`, noProxy)
	if !strings.Contains(init, `"protocolVersion":"2024-11-05"`) || !strings.Contains(init, `"capabilities":{"tools":{}}`) || !strings.Contains(init, `"name":"jean"`) {
		t.Errorf("initialize: %s", init)
	}
	list := protocol(t, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`, noProxy)
	if strings.Count(list, `"inputSchema"`) != 56 {
		t.Errorf("tools/list: %d tools", strings.Count(list, `"inputSchema"`))
	}
	if got := protocol(t, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{}}`, noProxy); got != `{"error":{"code":-32000,"message":"missing 'name'"},"id":3,"jsonrpc":"2.0"}` {
		t.Errorf("missing name: %s", got)
	}
	var seen toolCallRequest
	got := protocol(t, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"list_projects"}}`, func(c toolCallRequest) (any, error) {
		seen = c
		return map[string]any{"ok": true}, nil
	})
	if got != `{"id":4,"jsonrpc":"2.0","result":{"ok":true}}` || seen.Name != "list_projects" || string(seen.Arguments) != "{}" {
		t.Errorf("tools/call: %s %+v", got, seen)
	}
}

func TestCanonicalSortsKeys(t *testing.T) {
	out, err := canonical(map[string]any{"b": 1, "a": []any{}, "c": map[string]any{}, "d": "<&>"}, "  ")
	if err != nil {
		t.Fatal(err)
	}
	want := "{\n  \"a\": [],\n  \"b\": 1,\n  \"c\": {},\n  \"d\": \"<&>\"\n}"
	if string(out) != want {
		t.Fatalf("got %s", out)
	}
}
