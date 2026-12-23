package projects

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/coollabsio/jean/internal/core"
)

// Data for "Prompt multiple models" (one prompt, one new worktree per
// backend/model). start_prompt_on_models itself is in
// internal/projects/chatops: it needs create_worktree and the chat session
// pipeline.

const (
	MinPromptTargets = 1
	MaxPromptTargets = 6
)

// PromptModelTarget is one backend/model to run the prompt on.
type PromptModelTarget struct {
	Backend     string  `json:"backend"`
	Model       string  `json:"model"`
	Provider    *string `json:"provider"`
	EffortLevel *string `json:"effortLevel"`
	// ThinkingLevel overrides the default thinking level for this target.
	ThinkingLevel *string `json:"thinkingLevel"`
}

// PromptOnModelsResult lists the worktrees created, one per target.
type PromptOnModelsResult struct {
	WorktreeIDs []string `json:"worktreeIds"`
}

// PromptAttachments are files the client saved on this server before the
// prompt: the frontend's pending images, files and text files, as JSON
// objects. They are queued with the prompt unchanged.
type PromptAttachments struct {
	Images    []json.RawMessage `json:"pendingImages"`
	Files     []json.RawMessage `json:"pendingFiles"`
	TextFiles []json.RawMessage `json:"pendingTextFiles"`
}

// SendPromptToNewWorktree is installed by the chat package. For one target it
// waits for the worktree, opens or creates its session, applies the target's
// backend, model, provider, effort and executionMode, and enqueues prompt.
// start_prompt_on_models runs it in the background for each created worktree.
var SendPromptToNewWorktree func(ctx context.Context, rt *core.Runtime, worktreeID, prompt string, attachments PromptAttachments, target PromptModelTarget, executionMode, thinkingLevel string) error

// ValidatePromptOnModels checks the prompt, the target count, duplicate
// backend/model pairs and the execution mode.
func ValidatePromptOnModels(prompt string, targets []PromptModelTarget, executionMode *string) error {
	if strings.TrimSpace(prompt) == "" {
		return fmt.Errorf("Prompt is empty")
	}
	if len(targets) < MinPromptTargets || len(targets) > MaxPromptTargets {
		return fmt.Errorf("Pick between %d and %d models (got %d)", MinPromptTargets, MaxPromptTargets, len(targets))
	}
	seen := map[[2]string]bool{}
	for _, t := range targets {
		key := [2]string{t.Backend, t.Model}
		if seen[key] {
			return fmt.Errorf("Duplicate model: %s:%s", t.Backend, t.Model)
		}
		seen[key] = true
	}
	if executionMode != nil && !mmIsExecutionMode(*executionMode) {
		return fmt.Errorf("Invalid execution mode: %s", *executionMode)
	}
	return nil
}

// PromptExecutionMode is the requested mode, else the preferences default
// when it is valid, else "build".
func PromptExecutionMode(requested *string, defaultExecutionMode string) string {
	if requested != nil {
		return *requested
	}
	if mmIsExecutionMode(defaultExecutionMode) {
		return defaultExecutionMode
	}
	return "build"
}

func mmIsExecutionMode(mode string) bool {
	return mode == "supervised" || mode == "plan" || mode == "build" || mode == "yolo"
}
