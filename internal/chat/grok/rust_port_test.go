package grok

// Port of the Rust unit tests in jean-core/src/chat/grok.rs (`mod tests` and
// `mod space_regression_tests`). Each test is TestRP<RustNameInCamel>.

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
)

// --- helpers ---

func rpJSON(t *testing.T, text string) any {
	t.Helper()
	value, ok := decodeJSON(text)
	if !ok {
		t.Fatalf("invalid test JSON: %s", text)
	}
	return value
}

// rpAt walks string keys and int indexes like serde_json's Index; nil when
// missing.
func rpAt(value any, path ...any) any {
	for _, step := range path {
		switch key := step.(type) {
		case string:
			object, ok := value.(map[string]any)
			if !ok {
				return nil
			}
			value = object[key]
		case int:
			array, ok := value.([]any)
			if !ok || key >= len(array) {
				return nil
			}
			value = array[key]
		}
	}
	return value
}

func rpHas(value any, key string) bool {
	object, ok := value.(map[string]any)
	if !ok {
		return false
	}
	_, present := object[key]
	return present
}

// rpEqJSON compares actual with the JSON text expected by value.
func rpEqJSON(t *testing.T, label string, actual any, expected string) {
	t.Helper()
	if !jsonEqual(actual, rpJSON(t, expected)) {
		t.Errorf("%s = %s, want %s", label, jsonText(actual), expected)
	}
}

func rpEq[T comparable](t *testing.T, label string, got, want T) {
	t.Helper()
	if got != want {
		t.Errorf("%s = %#v, want %#v", label, got, want)
	}
}

func rpTrue(t *testing.T, label string, cond bool) {
	t.Helper()
	if !cond {
		t.Errorf("expected: %s", label)
	}
}

func rpContains(list []string, s string) bool {
	for _, item := range list {
		if item == s {
			return true
		}
	}
	return false
}

func rpPtr[T any](v T) *T { return &v }

func rpParse(t *testing.T, input, initialSessionID string) *grokResponse {
	t.Helper()
	response, err := parseGrokStream(strings.NewReader(input), initialSessionID, streamCallbacks{})
	if err != nil {
		t.Fatalf("parseGrokStream: %v", err)
	}
	return response
}

func rpParseWithEmitted(t *testing.T, input string) (*grokResponse, string) {
	t.Helper()
	var emitted strings.Builder
	response, err := parseGrokStream(strings.NewReader(input), "", streamCallbacks{OnChunk: func(chunk string) { emitted.WriteString(chunk) }})
	if err != nil {
		t.Fatalf("parseGrokStream: %v", err)
	}
	return response, emitted.String()
}

func rpToolInput(tool model.ToolCall) any { return tool.Input.Any() }

func rpHandle(t *testing.T, mode, request string) (map[string]any, error, *clientState) {
	t.Helper()
	var output bytes.Buffer
	client := newClientState(mode, nil)
	err := client.handleClientRequest(newACPWriter(&output), rpJSON(t, request))
	var response map[string]any
	if output.Len() > 0 {
		if jsonErr := json.Unmarshal(output.Bytes(), &response); jsonErr != nil {
			t.Fatalf("response is not one JSON object: %q", output.String())
		}
	}
	return response, err, client
}

const rpPermissionOptions = `[
	{ "optionId": "allow-once", "name": "Allow once", "kind": "allow_once" },
	{ "optionId": "reject-once", "name": "Reject", "kind": "reject_once" }
]`

func rpPermissionRequest(id int, params string) string {
	return `{"jsonrpc":"2.0","id":` + strconv.Itoa(id) + `,"method":"session/request_permission","params":` + params + `}`
}

func rpRun(runID, userMessageID, userMessage, m, mode string, status model.RunStatus, assistantID string, cancelled, recovered bool, pid *uint32, grokSessionID string) *model.RunEntry {
	return &model.RunEntry{
		RunID:              runID,
		UserMessageID:      userMessageID,
		UserMessage:        userMessage,
		Model:              rpPtr(m),
		ExecutionMode:      rpPtr(mode),
		Backend:            rpPtr(model.BackendGrok),
		StartedAt:          1,
		EndedAt:            rpPtr(uint64(2)),
		Status:             status,
		AssistantMessageID: rpPtr(assistantID),
		Cancelled:          cancelled,
		Recovered:          recovered,
		PID:                pid,
		GrokSessionID:      rpPtr(grokSessionID),
	}
}

// --- mod tests ---

func TestRPRestrictedPermissionModesStillImplement(t *testing.T) {
	for _, mode := range []string{"supervised", "auto"} {
		rpEq(t, mode, executionModeInstruction(mode), executionModeInstruction("build"))
	}
}

func TestRPOneShotJsonPromptRemindsSchemaWithoutEmbeddingIt(t *testing.T) {
	schema := `{"type":"object","required":["summary","slug"]}`
	prompt := buildOneShotJSONPrompt("Summarize this session", schema)
	rpTrue(t, "contains task", strings.Contains(prompt, "Summarize this session"))
	rpTrue(t, "schema not embedded", !strings.Contains(prompt, schema))
	rpTrue(t, "schema reminder", strings.Contains(prompt, "matching the provided JSON schema"))
	rpTrue(t, "no skills", strings.Contains(prompt, "Do not invoke skills"))
}

func TestRPOneShotJsonPromptWithoutSchemaStillRequestsJson(t *testing.T) {
	prompt := buildOneShotJSONPrompt("Name this session", "")
	rpTrue(t, "contains task", strings.Contains(prompt, "Name this session"))
	rpTrue(t, "requests JSON", strings.Contains(prompt, "Return only a single valid JSON object"))
}

func TestRPOneShotCliArgsUsePromptFileNotInlinePrompt(t *testing.T) {
	args := buildOneShotGrokCLIArgs("/tmp/jean-prompt.txt", "/repo", "grok-build", `{"type":"object"}`, "high")
	idx := -1
	for i, a := range args {
		if a == "--prompt-file" {
			idx = i
			break
		}
	}
	if idx < 0 || idx+1 >= len(args) {
		t.Fatalf("--prompt-file missing: %q", args)
	}
	rpEq(t, "prompt file", args[idx+1], "/tmp/jean-prompt.txt")
	for _, a := range args {
		rpTrue(t, "no inline prompt flag "+a, a != "-p" && a != "--prompt" && a != "--single")
		rpTrue(t, "no prompt body on argv", !strings.Contains(a, "diff --git") && len(a) <= 10_000)
	}
	for _, flag := range []string{"--json-schema", "--effort", "high", "--max-turns"} {
		rpTrue(t, "args contain "+flag, rpContains(args, flag))
	}
}

func TestRPOneShotCliArgsWithoutSchemaUseJsonOutput(t *testing.T) {
	args := buildOneShotGrokCLIArgs("/tmp/p.txt", ".", "grok-build", "", "")
	rpTrue(t, "--output-format", rpContains(args, "--output-format"))
	rpTrue(t, "json", rpContains(args, "json"))
	rpTrue(t, "no --json-schema", !rpContains(args, "--json-schema"))
}

func TestRPWriteOneShotPromptFileRoundTripsLargeContent(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	large := strings.Repeat("x", 250_000)
	path, err := writeOneShotPromptFile(large)
	if err != nil {
		t.Fatalf("write prompt file: %v", err)
	}
	read, err := os.ReadFile(path)
	_ = os.Remove(path)
	if err != nil {
		t.Fatalf("read prompt file: %v", err)
	}
	rpEq(t, "len", len(read), 250_000)
	rpTrue(t, "round trip", string(read) == large)
}

func TestRPFormatGrokCommandRedactsPromptFilePath(t *testing.T) {
	rendered := formatGrokCommand("grok", []string{"--prompt-file", "/tmp/secret-prompt.txt", "--model", "grok-build"})
	rpTrue(t, "flag kept", strings.Contains(rendered, "--prompt-file"))
	rpTrue(t, "redacted", strings.Contains(rendered, "<REDACTED_PROMPT>"))
	rpTrue(t, "path hidden: "+rendered, !strings.Contains(rendered, "secret-prompt"))
}

