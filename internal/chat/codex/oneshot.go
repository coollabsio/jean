package codex

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/codex/internal/jv"
	"github.com/coollabsio/jean/internal/chat/codex/transcript"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/proc"
	clicodex "github.com/coollabsio/jean/internal/cli/codex"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/preferences"
)

// oneShotTimeout bounds a `codex exec` one-shot; a stuck MCP server is the
// usual cause of hitting it.
var oneShotTimeout = 300 * time.Second

// oneShot runs a structured-output prompt with `codex exec` and returns the
// JSON text of its answer. Rust: codex::execute_one_shot_codex.
func oneShot(_ context.Context, rt *core.Runtime, req backend.OneShotRequest) (string, error) {
	cliPath := clicodex.ResolveBinary(rt)
	if !platform.ResolvedCLIExists(cliPath) {
		return "", errors.New("Codex CLI not installed")
	}
	actualModel, isFast := backend.SplitFastCodexModel(req.Model)
	log.Printf("Executing one-shot Codex CLI: model=%s, fast=%t, working_dir=%q, reasoning_effort=%q", actualModel, isFast, req.WorkingDir, req.Effort)

	// --output-schema takes a file path.
	schemaFile, err := os.CreateTemp("", fmt.Sprintf("jean-codex-schema-%d-*.json", os.Getpid()))
	if err != nil {
		return "", fmt.Errorf("Failed to write schema file: %v", err)
	}
	schemaPath := schemaFile.Name()
	defer os.Remove(schemaPath)
	_, err = schemaFile.WriteString(req.JSONSchema)
	if cerr := schemaFile.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", fmt.Errorf("Failed to write schema file: %v", err)
	}

	wsl := runtime.GOOS == "windows" && platform.GetWSLConfig().Enabled
	schemaArg, workingDirArg := schemaPath, req.WorkingDir
	if wsl {
		schemaArg = platform.WinToWSLPath(schemaPath)
		if workingDirArg != "" {
			workingDirArg = platform.WinToWSLPath(workingDirArg)
		}
	}
	args := buildOneShotArgs(actualModel, isFast, schemaArg, workingDirArg, nil)
	// User extra args go after `exec`, before Jean's flags.
	if args, err = proc.InsertExtraArgs(rt, model.BackendCodex, args, 1); err != nil {
		return "", err
	}
	cmd := platform.ResolvedCLICommand(cliPath, req.WorkingDir, args...)
	cmd.Stdin = strings.NewReader(req.Prompt)

	start := time.Now()
	// Its own process group, so a timeout also kills the MCP servers Codex
	// spawned; output is drained while waiting so a full pipe cannot stall it.
	out, err := platform.OutputWithTimeout(cmd, oneShotTimeout)
	if err != nil {
		return "", fmt.Errorf("Failed to spawn Codex CLI: %v", err)
	}
	if out.TimedOut {
		return "", fmt.Errorf("Codex CLI timed out after %ds. This often happens when an MCP server is stuck connecting. Check your Codex MCP server configuration.", int(oneShotTimeout.Seconds()))
	}
	status := exitStatusText(cmd)
	log.Printf("Codex CLI one-shot completed in %.1fs, exit: %s", time.Since(start).Seconds(), status)

	stdout := strings.ToValidUTF8(string(out.Stdout), "�")
	if !cmd.ProcessState.Success() {
		stderr := strings.ToValidUTF8(string(out.Stderr), "�")
		log.Printf("Codex CLI one-shot failed (exit %s): stderr=%s, stdout=%s", status, strings.TrimSpace(stderr), strings.TrimSpace(stdout))
		return "", errors.New(oneShotFailureMessage(status, oneShotFailureDetail(stderr, stdout)))
	}
	return extractStructuredOutput(stdout)
}

// exitStatusText is Rust's ExitStatus Display ("exit status: 1").
func exitStatusText(cmd *exec.Cmd) string {
	state := cmd.ProcessState
	if state == nil {
		return "unknown"
	}
	if code := state.ExitCode(); code >= 0 {
		return fmt.Sprintf("exit status: %d", code)
	}
	return state.String()
}

