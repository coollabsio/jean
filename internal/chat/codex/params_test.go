package codex

import (
	"errors"
	"slices"
	"testing"

	"github.com/coollabsio/jean/internal/chat/codex/internal/jv"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/proc"
	"github.com/coollabsio/jean/internal/preferences"
)

// at reads a path in a params tree as compact JSON ("" when absent).
func at(v any, keys ...string) string {
	cur := v
	for _, key := range keys {
		if !jv.Has(cur, key) {
			return ""
		}
		cur = jv.Get(cur, key)
	}
	return jv.Marshal(cur)
}

func strp(s string) *string { return &s }

func catalog(pages ...string) func(string, any) (any, error) {
	call := 0
	return func(method string, params any) (any, error) {
		if method != "model/list" || at(params, "includeHidden") != "false" {
			panic("unexpected request " + method + " " + jv.Marshal(params))
		}
		page := pages[min(call, len(pages)-1)]
		call++
		v, _ := jv.DecodeString(page)
		return v, nil
	}
}

func TestInheritedModelFromCatalog(t *testing.T) {
	got, err := resolveInheritedModelFromCatalog(strp("gpt-6.1-sol-fast"), catalog(`{"data":[{"model":"gpt-5.6-terra","isDefault":false},{"model":"gpt-6-luna","isDefault":true}]}`))
	if err != nil || got == nil || *got != "gpt-6-luna" {
		t.Fatalf("account default: %v %v", got, err)
	}
	// A supported fast selection on page 2 is kept, fast suffix included.
	var cursors []string
	pages := []string{`{"data":[{"model":"gpt-5.6-terra","isDefault":true}],"nextCursor":"page-2"}`, `{"data":[{"model":"gpt-6-luna","isDefault":false}]}`}
	call := 0
	got, err = resolveInheritedModelFromCatalog(strp("gpt-6-luna-fast"), func(_ string, params any) (any, error) {
		cursors = append(cursors, at(params, "cursor"))
		v, _ := jv.DecodeString(pages[call])
		call++
		return v, nil
	})
	if err != nil || got == nil || *got != "gpt-6-luna-fast" || !slices.Equal(cursors, []string{"null", `"page-2"`}) {
		t.Fatalf("paged: %v %v cursors=%v", got, err, cursors)
	}
	got, err = resolveInheritedModelFromCatalog(nil, catalog(`{"data":[{"model":"internal-review","hidden":true,"isDefault":true},{"model":"gpt-6-luna","isDefault":false}]}`))
	if err != nil || got == nil || *got != "gpt-6-luna" {
		t.Fatalf("first visible: %v %v", got, err)
	}
	got, err = resolveInheritedModelFromCatalog(strp("custom-model"), catalog(`{"data":[]}`))
	if err != nil || got == nil || *got != "custom-model" {
		t.Fatalf("empty catalog: %v %v", got, err)
	}
	if _, err := resolveInheritedModelFromCatalog(nil, catalog(`{"unexpected":[]}`)); err == nil {
		t.Fatal("malformed catalog accepted")
	}
	if _, err := resolveInheritedModelFromCatalog(nil, catalog(`{"data":[],"nextCursor":"same-page"}`)); err == nil {
		t.Fatal("repeated cursor accepted")
	}
	if _, err := resolveInheritedModelFromCatalog(strp("gpt-6-luna"), func(string, any) (any, error) { return nil, errors.New("offline") }); err == nil {
		t.Fatal("catalog error swallowed")
	}
}

func TestInheritedModelKeepsCustomProviderModelWithoutServer(t *testing.T) {
	rt := testRuntime(t)
	got := resolveInheritedModel(t.Context(), rt, strp("provider-only-model"), strp("work"))
	if got == nil || *got != "provider-only-model" {
		t.Fatalf("got %v", got)
	}
}

func TestPermissionPoliciesApplyToThreadsAndEveryTurn(t *testing.T) {
	for _, c := range []struct{ mode, approval, sandbox, reviewer, collab string }{
		{"supervised", `"untrusted"`, `"readOnly"`, `"user"`, `"default"`},
		{"auto", `"on-request"`, `"workspaceWrite"`, `"auto_review"`, `"default"`},
		{"yolo", `"never"`, `"dangerFullAccess"`, `"user"`, `"default"`},
		{"plan", `"never"`, `"readOnly"`, `"user"`, `"plan"`},
	} {
		thread := buildThreadStartParams("/tmp/worktree", "gpt-5.4", c.mode, false, "", "", nil)
		turn := buildTurnStartParams("thread-1", "hello", "/tmp/worktree", c.mode, "", nil, nil, "gpt-5.4")
		if at(thread, "approvalPolicy") != c.approval || at(thread, "approvalsReviewer") != c.reviewer ||
			at(turn, "approvalPolicy") != c.approval || at(turn, "approvalsReviewer") != c.reviewer ||
			at(turn, "sandboxPolicy", "type") != c.sandbox || at(turn, "collaborationMode", "mode") != c.collab {
			t.Errorf("mode %s: thread=%s turn=%s", c.mode, jv.Marshal(thread), jv.Marshal(turn))
		}
	}
}

