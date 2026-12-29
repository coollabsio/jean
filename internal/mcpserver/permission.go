package mcpserver

import (
	"encoding/json"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/chat/store"
)

func init() {
	registerTools(map[string]toolFunc{ClaudePermissionPromptTool: claudePermissionPrompt})
}

// claudePermissionPrompt answers a Claude CLI --permission-prompt-tool
// request. Jean passes that flag for Supervised runs (ask the user live, until
// the user chooses Full access; the run itself stays supervised) and
// for YOLO runs with Chrome enabled (Claude in Chrome asks for per-site
// approval even in bypassPermissions mode, so YOLO approves everything).
// The blocking tools Jean answers through its own UI (it stops the run when
// they appear) always keep the default headless denial. A caller that is
// not a session with a live run is denied.
func claudePermissionPrompt(c *call) (any, error) {
	toolName, _ := c.args.str("tool_name")
	if isBlockingPermissionTool(toolName) {
		return claudePermissionDecision(c.args, false), nil
	}
	approved := false
	if mode, worktreeID, ok := activeRun(c, c.source); ok {
		if mode != nil && *mode == "supervised" && !registry.IsYoloAutoApprove(c.source) {
			toolUseID, _ := c.args.str("tool_use_id")
			input := json.RawMessage("{}")
			if v, present := c.args["input"]; present {
				if raw, err := json.Marshal(v); err == nil {
					input = raw
				}
			}
			asker, err := backend.Capability[backend.PermissionAsker](model.BackendClaude)
			approved = err == nil && asker.AskPermission(c.ctx, c.rt, c.source, worktreeID, toolName, toolUseID, input)
		} else {
			approved = true
		}
	}
	return claudePermissionDecision(c.args, approved), nil
}

// activeRun is the execution mode and worktree of the session's newest
// running or resumable run.
func activeRun(c *call, sessionID string) (mode *string, worktreeID string, ok bool) {
	metadata, err := store.LoadMetadata(c.rt, sessionID)
	if err != nil || metadata == nil {
		return nil, "", false
	}
	for i := len(metadata.Runs) - 1; i >= 0; i-- {
		run := metadata.Runs[i]
		if run.Status == model.RunRunning || run.Status == model.RunResumable {
			return run.ExecutionMode, metadata.WorktreeID, true
		}
	}
	return nil, "", false
}

func isBlockingPermissionTool(toolName string) bool {
	return toolName == "AskUserQuestion" || toolName == "ExitPlanMode"
}

// claudePermissionDecision is the permission prompt response:
// https://docs.anthropic.com/en/docs/claude-code/sdk
func claudePermissionDecision(a args, approved bool) map[string]any {
	toolName, _ := a.str("tool_name")
	if approved && !isBlockingPermissionTool(toolName) {
		input, ok := a["input"]
		if !ok {
			input = map[string]any{}
		}
		return map[string]any{"behavior": "allow", "updatedInput": input}
	}
	return map[string]any{
		"behavior": "deny",
		"message":  "Permission to use " + toolName + " was not granted.",
	}
}
