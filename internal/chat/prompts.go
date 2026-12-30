package chat

import (
	"github.com/coollabsio/jean/internal/platform"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/coollabsio/jean/internal/chat/model"
	clicl "github.com/coollabsio/jean/internal/cli/claude"
	clicx "github.com/coollabsio/jean/internal/cli/codex"
	"github.com/coollabsio/jean/internal/cli/gh"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/preferences"
	"github.com/coollabsio/jean/internal/projects"
)

// System prompt assembly: each backend's system prompt becomes
// TurnRequest.SystemPrompt.

// promptRequest is what the per-backend assembly needs from a send.
type promptRequest struct {
	SessionID  string
	WorktreeID string
	Backend    model.Backend
	// ExecutionMode is "" for none (treated as build).
	ExecutionMode string
	AILanguage    string
	// ParallelPrompt is the sub-agent fan-out prompt; nil means fan-out off.
	ParallelPrompt *string
	IncludeRecap   bool
	// ProposeParallel: the recap can offer open work as parallel sub-sessions.
	ProposeParallel bool
	// DevinLocal: Devin runs on this machine and can read linked projects.
	DevinLocal bool
}

// assembleSystemPrompt returns the complete system prompt of one turn; ""
// means none.
func assembleSystemPrompt(rt *core.Runtime, req promptRequest) string {
	switch req.Backend {
	case model.BackendClaude:
		return claudeSystemPrompt(rt, req)
	case model.BackendCodex:
		return codexSystemPrompt(rt, req)
	case model.BackendOpencode:
		return opencodeSystemPrompt(rt, req)
	case model.BackendCommandcode:
		return terminalContextContent(rt, req.SessionID, req.WorktreeID, req.IncludeRecap)
	case model.BackendPi:
		if prefs, err := preferences.Read(rt); err == nil && prefs.PiAgentOwnsPolicy {
			return ""
		}
		return strings.Join(standardPromptParts(rt, req), "\n\n")
	case model.BackendGrok:
		parts := standardPromptParts(rt, req)
		if loaded := loadedContextContent(rt, req.SessionID, req.WorktreeID); loaded != "" {
			parts = append(parts, loaded)
		}
		return strings.Join(parts, "\n\n")
	case model.BackendDevin:
		parts := []string{}
		for _, part := range []string{kimiSystemPrompt(rt, req, req.DevinLocal), loadedContextContent(rt, req.SessionID, req.WorktreeID)} {
			if part != "" {
				parts = append(parts, part)
			}
		}
		return strings.Join(parts, "\n\n")
	case model.BackendKiro, model.BackendCopilot:
		parts := []string{}
		for _, part := range []string{kimiSystemPrompt(rt, req, true), loadedContextContent(rt, req.SessionID, req.WorktreeID)} {
			if part != "" {
				parts = append(parts, part)
			}
		}
		return strings.Join(parts, "\n\n")
	case model.BackendKimi, model.BackendAntigravity, model.BackendMuse:
		return kimiSystemPrompt(rt, req, true)
	}
	// Cursor.
	return strings.Join(standardPromptParts(rt, req), "\n\n")
}

// standardPromptParts is the prompt of the OpenCode, Cursor, Pi and Grok
// arms: language, sub-agent policy and global prompt, project prompt and
// linked projects, gh hints, embedded CLI paths, recap.
func standardPromptParts(rt *core.Runtime, req promptRequest) []string {
	var parts []string
	appendLanguage(&parts, req.AILanguage)
	prefs := readPreferences(rt)
	appendSubagentPolicyBeforeGlobal(&parts, req.ParallelPrompt, sessionGlobalSystemPrompt(rt, req.WorktreeID, prefs))
	appendProjectPrompts(rt, &parts, req.WorktreeID, linkedLong, false)
	gh.AppendSystemPrompt(rt, &parts)
	appendEmbeddedCLIPaths(rt, &parts)
	appendRecap(&parts, req)
	return parts
}

// appendRecap adds the recap instructions of a turn that ends with a recap.
func appendRecap(parts *[]string, req promptRequest) {
	if !req.IncludeRecap {
		return
	}
	*parts = append(*parts, recapInstruction)
	if req.ProposeParallel {
		*parts = append(*parts, parallelPlanInstruction)
	}
}