func TestMCPReloadBeforeThreadStart(t *testing.T) {
	err := reloadMCPServersBeforeThreadStart(func(method string, params any) (any, error) {
		if method != "config/mcpServer/reload" || params != nil {
			t.Fatalf("request %s %v", method, params)
		}
		return map[string]any{}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	err = reloadMCPServersBeforeThreadStart(func(string, any) (any, error) { return nil, errors.New("reload failed") })
	if err == nil || err.Error() != "reload failed" {
		t.Fatalf("reload failure = %v", err)
	}
}

func TestThreadStartParams(t *testing.T) {
	p := buildThreadStartParams("/tmp", "gpt-5.5", "plan", false, "Jean global system prompt", "", nil)
	if at(p, "developerInstructions") != `"Jean global system prompt"` || at(p, "baseInstructions") != "" {
		t.Errorf("developer instructions: %s", jv.Marshal(p))
	}
	p = buildThreadStartParams("/tmp", "gpt-5.5", "plan", false, "", "", nil)
	if at(p, "developerInstructions") != "" {
		t.Errorf("empty developer instructions sent: %s", jv.Marshal(p))
	}
	p = buildThreadStartParams("/tmp", "", "plan", false, "", "", nil)
	if at(p, "config", "features", "multi_agent") != "true" || at(p, "config", "agents", "max_threads") != "3" {
		t.Errorf("multi agent: %s", jv.Marshal(p))
	}
	if v := at(buildThreadStartParams("/tmp", "gpt-5.6-sol", "build", false, "", "", nil), "config", "model_verbosity"); v != `"medium"` {
		t.Errorf("default verbosity %s", v)
	}
	if v := at(buildThreadStartParams("/tmp", "gpt-5.6-sol", "build", false, "", "high", nil), "config", "model_verbosity"); v != `"high"` {
		t.Errorf("explicit verbosity %s", v)
	}
	p = buildThreadStartParams("/tmp", "gpt-5.3-fast", "plan", false, "", "", nil)
	if at(p, "model") != `"gpt-5.3"` || at(p, "serviceTier") != "" {
		t.Errorf("deprecated fast model: %s", jv.Marshal(p))
	}
	p = buildThreadStartParams("/tmp", "gpt-5.4", "build", false, "", "", nil)
	if at(p, "approvalPolicy", "granular") != `{"mcp_elicitations":false,"request_permissions":true,"rules":true,"sandbox_approval":true}` {
		t.Errorf("build approval policy: %s", at(p, "approvalPolicy"))
	}
	p = buildThreadStartParams("/tmp", "gpt-5.4", "plan", false, "", "", nil)
	if at(p, "approvalPolicy") != `"never"` || at(p, "sandbox") != `"read-only"` {
		t.Errorf("plan thread: %s", jv.Marshal(p))
	}
	if at(buildThreadStartParams("/tmp", "gpt-5.4", "yolo", false, "", "", nil), "approvalPolicy") != `"never"` {
		t.Error("yolo approval policy")
	}
	provider := &preferences.CodexProviderProfile{Name: "OpenRouter", ProviderID: "openrouter", BaseURL: "https://openrouter.ai/api/v1", EnvKey: "OPENROUTER_API_KEY", WireAPI: strp("responses")}
	p = buildThreadStartParams("/tmp", "gpt-5.4", "plan", false, "", "", provider)
	if at(p, "config", "model_provider") != `"openrouter"` ||
		at(p, "config", "model_providers", "openrouter", "base_url") != `"https://openrouter.ai/api/v1"` ||
		at(p, "config", "model_providers", "openrouter", "env_key") != `"OPENROUTER_API_KEY"` ||
		at(p, "config", "model_providers", "openrouter", "wire_api") != `"responses"` {
		t.Errorf("provider config: %s", at(p, "config"))
	}
}

func TestAutoCompactLimitOnlyWhenSet(t *testing.T) {
	params := map[string]any{"config": map[string]any{"model_verbosity": "medium"}}
	applyAutoCompactTokenLimit(params, nil)
	zero := uint64(0)
	applyAutoCompactTokenLimit(params, &zero)
	if at(params, "config", "model_auto_compact_token_limit") != "" {
		t.Fatalf("unset limit applied: %s", jv.Marshal(params))
	}
	limit := uint64(200_000)
	applyAutoCompactTokenLimit(params, &limit)
	if at(params, "config") != `{"model_auto_compact_token_limit":200000,"model_verbosity":"medium"}` {
		t.Fatalf("limit: %s", jv.Marshal(params))
	}
}

func TestMaxAgentThreadsOverridesDefaultOnlyWhenSet(t *testing.T) {
	params := buildThreadStartParams("/tmp", "gpt-5.4", "build", false, "", "", nil)
	applyMaxAgentThreads(params, 0)
	if got := at(params, "config", "agents", "max_threads"); got != "3" {
		t.Fatalf("unset threads = %s, want 3", got)
	}
	applyMaxAgentThreads(params, 8)
	if got := at(params, "config", "agents", "max_threads"); got != "8" {
		t.Fatalf("threads = %s, want 8", got)
	}
	applyMaxAgentThreads(params, 128)
	if got := at(params, "config", "agents", "max_threads"); got != "128" {
		t.Fatalf("threads = %s, want 128", got)
	}
}

func TestNormalizeModelVerbosity(t *testing.T) {
	for in, want := range map[string]string{"low": "low", "medium": "medium", "high": "high", "  HIGH  ": "medium", "nope": "medium", "": "medium"} {
		if got := normalizeModelVerbosity(in); got != want {
			t.Errorf("normalizeModelVerbosity(%q) = %q", in, got)
		}
	}
}

func TestTurnStartParams(t *testing.T) {
	p := buildTurnStartParams("thread-1", "hello", "/tmp/worktree", "plan", "", nil, nil, "gpt-5.4")
	if at(p, "sandboxPolicy") != `{"networkAccess":true,"type":"readOnly"}` || at(p, "approvalPolicy") != `"never"` ||
		at(p, "collaborationMode", "mode") != `"plan"` || at(p, "collaborationMode", "settings", "model") != `"gpt-5.4"` ||
		at(p, "collaborationMode", "settings", "developer_instructions") != "null" {
		t.Errorf("plan turn: %s", jv.Marshal(p))
	}
	p = buildTurnStartParams("thread-1", "hello", "/tmp/worktree", "build", "", []string{"/tmp/context"}, []string{"/tmp/git"}, "gpt-5.4-fast")
	if at(p, "sandboxPolicy", "type") != `"workspaceWrite"` || at(p, "sandboxPolicy", "writableRoots") != `["/tmp/worktree","/tmp/context","/tmp/git"]` ||
		at(p, "sandboxPolicy", "networkAccess") != "true" || at(p, "sandboxPolicy", "readOnlyAccess") != "" ||
		at(p, "approvalPolicy", "granular", "sandbox_approval") != "true" ||
		at(p, "collaborationMode", "mode") != `"default"` || at(p, "collaborationMode", "settings", "model") != `"gpt-5.4"` {
		t.Errorf("build turn: %s", jv.Marshal(p))
	}
	for _, roots := range [][]string{nil, {"/repo/.git/worktrees/worktree"}} {
		p = buildTurnStartParams("thread-1", "prompt", "/repo/worktree", "yolo", "", nil, roots, "gpt-5.4")
		if at(p, "sandboxPolicy", "type") != `"dangerFullAccess"` || at(p, "approvalPolicy") != `"never"` || at(p, "collaborationMode", "mode") != `"default"` {
			t.Errorf("yolo turn %v: %s", roots, jv.Marshal(p))
		}
	}
	for _, mode := range []string{"plan", "build", "yolo"} {
		p = buildTurnStartParams("thread-1", "hello", "/tmp/worktree", mode, "high", nil, nil, "gpt-5.4")
		if at(p, "effort") != `"high"` || at(p, "collaborationMode", "settings", "reasoning_effort") != `"high"` {
			t.Errorf("effort %s: %s", mode, jv.Marshal(p))
		}
	}
	p = buildTurnStartParams("thread-1", "hello", "/tmp/worktree", "build", "", nil, nil, "gpt-5.4")
	if at(p, "effort") != "" || at(p, "collaborationMode", "settings", "reasoning_effort") != "null" {
		t.Errorf("unset effort: %s", jv.Marshal(p))
	}
	p = buildTurnStartParams("thread-1", "hello", "/tmp/worktree", "plan", "", nil, nil, "")
	if at(p, "collaborationMode") != "" || at(p, "sandboxPolicy", "type") != `"readOnly"` {
		t.Errorf("plan turn without model: %s", jv.Marshal(p))
	}
}

func TestTurnSteerParamsShape(t *testing.T) {
	got := jv.Marshal(buildTurnSteerParams("thread-1", "turn-1", "hi"))
	want := `{"expectedTurnId":"turn-1","input":[{"text":"hi","text_elements":[],"type":"text"}],"threadId":"thread-1"}`
	if got != want {
		t.Fatalf("got %s", got)
	}
}

func TestCodexReasoningEffort(t *testing.T) {
	for _, c := range []struct {
		effort model.EffortLevel
		model  string
		want   string
	}{
		{model.EffortOff, "gpt-5.4", ""}, {model.EffortAdaptive, "gpt-5.4", ""},
		{model.EffortMinimal, "gpt-5.4", "low"}, {"high", "gpt-5.4", "high"},
		{model.EffortUltracode, "gpt-5.6-terra", "ultra"}, {model.EffortUltracode, "gpt-5.4", "xhigh"},
		{"persistent", "gpt-6.3-astra", "persistent"},
	} {
		if got := codexReasoningEffort(c.effort, c.model); got != c.want {
			t.Errorf("codexReasoningEffort(%s, %s) = %q, want %q", c.effort, c.model, got, c.want)
		}
	}
}

func TestOneShotArgs(t *testing.T) {
	args := buildOneShotArgs("gpt-5.4", false, "/tmp/jean-codex-schema.json", "", nil)
	args, err := proc.SpliceExtraArgs(`--profile work -c 'web_search="live"' --sandbox danger-full-access --model o3`, model.BackendCodex, args, 1)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(args[:6], []string{"exec", "--profile", "work", "-c", `web_search="live"`, "--json"}) {
		t.Fatalf("user flags not after exec: %q", args)
	}
	count := func(s string) int {
		n := 0
		for _, a := range args {
			if a == s {
				n++
			}
		}
		return n
	}
	// Jean's sandbox and model stay the only values.
	if count("--sandbox") != 1 || count("--model") != 1 || count("danger-full-access") != 0 || count("o3") != 0 || args[len(args)-1] != "-" {
		t.Fatalf("args %q", args)
	}

	args = buildOneShotArgs("gpt-5.4", true, "/tmp/schema.json", "/tmp/project", &preferences.CodexProviderProfile{
		Name: "OpenRouter", ProviderID: "openrouter", BaseURL: "https://openrouter.ai/api/v1", EnvKey: "OPENROUTER_API_KEY", WireAPI: strp("responses"),
	})
	want := []string{"exec", "--json", "--model", "gpt-5.4", "--sandbox", "workspace-write", "--output-schema", "/tmp/schema.json",
		"-c", `model_verbosity="low"`, "-c", `service_tier="fast"`,
		"-c", `model_provider="openrouter"`, "-c", `model_providers.openrouter.name="OpenRouter"`,
		"-c", `model_providers.openrouter.base_url="https://openrouter.ai/api/v1"`,
		"-c", `model_providers.openrouter.env_key="OPENROUTER_API_KEY"`, "-c", `model_providers.openrouter.wire_api="responses"`,
		"--cd", "/tmp/project", "-"}
	if !slices.Equal(args, want) {
		t.Fatalf("args\n got %q\nwant %q", args, want)
	}
}

func TestOneShotOutputHelpers(t *testing.T) {
	if got := oneShotFailureDetail("", `{"type":"turn.failed","error":{"message":"Model is not available"}}`); got != "Model is not available" {
		t.Errorf("stdout detail = %q", got)
	}
	if got := oneShotFailureDetail("stderr detail", `{"type":"turn.failed","error":{"message":"stdout detail"}}`); got != "stderr detail" {
		t.Errorf("stderr detail = %q", got)
	}
	out := `{"type":"item.completed","item":{"type":"agent_message","text":"not json"}}
{"type":"item.completed","item":{"type":"agent_message","text":"{\"a\":1}"}}
{"type":"item.completed","item":{"type":"agent_message","text":"{\"a\":2}"}}`
	if got, err := extractStructuredOutput(out); err != nil || got != `{"a":2}` {
		t.Errorf("structured = %q, %v", got, err)
	}
	if got, err := extractStructuredOutput(`{"type":"turn.completed","output":{"b":true}}`); err != nil || got != `{"b":true}` {
		t.Errorf("turn output = %q, %v", got, err)
	}
	if _, err := extractStructuredOutput(`{"type":"turn.started"}`); err == nil || err.Error() != "No structured output found in Codex response" {
		t.Errorf("missing output err = %v", err)
	}
	long := ""
	for range 250 {
		long += "é"
	}
	if got := oneShotFailureMessage("exit status: 1", long); got != "Codex CLI failed (exit exit status: 1): "+long[:400]+"…" {
		t.Errorf("truncated message = %q", got)
	}
	if got := oneShotFailureMessage("exit status: 1", "mcp AuthRequired"); got != "Codex CLI failed: an MCP server requires authentication. Check your Codex MCP server configuration." {
		t.Errorf("auth message = %q", got)
	}
}
