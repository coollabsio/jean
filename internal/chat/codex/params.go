package codex

import (
	"context"
	"errors"
	"log"
	"strings"

	"github.com/coollabsio/jean/internal/agentbrowser"
	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/codex/internal/jv"
	"github.com/coollabsio/jean/internal/chat/codex/server"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/jeanmcp"
	"github.com/coollabsio/jean/internal/preferences"
)

// defaultModelVerbosity is the Codex chat model_verbosity: medium matches
// interactive Codex better than low, which suppresses mid-turn text.
const defaultModelVerbosity = "medium"

// defaultMaxAgentThreads caps concurrent Codex subagent threads when the
// codex_max_agent_threads preference is unset.
const defaultMaxAgentThreads = 3

// normalizeModelVerbosity maps a preference to a valid model_verbosity.
func normalizeModelVerbosity(value string) string {
	switch strings.TrimSpace(value) {
	case "low", "high", "medium":
		return strings.TrimSpace(value)
	}
	return defaultModelVerbosity
}

// resolveModelVerbosity reads default_codex_model_verbosity (default medium).
func resolveModelVerbosity(rt *core.Runtime) string {
	prefs, err := preferences.Read(rt)
	if err != nil {
		return defaultModelVerbosity
	}
	return normalizeModelVerbosity(prefs.DefaultCodexModelVerbosity)
}

// orBuild is mode, or "build" when mode is "".
func orBuild(mode string) string {
	if mode == "" {
		return "build"
	}
	return mode
}

// resolveInheritedModelFromCatalog checks an inherited default against the
// account's model/list catalog: the preferred model when listed, else the
// catalog default, else its first visible model, else preferred. nil means
// no model.
func resolveInheritedModelFromCatalog(preferred *string, request func(method string, params any) (any, error)) (*string, error) {
	preferredBase := ""
	if preferred != nil {
		preferredBase, _ = backend.SplitFastCodexModel(*preferred)
	}
	var cursor any // nil: first page
	var first, def *string
	seen := map[string]bool{}
	for {
		response, err := request("model/list", map[string]any{"includeHidden": false, "cursor": cursor})
		if err != nil {
			return nil, err
		}
		models, ok := jv.AsArr(jv.Get(response, "data"))
		if !ok {
			return nil, errors.New("Codex model/list returned no model data")
		}
		for _, entry := range models {
			if hidden, ok := jv.Bool(entry, "hidden"); ok && hidden {
				continue
			}
			m, ok := jv.Str(entry, "model")
			if !ok || m == "" {
				continue
			}
			if preferred != nil && preferredBase == m {
				return preferred, nil
			}
			if first == nil {
				first = &m
			}
			if isDefault, ok := jv.Bool(entry, "isDefault"); ok && isDefault && def == nil {
				def = &m
			}
		}
		next, ok := jv.Str(response, "nextCursor")
		if !ok {
			break
		}
		if seen[next] {
			return nil, errors.New("Codex model/list repeated a pagination cursor")
		}
		seen[next] = true
		cursor = next
	}
	if def != nil {
		return def, nil
	}
	if first != nil {
		return first, nil
	}
	return preferred, nil
}

// resolveInheritedModel is the DefaultModelResolver capability. The catalog
// belongs to the CLI's current account, so custom-provider model ids are
// never checked against it.
func resolveInheritedModel(_ context.Context, rt *core.Runtime, preferred, customProvider *string) *string {
	if customProvider != nil && strings.TrimSpace(*customProvider) != "" {
		return preferred
	}
	if err := server.EnsureRunning(rt); err != nil {
		log.Printf("Could not check inherited Codex model: %v", err)
		return preferred
	}
	resolved, err := resolveInheritedModelFromCatalog(preferred, server.SendRequest)
	server.DecrementUsageCount()
	if err != nil {
		log.Printf("Could not check inherited Codex model: %v", err)
		return preferred
	}
	return resolved
}