// oneShotFailureMessage is the user-facing error of a failed one-shot.
func oneShotFailureMessage(status, detail string) string {
	if strings.Contains(detail, "AuthRequired") || strings.Contains(detail, "invalid_token") {
		return "Codex CLI failed: an MCP server requires authentication. Check your Codex MCP server configuration."
	}
	trimmed := strings.TrimSpace(detail)
	switch {
	case len(trimmed) > 200:
		// The first 200 characters (Rust char_indices().nth(200)).
		end, chars := len(trimmed), 0
		for i := range trimmed {
			if chars == 200 {
				end = i
				break
			}
			chars++
		}
		return fmt.Sprintf("Codex CLI failed (exit %s): %s…", status, trimmed[:end])
	case trimmed == "":
		return fmt.Sprintf("Codex CLI failed (exit %s)", status)
	}
	return fmt.Sprintf("Codex CLI failed (exit %s): %s", status, trimmed)
}

// oneShotFailureDetail is stderr, else the error of the last turn.failed
// line on stdout. Rust: one_shot_failure_detail.
func oneShotFailureDetail(stderr, stdout string) string {
	if trimmed := strings.TrimSpace(stderr); trimmed != "" {
		return trimmed
	}
	lines := strings.Split(stdout, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		event, err := jv.Decode([]byte(strings.TrimSuffix(lines[i], "\r")))
		if err != nil || jv.StrOr(event, "type", "") != "turn.failed" {
			continue
		}
		if message, ok := transcript.ErrorMessage(event); ok {
			return message
		}
	}
	return ""
}

// buildOneShotArgs is the `codex exec` command line. Rust:
// build_one_shot_codex_args.
func buildOneShotArgs(actualModel string, isFast bool, schemaFile, workingDir string, provider *preferences.CodexProviderProfile) []string {
	args := []string{
		"exec", "--json",
		"--model", actualModel,
		"--sandbox", "workspace-write",
		"--output-schema", schemaFile,
		"-c", fmt.Sprintf("model_verbosity=%q", backend.CodexOneShotModelVerbosity),
	}
	if isFast {
		args = append(args, "-c", `service_tier="fast"`)
	}
	if provider != nil {
		if providerID := strings.TrimSpace(provider.ProviderID); providerID != "" {
			displayName := strings.TrimSpace(provider.Name)
			if displayName == "" {
				displayName = providerID
			}
			args = append(args,
				"-c", fmt.Sprintf(`model_provider="%s"`, providerID),
				"-c", fmt.Sprintf(`model_providers.%s.name="%s"`, providerID, displayName),
				"-c", fmt.Sprintf(`model_providers.%s.base_url="%s"`, providerID, strings.TrimSpace(provider.BaseURL)))
			if envKey := strings.TrimSpace(provider.EnvKey); envKey != "" {
				args = append(args, "-c", fmt.Sprintf(`model_providers.%s.env_key="%s"`, providerID, envKey))
			}
			if provider.WireAPI != nil {
				if wire := strings.TrimSpace(*provider.WireAPI); wire != "" {
					args = append(args, "-c", fmt.Sprintf(`model_providers.%s.wire_api="%s"`, providerID, wire))
				}
			}
		}
	}
	if workingDir != "" {
		args = append(args, "--cd", workingDir)
	} else {
		// Callers without a repository still need to run.
		args = append(args, "--skip-git-repo-check")
	}
	return append(args, "-")
}

// extractStructuredOutput finds the structured answer in `codex exec
// --json` output: the last JSON agent_message text, or a turn.completed
// output. Rust: extract_codex_structured_output.
func extractStructuredOutput(output string) (string, error) {
	structured, found := "", false
	isJSON := func(text string) bool {
		_, err := jv.Decode([]byte(text))
		return err == nil
	}
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parsed, err := jv.Decode([]byte(line))
		if err != nil {
			continue
		}
		switch jv.StrOr(parsed, "type", "") {
		case "item.completed":
			item := jv.Get(parsed, "item")
			if jv.StrOr(item, "type", "") != "agent_message" {
				continue
			}
			if text, ok := transcript.AgentMessageText(item); ok && isJSON(text) {
				structured, found = text, true
			}
		case "turn.completed":
			if !jv.Has(parsed, "output") {
				continue
			}
			value := jv.Get(parsed, "output")
			if text, ok := transcript.TurnOutputText(value); ok {
				if isJSON(text) {
					structured, found = text, true
				}
			} else if value != nil {
				structured, found = jv.Marshal(value), true
			}
		}
	}
	if !found {
		return "", errors.New("No structured output found in Codex response")
	}
	return structured, nil
}