func TestRPResolveOneShotGrokModelCoercesNonGrokToDefault(t *testing.T) {
	rpEq(t, "claude", resolveOneShotGrokModel("claude-opus-4-8[1m]"), grokDefaultModel)
	rpEq(t, "sonnet", resolveOneShotGrokModel("sonnet"), grokDefaultModel)
	rpEq(t, "grok-build", resolveOneShotGrokModel("grok-build"), "grok-build")
	rpEq(t, "default", grokDefaultModel, "grok-4.6")
	rpEq(t, "grok/grok-4.5", resolveOneShotGrokModel("grok/grok-4.5"), "grok/grok-4.5")
	rpEq(t, "grok/grok-4.6", resolveOneShotGrokModel("grok/grok-4.6"), "grok/grok-4.6")
}

func TestRPBuildsAcpImageBlocksFromJeanAttachments(t *testing.T) {
	path := filepath.Join(t.TempDir(), "jean-grok-image.png")
	if err := os.WriteFile(path, []byte{1, 2, 3}, 0o644); err != nil {
		t.Fatal(err)
	}
	message := "Inspect this image\n\n[Image attached: " + path + " - Use the Read tool to view this image]"
	prompt, err := buildACPPrompt(message)
	if err != nil {
		t.Fatalf("buildACPPrompt: %v", err)
	}
	if len(prompt) < 2 {
		t.Fatalf("prompt = %s, want text + image", jsonText(prompt))
	}
	rpEq(t, "[0].type", rpAt(prompt[0], "type"), any("text"))
	rpEq(t, "[0].text", rpAt(prompt[0], "text"), any("Inspect this image"))
	rpEq(t, "[1].type", rpAt(prompt[1], "type"), any("image"))
	rpEq(t, "[1].mimeType", rpAt(prompt[1], "mimeType"), any("image/png"))
	rpEq(t, "[1].data", rpAt(prompt[1], "data"), any("AQID"))
}

func TestRPClientCapabilitiesLeaveLocalFileReadsToGrok(t *testing.T) {
	capabilities := grokClientCapabilities()
	rpEq(t, "terminal", capabilities["terminal"], any(true))
	_, hasFS := capabilities["fs"]
	rpTrue(t, "no fs capability", !hasFS)
}

func TestRPBinaryTextFileRequestReturnsAcpErrorWithoutEndingConnection(t *testing.T) {
	path := filepath.Join(t.TempDir(), "jean-grok-acp-binary")
	if err := os.WriteFile(path, []byte{0xff, 0xfe}, 0o644); err != nil {
		t.Fatal(err)
	}
	pathJSON, _ := json.Marshal(path)
	response, err, _ := rpHandle(t, "yolo", `{"jsonrpc":"2.0","id":1,"method":"fs/read_text_file","params":{"path":`+string(pathJSON)+`}}`)
	if err != nil {
		t.Fatalf("handleClientRequest returned error: %v", err)
	}
	message, _ := rpAt(response, "error", "message").(string)
	rpTrue(t, "UTF-8 error message, got "+message, strings.Contains(message, "stream did not contain valid UTF-8"))
}

func TestRPPlanModeAllowsWebFetchPermission(t *testing.T) {
	params := `{
		"sessionId": "sess-1",
		"toolCall": {
			"toolCallId": "call-1",
			"title": "Fetch: https://example.com/docs",
			"kind": "fetch",
			"rawInput": { "variant": "WebFetch", "url": "https://example.com/docs" },
			"_meta": { "x.ai/tool": { "name": "web_fetch", "kind": "web_fetch", "read_only": true } }
		},
		"options": ` + rpPermissionOptions + `}`
	rpTrue(t, "plan allows web fetch", shouldAllowACPPermission("plan", rpJSON(t, params)))
	response, err, _ := rpHandle(t, "plan", rpPermissionRequest(7, params))
	if err != nil {
		t.Fatal(err)
	}
	rpEq(t, "optionId", rpAt(response, "result", "outcome", "optionId"), any("allow-once"))
}

func TestRPPlanModeAllowsExecutePermissionForResearchShell(t *testing.T) {
	params := `{
		"sessionId": "sess-1",
		"toolCall": {
			"toolCallId": "call-2",
			"title": "Execute ` + "`/usr/bin/gh pr view 10538`" + `",
			"kind": "execute",
			"rawInput": { "variant": "Bash", "command": "/usr/bin/gh pr view 10538" },
			"_meta": { "x.ai/tool": { "name": "run_terminal_command", "kind": "execute", "read_only": false } }
		},
		"options": ` + rpPermissionOptions + `}`
	rpTrue(t, "plan allows execute", shouldAllowACPPermission("plan", rpJSON(t, params)))
	response, err, _ := rpHandle(t, "plan", rpPermissionRequest(8, params))
	if err != nil {
		t.Fatal(err)
	}
	rpEq(t, "optionId", rpAt(response, "result", "outcome", "optionId"), any("allow-once"))
}

func TestRPPlanModeRejectsEditPermission(t *testing.T) {
	params := `{
		"sessionId": "sess-1",
		"toolCall": {
			"toolCallId": "call-edit",
			"title": "Edit ` + "`src/foo.rs`" + `",
			"kind": "edit",
			"rawInput": { "variant": "SearchReplace", "file_path": "src/foo.rs" },
			"_meta": { "x.ai/tool": { "name": "search_replace", "kind": "edit", "read_only": false } }
		},
		"options": ` + rpPermissionOptions + `}`
	rpTrue(t, "plan rejects edit", !shouldAllowACPPermission("plan", rpJSON(t, params)))
	response, err, _ := rpHandle(t, "plan", rpPermissionRequest(9, params))
	if err != nil {
		t.Fatal(err)
	}
	rpEq(t, "optionId", rpAt(response, "result", "outcome", "optionId"), any("reject-once"))
}

func TestRPPlanModeAllowsTerminalCreate(t *testing.T) {
	cwd, _ := json.Marshal(t.TempDir())
	response, err, client := rpHandle(t, "plan", `{"jsonrpc":"2.0","id":10,"method":"terminal/create","params":{"command":"echo research-ok","cwd":`+string(cwd)+`}}`)
	defer client.releaseTerminals()
	if err != nil {
		t.Fatal(err)
	}
	_, hasError := response["error"]
	rpTrue(t, "plan mode must allow research shell: "+jsonText(response), !hasError)
	_, isString := rpAt(response, "result", "terminalId").(string)
	rpTrue(t, "terminalId is a string", isString)
}

func TestRPYoloModeAllowsExecutePermission(t *testing.T) {
	params := rpJSON(t, `{
		"sessionId": "sess-1",
		"toolCall": { "toolCallId": "call-3", "kind": "execute", "title": "Execute `+"`ls`"+`" },
		"options": `+rpPermissionOptions+`}`)
	rpTrue(t, "yolo allows execute", shouldAllowACPPermission("yolo", params))
}

func TestRPInjectSyntheticPlanSkipsResearchPreamble(t *testing.T) {
	response := &grokResponse{
		Content:   "I'll draft a full Hermes integration plan with Hermes profiles as a first-class requirement. Gathering Jean's backend patterns and Hermes profile docs so the plan matches both systems.",
		SessionID: "s1",
	}
	rpEq(t, "plan id", injectSyntheticPlan(response), "")
	rpEq(t, "tool calls", len(response.ToolCalls), 0)
}

