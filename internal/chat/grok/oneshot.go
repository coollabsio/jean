package grok

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/proc"
	grokcli "github.com/coollabsio/jean/internal/cli/grok"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

const errNoJSONObject = "No JSON object found in Grok response"

// isGrokCLIJSONWrapper: stdout is the headless CLI envelope
// (--output-format json / --json-schema), not the model's payload.
func isGrokCLIJSONWrapper(value any) bool {
	object := asObject(value)
	if object == nil {
		return false
	}
	for _, key := range []string{"stopReason", "sessionId", "requestId", "structuredOutput", "structuredOutputError"} {
		if _, ok := object[key]; ok {
			return true
		}
	}
	_, text := object["text"]
	_, usage := object["usage"]
	return text && usage
}

// scanJSONObject finds the first parseable JSON object in free text.
func scanJSONObject(text string) (string, error) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return "", errors.New(errNoJSONObject)
	}
	if value, ok := decodeJSON(trimmed); ok {
		if isGrokCLIJSONWrapper(value) {
			return "", errors.New(errNoJSONObject)
		}
		return trimmed, nil
	}
	start, end := strings.IndexByte(trimmed, '{'), strings.LastIndexByte(trimmed, '}')
	if start < 0 || end < 0 || end < start {
		return "", errors.New(errNoJSONObject)
	}
	candidate := trimmed[start : end+1]
	if _, ok := decodeJSON(candidate); !ok {
		return "", fmt.Errorf("Invalid JSON object in Grok response: %s", jsonSyntaxError(candidate))
	}
	return candidate, nil
}

// extractJSONObject reads the one-shot reply: the CLI envelope's
// structuredOutput, else JSON in its text or thought, else a bare JSON
// value, else the first object in the text. Rust: extract_json_object.
func extractJSONObject(text string) (string, error) {
	trimmed := strings.TrimSpace(text)
	value, ok := decodeJSON(trimmed)
	if !ok {
		return scanJSONObject(trimmed)
	}
	if !isGrokCLIJSONWrapper(value) {
		return trimmed, nil
	}
	if structured, present := lookup(value, "structuredOutput"); present {
		switch v := structured.(type) {
		case map[string]any, []any:
			return jsonText(v), nil
		case string:
			if strings.TrimSpace(v) != "" {
				return scanJSONObject(v)
			}
		case nil:
		default:
			return "", fmt.Errorf("Unexpected structuredOutput type in Grok response: %s", jsonText(v))
		}
	}
	lastErr := errors.New(errNoJSONObject)
	for _, key := range []string{"text", "thought"} {
		if inner, ok := getString(value, key); ok {
			found, err := scanJSONObject(inner)
			if err == nil {
				return found, nil
			}
			lastErr = err
		}
	}
	if structuredErr, ok := getString(value, "structuredOutputError"); ok && strings.TrimSpace(structuredErr) != "" {
		return "", fmt.Errorf("Grok structured output failed: %s (%v)", structuredErr, lastErr)
	}
	return "", lastErr
}

func jsonSyntaxError(text string) string {
	var v any
	if err := json.Unmarshal([]byte(text), &v); err != nil {
		return err.Error()
	}
	return "invalid JSON"
}

func buildOneShotJSONPrompt(prompt, jsonSchema string) string {
	if jsonSchema != "" {
		return prompt + "\n\nReturn only a single valid JSON object matching the provided JSON schema. Do not wrap it in markdown or add commentary. Do not invoke skills, subagents, or tools — the full input is already in this message."
	}
	return prompt + "\n\nReturn only a single valid JSON object. Do not wrap it in markdown."
}

// oneShotStructuredRules keep structured one-shots from detouring into
// skills, MCP, or tools (which often cancels constrained decoding).
const oneShotStructuredRules = "Complete structured JSON output in a single turn without tools, skills, subagents, or MCP. " +
	"Review/answer only from content already in the user message. " +
	"When the task is a code review, report clear security, correctness, race, data-loss, and contract bugs with high confidence — do not approve with empty findings when the provided diff introduces obvious defects. " +
	"Prefer no finding only when no actionable defect is present."