// claudeSystemPrompt is the combined file build_claude_args passes with
// --append-system-prompt-file: the instructions, then every loaded context
// (with a summary of what is loaded).
func claudeSystemPrompt(rt *core.Runtime, req promptRequest) string {
	var parts []string
	appendLanguage(&parts, req.AILanguage)
	// Read preferences.json directly: no file, no global prompt.
	global := ""
	if prefs := readPreferencesFile(rt); prefs != nil {
		global = applyAgentBrowserPreference(serverOrEffectiveGlobalPrompt(rt, req.WorktreeID, prefs), prefs)
	}
	appendSubagentPolicyBeforeGlobal(&parts, req.ParallelPrompt, global)
	if instruction := claudeExecutionModeInstruction(req.ExecutionMode); instruction != "" {
		parts = append(parts, instruction)
	}
	appendProjectPrompts(rt, &parts, req.WorktreeID, linkedLong, false)
	gh.AppendSystemPrompt(rt, &parts)
	appendEmbeddedCLIPaths(rt, &parts)
	appendRecap(&parts, req)

	paths := collectContextPaths(rt, req.SessionID, req.WorktreeID, true)
	if len(paths) == 0 && len(parts) == 0 {
		return ""
	}
	content := instructionsBlock(parts)
	if len(paths) > 0 {
		content += "# Loaded Context\n\nThe following context has been loaded. You should be aware of this when working on this task.\n\n"
		content += claudeContextSummary(paths)
	}
	return content + inlineContexts(paths)
}

// codexSystemPrompt is the Codex developer instructions. It also writes them
// to combined-contexts/{session}-codex-combined.md, as earlier Jean versions
// did, so the files on disk stay the same.
func codexSystemPrompt(rt *core.Runtime, req promptRequest) string {
	var parts []string
	appendLanguage(&parts, req.AILanguage)
	prefs := readPreferencesFile(rt)
	global, ok := projects.ServerSystemPrompt(rt, req.WorktreeID)
	if !ok {
		global = resolveCodexGlobalSystemPrompt(effectiveMagicPrompts(rt, req.WorktreeID, prefs).GlobalSystemPrompt, req.ExecutionMode)
	}
	appendSubagentPolicyBeforeGlobal(&parts, req.ParallelPrompt, applyAgentBrowserPreference(global, prefs))
	appendProjectPrompts(rt, &parts, req.WorktreeID, linkedLong, false)
	gh.AppendSystemPrompt(rt, &parts)
	appendEmbeddedCLIPaths(rt, &parts)
	appendRecap(&parts, req)
	if instruction := codexExecutionModeInstruction(req.ExecutionMode); instruction != "" {
		parts = append(parts, instruction)
	}

	paths := collectContextPaths(rt, req.SessionID, req.WorktreeID, false)
	if len(parts) == 0 && len(paths) == 0 {
		return ""
	}
	content := instructionsBlock(parts)
	if len(paths) > 0 {
		content += "# Loaded Context\n\n" + loadedContextIntro + inlineContexts(paths)
	}
	dir := filepath.Join(rt.DataDir, "combined-contexts")
	_ = os.MkdirAll(dir, 0o755)
	if err := os.WriteFile(filepath.Join(dir, req.SessionID+"-codex-combined.md"), []byte(content), 0o644); err != nil {
		log.Printf("Failed to write Codex instructions file: %v", err)
		return ""
	}
	return content
}

// opencodeSystemPrompt is the standard prompt with the loaded context
// inlined after it.
func opencodeSystemPrompt(rt *core.Runtime, req promptRequest) string {
	prompt := strings.Join(standardPromptParts(rt, req), "\n\n")
	context := inlineContexts(collectContextPaths(rt, req.SessionID, req.WorktreeID, false))
	if context == "" {
		return prompt
	}
	if prompt != "" {
		prompt += contextEntrySeparator
	}
	return prompt + "# Loaded Context\n\n" + loadedContextIntro + context
}

