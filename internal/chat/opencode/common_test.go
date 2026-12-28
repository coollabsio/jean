package opencode

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/registry"
)

func TestParseProviderModel(t *testing.T) {
	cases := []struct {
		in, provider, model string
		ok                  bool
	}{
		// opencode IS the provider when only one segment follows.
		{"opencode/gpt-5.5", "opencode", "gpt-5.5", true},
		// The Jean wrapper is stripped for wrapped paths.
		{"opencode/ollama/Qwen", "ollama", "Qwen", true},
		{"anthropic/claude-sonnet-4-6", "anthropic", "claude-sonnet-4-6", true},
		// HF-style local ids: the first slash is the provider, the rest the model.
		{"ollama/hf.co/unsloth/Qwen3-Coder-30B-A3B-Instruct-GGUF:Q5_K_M", "ollama", "hf.co/unsloth/Qwen3-Coder-30B-A3B-Instruct-GGUF:Q5_K_M", true},
		{"opencode/ollama/hf.co/unsloth/Qwen3-Coder-30B-A3B-Instruct-GGUF:Q5_K_M", "ollama", "hf.co/unsloth/Qwen3-Coder-30B-A3B-Instruct-GGUF:Q5_K_M", true},
		{"openrouter/anthropic/claude-3.5-haiku:free", "openrouter", "anthropic/claude-3.5-haiku:free", true},
		{"  ", "", "", false},
		{"gpt-5", "", "", false},
		{"/gpt-5", "", "", false},
	}
	for _, c := range cases {
		provider, m, ok := parseProviderModel(c.in)
		if provider != c.provider || m != c.model || ok != c.ok {
			t.Errorf("parseProviderModel(%q) = %q, %q, %v; want %q, %q, %v", c.in, provider, m, ok, c.provider, c.model, c.ok)
		}
	}
}

// actionFor is the action OpenCode picks for a permission: the last rule
// that matches it or the catch-all.
func actionFor(t *testing.T, mode, permission string) string {
	t.Helper()
	rules := permissionRulesForMode(mode)
	for i := len(rules) - 1; i >= 0; i-- {
		if rules[i].Permission == permission || rules[i].Permission == "*" {
			return rules[i].Action
		}
	}
	t.Fatalf("no rule for %s/%s", mode, permission)
	return ""
}

func TestPermissionModesOverrideProviderDefaults(t *testing.T) {
	cases := []struct{ mode, permission, want string }{
		{"plan", "bash", "deny"},
		{"plan", "edit", "deny"},
		{"supervised", "edit", "ask"},
		{"supervised", "bash", "ask"},
		{"build", "edit", "allow"},
		{"build", "bash", "ask"},
		{"build", "external_directory", "ask"},
		{"yolo", "bash", "allow"},
		{"yolo", "external_directory", "allow"},
	}
	for _, c := range cases {
		if got := actionFor(t, c.mode, c.permission); got != c.want {
			t.Errorf("%s %s = %s, want %s", c.mode, c.permission, got, c.want)
		}
	}
	if permissionRulesForMode("unknown") != nil {
		t.Error("unknown mode must have no rules")
	}
}

func TestPermissionRulesetsStartWithCatchAll(t *testing.T) {
	// Suffix verification relies on it: OpenCode evaluates last match wins.
	for _, mode := range []string{"plan", "build", "supervised", "yolo"} {
		rules := permissionRulesForMode(mode)
		if rules[0].Permission != "*" || rules[0].Pattern != "*" {
			t.Errorf("%s starts with %+v", mode, rules[0])
		}
	}
}

func TestPermissionRulesSerialize(t *testing.T) {
	data, err := json.Marshal(permissionRulesForMode("yolo"))
	if err != nil {
		t.Fatal(err)
	}
	want := `[{"action":"allow","pattern":"*","permission":"*"},{"action":"allow","pattern":"*","permission":"external_directory"}]`
	if string(data) != want {
		t.Errorf("got %s", data)
	}
}

func TestAgentAndVariant(t *testing.T) {
	if agentForExecutionMode("plan") != "plan" || agentForExecutionMode("") != "build" || agentForExecutionMode("yolo") != "build" {
		t.Error("agentForExecutionMode")
	}
	for effort, want := range map[string][2]string{ // 1.x, 2.x
		"off": {"", "none"}, "adaptive": {"", ""}, "": {"", ""}, "custom": {"", ""},
		"minimal": {"low", "minimal"}, "low": {"low", "low"}, "medium": {"medium", "medium"}, "high": {"high", "high"},
		"xhigh": {"max", "xhigh"}, "max": {"max", "max"}, "ultracode": {"max", "max"},
	} {
		if got := [2]string{v1Variant(effort), v2Variant(effort)}; got != want {
			t.Errorf("variants of %q = %q, want %q", effort, got, want)
		}
	}
}

func TestNearestVariant(t *testing.T) {
	for _, c := range []struct {
		wanted, available, want string
	}{
		{"medium", "low medium high", "medium"},
		{"medium", "low high max", "high"},
		{"low", "high max", "high"},
		{"max", "low medium high xhigh", "xhigh"},
		{"high", "none minimal low", "low"},
		{"high", "none", ""},
		{"high", "", ""},
		{"none", "none high", "none"},
		{"none", "low high", ""},
	} {
		if got := nearestVariant(c.wanted, strings.Fields(c.available)); got != c.want {
			t.Errorf("nearestVariant(%q, %q) = %q, want %q", c.wanted, c.available, got, c.want)
		}
	}
}