// applyProviderToConfig adds a Jean-managed Codex provider profile to a
// thread's config overrides (never to ~/.codex/config.toml).
func applyProviderToConfig(config map[string]any, provider *preferences.CodexProviderProfile) {
	providerID := strings.TrimSpace(provider.ProviderID)
	if providerID == "" {
		return
	}
	name := strings.TrimSpace(provider.Name)
	if name == "" {
		name = providerID
	}
	entry := map[string]any{
		"name":     name,
		"base_url": strings.TrimSpace(provider.BaseURL),
	}
	if envKey := strings.TrimSpace(provider.EnvKey); envKey != "" {
		entry["env_key"] = envKey
	}
	if provider.WireAPI != nil {
		if wire := strings.TrimSpace(*provider.WireAPI); wire != "" {
			entry["wire_api"] = wire
		}
	}
	config["model_provider"] = providerID
	config["model_providers"] = map[string]any{providerID: entry}
}

func granularApprovalPolicy() map[string]any {
	return map[string]any{"granular": map[string]any{
		"mcp_elicitations":    false,
		"sandbox_approval":    true,
		"rules":               true,
		"request_permissions": true,
	}}
}

// buildThreadStartParams is the thread/start (and thread/resume override)
// params. "" means unset for model, executionMode, developerInstructions and
// modelVerbosity.
func buildThreadStartParams(workingDir, model, executionMode string, searchEnabled bool, developerInstructions, modelVerbosity string, provider *preferences.CodexProviderProfile) map[string]any {
	params := map[string]any{
		"cwd":                    workingDir,
		"experimentalRawEvents":  false,
		"persistExtendedHistory": true,
	}
	if model != "" {
		actual, fast := backend.SplitFastCodexModel(model)
		params["model"] = actual
		if fast {
			params["serviceTier"] = "fast"
		}
	}
	params["approvalsReviewer"] = "user"

	// Plan mode is read-only and never asks for permissions. Build mode
	// auto-approves MCP elicitations (mcp_elicitations=false), as Claude
	// Code does; it is a no-op without MCP servers.
	switch orBuild(executionMode) {
	case "build", "auto":
		params["approvalPolicy"] = granularApprovalPolicy()
		params["sandbox"] = "workspace-write"
		if executionMode == "auto" {
			params["approvalsReviewer"] = "auto_review"
			params["approvalPolicy"] = "on-request"
		}
	case "supervised":
		params["approvalPolicy"] = "untrusted"
		params["approvalsReviewer"] = "user"
		params["sandbox"] = "read-only"
	case "yolo":
		params["approvalPolicy"] = "never"
		params["sandbox"] = "danger-full-access"
	default:
		params["approvalPolicy"] = "never"
		params["sandbox"] = "read-only"
	}

	// Jean's context is additive developer guidance; baseInstructions would
	// replace Codex's own prompt.
	if developerInstructions != "" {
		params["developerInstructions"] = developerInstructions
	}

	webSearch := "disabled"
	if searchEnabled {
		webSearch = "live"
	}
	config := map[string]any{
		"model_verbosity": normalizeModelVerbosity(modelVerbosity),
		"web_search":      webSearch,
		// Multi-agent is always on so Codex can run subagents in parallel.
		"features": map[string]any{"multi_agent": true},
		"agents":   map[string]any{"max_threads": defaultMaxAgentThreads},
	}
	if provider != nil {
		applyProviderToConfig(config, provider)
	}
	params["config"] = config
	return params
}

// buildCollaborationModeParams maps the execution mode to Codex's native
// collaboration mode (plan template or default). nil when the model is
// unknown. reasoning_effort must be set here: with collaborationMode, Codex
// ignores turn/start.effort (issue #939).
func buildCollaborationModeParams(executionMode, model, reasoningEffort string) map[string]any {
	if model == "" {
		return nil
	}
	base, _ := backend.SplitFastCodexModel(model)
	mode := "default"
	if orBuild(executionMode) == "plan" {
		mode = "plan"
	}
	var effort any
	if reasoningEffort != "" {
		effort = reasoningEffort
	}
	return map[string]any{
		"mode": mode,
		"settings": map[string]any{
			"model":                  base,
			"developer_instructions": nil, // built-in template for the mode
			"reasoning_effort":       effort,
		},
	}
}

