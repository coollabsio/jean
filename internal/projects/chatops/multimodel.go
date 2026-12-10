package chatops

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/preferences"
	"github.com/coollabsio/jean/internal/projects"
)

// start_prompt_on_models: one prompt, one new
// worktree per backend/model. The worktrees are created up front so every
// client shows them at once; projects.SendPromptToNewWorktree (installed by
// the chat queue) then waits for each one, prepares its session and queues
// the prompt in a background goroutine that outlives the request.

func init() {
	core.CommandRequired("start_prompt_on_models", []string{"project_id", "prompt", "targets"}, cwStartPromptOnModelsCmd)
}

type cwPromptOnModelsArgs struct {
	ProjectID     string          `json:"projectId"`
	Prompt        string          `json:"prompt"`
	Targets       json.RawMessage `json:"targets"`
	ExecutionMode *string         `json:"executionMode"`
	BaseBranch    *string         `json:"baseBranch"` // optional; blank = project default
	// Optional files saved on this server, queued with the prompt.
	PendingImages    []json.RawMessage `json:"pendingImages"`
	PendingFiles     []json.RawMessage `json:"pendingFiles"`
	PendingTextFiles []json.RawMessage `json:"pendingTextFiles"`
}

func cwStartPromptOnModelsCmd(_ context.Context, rt *core.Runtime, a cwPromptOnModelsArgs) (projects.PromptOnModelsResult, error) {
	targets, err := cwParsePromptTargets(a.Targets)
	if err != nil {
		return projects.PromptOnModelsResult{}, err
	}
	if err := projects.ValidatePromptOnModels(a.Prompt, targets, a.ExecutionMode); err != nil {
		return projects.PromptOnModelsResult{}, err
	}
	prefs, err := preferences.Load(rt)
	if err != nil {
		return projects.PromptOnModelsResult{}, err
	}
	mode := projects.PromptExecutionMode(a.ExecutionMode, prefs.DefaultExecutionMode)

	var baseBranch *string
	if a.BaseBranch != nil && strings.TrimSpace(*a.BaseBranch) != "" {
		baseBranch = core.Ptr(strings.TrimSpace(*a.BaseBranch))
	}

	attachments := projects.PromptAttachments{Images: a.PendingImages, Files: a.PendingFiles, TextFiles: a.PendingTextFiles}
	ids := make([]string, 0, len(targets))
	for _, target := range targets {
		worktree, err := cwCreateWorktree(rt, cwCreateArgs{ProjectID: a.ProjectID, BaseBranch: baseBranch, AutoOpenInJean: core.Ptr(false)})
		if err != nil {
			return projects.PromptOnModelsResult{}, err
		}
		ids = append(ids, worktree.ID)
		go cwSendPrompt(rt, worktree.ID, a.Prompt, attachments, target, mode, prefs.ThinkingLevel)
	}
	return projects.PromptOnModelsResult{WorktreeIDs: ids}, nil
}

// cwParsePromptTargets decodes the targets: backend and model are required
// in every target.
func cwParsePromptTargets(raw json.RawMessage) ([]projects.PromptModelTarget, error) {
	var fields []map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, fmt.Errorf("Invalid field 'targets': %v", err)
	}
	for _, f := range fields {
		for _, key := range []string{"backend", "model"} {
			if _, ok := f[key]; !ok {
				return nil, fmt.Errorf("Invalid field 'targets': missing field `%s`", key)
			}
		}
	}
	var targets []projects.PromptModelTarget
	if err := json.Unmarshal(raw, &targets); err != nil {
		return nil, fmt.Errorf("Invalid field 'targets': %v", err)
	}
	return targets, nil
}

// cwSendPrompt runs the SendPromptToNewWorktree hook for one target and logs
// the outcome; the caller has already returned.
func cwSendPrompt(rt *core.Runtime, worktreeID, prompt string, attachments projects.PromptAttachments, target projects.PromptModelTarget, mode, thinkingLevel string) {
	label := target.Backend + ":" + target.Model
	defer func() {
		if r := recover(); r != nil {
			log.Printf("Prompt multiple models: worktree %s (%s) failed: %v", worktreeID, label, r)
		}
	}()
	send := projects.SendPromptToNewWorktree
	if send == nil {
		log.Printf("Prompt multiple models: worktree %s (%s) skipped: no chat queue installed", worktreeID, label)
		return
	}
	if err := send(context.Background(), rt, worktreeID, prompt, attachments, target, mode, thinkingLevel); err != nil {
		log.Printf("Prompt multiple models: worktree %s (%s) failed: %v", worktreeID, label, err)
		return
	}
	log.Printf("Prompt multiple models: queued prompt in worktree %s (%s)", worktreeID, label)
}