func TestRPInjectSyntheticPlanAcceptsStructuredPlan(t *testing.T) {
	plan := `# Hermes Backend Integration Plan

## Overview
Integrate Hermes as a first-class Jean AI backend with profile support.

## Tasks
1. Add backend enum and preferences
2. Wire Rust execution module
3. Add auth/install CLI commands
4. Update chat toolbar and settings UI

### Testing
- [ ] Unit tests for profile resolution
- [ ] E2E session create with Hermes backend
`
	response := &grokResponse{Content: plan, SessionID: "s1"}
	rpEq(t, "plan id", injectSyntheticPlan(response), "grok-plan")
	if len(response.ToolCalls) != 1 {
		t.Fatalf("tool calls = %d, want 1", len(response.ToolCalls))
	}
	rpEq(t, "name", response.ToolCalls[0].Name, "ExitPlanMode")
	rpEq(t, "plan", rpAt(rpToolInput(response.ToolCalls[0]), "plan"), any(plan))
}

func TestRPInjectSyntheticPlanEnrichesThinExistingPlanTool(t *testing.T) {
	plan := `# Full Plan

## Overview
Ship the feature end-to-end with tests and clear handoff notes for YOLO.

## Tasks
1. Inspect existing server ports and free anything still bound to :8000
2. Start instance a on :8001 with a clean multi-instance config
3. Start instance b on :8002 with a clean multi-instance config
4. Verify transfer between instances stays healthy under load

### Testing
- [ ] Smoke both instances
- [ ] Run transfer integration test
`
	input, err := model.NewValue(map[string]any{"source": "grok", "plan": "thin"})
	if err != nil {
		t.Fatal(err)
	}
	response := &grokResponse{
		Content:   plan,
		SessionID: "s1",
		ToolCalls: []model.ToolCall{{ID: "existing-plan", Name: "ExitPlanMode", Input: input}},
		ContentBlocks: []model.ContentBlock{
			model.TextBlock("research done"),
			model.ToolUseBlock("existing-plan"),
			model.TextBlock(plan),
		},
	}
	rpEq(t, "plan id", injectSyntheticPlan(response), "existing-plan")
	if len(response.ToolCalls) != 1 {
		t.Fatalf("tool calls = %d, want 1", len(response.ToolCalls))
	}
	rpEq(t, "plan", rpAt(rpToolInput(response.ToolCalls[0]), "plan"), any(plan))
	last := response.ContentBlocks[len(response.ContentBlocks)-1]
	rpEq(t, "last block", last, model.ToolUseBlock("existing-plan"))
}

func TestRPParseGrokStreamingJsonTextChunksAndSessionId(t *testing.T) {
	response := rpParse(t, `
{"type":"session","session_id":"grok-session-1"}
{"type":"assistant","delta":"Hello "}
{"type":"assistant","delta":"from Grok"}
{"type":"result","usage":{"input_tokens":3,"output_tokens":4}}
`, "")
	rpEq(t, "content", response.Content, "Hello from Grok")
	rpEq(t, "session", response.SessionID, "grok-session-1")
	if response.Usage == nil {
		t.Fatal("usage missing")
	}
	rpEq(t, "output tokens", response.Usage.OutputTokens, uint64(4))
	rpTrue(t, "no error", response.Error == nil)
}

func TestRPParseGrokStreamCapturesHostErrorMarker(t *testing.T) {
	response := rpParse(t, `
{"type":"session","session_id":"grok-err-1"}
{"type":"error","error":{"code":-32000,"message":"Rate limit exceeded","data":"retry after 60s"},"session_id":"grok-err-1"}
`, "")
	rpEq(t, "content", response.Content, "")
	rpEq(t, "session", response.SessionID, "grok-err-1")
	if response.Error == nil {
		t.Fatal("error not captured")
	}
	rpTrue(t, "rate limit in "+*response.Error, strings.Contains(strings.ToLower(*response.Error), "rate limit"))
	rpTrue(t, "retry hint in "+*response.Error, strings.Contains(*response.Error, "retry after 60s"))
}

func TestRPParseGrokStreamErrorSurvivesLegacyTrailingResult(t *testing.T) {
	response := rpParse(t, `
{"type":"error","error":"usage limit reached for this period","session_id":"s-legacy"}
{"type":"result","session_id":"s-legacy"}
`, "")
	if response.Error == nil {
		t.Fatal("error lost")
	}
	rpEq(t, "error", *response.Error, "usage limit reached for this period")
	rpEq(t, "content", response.Content, "")
}

func TestRPExtractAndFormatGrokRateLimitErrors(t *testing.T) {
	raw := extractGrokErrorMessage(rpJSON(t, `{"code":-32000,"message":"Rate limit exceeded","data":{"message":"Too many requests"}}`))
	rpTrue(t, "message in "+raw, strings.Contains(raw, "Rate limit exceeded"))
	rpTrue(t, "data in "+raw, strings.Contains(raw, "Too many requests"))
	formatted := formatGrokUserError(raw)
	rpTrue(t, "expected friendly rate-limit copy, got: "+formatted, strings.Contains(formatted, "rate/usage limit"))
	rpTrue(t, "details kept", strings.Contains(formatted, "Rate limit exceeded"))
}

func TestRPExtractAndFormatGrokRateLimitFromJsonRpcCode(t *testing.T) {
	raw := extractGrokErrorMessage(rpJSON(t, `{"code":429,"message":"Please slow down"}`))
	rpTrue(t, "code in "+raw, strings.Contains(raw, "429"))
	formatted := formatGrokUserError(raw)
	rpTrue(t, "expected friendly rate-limit copy, got: "+formatted, strings.Contains(formatted, "rate/usage limit"))
}

func TestRPFormatGrokUserErrorAuthGuidance(t *testing.T) {
	formatted := formatGrokUserError("Run `grok login` first, or set XAI_API_KEY.")
	rpTrue(t, "auth copy: "+formatted, strings.Contains(formatted, "authentication failed"))
	rpTrue(t, "login hint", strings.Contains(formatted, "grok login"))
}

func TestRPFormatGrokUserErrorIsIdempotent(t *testing.T) {
	for _, raw := range []string{"Rate limit exceeded", "Run `grok login` first", "Unexpected Grok failure"} {
		formatted := formatGrokUserError(raw)
		rpEq(t, raw, formatGrokUserError(formatted), formatted)
	}
}

func TestRPGrokHostTerminalMarkerIsErrorOrResultNotBoth(t *testing.T) {
	ok := grokHostTerminalMarker("sess-1", nil, false)
	rpEq(t, "ok type", ok["type"], any("result"))
	_, hasError := ok["error"]
	rpTrue(t, "ok has no error", !hasError)
	rpEq(t, "ok session", ok["session_id"], any("sess-1"))

	payload := rpJSON(t, `{"code":429,"message":"rate limit"}`)
	failed := grokHostTerminalMarker("sess-2", payload, true)
	rpEq(t, "err type", failed["type"], any("error"))
	rpEqJSON(t, "err error", failed["error"], `{"code":429,"message":"rate limit"}`)
	rpEq(t, "err session", failed["session_id"], any("sess-2"))
}

func TestRPGrokLineClassifiersDistinguishErrorAndResult(t *testing.T) {
	errLine := `{"type":"error","error":"nope","session_id":"s"}`
	resultLine := `{"type":"result","session_id":"s"}`
	rpTrue(t, "error is error marker", grokLineIsErrorMarker(errLine))
	rpTrue(t, "result is not error marker", !grokLineIsErrorMarker(resultLine))
	rpTrue(t, "result is completion", grokLineIsCompletionResult(resultLine))
	rpTrue(t, "error is not completion", !grokLineIsCompletionResult(errLine))
}

func TestRPParseGrokRunToMessageSurfacesRateLimitError(t *testing.T) {
	lines := []string{
		`{"type":"session","session_id":"grok-hist-err"}`,
		`{"type":"assistant","delta":"Partial reply before failure."}`,
		`{"type":"error","error":{"code":-32000,"message":"Rate limit exceeded"},"session_id":"grok-hist-err"}`,
	}
	run := rpRun("run-err", "u-err", "hello grok", "grok-4.5", "plan", model.RunCompleted, "a-err", false, false, nil, "grok-hist-err")
	message, err := parseGrokRunToMessage(lines, run)
	if err != nil {
		t.Fatal(err)
	}
	rpTrue(t, "partial kept", strings.Contains(message.Content, "Partial reply before failure."))
	rpTrue(t, "expected rate-limit message, got: "+message.Content,
		strings.Contains(message.Content, "rate/usage limit") || strings.Contains(strings.ToLower(message.Content), "rate limit"))
	rpTrue(t, "no 'not captured'", !strings.Contains(message.Content, "not captured"))
}