// kimiSystemPrompt is build_kimi_system_prompt (Kimi, Devin, Antigravity,
// Muse): no embedded CLI paths, and linked projects only when the agent can
// read local files.
func kimiSystemPrompt(rt *core.Runtime, req promptRequest, localFilesAvailable bool) string {
	var parts []string
	appendLanguage(&parts, req.AILanguage)
	appendSubagentPolicyBeforeGlobal(&parts, req.ParallelPrompt, sessionGlobalSystemPrompt(rt, req.WorktreeID, readPreferences(rt)))
	style := linkedShort
	if !localFilesAvailable {
		style = linkedNone
	}
	appendProjectPrompts(rt, &parts, req.WorktreeID, style, true)
	gh.AppendSystemPrompt(rt, &parts)
	appendRecap(&parts, req)
	return strings.Join(parts, "\n\n")
}

// terminalContextContent is build_combined_terminal_context_content: the
// instructions and loaded context for a CLI started in a terminal, and the
// Command Code system context. Language and sub-agent policy come from
// preferences, not from a send.
func terminalContextContent(rt *core.Runtime, sessionID, worktreeID string, includeRecap bool) string {
	prefs := readPreferencesFile(rt)
	magic := effectiveMagicPrompts(rt, worktreeID, prefs)
	var parts []string
	if prefs != nil {
		appendLanguage(&parts, prefs.AILanguage)
	}
	// No preferences file and no override: the default fan-out prompt, as
	// chat sends use.
	parallel := resolveStoredParallelExecutionPrompt(magic.ParallelExecution)
	global, ok := projects.ServerSystemPrompt(rt, worktreeID)
	if !ok {
		global = effectiveGlobalSystemPrompt(magic.GlobalSystemPrompt)
	}
	appendSubagentPolicyBeforeGlobal(&parts, parallel, applyAgentBrowserPreference(global, prefs))
	appendProjectPrompts(rt, &parts, worktreeID, linkedLong, true)
	gh.AppendSystemPrompt(rt, &parts)
	appendEmbeddedCLIPaths(rt, &parts)
	if includeRecap {
		parts = append(parts, recapInstruction)
	}
	return instructionsBlock(parts) + loadedContextContent(rt, sessionID, worktreeID)
}

// --- parts ---

func appendLanguage(parts *[]string, language string) {
	if language = strings.TrimSpace(language); language != "" {
		*parts = append(*parts, "Respond to the user in "+language+".")
	}
}

// subagentPolicyText is the fan-out prompt when parallel prompting is on,
// otherwise the explicit stop.
func subagentPolicyText(parallelPrompt *string) string {
	if parallelPrompt != nil {
		if prompt := strings.TrimSpace(*parallelPrompt); prompt != "" {
			return prompt
		}
	}
	return noSubagentInstruction
}

// appendSubagentPolicyBeforeGlobal puts the sub-agent policy first so a
// user-authored global prompt, later in the instructions, has the last word.
func appendSubagentPolicyBeforeGlobal(parts *[]string, parallelPrompt *string, global string) {
	*parts = append(*parts, subagentPolicyText(parallelPrompt))
	if strings.TrimSpace(global) != "" {
		*parts = append(*parts, global)
	}
}

// linkedStyle is how a backend lists linked projects.
type linkedStyle int

const (
	linkedNone  linkedStyle = iota
	linkedLong              // "Check the following directories ... (e.g., CLAUDE.md, AGENTS.md, docs/)"
	linkedShort             // build_kimi_system_prompt's shorter text
)

