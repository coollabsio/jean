package claude

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/proc"
	claudecli "github.com/coollabsio/jean/internal/cli/claude"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// defaultOneShotMaxTurns is --max-turns when the caller sets none (PR,
// commit, release notes and checkpoint restores in Rust).
const defaultOneShotMaxTurns = 3

// OneShot runs one prompt through `claude --print` with stream-json in and
// out and returns the reply: the structured output when the run produced one
// (--json-schema), else the assistant text. Rust: every Claude CLI one-shot
// spawn (execute_summarization_claude, naming::generate_names, projects
// claude_one_shot_args callers, checkpoints' Claude arm).
func (claudeBackend) OneShot(ctx context.Context, rt *core.Runtime, req backend.OneShotRequest) (string, error) {
	cliPath := claudecli.ResolveBinary(rt)
	if _, err := os.Stat(cliPath); err != nil {
		return "", fmt.Errorf("Claude CLI not installed")
	}
	args, err := oneShotArgs(rt, req)
	if err != nil {
		return "", err
	}
	cmd := platform.CLICommand(cliPath, req.WorkingDir, args...)
	if env := profileEnv(req.CustomProfileName); len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	}
	stdin := userInputLine(req.Prompt) + "\n"
	cmd.Stdin = strings.NewReader(stdin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("Failed to spawn Claude CLI: %v", err)
	}
	waited := make(chan error, 1)
	go func() { waited <- cmd.Wait() }()
	var waitErr error
	select {
	case waitErr = <-waited:
	case <-ctx.Done():
		killProcessTree(cmd.Process.Pid)
		<-waited
		return "", fmt.Errorf("Claude CLI cancelled: %w", ctx.Err())
	}
	if waitErr != nil {
		if cmd.ProcessState == nil {
			return "", fmt.Errorf("Failed to wait for Claude CLI: %v", waitErr)
		}
		return "", fmt.Errorf("%s", formatCLIFailure(platform.Lossy(stderr.Bytes()), platform.Lossy(stdout.Bytes())))
	}
	return oneShotReply(platform.Lossy(stdout.Bytes()), req.JSONSchema != "")
}

// oneShotArgs is the one-shot command line: the profile's --settings, Jean's
// flags, then the user's extra Claude args.
func oneShotArgs(rt *core.Runtime, req backend.OneShotRequest) ([]string, error) {
	args := profileSettingsArgs(req.CustomProfileName)
	args = append(args,
		"--print",
		"--verbose",
		"--input-format", "stream-json",
		"--output-format", "stream-json",
	)
	if req.Model != "" {
		args = append(args, "--model", req.Model)
	}
	args = append(args, "--no-session-persistence")
	opts := req.Claude
	if opts.Tools != nil {
		args = append(args, "--tools", *opts.Tools)
	}
	for _, tool := range opts.AllowedTools {
		args = append(args, "--allowedTools", tool)
	}
	for _, dir := range opts.AddDirs {
		args = append(args, "--add-dir", dir)
	}
	maxTurns := opts.MaxTurns
	if maxTurns <= 0 {
		maxTurns = defaultOneShotMaxTurns
	}
	args = append(args, "--max-turns", strconv.Itoa(maxTurns))
	if req.JSONSchema != "" {
		args = append(args, "--json-schema", req.JSONSchema)
	}
	if opts.PermissionMode != "" {
		args = append(args, "--permission-mode", opts.PermissionMode)
	}
	extra, err := proc.ExtraArgsFor(rt, model.BackendClaude, args)
	if err != nil {
		return nil, err
	}
	return append(args, extra...), nil
}