func TestRPParseGrokStreamingJsonTextDataAndEndEvent(t *testing.T) {
	response := rpParse(t, `
{"type":"text","data":"Hello "}
{"type":"thought","data":"thinking out loud"}
{"type":"text","data":"world"}
{"type":"end","stopReason":"EndTurn","sessionId":"grok-session-9"}
`, "")
	rpEq(t, "content", response.Content, "Hello world")
	rpEq(t, "session", response.SessionID, "grok-session-9")
}

func TestRPExtractJsonObjectReadsGrokJsonOutputTextWrapper(t *testing.T) {
	stdout := `{
  "text": "{\"summary\":\"Done\",\"slug\":\"done\"}",
  "stopReason": "EndTurn",
  "sessionId": "grok-session-1"
}`
	got, err := extractJSONObject(stdout)
	if err != nil {
		t.Fatal(err)
	}
	rpEq(t, "json", got, `{"summary":"Done","slug":"done"}`)
}

func TestRPExtractJsonObjectPrefersStructuredOutputField(t *testing.T) {
	stdout := `{
  "text": "I'll produce structured output now.",
  "stopReason": "EndTurn",
  "sessionId": "grok-session-1",
  "structuredOutput": {"summary":"Looks good","findings":[],"approval_status":"approved"},
  "structuredOutputError": null
}`
	got, err := extractJSONObject(stdout)
	if err != nil {
		t.Fatal(err)
	}
	value := rpJSON(t, got)
	rpEq(t, "approval_status", rpAt(value, "approval_status"), any("approved"))
	rpEq(t, "summary", rpAt(value, "summary"), any("Looks good"))
	findings, ok := rpAt(value, "findings").([]any)
	rpTrue(t, "findings is an empty array", ok && len(findings) == 0)
}

func TestRPExtractJsonObjectSurfacesStructuredOutputError(t *testing.T) {
	stdout := `{
  "text": "Working on it...",
  "stopReason": "Cancelled",
  "sessionId": "grok-session-1",
  "structuredOutput": null,
  "structuredOutputError": "model did not produce structured output"
}`
	_, err := extractJSONObject(stdout)
	if err == nil {
		t.Fatal("want error")
	}
	rpTrue(t, "unexpected error: "+err.Error(), strings.Contains(err.Error(), "model did not produce structured output"))
}

func TestRPExtractJsonObjectRecoversJsonFromThoughtWhenStructuredOutputMissing(t *testing.T) {
	stdout := `{
  "text": "",
  "thought": "Drafting review.\n{\"summary\":\"Bug found\",\"findings\":[{\"severity\":\"critical\",\"category\":\"security\",\"confidence\":\"high\",\"blocking\":true,\"introduced_by_diff\":true,\"file\":\"a.rs\",\"line\":1,\"title\":\"auth bypass\",\"description\":\"always true\",\"failure_scenario\":\"any login\",\"suggestion\":\"check password\"}],\"approval_status\":\"changes_requested\"}",
  "stopReason": "Cancelled",
  "sessionId": "grok-session-1",
  "structuredOutput": null,
  "structuredOutputError": "model did not produce structured output"
}`
	got, err := extractJSONObject(stdout)
	if err != nil {
		t.Fatal(err)
	}
	value := rpJSON(t, got)
	rpEq(t, "approval_status", rpAt(value, "approval_status"), any("changes_requested"))
	findings, _ := rpAt(value, "findings").([]any)
	rpEq(t, "findings", len(findings), 1)
}

func TestRPBuildGrokInterjectParamsShape(t *testing.T) {
	params := interjectParams("acp-sess-1", "also fix tests", "jean-steer-1")
	rpEq(t, "sessionId", params["sessionId"], any("acp-sess-1"))
	rpEq(t, "text", params["text"], any("also fix tests"))
	rpEq(t, "interjectionId", params["interjectionId"], any("jean-steer-1"))
}

func TestRPGrokAcpInterjectMethodUsesUnderscoreExtensionPrefix(t *testing.T) {
	rpEq(t, "method", interjectMethod, "_x.ai/interject")
	rpTrue(t, "expected underscore-prefixed xAI ACP extension method", strings.HasPrefix(interjectMethod, "_x.ai/"))
}

func TestRPParseGrokStreamReadsAcpAgentMessageChunks(t *testing.T) {
	response := rpParse(t, `
{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"grok-acp-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Hello"}}}}
{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"grok-acp-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":" world"}}}}
`, "")
	rpEq(t, "content", response.Content, "Hello world")
	rpEq(t, "session", response.SessionID, "grok-acp-1")
	if len(response.ContentBlocks) != 1 {
		t.Fatalf("blocks = %+v, want 1", response.ContentBlocks)
	}
	rpEq(t, "block", response.ContentBlocks[0], model.TextBlock("Hello world"))
}

func TestRPParseGrokStreamReadsAcpToolCallUpdates(t *testing.T) {
	response := rpParse(t, `
{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"grok-acp-2","update":{"sessionUpdate":"tool_call","toolCallId":"tool-1","title":"Shell","rawInput":{"command":"ls -la"}}}}
{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"grok-acp-2","update":{"sessionUpdate":"tool_call_update","toolCallId":"tool-1","rawOutput":"file list"}}}
`, "")
	rpEq(t, "session", response.SessionID, "grok-acp-2")
	if len(response.ToolCalls) != 1 {
		t.Fatalf("tool calls = %d, want 1", len(response.ToolCalls))
	}
	tool := response.ToolCalls[0]
	rpEq(t, "id", tool.ID, "tool-1")
	rpEq(t, "name", tool.Name, "Bash")
	rpEq(t, "command", rpAt(rpToolInput(tool), "command"), any("ls -la"))
	rpTrue(t, "output", tool.Output != nil && *tool.Output == "file list")
	if len(response.ContentBlocks) != 1 {
		t.Fatalf("blocks = %+v, want 1", response.ContentBlocks)
	}
	rpEq(t, "block", response.ContentBlocks[0], model.ToolUseBlock("tool-1"))
}

func TestRPParseGrokStreamAttachesMessageContentToolResults(t *testing.T) {
	response := rpParse(t, `
{"type":"assistant","message":{"content":[{"type":"tool_use","id":"call-1","name":"Read `+"`src/main.ts`"+`","input":{"target_file":"src/main.ts","variant":"ReadFile"}},{"type":"text","text":"Done"}]}}
{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"call-1","content":"file contents"}]}}
`, "")
	rpEq(t, "content", response.Content, "Done")
	if len(response.ToolCalls) != 1 {
		t.Fatalf("tool calls = %d, want 1", len(response.ToolCalls))
	}
	tool := response.ToolCalls[0]
	rpEq(t, "id", tool.ID, "call-1")
	rpEq(t, "name", tool.Name, "Read")
	rpEq(t, "file_path", rpAt(rpToolInput(tool), "file_path"), any("src/main.ts"))
	rpTrue(t, "output", tool.Output != nil && *tool.Output == "file contents")
	if len(response.ContentBlocks) != 2 {
		t.Fatalf("blocks = %+v, want 2", response.ContentBlocks)
	}
	rpEq(t, "block 0", response.ContentBlocks[0], model.ToolUseBlock("call-1"))
	rpEq(t, "block 1", response.ContentBlocks[1], model.TextBlock("Done"))
}