// appendProjectPrompts adds the project's custom system prompt and the
// directories of its linked projects. trimPaths lists the trimmed path (Kimi
// and the terminal context); the send arms list it as stored.
func appendProjectPrompts(rt *core.Runtime, parts *[]string, worktreeID string, style linkedStyle, trimPaths bool) {
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		return
	}
	project := data.ProjectForWorktree(worktreeID)
	if project == nil {
		return
	}
	if project.CustomSystemPrompt != nil {
		if prompt := strings.TrimSpace(*project.CustomSystemPrompt); prompt != "" {
			*parts = append(*parts, prompt)
		}
	}
	var lines []string
	for _, id := range project.LinkedProjectIDs {
		linked := data.FindProject(id)
		if linked == nil || strings.TrimSpace(linked.Path) == "" {
			continue
		}
		path := linked.Path
		if trimPaths {
			path = strings.TrimSpace(path)
		}
		lines = append(lines, "- "+path)
	}
	if len(lines) == 0 {
		return
	}
	switch style {
	case linkedLong:
		*parts = append(*parts, "This project is linked to other projects for cross-project context. "+
			"Check the following directories for additional instructions and documentation "+
			"(e.g., CLAUDE.md, AGENTS.md, docs/):\n"+strings.Join(lines, "\n"))
	case linkedShort:
		*parts = append(*parts, "This project is linked to other projects for cross-project context. "+
			"Check these directories for instructions and documentation:\n"+strings.Join(lines, "\n"))
	}
}

// appendEmbeddedCLIPaths names the Jean-managed Claude and Codex binaries, so
// the agent never runs a bare `claude` or `codex`.
func appendEmbeddedCLIPaths(rt *core.Runtime, parts *[]string) {
	var lines []string
	for _, cli := range []struct{ name, path string }{
		{"claude", clicl.BinaryPath(rt)},
		{"codex", clicx.BinaryPath(rt)},
	} {
		if platform.Exists(cli.path) {
			lines = append(lines, "- `"+cli.name+"`: "+cli.path)
		}
	}
	if len(lines) > 0 {
		*parts = append(*parts, "Run these CLIs only with the full path of the embedded binary, never the bare name:\n"+strings.Join(lines, "\n"))
	}
}

// --- global prompt ---

// effectiveGlobalSystemPrompt: an unset or empty stored prompt uses the
// built-in one. preferences.Read already dropped legacy built-in prompts.
func effectiveGlobalSystemPrompt(stored *string) string {
	if stored != nil {
		if prompt := strings.TrimSpace(*stored); prompt != "" {
			return prompt
		}
	}
	return preferences.DefaultGlobalSystemPrompt
}

// serverOrEffectiveGlobalPrompt: server projects replace the global prompt
// with the server prompt.
func serverOrEffectiveGlobalPrompt(rt *core.Runtime, worktreeID string, prefs *preferences.AppPreferences) string {
	if prompt, ok := projects.ServerSystemPrompt(rt, worktreeID); ok {
		return prompt
	}
	return effectiveGlobalSystemPrompt(effectiveMagicPrompts(rt, worktreeID, prefs).GlobalSystemPrompt)
}

// effectiveMagicPrompts is the magic prompts with the worktree's project
// and jean.json overrides; nil prefs stands for the defaults.
func effectiveMagicPrompts(rt *core.Runtime, worktreeID string, prefs *preferences.AppPreferences) preferences.MagicPrompts {
	return projects.EffectiveMagicFor(rt, prefs, worktreeID, "").MagicPrompts
}

// sessionGlobalSystemPrompt is resolve_session_global_system_prompt.
func sessionGlobalSystemPrompt(rt *core.Runtime, worktreeID string, prefs *preferences.AppPreferences) string {
	return applyAgentBrowserPreference(serverOrEffectiveGlobalPrompt(rt, worktreeID, prefs), prefs)
}

// applyAgentBrowserPreference adds the MCP and screenshot rules when Agent Browser is
// on, and otherwise drops every line that mentions it, so agents are not told
// to use a tool that is not there.
func applyAgentBrowserPreference(prompt string, prefs *preferences.AppPreferences) string {
	if prefs != nil && prefs.AgentBrowserEnabled {
		return prompt + "\n" + agentBrowserRules
	}
	var kept []string
	for _, line := range splitLines(prompt) {
		lower := strings.ToLower(line)
		if !strings.Contains(lower, "agent browser") && !strings.Contains(lower, "agent-browser") {
			kept = append(kept, line)
		}
	}
	return strings.Join(kept, "\n")
}

// splitLines splits on \n, drops a trailing \r, and keeps no final empty
// line.
func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	lines := strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	for i, line := range lines {
		lines[i] = strings.TrimSuffix(line, "\r")
	}
	return lines
}