// extractStructuredOutput returns the --json-schema output of Claude
// stream-json: the final result's structured_output, else the LAST
// StructuredOutput tool_use input (Claude may retry the tool after a schema
// validation failure). Rust: extract_claude_structured_output.
func extractStructuredOutput(output string) (model.Value, bool) {
	var fromResult, lastTool any
	haveResult, haveTool := false, false
	for _, line := range strings.Split(output, "\n") {
		parsed, ok := parseLine(strings.TrimSpace(line))
		if !ok {
			continue
		}
		switch strOr(parsed, "type", "") {
		case "result":
			if v := field(parsed, "structured_output"); v != nil {
				fromResult, haveResult = v, true
			}
		case "assistant":
			for _, block := range array(field(parsed, "message"), "content") {
				if strOr(block, "type", "") != "tool_use" || strOr(block, "name", "") != "StructuredOutput" {
					continue
				}
				if m, ok := block.(map[string]any); ok {
					if input, ok := m["input"]; ok {
						lastTool, haveTool = input, true
					}
				}
			}
		}
	}
	switch {
	case haveResult:
		return value(fromResult), true
	case haveTool:
		return value(lastTool), true
	}
	return nil, false
}

// oneShotReply is the reply of a one-shot run: the structured output, else
// the assistant text (the result text when there is none, or a result
// object).
func oneShotReply(stdout string, wantJSON bool) (string, error) {
	if structured, ok := extractStructuredOutput(stdout); ok {
		return string(structured), nil
	}
	var text strings.Builder
	var resultObject any
	for _, line := range strings.Split(stdout, "\n") {
		parsed, ok := parseLine(strings.TrimSpace(line))
		if !ok {
			continue
		}
		switch strOr(parsed, "type", "") {
		case "assistant":
			for _, block := range array(field(parsed, "message"), "content") {
				if strOr(block, "type", "") == "text" {
					text.WriteString(strOr(block, "text", ""))
				}
			}
		case "result":
			switch result := field(parsed, "result").(type) {
			case string:
				if text.Len() == 0 {
					text.WriteString(result)
				}
			case map[string]any:
				if resultObject == nil {
					resultObject = result
				}
			}
		}
	}
	if resultObject != nil {
		return compactJSON(resultObject), nil
	}
	if reply := strings.TrimSpace(text.String()); reply != "" {
		return reply, nil
	}
	if wantJSON {
		return "", fmt.Errorf("No structured output found in Claude response")
	}
	return "", fmt.Errorf("No text content found in Claude response")
}

// claudeStreamError is the error a failed one-shot reported in its stream:
// an is_error result, or assistant text that reads like an error.
func claudeStreamError(stdout string) (string, bool) {
	var assistant strings.Builder
	for _, line := range strings.Split(stdout, "\n") {
		parsed, ok := parseLine(strings.TrimSpace(line))
		if !ok {
			continue
		}
		switch strOr(parsed, "type", "") {
		case "result":
			if !isTrue(parsed, "is_error") {
				continue
			}
			if strOr(parsed, "subtype", "") == "error_max_turns" {
				return "reached max turns before producing structured output", true
			}
			if result, ok := str(parsed, "result"); ok && strings.TrimSpace(result) != "" {
				return strings.TrimSpace(result), true
			}
		case "assistant":
			for _, block := range array(field(parsed, "message"), "content") {
				if strOr(block, "type", "") == "text" {
					assistant.WriteString(strOr(block, "text", ""))
				}
			}
		}
	}
	text := strings.TrimSpace(assistant.String())
	lower := strings.ToLower(text)
	looksLikeError := strings.Contains(lower, "error") || strings.Contains(lower, "failed") ||
		strings.Contains(lower, "authenticate") || strings.Contains(lower, "unauthorized")
	if text == "" || !looksLikeError {
		return "", false
	}
	return text, true
}

func truncateErrorContext(v string) string {
	const maxChars = 600
	v = strings.TrimSpace(v)
	if utf8.RuneCountInString(v) <= maxChars {
		return v
	}
	return string([]rune(v)[:maxChars]) + "…"
}

// formatCLIFailure is the error of a one-shot run that exited non-zero.
// Rust: projects::format_claude_cli_failure.
func formatCLIFailure(stderr, stdout string) string {
	if msg, ok := claudeStreamError(stdout); ok {
		return "Claude CLI failed: " + msg
	}
	if s := strings.TrimSpace(stderr); s != "" {
		return "Claude CLI failed: " + truncateErrorContext(s)
	}
	if s := strings.TrimSpace(stdout); s != "" {
		return "Claude CLI failed: " + truncateErrorContext(s)
	}
	return "Claude CLI failed with no output"
}