func TestRPNormalizeGrokToolCallMapsVariantsAndTitleSummaries(t *testing.T) {
	grep := normalizeGrokToolCall(parsedToolCall{ID: "g1", Name: "steer|steering", Input: rpJSON(t, `{
		"pattern": "steer|steering", "path": "/tmp", "glob": "**/*.rs", "-i": true, "variant": "Grep"}`)})
	rpEq(t, "grep name", grep.Name, "Grep")
	rpEq(t, "grep pattern", rpAt(grep.Input, "pattern"), any("steer|steering"))
	rpEq(t, "grep case_insensitive", rpAt(grep.Input, "case_insensitive"), any(true))
	rpTrue(t, "grep variant removed", !rpHas(grep.Input, "variant"))

	bash := normalizeGrokToolCall(parsedToolCall{ID: "b1", Name: "Execute `ls -la`", Input: rpJSON(t, `{
		"command": "ls -la", "description": "list files", "variant": "Bash"}`)})
	rpEq(t, "bash name", bash.Name, "Bash")
	rpEq(t, "bash command", rpAt(bash.Input, "command"), any("ls -la"))

	list := normalizeGrokToolCall(parsedToolCall{ID: "l1", Name: "List `/tmp`", Input: rpJSON(t, `{
		"target_directory": "/tmp", "variant": "ListDir"}`)})
	rpEq(t, "list name", list.Name, "List")
	rpEq(t, "list path", rpAt(list.Input, "path"), any("/tmp"))

	fetch := normalizeGrokToolCall(parsedToolCall{ID: "f1", Name: "Fetch: https://docs.x.ai/build", Input: rpJSON(t, `{"variant": "WebFetch"}`)})
	rpEq(t, "fetch name", fetch.Name, "WebFetch")
	rpEq(t, "fetch url", rpAt(fetch.Input, "url"), any("https://docs.x.ai/build"))

	search := normalizeGrokToolCall(parsedToolCall{ID: "w1", Name: "Web search:", Input: nil})
	rpEq(t, "search name", search.Name, "WebSearch")

	edit := normalizeGrokToolCall(parsedToolCall{ID: "e1", Name: "Edit `src/a.ts`", Input: rpJSON(t, `{
		"path": "src/a.ts", "oldText": "foo", "newText": "bar", "variant": "SearchReplace"}`)})
	rpEq(t, "edit name", edit.Name, "Edit")
	rpEq(t, "edit file_path", rpAt(edit.Input, "file_path"), any("src/a.ts"))
	rpEq(t, "edit old_string", rpAt(edit.Input, "old_string"), any("foo"))
	rpEq(t, "edit new_string", rpAt(edit.Input, "new_string"), any("bar"))

	todos := normalizeGrokToolCall(parsedToolCall{ID: "t1", Name: "Updating plan", Input: rpJSON(t, `{
		"merge": false,
		"todos": [
			{"id": "1", "content": "Investigate steering", "status": "in_progress"},
			{"id": "2", "content": "Fix tool calls", "status": "pending"}
		],
		"variant": "TodoWrite"}`)})
	rpEq(t, "todos name", todos.Name, "TodoWrite")
	rpEq(t, "todos[0].content", rpAt(todos.Input, "todos", 0, "content"), any("Investigate steering"))
	rpEq(t, "todos[0].activeForm", rpAt(todos.Input, "todos", 0, "activeForm"), any("Investigate steering"))
	rpEq(t, "todos[0].status", rpAt(todos.Input, "todos", 0, "status"), any("in_progress"))
	rpEq(t, "todos[1].status", rpAt(todos.Input, "todos", 1, "status"), any("pending"))
	rpTrue(t, "todos variant removed", !rpHas(todos.Input, "variant"))

	todos2 := normalizeGrokToolCall(parsedToolCall{ID: "t2", Name: "todo_write", Input: rpJSON(t, `{
		"todos": [{"content": "A", "status": "completed"}]}`)})
	rpEq(t, "todos2 name", todos2.Name, "TodoWrite")
	rpEq(t, "todos2[0].activeForm", rpAt(todos2.Input, "todos", 0, "activeForm"), any("A"))
}

func TestRPMergeTodoSnapshotAppliesStatusOnlyPatches(t *testing.T) {
	initial := rpJSON(t, `[
		{"id": "1", "content": "Explore", "status": "in_progress"},
		{"id": "2", "content": "Identify", "status": "pending"},
		{"id": "3", "content": "Fix", "status": "pending"}
	]`)
	snapshot := mergeTodoSnapshot(nil, initial, false)
	if len(snapshot) != 3 {
		t.Fatalf("snapshot = %s, want 3 items", jsonText(snapshot))
	}
	rpEq(t, "snapshot[0].status", rpAt(snapshot, 0, "status"), any("in_progress"))

	patch := rpJSON(t, `[
		{"id": "1", "content": null, "status": "completed"},
		{"id": "2", "content": null, "status": "completed"},
		{"id": "3", "content": null, "status": "in_progress"}
	]`)
	merged := mergeTodoSnapshot(snapshot, patch, true)
	if len(merged) != 3 {
		t.Fatalf("merged = %s, want 3 items", jsonText(merged))
	}
	rpEq(t, "merged[0].content", rpAt(merged, 0, "content"), any("Explore"))
	rpEq(t, "merged[0].status", rpAt(merged, 0, "status"), any("completed"))
	rpEq(t, "merged[1].content", rpAt(merged, 1, "content"), any("Identify"))
	rpEq(t, "merged[1].status", rpAt(merged, 1, "status"), any("completed"))
	rpEq(t, "merged[2].content", rpAt(merged, 2, "content"), any("Fix"))
	rpEq(t, "merged[2].status", rpAt(merged, 2, "status"), any("in_progress"))

	done := mergeTodoSnapshot(merged, rpJSON(t, `[{"id": "3", "status": "completed"}]`), true)
	if len(done) != 3 {
		t.Fatalf("done = %s, want 3 items", jsonText(done))
	}
	rpEq(t, "done[2].status", rpAt(done, 2, "status"), any("completed"))
	rpEq(t, "done[2].content", rpAt(done, 2, "content"), any("Fix"))
}

func TestRPExtractAcpPlanTodoWriteMapsEntries(t *testing.T) {
	tool, ok := extractACPPlanTodoWrite(rpJSON(t, `{
		"sessionUpdate": "plan",
		"entries": [
			{"content": "Explore existing browser tests", "priority": "medium", "status": "completed"},
			{"content": "Add shared helpers", "priority": "medium", "status": "in_progress"},
			{"content": "Write core tests", "priority": "medium", "status": "pending"}
		]}`))
	if !ok {
		t.Fatal("plan tool missing")
	}
	rpEq(t, "id", tool.ID, grokACPPlanTodoToolID)
	rpEq(t, "name", tool.Name, "TodoWrite")
	todos, _ := rpAt(tool.Input, "todos").([]any)
	rpEq(t, "todos", len(todos), 3)
	rpEq(t, "todos[0].status", rpAt(tool.Input, "todos", 0, "status"), any("completed"))
	rpEq(t, "todos[1].status", rpAt(tool.Input, "todos", 1, "status"), any("in_progress"))
	rpEq(t, "todos[0].id", rpAt(tool.Input, "todos", 0, "id"), any("1"))
	rpEq(t, "todos[1].content", rpAt(tool.Input, "todos", 1, "content"), any("Add shared helpers"))
}