func TestDetectsProviderRejectionOfStructuredOutputInThinkingMode(t *testing.T) {
	if !shouldRetryStructuredOutputAsText("[invalid_request_error] Thinking mode does not support this tool_choice") {
		t.Error("thinking-mode rejection must retry")
	}
	if shouldRetryStructuredOutputAsText("quota exceeded") {
		t.Error("other errors must not retry")
	}
}

func TestTextFallbackPromptRequiresJSONMatchingTheSchema(t *testing.T) {
	prompt := structuredOutputTextPrompt("Generate a PR", `{"type":"object"}`)
	for _, part := range []string{"Generate a PR", `{"type":"object"}`, "Return only the JSON object"} {
		if !strings.Contains(prompt, part) {
			t.Errorf("prompt lacks %q: %s", part, prompt)
		}
	}
}

func TestNormalizeToolMapsNamesAndKeys(t *testing.T) {
	input := map[string]any{"filePath": "/a", "oldString": "x", "newString": "y", "replaceAll": true}
	if name := normalizeTool("edit", input); name != "Edit" {
		t.Errorf("name %s", name)
	}
	want := map[string]any{"file_path": "/a", "old_string": "x", "new_string": "y", "replace_all": true}
	if !v1JSONEqual(input, want) {
		t.Errorf("input %v", input)
	}

	// An existing target key wins; the source key is dropped.
	input = map[string]any{"path": "/2x", "file_path": "/claude"}
	normalizeTool("read", input)
	if !v1JSONEqual(input, map[string]any{"file_path": "/claude"}) {
		t.Errorf("read input %v", input)
	}

	input = map[string]any{"include": "*.go", "pattern": "x"}
	if normalizeTool("grep", input) != "Grep" || !v1JSONEqual(input, map[string]any{"glob": "*.go", "pattern": "x"}) {
		t.Errorf("grep input %v", input)
	}

	for raw, want := range map[string]string{"shell": "Bash", "bash": "Bash", "task": "Task", "todowrite": "TodoWrite", "plan_exit": "ExitPlanMode", "plan_enter": "EnterPlanMode", "question": "question", "lsp": "lsp"} {
		if got := normalizeTool(raw, nil); got != want {
			t.Errorf("normalizeTool(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestPreparePartsInlinesAttachments(t *testing.T) {
	dir := t.TempDir()
	image := filepath.Join(dir, "shot.JPG")
	skill := filepath.Join(dir, "review.md")
	text := filepath.Join(dir, "notes.txt")
	for path, content := range map[string]string{image: "jpegbytes", skill: "be strict", text: "pasted"} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	missing := filepath.Join(dir, "gone.png")
	prompt := "Look [Image attached: " + image + " - Use the Read tool to view this image]" +
		" [Image attached: " + missing + " - Use the Read tool to view this image]" +
		"\n[Skill: " + skill + " - Read and use this skill to guide your response]" +
		"\n[Text file attached: " + text + " - Use the Read tool to view this file]  "

	parts := prepareParts(prompt)
	if len(parts) != 2 {
		t.Fatalf("parts %v", parts)
	}
	wantText := "Look  \n<skill name=\"review\">\nbe strict\n</skill>\n<pasted-text name=\"notes.txt\">\npasted\n</pasted-text>  \n[Image could not be loaded: " + missing + "]"
	if parts[0]["type"] != "text" || parts[0]["text"] != wantText {
		t.Errorf("text part %q", parts[0]["text"])
	}
	wantImage := map[string]any{
		"type": "file", "mime": "image/jpeg", "filename": "shot.JPG",
		"url": "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString([]byte("jpegbytes")),
	}
	if !v1JSONEqual(parts[1], wantImage) {
		t.Errorf("image part %v", parts[1])
	}
}

func TestMergeConsecutiveThinking(t *testing.T) {
	blocks := []model.ContentBlock{
		model.ThinkingBlock("a"), model.ThinkingBlock("b"), model.TextBlock("t"),
		model.ThinkingBlock("c"), model.ToolUseBlock("call"), model.ThinkingBlock("d"), model.ThinkingBlock("e"),
	}
	got := mergeConsecutiveThinking(blocks)
	want := []model.ContentBlock{
		model.ThinkingBlock("ab"), model.TextBlock("t"), model.ThinkingBlock("c"),
		model.ToolUseBlock("call"), model.ThinkingBlock("de"),
	}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("block %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	if textContent(got) != "t" {
		t.Errorf("textContent %q", textContent(got))
	}
}

func TestShouldAutoApproveUsesTurnModeOrMidTurnSwitch(t *testing.T) {
	registry.SetYoloAutoApprove("s1", false)
	t.Cleanup(func() { registry.SetYoloAutoApprove("s1", false) })
	if !shouldAutoApprove("s1", "yolo") {
		t.Error("a yolo turn auto-approves")
	}
	if shouldAutoApprove("s1", "build") {
		t.Error("a build turn must ask")
	}
	// The user picks yolo while the build turn runs (#328).
	registry.SetYoloAutoApprove("s1", true)
	if !shouldAutoApprove("s1", "build") {
		t.Error("a switch to yolo mid-turn auto-approves")
	}
}

func TestOneShotPermissionRulesDenyTheShellAndNeverAsk(t *testing.T) {
	rules := oneShotPermissionRules()
	if rules[0] != (permissionRule{Permission: "*", Pattern: "*", Action: "deny"}) {
		t.Fatalf("catch-all %+v", rules[0])
	}
	for _, r := range rules {
		if r.Action == "ask" || r.Action == "allow" && (r.Permission == "bash" || r.Permission == "edit") {
			t.Errorf("rule %+v", r)
		}
	}
}