// resolveStoredParallelExecutionPrompt: unset uses the default (fan-out on),
// empty text means the user cleared it (fan-out off), and a stored copy of
// the legacy built-in prompt becomes the current default.
func resolveStoredParallelExecutionPrompt(stored *string) *string {
	if stored == nil {
		return core.Ptr(preferences.DefaultParallelExecutionPrompt())
	}
	if prompt := strings.TrimSpace(*stored); prompt != "" {
		return upgradeLegacyParallelExecutionPrompt(&prompt)
	}
	return nil
}

// upgradeLegacyParallelExecutionPrompt replaces the built-in prompt from
// before the sub-agent section was added with the current default.
func upgradeLegacyParallelExecutionPrompt(prompt *string) *string {
	if prompt == nil {
		return nil
	}
	// The default is the sub-agent section, a blank line, then the legacy
	// prompt; the section itself has no blank line.
	current := preferences.DefaultParallelExecutionPrompt()
	if _, legacy, ok := strings.Cut(current, "\n\n"); ok && strings.TrimSpace(*prompt) == strings.TrimSpace(legacy) {
		return &current
	}
	return prompt
}

// --- execution modes ---

// claudeExecutionModeInstruction: build-like modes and yolo tell Claude to
// implement now; plan gets none.
func claudeExecutionModeInstruction(mode string) string {
	switch orBuild(mode) {
	case "build", "auto", "supervised":
		return claudeBuildModeInstruction
	case "yolo":
		return claudeYoloModeInstruction
	}
	return ""
}

func codexExecutionModeInstruction(mode string) string {
	switch orBuild(mode) {
	case "build", "supervised", "auto":
		return codexBuildModeInstruction
	case "yolo":
		return codexYoloModeInstruction
	}
	return ""
}

func codexDefaultGlobalSystemPrompt(mode string) string {
	switch orBuild(mode) {
	case "build", "yolo", "supervised", "auto":
		return codexDefaultNotPlanModePrompt
	}
	return codexDefaultPlanModePrompt
}

// isCodexDefaultGlobalSystemPrompt: an empty prompt, the built-in global
// prompt, or a built-in Codex block counts as "use the Codex default".
func isCodexDefaultGlobalSystemPrompt(prompt string) bool {
	trimmed := strings.TrimSpace(prompt)
	return trimmed == "" ||
		trimmed == strings.TrimSpace(preferences.DefaultGlobalSystemPrompt) ||
		trimmed == strings.TrimSpace(codexDefaultPlanModePrompt) ||
		trimmed == strings.TrimSpace(codexDefaultNotPlanModePrompt) ||
		trimmed == strings.TrimSpace(legacyCodexDefaultNotPlanModePrompt) ||
		(strings.Contains(trimmed, "### 1. Plan Mode Default") &&
			strings.Contains(trimmed, "Every Codex plan-mode response") &&
			strings.Contains(trimmed, "Jean Worktree Policy"))
}

// resolveCodexGlobalSystemPrompt keeps a custom global prompt; a default one
// becomes the global default plus the Codex block for the mode.
func resolveCodexGlobalSystemPrompt(stored *string, mode string) string {
	if stored != nil && !isCodexDefaultGlobalSystemPrompt(*stored) {
		return strings.TrimSpace(*stored)
	}
	return preferences.DefaultGlobalSystemPrompt + "\n\n" + codexDefaultGlobalSystemPrompt(mode)
}

func orBuild(mode string) string {
	if mode == "" {
		return "build"
	}
	return mode
}

// --- preferences ---

// readPreferences is load_preferences_sync: defaults when there is no file,
// nil when the file cannot be read.
func readPreferences(rt *core.Runtime) *preferences.AppPreferences {
	prefs, err := preferences.Read(rt)
	if err != nil {
		return nil
	}
	return &prefs
}

// readPreferencesFile reads preferences.json raw: nil when there is no file
// or it cannot be read.
func readPreferencesFile(rt *core.Runtime) *preferences.AppPreferences {
	if !platform.Exists(filepath.Join(rt.DataDir, "preferences.json")) {
		return nil
	}
	return readPreferences(rt)
}