func TestRPParseGrokStreamMergesTodoWriteAndPlanUpdates(t *testing.T) {
	response := rpParse(t, `
{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"tool_call","toolCallId":"t-todo-1","title":"todo_write","rawInput":{"merge":false,"todos":[{"id":"1","content":"Explore","status":"in_progress"},{"id":"2","content":"Fix","status":"pending"}]}}}}
{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"tool_call_update","toolCallId":"t-todo-1","title":"Updating plan","kind":"think","rawInput":{"variant":"TodoWrite","merge":false,"todos":[{"id":"1","content":"Explore","status":"in_progress"},{"id":"2","content":"Fix","status":"pending"}]}}}}
{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"plan","entries":[{"content":"Explore","priority":"medium","status":"in_progress"},{"content":"Fix","priority":"medium","status":"pending"}]}}}
{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"tool_call","toolCallId":"t-todo-2","title":"todo_write","rawInput":{"merge":true,"todos":[{"id":"1","status":"completed"},{"id":"2","status":"in_progress"}]}}}}
{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"tool_call_update","toolCallId":"t-todo-2","title":"Updating plan","rawInput":{"variant":"TodoWrite","merge":true,"todos":[{"id":"1","content":null,"status":"completed"},{"id":"2","content":null,"status":"in_progress"}]}}}}
{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"plan","entries":[{"content":"Explore","priority":"medium","status":"completed"},{"content":"Fix","priority":"medium","status":"in_progress"}]}}}
{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"tool_call","toolCallId":"t-todo-3","title":"todo_write","rawInput":{"merge":true,"todos":[{"id":"2","status":"completed"}]}}}}
{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"plan","entries":[{"content":"Explore","priority":"medium","status":"completed"},{"content":"Fix","priority":"medium","status":"completed"}]}}}
`, "s")

	var latest *model.ToolCall
	for i := len(response.ToolCalls) - 1; i >= 0; i-- {
		if response.ToolCalls[i].Name == "TodoWrite" {
			latest = &response.ToolCalls[i]
			break
		}
	}
	if latest == nil {
		t.Fatal("TodoWrite missing")
	}
	input := rpToolInput(*latest)
	items, _ := rpAt(input, "todos").([]any)
	if len(items) != 2 {
		t.Fatalf("merge must keep full list, got: %s", jsonText(items))
	}
	rpEq(t, "items[0].content", rpAt(items, 0, "content"), any("Explore"))
	rpEq(t, "items[0].status", rpAt(items, 0, "status"), any("completed"))
	rpEq(t, "items[1].content", rpAt(items, 1, "content"), any("Fix"))
	rpEq(t, "items[1].status", rpAt(items, 1, "status"), any("completed"))

	var mid *model.ToolCall
	for i := range response.ToolCalls {
		if response.ToolCalls[i].ID == "t-todo-2" {
			mid = &response.ToolCalls[i]
			break
		}
	}
	if mid == nil {
		t.Fatal("mid todo missing")
	}
	midInput := rpToolInput(*mid)
	midTodos, _ := rpAt(midInput, "todos").([]any)
	rpEq(t, "mid todos", len(midTodos), 2)
	rpEq(t, "mid[0].status", rpAt(midInput, "todos", 0, "status"), any("completed"))
	rpEq(t, "mid[0].content", rpAt(midInput, "todos", 0, "content"), any("Explore"))
	rpEq(t, "mid[1].status", rpAt(midInput, "todos", 1, "status"), any("in_progress"))
}

func TestRPNormalizeGrokToolCallMapsAllObservedAcpVariants(t *testing.T) {
	cases := []struct{ variant, input, name, key, value string }{
		{"CursorRead", `{"variant": "CursorRead", "path": "/tmp/a.rs"}`, "Read", "file_path", `"/tmp/a.rs"`},
		{"CursorGrep", `{"variant": "CursorGrep", "pattern": "needle"}`, "Grep", "pattern", `"needle"`},
		{"CursorGlob", `{"variant": "CursorGlob", "target_directory": "/tmp", "glob_pattern": "**/*.rs"}`, "Glob", "pattern", `"**/*.rs"`},
		{"CursorShell", `{"variant": "CursorShell", "command": "pwd"}`, "Bash", "command", `"pwd"`},
		{"CursorStrReplace", `{"variant": "CursorStrReplace", "path": "/tmp/a.rs", "old_string": "old", "new_string": "new"}`, "Edit", "file_path", `"/tmp/a.rs"`},
		{"CursorWrite", `{"variant": "CursorWrite", "path": "/tmp/a.rs", "contents": "hello"}`, "Write", "content", `"hello"`},
		{"CursorTodoWrite", `{"variant": "CursorTodoWrite", "todos": [{"content": "Test", "status": "pending"}]}`, "TodoWrite", "todos",
			`[{"content": "Test", "activeForm": "Test", "status": "pending"}]`},
		{"TaskOutput", `{"variant": "TaskOutput", "task_ids": ["task-1", "task-2"], "timeout_ms": 120000}`, "WaitForAgents", "receiver_thread_ids",
			`["task-1", "task-2"]`},
	}
	for _, c := range cases {
		tool := normalizeGrokToolCall(parsedToolCall{ID: c.variant, Name: "other", Input: rpJSON(t, c.input)})
		rpEq(t, "variant "+c.variant, tool.Name, c.name)
		rpEqJSON(t, "variant "+c.variant+" input."+c.key, rpAt(tool.Input, c.key), c.value)
		rpTrue(t, "variant "+c.variant+" variant removed", !rpHas(tool.Input, "variant"))
	}
	enterPlan := normalizeGrokToolCall(parsedToolCall{ID: "plan", Name: "Plan: Enter", Input: rpJSON(t, `{"variant": "EnterPlanMode"}`)})
	rpEq(t, "enter plan", enterPlan.Name, "EnterPlanMode")
}

func TestRPNormalizeGrokToolCallMapsInitialNativeToolNames(t *testing.T) {
	for _, c := range [][2]string{
		{"write", "Write"},
		{"spawn_subagent", "Task"},
		{"get_command_or_subagent_output", "WaitForAgents"},
		{"enter_plan_mode", "EnterPlanMode"},
		{"exit_plan_mode", "ExitPlanMode"},
	} {
		tool := normalizeGrokToolCall(parsedToolCall{ID: c[0], Name: c[0], Input: nil})
		rpEq(t, "native tool "+c[0], tool.Name, c[1])
	}
}

func TestRPParseGrokStreamNormalizesMixedAcpToolKinds(t *testing.T) {
	response := rpParse(t, `
{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"tool_call","toolCallId":"t-read","title":"Read `+"`/a.rs`"+`","rawInput":{"target_file":"/a.rs","limit":10,"variant":"ReadFile"}}}}
{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"tool_call","toolCallId":"t-grep","title":"foo|bar","rawInput":{"pattern":"foo|bar","path":".","variant":"Grep"}}}}
{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"tool_call","toolCallId":"t-bash","title":"Execute `+"`echo hi`"+`","rawInput":{"command":"echo hi","variant":"Bash"}}}}
{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"tool_call","toolCallId":"t-web","title":"Web search: grok steering","rawInput":null}}}
`, "")
	if len(response.ToolCalls) != 4 {
		t.Fatalf("tool calls = %d, want 4", len(response.ToolCalls))
	}
	byID := func(id string) model.ToolCall {
		for _, tool := range response.ToolCalls {
			if tool.ID == id {
				return tool
			}
		}
		t.Fatalf("missing tool %s", id)
		return model.ToolCall{}
	}
	rpEq(t, "t-read name", byID("t-read").Name, "Read")
	rpEq(t, "t-read file_path", rpAt(rpToolInput(byID("t-read")), "file_path"), any("/a.rs"))
	rpEq(t, "t-grep name", byID("t-grep").Name, "Grep")
	rpEq(t, "t-grep pattern", rpAt(rpToolInput(byID("t-grep")), "pattern"), any("foo|bar"))
	rpEq(t, "t-bash name", byID("t-bash").Name, "Bash")
	rpEq(t, "t-bash command", rpAt(rpToolInput(byID("t-bash")), "command"), any("echo hi"))
	rpEq(t, "t-web name", byID("t-web").Name, "WebSearch")
	rpEq(t, "t-web query", rpAt(rpToolInput(byID("t-web")), "query"), any("grok steering"))
}

func TestRPAcpToolOutputPrefersReadableRawOutputFields(t *testing.T) {
	text, ok := acpToolOutput(rpJSON(t, `{"rawOutput": {"type": "Bash", "output": [105, 103, 110, 111, 114, 101, 100], "output_for_prompt": "Exit code: 0\nhello"}}`))
	rpTrue(t, "output_for_prompt present", ok)
	rpEq(t, "output_for_prompt", text, "Exit code: 0\nhello")

	text, ok = acpToolOutput(rpJSON(t, `{"rawOutput": {"type": "Bash", "output": [102, 105, 108, 101, 115]}}`))
	rpTrue(t, "byte output present", ok)
	rpEq(t, "byte output", text, "files")
}