// buildTurnStartParams is the turn/start params. "" means unset for
// executionMode, reasoningEffort and model.
func buildTurnStartParams(threadID, prompt, workingDir, executionMode, reasoningEffort string, addDirs, gitWritableRoots []string, model string) map[string]any {
	params := map[string]any{
		"threadId": threadID,
		"input": []any{map[string]any{
			"type":          "text",
			"text":          prompt,
			"text_elements": []any{},
		}},
	}
	if reasoningEffort != "" {
		params["effort"] = reasoningEffort
	}
	mode := orBuild(executionMode)
	params["approvalsReviewer"] = "user"
	if mode == "auto" {
		params["approvalsReviewer"] = "auto_review"
	}
	// Per-turn policies apply to this and later turns. Build mode gets the
	// worktree, add-dirs and git metadata dirs as writable roots (issue
	// #280). Yolo keeps danger-full-access: a workspaceWrite policy here
	// would re-sandbox it (issue #328).
	switch mode {
	case "yolo":
		params["approvalPolicy"] = "never"
		params["sandboxPolicy"] = map[string]any{"type": "dangerFullAccess"}
	case "build", "auto":
		params["approvalPolicy"] = granularApprovalPolicy()
		if mode == "auto" {
			params["approvalPolicy"] = "on-request"
		}
		roots := []any{workingDir}
		for _, dir := range addDirs {
			roots = append(roots, dir)
		}
		for _, dir := range gitWritableRoots {
			roots = append(roots, dir)
		}
		params["sandboxPolicy"] = map[string]any{
			"type":                "workspaceWrite",
			"writableRoots":       roots,
			"networkAccess":       true,
			"excludeTmpdirEnvVar": false,
			"excludeSlashTmp":     false,
		}
	case "supervised":
		params["approvalPolicy"] = "untrusted"
		params["sandboxPolicy"] = map[string]any{"type": "readOnly", "networkAccess": true}
	default:
		params["approvalPolicy"] = "never"
		params["sandboxPolicy"] = map[string]any{"type": "readOnly", "networkAccess": true}
	}
	if collab := buildCollaborationModeParams(executionMode, model, reasoningEffort); collab != nil {
		params["collaborationMode"] = collab
	}
	params["cwd"] = workingDir
	return params
}

// buildTurnSteerParams is turn/steer with one text input. The server
// rejects it when expectedTurnId is no longer the active turn.
func buildTurnSteerParams(threadID, turnID, text string) map[string]any {
	return buildTurnSteerParamsWithInput(threadID, turnID, []any{map[string]any{
		"type":          "text",
		"text":          text,
		"text_elements": []any{},
	}})
}

func buildTurnSteerParamsWithInput(threadID, turnID string, input []any) map[string]any {
	return map[string]any{"threadId": threadID, "expectedTurnId": turnID, "input": input}
}

// reloadMCPServersBeforeThreadStart refreshes the long-lived server's MCP
// registry so it matches ~/.codex/config.toml as a fresh CLI would.
func reloadMCPServersBeforeThreadStart(request func(method string, params any) (any, error)) error {
	_, err := request("config/mcpServer/reload", nil)
	return err
}

// configObject returns params["config"], replacing a non-object with {}.
func configObject(params map[string]any) map[string]any {
	config, ok := params["config"].(map[string]any)
	if !ok {
		config = map[string]any{}
		params["config"] = config
	}
	return config
}

// applyAgentBrowserSession points the thread's agent-browser and Jean MCP
// servers at this Jean session (per-thread config overrides).
func applyAgentBrowserSession(params map[string]any, sessionID string) {
	if key, value, ok := agentbrowser.CodexSessionConfigOverride(sessionID); ok {
		configObject(params)[key] = value
	}
	// Jean MCP must see the real session (current context, secrets).
	if key, value, ok := jeanmcp.CodexSessionConfigOverride(sessionID); ok {
		configObject(params)[key] = value
	}
}

// applyMaxAgentThreads sets agents.max_threads (Codex has no upper limit);
// 0 keeps the default.
func applyMaxAgentThreads(params map[string]any, threads uint32) {
	if threads == 0 {
		return
	}
	configObject(params)["agents"] = map[string]any{"max_threads": threads}
}

// applyAutoCompactTokenLimit sets model_auto_compact_token_limit; nil or 0
// keeps Codex's own setting.
func applyAutoCompactTokenLimit(params map[string]any, limit *uint64) {
	if limit == nil || *limit == 0 {
		return
	}
	configObject(params)["model_auto_compact_token_limit"] = *limit
}