// buildOneShotGrokCLIArgs is the argv of a headless one-shot. The prompt
// always goes through --prompt-file so large inputs never hit ARG_MAX.
func buildOneShotGrokCLIArgs(promptFile, cwd, m, jsonSchema, effort string) []string {
	args := []string{
		"--no-auto-update", "--no-memory", "--no-subagents", "--disable-web-search",
		"--prompt-file", promptFile,
		"--cwd", cwd,
		"--permission-mode", "dontAsk",
		"--sandbox", "read-only",
		"--model", rawGrokModel(m),
	}
	if jsonSchema != "" {
		args = append(args,
			"--json-schema", jsonSchema,
			"--tools", "",
			"--deny", "MCPTool(*)",
			"--rules", oneShotStructuredRules,
			"--max-turns", "2",
		)
	} else {
		args = append(args, "--output-format", "json")
	}
	if effort != "" {
		args = append(args, "--effort", effort)
	}
	return args
}

func writeOneShotPromptFile(prompt string) (string, error) {
	path := filepath.Join(os.TempDir(), fmt.Sprintf("jean-grok-one-shot-prompt-%d-%d.txt", os.Getpid(), time.Now().UnixNano()))
	if err := os.WriteFile(path, []byte(prompt), 0o644); err != nil {
		return "", fmt.Errorf("Failed to write Grok one-shot prompt file: %v", err)
	}
	return path, nil
}

// resolveCLIPathArg converts a host temp path for a CLI that runs in WSL.
func resolveCLIPathArg(path string) string {
	if runtime.GOOS == "windows" && platform.GetWSLConfig().Enabled {
		return platform.WinToWSLPath(path)
	}
	return path
}

// formatGrokCommand renders the CLI call for logs with the prompt redacted.
func formatGrokCommand(cliPath string, args []string) string {
	quote := func(arg string) string {
		if arg == "" || strings.ContainsAny(arg, " \"'\n\t") {
			return "'" + strings.ReplaceAll(arg, "'", `'\''`) + "'"
		}
		return arg
	}
	parts := []string{quote(cliPath)}
	redactNext := false
	for _, arg := range args {
		if redactNext {
			parts = append(parts, "<REDACTED_PROMPT>")
			redactNext = false
			continue
		}
		if arg == "-p" || arg == "--prompt" || arg == "--prompt-file" {
			redactNext = true
		}
		parts = append(parts, quote(arg))
	}
	return strings.Join(parts, " ")
}

// executeOneShotGrok runs one headless Grok prompt and returns its JSON
// object. Rust: execute_one_shot_grok.
func executeOneShotGrok(_ context.Context, rt *core.Runtime, req backend.OneShotRequest) (string, error) {
	cliPath := grokcli.ResolveBinary(rt)
	if !grokcli.BinaryExists(cliPath) {
		return "", errNotInstalled
	}
	dir := req.WorkingDir
	if dir == "" {
		dir = "."
	}
	jsonPrompt := buildOneShotJSONPrompt(req.Prompt, req.JSONSchema)
	promptFile, err := writeOneShotPromptFile(jsonPrompt)
	if err != nil {
		return "", err
	}
	defer os.Remove(promptFile)
	args := buildOneShotGrokCLIArgs(resolveCLIPathArg(promptFile), dir, resolveOneShotGrokModel(req.Model), req.JSONSchema, req.Effort)
	extra, err := proc.ExtraArgsFor(rt, model.BackendGrok, args)
	if err != nil {
		return "", err
	}
	args = append(args, extra...)
	cmd := platform.CLICommand(cliPath, "", args...)
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	log.Printf("[Grok one-shot] command: %s", formatGrokCommand(cliPath, args))
	if err := cmd.Run(); err != nil {
		var exitErr interface{ ExitCode() int }
		if !errors.As(err, &exitErr) {
			return "", fmt.Errorf("Failed to run Grok one-shot request: %v", err)
		}
		return "", fmt.Errorf("Grok one-shot request failed: %s", strings.TrimSpace(stripANSI(strings.ToValidUTF8(stderr.String(), "�"))))
	}
	out := strings.ToValidUTF8(stdout.String(), "�")
	if wrapper, ok := decodeJSON(strings.TrimSpace(out)); ok && isGrokCLIJSONWrapper(wrapper) {
		stop, _ := getString(wrapper, "stopReason")
		structured := get(wrapper, "structuredOutput")
		_, isObject := structured.(map[string]any)
		_, isArray := structured.([]any)
		_, isString := structured.(string)
		if strings.EqualFold(stop, "cancelled") && !isObject && !isArray && !isString {
			log.Printf("Grok one-shot cancelled without structuredOutput; attempting recovery from text/thought")
		}
	}
	return extractJSONObject(out)
}

var errNotInstalled = errors.New("Grok CLI not installed")