func TestRPBuildGrokAgentArgsUseAcpStdio(t *testing.T) {
	args := buildAgentArgs("grok/grok-4.5", "yolo", "high")
	if len(args) < 4 {
		t.Fatalf("args = %q", args)
	}
	rpEq(t, "args[0]", args[0], "--no-auto-update")
	for _, want := range []string{"agent", "stdio", "--model", "grok-4.5", "--reasoning-effort", "high", "--always-approve", "--leader"} {
		rpTrue(t, "args contain "+want, rpContains(args, want))
	}
	rpTrue(t, "no -p", !rpContains(args, "-p"))
	rpTrue(t, "no --no-leader", !rpContains(args, "--no-leader"))
	rpEq(t, "args[1]", args[1], "--no-plan")
	rpEq(t, "args[2]", args[2], "--permission-mode")
	rpEq(t, "args[3]", args[3], "bypassPermissions")
}

func TestRPBuildGrokAgentArgsDisablesNativePlanInAllModes(t *testing.T) {
	plan := buildAgentArgs("", "plan", "")
	build := buildAgentArgs("", "build", "")
	yolo := buildAgentArgs("", "yolo", "")
	rpTrue(t, "plan --no-plan", rpContains(plan, "--no-plan"))
	rpTrue(t, "build --no-plan", rpContains(build, "--no-plan"))
	rpTrue(t, "yolo --no-plan", rpContains(yolo, "--no-plan"))
	rpTrue(t, "plan no --always-approve", !rpContains(plan, "--always-approve"))
	rpTrue(t, "build no --always-approve", !rpContains(build, "--always-approve"))
	rpTrue(t, "build --no-leader", rpContains(build, "--no-leader"))
	supervised := buildAgentArgs("", "supervised", "")
	rpTrue(t, "supervised no --always-approve", !rpContains(supervised, "--always-approve"))
	rpTrue(t, "supervised --no-leader", rpContains(supervised, "--no-leader"))
}

func TestRPBuildGrokMessageIncludesPlanModeContract(t *testing.T) {
	message := buildMessage("plan the feature", "", "plan")
	rpTrue(t, "PLAN MODE", strings.Contains(message, "PLAN MODE"))
	rpTrue(t, "research shell", strings.Contains(message, "shell commands") || strings.Contains(message, "gh"))
	rpTrue(t, "no file edits", strings.Contains(message, "Do NOT edit or write files"))
	rpTrue(t, "exit_plan_mode", strings.Contains(message, "exit_plan_mode"))
	rpTrue(t, "structured plan", strings.Contains(message, "Implementation Plan") || strings.Contains(message, "structured"))
	rpTrue(t, "ends with message", strings.HasSuffix(message, "plan the feature"))
}

func TestRPSelectedPermissionOptionFallsBackToKindPrefix(t *testing.T) {
	params := rpJSON(t, `{"options": [
		{ "optionId": "ok", "kind": "allow_for_session" },
		{ "optionId": "nope", "kind": "deny_once" }
	]}`)
	allow, ok := selectedPermissionOption(params, true)
	rpTrue(t, "allow option found", ok)
	rpEq(t, "allow", allow, "ok")
	deny, ok := selectedPermissionOption(params, false)
	rpTrue(t, "deny option found", ok)
	rpEq(t, "deny", deny, "nope")
}

func TestRPBuildGrokMessageMakesYoloModeAuthoritative(t *testing.T) {
	message := buildMessage("fix it", "Custom project instructions", "yolo")
	custom := strings.Index(message, "Custom project instructions")
	override := strings.Index(message, "FULL ACCESS MODE")
	rpTrue(t, "custom instructions are included", custom >= 0)
	rpTrue(t, "yolo mode override is included", override >= 0)
	rpTrue(t, "override after custom", override > custom)
	rpTrue(t, "no plan tools", strings.Contains(message, "Do not call enter_plan_mode or exit_plan_mode"))
	rpTrue(t, "ends with message", strings.HasSuffix(message, "fix it"))
}

func TestRPSerializeGrokHostCommandIsLfJsonl(t *testing.T) {
	line := serializeHostCommand("prompt", rpPtr("hello"), rpPtr("req-1"), nil)
	rpTrue(t, "ends with LF", strings.HasSuffix(line, "\n"))
	value := rpJSON(t, strings.TrimSpace(line))
	rpEq(t, "type", rpAt(value, "type"), any("prompt"))
	rpEq(t, "message", rpAt(value, "message"), any("hello"))
	rpEq(t, "id", rpAt(value, "id"), any("req-1"))
}

func TestRPSerializeGrokHostPromptIncludesOutputPath(t *testing.T) {
	line := serializeHostCommand("prompt", rpPtr("hello"), rpPtr("prompt-1"), rpPtr("/tmp/run.jsonl"))
	value := rpJSON(t, strings.TrimSpace(line))
	rpEq(t, "type", rpAt(value, "type"), any("prompt"))
	rpEq(t, "output", rpAt(value, "output"), any("/tmp/run.jsonl"))
}

func TestRPGrokResultMarkerIsCancelledRequiresFlag(t *testing.T) {
	cancelled := `{"type":"result","session_id":"abc","cancelled":true}`
	rpTrue(t, "cancelled flag", grokResultMarkerIsCancelled(cancelled))
	rpTrue(t, "no flag", !grokResultMarkerIsCancelled(`{"type":"result","session_id":"abc"}`))
	rpTrue(t, "cancelled result is completion", grokLineIsCompletionResult(cancelled))
}

func TestRPShouldReuseGrokAcpHostMatchesSessionAndFingerprint(t *testing.T) {
	fp := hostFingerprint("/work", []string{"--model", "grok-4.7"}, "yolo", nil)
	rpTrue(t, "same session reuses", shouldReuseHost(fp, "grok-session", true, fp, "grok-session", true, true, true))
	rpTrue(t, "other session", !shouldReuseHost(fp, "grok-session", true, fp, "other-session", true, true, true))
	rpTrue(t, "a fresh conversation must not resume the previous Grok session",
		!shouldReuseHost(fp, "grok-session", true, fp, "", true, true, true))
	rpTrue(t, "not keep warm", !shouldReuseHost(fp, "grok-session", true, fp, "grok-session", false, true, true))
	rpTrue(t, "different fingerprint", !shouldReuseHost(fp, "grok-session", true, "different", "grok-session", true, true, true))
	rpTrue(t, "dead pid", !shouldReuseHost(fp, "grok-session", true, fp, "grok-session", true, false, true))
}

func TestRPGrokLineIsCompletionResultDetectsResultMarker(t *testing.T) {
	rpTrue(t, "result marker", grokLineIsCompletionResult(`{"type":"result","session_id":"abc"}`))
	rpTrue(t, "session update", !grokLineIsCompletionResult(`{"jsonrpc":"2.0","method":"session/update"}`))
}

func TestRPGrokAcpSocketPathIsStablePerJeanSession(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Rust test is #[cfg(unix)]")
	}
	// Go's socketPath has no run id argument (Rust ignores it): both calls
	// stand for the two runs of one Jean session.
	first := socketPath("/tmp/jean-app-data", "session-abcdefghijklmnop")
	second := socketPath("/tmp/jean-app-data", "session-abcdefghijklmnop")
	rpEq(t, "stable", first, second)
	rpTrue(t, "under grok-acp: "+first, strings.HasPrefix(first, "/tmp/jean-app-data/grok-acp"))
	rpTrue(t, "suffix: "+first, strings.HasSuffix(first, "ssessiona.sock"))
	rpTrue(t, "short path", len(first) < 100)
}

