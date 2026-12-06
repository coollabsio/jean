package aiops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/proc"
	"github.com/coollabsio/jean/internal/cli/codex"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// The Codex review runs `codex exec` itself instead of the Codex one-shot:
// it needs the read-only sandbox and the repository as working directory.
// Rust: execute_codex_review.

// buildCodexReviewArgs is build_codex_review_args.
func buildCodexReviewArgs(actualModel string, fast bool, schemaFile, workingDir string) []string {
	args := []string{
		"exec", "--json", "--model", actualModel, "--sandbox", "read-only",
		"--output-schema", schemaFile,
		"-c", fmt.Sprintf("model_verbosity=%q", backend.CodexOneShotModelVerbosity),
	}
	if fast {
		args = append(args, "-c", `service_tier="fast"`)
	}
	if workingDir != "" {
		args = append(args, "--cd", workingDir)
	} else {
		args = append(args, "--skip-git-repo-check")
	}
	return append(args, "-")
}

// commandWithContext rebuilds cmd as an exec.CommandContext so cancelling
// ctx kills the process (Rust kills the registered PID).
func commandWithContext(ctx context.Context, cmd *exec.Cmd) *exec.Cmd {
	c := exec.CommandContext(ctx, cmd.Path, cmd.Args[1:]...)
	c.Dir, c.Env, c.SysProcAttr = cmd.Dir, cmd.Env, cmd.SysProcAttr
	// The kill reaches only the CLI: a child that holds its output pipes
	// must not block the cancel.
	c.WaitDelay = time.Second
	return c
}

// executeCodexReview runs the review prompt through `codex exec` with the
// review schema and returns the structured JSON.
func executeCodexReview(ctx context.Context, rt *core.Runtime, prompt, modelName, workingDir string) (string, error) {
	cliPath := codex.ResolveBinary(rt)
	if !platform.ResolvedCLIExists(cliPath) {
		return "", errors.New("Codex CLI not installed")
	}
	// Rust names the file by process id only; a per-run name keeps two
	// parallel reviews from sharing (and deleting) one schema file.
	schemaFile := filepath.Join(os.TempDir(), fmt.Sprintf("jean-codex-review-schema-%d-%s.json", os.Getpid(), core.NewUUID()))
	if err := os.WriteFile(schemaFile, []byte(reviewSchema), 0o644); err != nil {
		return "", fmt.Errorf("Failed to write schema file: %v", err)
	}
	defer os.Remove(schemaFile)

	actualModel, fast := backend.SplitFastCodexModel(modelName)
	log.Printf("Executing Codex review CLI: model=%s, fast=%t, working_dir=%q", actualModel, fast, workingDir)
	// The user's extra args go after `exec`, before Jean's flags.
	args, err := proc.InsertExtraArgs(rt, model.BackendCodex, buildCodexReviewArgs(actualModel, fast, schemaFile, workingDir), 1)
	if err != nil {
		return "", err
	}
	r, err := runProcess(commandWithContext(ctx, platform.CLICommand(cliPath, workingDir, args...)), prompt)
	if ctx.Err() != nil {
		return "", errReviewCancelled
	}
	if err != nil {
		return "", fmt.Errorf("Failed to spawn Codex CLI: %v", err)
	}
	if !r.ok {
		return "", fmt.Errorf("Codex CLI failed (%s): stderr=%s, stdout=%s", r.status, strings.TrimSpace(r.stderr), strings.TrimSpace(r.stdout))
	}
	return extractCodexReviewStructuredOutput(r.stdout)
}

// extractCodexReviewStructuredOutput finds the JSON answer in `codex exec
// --json` events: an output_text block that is JSON, a turn.completed
// output, else the last agent message when it is JSON.
func extractCodexReviewStructuredOutput(output string) (string, error) {
	var lastAgentMessage *string
	for _, line := range rustLines(output) {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var event struct {
			Type string          `json:"type"`
			Item json.RawMessage `json:"item"`
			// Output distinguishes absent from null.
			Output *json.RawMessage `json:"output"`
		}
		if json.Unmarshal([]byte(line), &event) != nil {
			continue
		}
		switch event.Type {
		case "item.completed":
			var item struct {
				Type    string `json:"type"`
				Text    any    `json:"text"`
				Content []struct {
					Type string `json:"type"`
					Text any    `json:"text"`
				} `json:"content"`
			}
			if len(event.Item) == 0 || json.Unmarshal(event.Item, &item) != nil || item.Type != "agent_message" {
				continue
			}
			if text, ok := item.Text.(string); ok {
				lastAgentMessage = &text
			}
			for _, block := range item.Content {
				text, ok := block.Text.(string)
				if !ok {
					continue
				}
				switch block.Type {
				case "text":
					lastAgentMessage = &text
				case "output_text":
					if json.Valid([]byte(text)) {
						return text, nil
					}
				}
			}
		case "turn.completed":
			if event.Output != nil && string(*event.Output) != "null" {
				compact, err := model.RawValue(*event.Output)
				if err == nil {
					return string(compact), nil
				}
				return string(*event.Output), nil
			}
		}
	}
	if lastAgentMessage != nil && json.Valid([]byte(*lastAgentMessage)) {
		return *lastAgentMessage, nil
	}
	return "", errors.New("No structured output found in Codex response")
}