func TestRPParseGrokRunToMessageReadsAcpStream(t *testing.T) {
	lines := []string{
		`{"type":"session","session_id":"grok-hist-1"}`,
		`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"grok-hist-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Survived restart"}}}}`,
		`{"type":"result","session_id":"grok-hist-1"}`,
	}
	run := rpRun("run-1", "u1", "hi", "grok-build", "build", model.RunCompleted, "a1", false, false, rpPtr(uint32(42)), "grok-hist-1")
	message, err := parseGrokRunToMessage(lines, run)
	if err != nil {
		t.Fatal(err)
	}
	rpEq(t, "content", message.Content, "Survived restart")
	rpEq(t, "id", message.ID, "a1")
}

func TestRPParseGrokRunToMessageKeepsTextWhenCancelMarkerFollows(t *testing.T) {
	lines := []string{
		`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Partial reply before cancel"}}}}`,
		`{"type":"result","session_id":"s","cancelled":true}`,
	}
	run := rpRun("run-cancel", "u1", "hi", "grok/grok-4.7", "yolo", model.RunCancelled, "a-cancel", true, true, nil, "s")
	message, err := parseGrokRunToMessage(lines, run)
	if err != nil {
		t.Fatal(err)
	}
	rpEq(t, "content", message.Content, "Partial reply before cancel")
	rpTrue(t, "cancelled", message.Cancelled)
}

func TestRPParseGrokStreamKeepsSteeredUserMessageOutOfAssistantText(t *testing.T) {
	response := rpParse(t, `
{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Waiting 10 seconds."}}}}
{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"tool_call","toolCallId":"t-bash","title":"Bash","rawInput":{"command":"sleep 10","variant":"Bash"}}}}
{"type":"steered_user_message","text":"who are you"}
{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"I'm Grok 4.5"}}}}
`, "")
	rpEq(t, "content", response.Content, "Waiting 10 seconds. I'm Grok 4.5")
	rpTrue(t, "steered prompt must not leak into assistant content blob: "+response.Content, !strings.Contains(response.Content, "who are you"))
	want := []model.ContentBlock{
		model.TextBlock("Waiting 10 seconds."),
		model.ToolUseBlock("t-bash"),
		model.UserInputBlock("who are you"),
		model.TextBlock(" I'm Grok 4.5"),
	}
	if len(response.ContentBlocks) != len(want) {
		t.Fatalf("blocks = %+v, want %+v", response.ContentBlocks, want)
	}
	for i := range want {
		rpEq(t, "block "+strconv.Itoa(i), response.ContentBlocks[i], want[i])
	}
}

func TestRPParseGrokRunToMessagePreservesSteeredUserMessages(t *testing.T) {
	lines := []string{
		`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Before"}}}}`,
		`{"type":"steered_user_message","text":"also check tests"}`,
		`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"After"}}}}`,
		`{"type":"result","session_id":"s"}`,
	}
	run := rpRun("run-steer", "u-steer", "start", "grok-build", "build", model.RunCompleted, "a-steer", false, false, rpPtr(uint32(42)), "s")
	message, err := parseGrokRunToMessage(lines, run)
	if err != nil {
		t.Fatal(err)
	}
	rpEq(t, "content", message.Content, "BeforeAfter")
	rpTrue(t, "steer not in content", !strings.Contains(message.Content, "also check tests"))
	want := []model.ContentBlock{
		model.TextBlock("Before"),
		model.UserInputBlock("also check tests"),
		model.TextBlock("After"),
	}
	if len(message.ContentBlocks) != len(want) {
		t.Fatalf("blocks = %+v, want %+v", message.ContentBlocks, want)
	}
	for i := range want {
		rpEq(t, "block "+strconv.Itoa(i), message.ContentBlocks[i], want[i])
	}
}

// --- mod space_regression_tests ---

func TestRPLineByLineTailParsingPreservesLeadingSpaces(t *testing.T) {
	input := `
{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"I'll"}}}}
{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":" check"}}}}
{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":" how"}}}}
`
	var content strings.Builder
	for _, line := range strings.Split(input, "\n") {
		if line == "" {
			continue
		}
		content.WriteString(rpParse(t, line, "").Content)
	}
	rpEq(t, "content", content.String(), "I'll check how")
}

func TestRPGrokAgentMessageChunksPreserveLeadingSpaces(t *testing.T) {
	response, emitted := rpParseWithEmitted(t, `
{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"I'll"}}}}
{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":" add"}}}}
{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":" SQ"}}}}
{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Lite"}}}}
{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":" backup"}}}}
`)
	rpEq(t, "content", response.Content, "I'll add SQLite backup")
	rpEq(t, "emitted", emitted, "I'll add SQLite backup")
	rpTrue(t, "emitted stream must keep spaces between tokens: "+emitted, !strings.Contains(emitted, "I'lladd"))
	rpTrue(t, "content must keep spaces between tokens: "+response.Content, !strings.Contains(response.Content, "I'lladd"))
}

func TestRPRealStyleInvoiceChunksPreserveSpacesThroughParser(t *testing.T) {
	chunks := []string{"```", "bash", `\n`, "bun", " run", " process", ":", "in", "voices", `\n`, "```", `\n\n`, "**", "Test", " first", "**"}
	var input strings.Builder
	for _, chunk := range chunks {
		input.WriteString(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"` + chunk + `"}}}}` + "\n")
	}
	response, emitted := rpParseWithEmitted(t, input.String())
	rpTrue(t, "content missing spaced command: "+response.Content, strings.Contains(response.Content, "bun run process:invoices"))
	rpTrue(t, "content glued: "+response.Content, !strings.Contains(response.Content, "bunrunprocess"))
	rpTrue(t, "emitted glued: "+emitted, !strings.Contains(emitted, "bunrunprocess"))
	rpTrue(t, "missing Test first: "+response.Content, strings.Contains(response.Content, "Test first"))
	rpTrue(t, "Testfirst glued: "+response.Content, !strings.Contains(response.Content, "Testfirst"))
}

func TestRPNewMessageAfterThoughtKeepsSentenceSpace(t *testing.T) {
	response, emitted := rpParseWithEmitted(t, `
{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"SQL constraints"}}}}
{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"."}}}}
{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"Reading files"}}}}
{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"I"}}}}
{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":" have"}}}}
`)
	rpEq(t, "content", response.Content, "SQL constraints. I have")
	rpEq(t, "emitted", emitted, response.Content)
	if len(response.ContentBlocks) != 1 {
		t.Fatalf("blocks = %+v, want one text block", response.ContentBlocks)
	}
	rpEq(t, "block", response.ContentBlocks[0], model.TextBlock("SQL constraints. I have"))
}

func TestRPNewMessageAfterToolCallKeepsSentenceSpace(t *testing.T) {
	response, emitted := rpParseWithEmitted(t, `
{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Done!"}}}}
{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"tool_call","toolCallId":"t1","title":"Read","kind":"read","rawInput":{}}}}
{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Next"}}}}
`)
	rpEq(t, "content", response.Content, "Done! Next")
	rpEq(t, "emitted", emitted, "Done! Next")
}

func TestRPDotUppercaseInsideOneMessageStaysGlued(t *testing.T) {
	response, emitted := rpParseWithEmitted(t, `
{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"`+"`{{team."+`"}}}}
{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"KEY}}`+"`"+`"}}}}
`)
	rpEq(t, "content", response.Content, "`{{team.KEY}}`")
	rpEq(t, "emitted", emitted, "`{{team.KEY}}`")
}

func TestRPChunkEventJsonPreservesLeadingSpace(t *testing.T) {
	data, err := json.Marshal(backend.ChunkEvent{SessionID: "s", WorktreeID: "w", Content: " add"})
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	rpTrue(t, "JSON must preserve leading space in content: "+text, strings.Contains(text, `"content":" add"`))
	var parsed map[string]any
	if err := json.Unmarshal(data, &parsed); err != nil {
		t.Fatal(err)
	}
	rpEq(t, "content", parsed["content"], any(" add"))
}
