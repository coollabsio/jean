package claude

import (
	"encoding/json"
	"fmt"
	"log"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coollabsio/jean/internal/agentbrowser"
	"github.com/coollabsio/jean/internal/appcmds"
	"github.com/coollabsio/jean/internal/chat/mcp"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/proc"
	claudecli "github.com/coollabsio/jean/internal/cli/claude"
	"github.com/coollabsio/jean/internal/cli/gh"
	"github.com/coollabsio/jean/internal/cli/glab"
	"github.com/coollabsio/jean/internal/cli/tea"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/jeanmcp"
	"github.com/coollabsio/jean/internal/mcpauth"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/preferences"
	"github.com/coollabsio/jean/internal/projects"
)

const (
	systemPromptSnapshotFlag = "--system-prompt-snapshot"
	autocompactFlag          = "--autocompact"
	// replayUserMessagesFlag is the CLI flag the host needs to know when a
	// steer was consumed.
	replayUserMessagesFlag = "--replay-user-messages"
	// permissionPromptTool is the Jean MCP tool that answers Claude
	// permission prompts.
	permissionPromptTool = "claude_permission_prompt"
	// LivePromptMCPTimeoutMS is the Claude CLI MCP tool timeout (ms) for runs
	// with live prompts. Some CLI versions default to 60s (or less), which
	// would deny a slow answer.
	LivePromptMCPTimeoutMS = "86400000"
)

// devBuild replaces cfg!(debug_assertions): a dev build gives Claude the
// whole app data dir.
func devBuild() bool { return jeanmcp.CurrentMode() == jeanmcp.ModeDev }

// splitFastModel strips a "-fast" suffix: "opus-fast" is ("opus", true).
func splitFastModel(m string) (string, bool) {
	if base, ok := strings.CutSuffix(m, "-fast"); ok {
		return base, true
	}
	return m, false
}

// implementMode is the execution mode (default "build") for the modes that
// implement (not plan).
func implementMode(mode string) bool {
	switch orBuild(mode) {
	case "build", "yolo", "auto", "supervised":
		return true
	}
	return false
}

func orBuild(mode string) string {
	if mode == "" {
		return "build"
	}
	return mode
}

// disallowedToolsArgs removes both plan tools in implement modes:
// EnterPlanMode would switch the CLI into plan permission with no way out,
// and ExitPlanMode would loop back into plan approval. Jean's Plan mode is the
// way to plan.
func disallowedToolsArgs(mode string) []string {
	if !implementMode(mode) {
		return nil
	}
	return []string{"--disallowedTools", "EnterPlanMode", "--disallowedTools", "ExitPlanMode"}
}

func claudePermissionMode(mode string) string {
	switch orBuild(mode) {
	case "supervised":
		return "default"
	case "build":
		return "acceptEdits"
	case "auto":
		return "auto"
	case "yolo":
		return "bypassPermissions"
	}
	return "plan"
}

// claudeNeedsRootSandboxEnv: Claude Code refuses bypassPermissions as root
// unless the process declares a deliberate sandbox (IS_SANDBOX=1). The user
// opted into YOLO explicitly, so set it for root YOLO runs instead of
// degrading to acceptEdits.
func claudeNeedsRootSandboxEnv(mode string, root bool) bool {
	return root && mode == "yolo"
}

func isRunningAsRoot() bool {
	return runtime.GOOS != "windows" && os.Geteuid() == 0
}

// isValidAutoCompactWindow: "auto", or a token count with an optional k/M
// suffix (the CLI accepts 100k-1M).
func isValidAutoCompactWindow(v string) bool {
	if v == "auto" {
		return true
	}
	digits := v
	if strings.HasSuffix(v, "k") || strings.HasSuffix(v, "M") {
		digits = v[:len(v)-1]
	}
	if digits == "" {
		return false
	}
	for _, c := range digits {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func helpTextMentionsFlag(help, flag string) bool {
	for _, token := range strings.FieldsFunc(help, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\v' || r == '\f'
	}) {
		if token == flag {
			return true
		}
	}
	return false
}

type flagProbeKey struct {
	path    string
	modTime time.Time
	flag    string
}

var (
	flagProbeMu    sync.Mutex
	flagProbeCache = map[flagProbeKey]bool{}
)

// cliSupportsFlag reports whether the Claude CLI at cliPath lists flag in
// --help. Cached per (binary, mtime, flag) so an in-app install re-probes;
// failed probes are not cached.
func cliSupportsFlag(cliPath, flag string) bool {
	var mod time.Time
	if info, err := os.Stat(cliPath); err == nil {
		mod = info.ModTime()
	}
	key := flagProbeKey{cliPath, mod, flag}
	flagProbeMu.Lock()
	supported, ok := flagProbeCache[key]
	flagProbeMu.Unlock()
	if ok {
		return supported
	}
	out, err := platform.CLICommand(cliPath, "", "--help").Output()
	if err != nil {
		return false
	}
	supported = helpTextMentionsFlag(string(out), flag)
	flagProbeMu.Lock()
	flagProbeCache[key] = supported
	flagProbeMu.Unlock()
	return supported
}

// profilePath is the custom profile's settings file when it exists.
func profilePath(name string) (string, bool) {
	if name == "" {
		return "", false
	}
	path, err := appcmds.CLIProfilePath(name)
	if err != nil {
		return "", false
	}
	if _, err := os.Stat(path); err != nil {
		log.Printf("CLI profile file not found for '%s': %s", name, path)
		return "", false
	}
	return path, true
}

// profileSettingsArgs is apply_custom_profile_settings: --settings <profile>.
func profileSettingsArgs(name string) []string {
	if path, ok := profilePath(name); ok {
		return []string{"--settings", path}
	}
	return nil
}

// profileEnvFromSettings reads the string entries of a profile's "env"
// object as KEY=VALUE pairs, sorted by key.
func profileEnvFromSettings(settings string) ([]string, error) {
	var raw any
	if err := json.Unmarshal([]byte(settings), &raw); err != nil {
		return nil, fmt.Errorf("Invalid CLI profile JSON: %v", err)
	}
	vars, _ := field(raw, "env").(map[string]any)
	var env []string
	for _, k := range sortedKeys(vars) {
		if s, ok := vars[k].(string); ok {
			env = append(env, k+"="+s)
		}
	}
	return env, nil
}

// profileEnv is load_custom_profile_env_vars. Newer Claude CLI versions may
// check authentication before applying --settings env, so API-compatible
// providers need their ANTHROPIC_* vars in the child environment too.
func profileEnv(name string) []string {
	path, ok := profilePath(name)
	if !ok {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		log.Printf("Failed to read CLI profile '%s': %v", path, err)
		return nil
	}
	env, err := profileEnvFromSettings(string(data))
	if err != nil {
		log.Print(err)
		return nil
	}
	return env
}

func mirrorProfileEnvForDetached() bool {
	return runtime.GOOS == "windows" && !platform.GetWSLConfig().Enabled
}

// mergeClaudeSettings overlays runtime settings on a profile's settings
// object. Runtime keys win.
func mergeClaudeSettings(profile any, runtimeSettings map[string]any) map[string]any {
	merged := map[string]any{}
	if obj, ok := profile.(map[string]any); ok {
		for k, v := range obj {
			merged[k] = v
		}
	}
	for k, v := range runtimeSettings {
		merged[k] = v
	}
	return merged
}

// writePrivateSettingsFile writes settings that may hold profile secrets to
// an owner-only file, so they never appear on the command line.
func writePrivateSettingsFile(path, contents string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	// The mode only applies on create; tighten pre-existing files too.
	if err := f.Chmod(0o600); err != nil && runtime.GOOS != "windows" {
		return err
	}
	_, err = f.WriteString(contents)
	return err
}

// resolveSettingsArg is the single --settings value of a run. The CLI option
// is single-valued, so a custom profile and runtime settings are merged into
// a private per-session file; without a profile the runtime settings go
// inline.
func resolveSettingsArg(rt *core.Runtime, sessionID, profileName string, runtimeSettings map[string]any) (string, bool) {
	path, ok := profilePath(profileName)
	if !ok {
		if len(runtimeSettings) == 0 {
			return "", false
		}
		return compactJSON(runtimeSettings), true
	}
	if len(runtimeSettings) == 0 {
		return path, true
	}
	data, err := os.ReadFile(path)
	var profile any
	if err == nil {
		var ok bool
		profile, ok = parseLine(strings.TrimSpace(string(data)))
		if !ok {
			err = fmt.Errorf("invalid JSON")
		}
	}
	if err != nil {
		log.Printf("Failed to read CLI profile '%s', ignoring runtime settings: %v", path, err)
		return path, true
	}
	merged := filepath.Join(rt.DataDir, "claude-settings", sessionID+".json")
	if err := writePrivateSettingsFile(merged, compactJSON(mergeClaudeSettings(profile, runtimeSettings))); err != nil {
		log.Printf("Failed to write merged Claude settings %s: %v", merged, err)
		return path, true
	}
	return merged, true
}

// claudeMCPToolPrefix is the Claude tool-name prefix of an MCP server
// ("claude.ai Gmail" -> "claude_ai_Gmail").
func claudeMCPToolPrefix(name string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x80 && (r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-') {
			return r
		}
		return '_'
	}, name)
}

// appendMCPConfigArgs adds the MCP args for the enabled servers of config
// and returns the servers Claude must deny through deniedMcpServers.
//
// Normally the enabled servers go with --strict-mcp-config, so Claude loads
// nothing else. That flag also drops claude.ai connectors and plugin
// servers, which Claude resolves itself. When one of them is enabled, the
// flag is left out and every other known server that is off is denied.
func appendMCPConfigArgs(args []string, config string, knownServers func() []string) ([]string, []string) {
	if config == "" {
		return args, nil
	}
	parsed, parsedOK := parseLine(config)
	servers, _ := field(parsed, "mcpServers").(map[string]any)
	var enabled, external []string
	if servers != nil {
		for _, name := range sortedKeys(servers) {
			if marker, ok := field(servers[name], mcp.ExternalServerMarker).(bool); ok && marker {
				external = append(external, name)
			}
		}
		for _, name := range external {
			delete(servers, name)
		}
		enabled = sortedKeys(servers)
		enabled = append(enabled, external...)
	}

	var denied []string
	if len(external) == 0 {
		args = append(args, "--mcp-config", config, "--strict-mcp-config")
	} else {
		if len(enabled) > len(external) && parsedOK {
			args = append(args, "--mcp-config", compactJSON(parsed))
		}
		on := map[string]bool{}
		for _, name := range enabled {
			on[name] = true
		}
		for _, name := range knownServers() {
			if !on[name] {
				denied = append(denied, name)
			}
		}
	}
	// Auto-allow every tool of the configured servers. The CLI has accepted
	// both the server form and the wildcard form across releases.
	for _, name := range enabled {
		prefix := claudeMCPToolPrefix(name)
		args = append(args, "--allowedTools", "mcp__"+prefix, "--allowedTools", "mcp__"+prefix+"__*")
	}
	return args, denied
}

// jeanPermissionPromptTool is the Jean MCP permission hook tool, when the
// Jean MCP server is in config.
func jeanPermissionPromptTool(config string) (string, bool) {
	if config == "" {
		return "", false
	}
	parsed, ok := parseLine(config)
	if !ok {
		return "", false
	}
	serverName := jeanmcp.CurrentMode().ServerName()
	servers, ok := field(parsed, "mcpServers").(map[string]any)
	if !ok {
		return "", false
	}
	if _, ok := servers[serverName]; !ok {
		return "", false
	}
	return "mcp__" + serverName + "__" + permissionPromptTool, true
}

// permissionPromptArgs returns --permission-prompt-tool and its env.
// Headless runs deny every permission ask, so asks go to Jean MCP:
// Supervised shows a live approval card and waits for the user; YOLO with
// Chrome approves Claude in Chrome's per-site asks, which bypassPermissions
// does not skip. Without Jean MCP, Supervised falls back to the approval
// card after the turn (from the result's permission_denials).
func permissionPromptArgs(mode string, chrome bool, config string) ([]string, []string) {
	live := mode == "supervised"
	if !live && !(chrome && mode == "yolo") {
		return nil, nil
	}
	tool, ok := jeanPermissionPromptTool(config)
	if !ok {
		return nil, nil
	}
	var env []string
	if live {
		env = append(env, "MCP_TOOL_TIMEOUT="+LivePromptMCPTimeoutMS)
	}
	return []string{"--permission-prompt-tool", tool}, env
}

// argsInput is what buildArgs reads from a turn, with plan-mode web tools
// already added to AllowedTools.
type argsInput struct {
	SessionID, WorktreeID, WorkingDir string
	ResumeID                          string
	Model, ExecutionMode              string
	ThinkingLevel                     *model.ThinkingLevel
	Effort                            *model.EffortLevel
	AllowedTools                      []string
	MCPConfig                         string
	Chrome                            bool
	CustomProfileName                 string
	SystemPrompt                      string
	CLIPath                           string
}

// buildArgs returns the Claude CLI args and the extra KEY=VALUE env of a chat
// turn. The prompt text itself comes assembled in TurnRequest.SystemPrompt.
func buildArgs(rt *core.Runtime, in argsInput) ([]string, []string) {
	args := []string{
		"--print",
		"--output-format", "stream-json",
		"--input-format", "stream-json",
		"--verbose",
		"--tools", "default",
		// Partial messages let long-running tools (Monitor) push events
		// without waiting for message boundaries.
		"--include-partial-messages",
	}
	var env []string

	if devBuild() {
		args = append(args, "--add-dir", rt.DataDir)
	} else {
		for _, sub := range []string{"pasted-images", "pasted-texts", "session-context", "git-context", "combined-contexts"} {
			args = append(args, "--add-dir", filepath.Join(rt.DataDir, sub))
		}
		args = append(args, "--add-dir", filepath.Join(rt.DataDir, "runs", in.SessionID))
	}

	// Linked project directories for read access.
	if data, err := projects.LoadProjectsData(rt); err == nil {
		if project := data.ProjectForWorktree(in.WorktreeID); project != nil {
			for _, id := range project.LinkedProjectIDs {
				if linked := data.FindProject(id); linked != nil && strings.TrimSpace(linked.Path) != "" {
					args = append(args, "--add-dir", linked.Path)
				}
			}
		}
	}

	// ~/.claude/skills and ~/.claude/commands.
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		for _, sub := range []string{"skills", "commands"} {
			dir := filepath.Join(home, ".claude", sub)
			if _, err := os.Stat(dir); err == nil {
				args = append(args, "--add-dir", dir)
			}
		}
	}

	// "opus-fast" runs model "opus" with the fastMode setting.
	fast, fastBase := false, ""
	if in.Model != "" {
		base, isFast := splitFastModel(in.Model)
		args = append(args, "--model", base)
		fast = isFast
		if isFast {
			fastBase = base
		}
	}

	args = append(args, "--permission-mode", claudePermissionMode(in.ExecutionMode))
	if claudeNeedsRootSandboxEnv(in.ExecutionMode, isRunningAsRoot()) {
		env = append(env, "IS_SANDBOX=1")
	}
	args = append(args, disallowedToolsArgs(in.ExecutionMode)...)

	if mirrorProfileEnvForDetached() {
		env = append(env, profileEnv(in.CustomProfileName)...)
	}

	// Runtime settings merged with the custom profile into one --settings.
	runtimeSettings := map[string]any{}
	var denied []string
	args, denied = appendMCPConfigArgs(args, in.MCPConfig, func() []string {
		var names []string
		for _, s := range claudecli.MCPServers(in.WorkingDir) {
			names = append(names, s.Name)
		}
		return names
	})
	if len(denied) > 0 {
		list := make([]any, 0, len(denied))
		for _, name := range denied {
			list = append(list, map[string]any{"serverName": name})
		}
		runtimeSettings["deniedMcpServers"] = list
	}

	if in.Effort != nil {
		// --effort takes low/medium/high/xhigh/max; Off and Adaptive omit it
		// so the model decides.
		if flag, ok := in.Effort.ClaudeEffortFlag(); ok {
			args = append(args, "--effort", flag)
		}
		if in.Effort.IsClaudeUltracode() {
			runtimeSettings["ultracode"] = true
		}
	} else if in.ThinkingLevel != nil && !in.ThinkingLevel.OmitsThinkingSettings() {
		runtimeSettings["alwaysThinkingEnabled"] = in.ThinkingLevel.IsEnabled()
		if tokens, ok := in.ThinkingLevel.ThinkingTokens(); ok {
			env = append(env, fmt.Sprintf("MAX_THINKING_TOKENS=%d", tokens))
		}
	}
	if fast {
		runtimeSettings["fastMode"] = true
	}
	// Fast mode picks the CLI's default fast Opus version; pin 4.6 when the
	// user selected the 4.6 fast variant.
	if fastBase == "claude-opus-4-6[1m]" {
		env = append(env, "CLAUDE_CODE_OPUS_4_6_FAST_MODE_OVERRIDE=1")
	}
	if settings, ok := resolveSettingsArg(rt, in.SessionID, in.CustomProfileName, runtimeSettings); ok {
		args = append(args, "--settings", settings)
	}

	if in.ExecutionMode == "yolo" {
		args = append(args, "--allowedTools", "Bash(*)")
	}
	for _, tool := range in.AllowedTools {
		args = append(args, "--allowedTools", tool)
	}
	// Pre-approve the embedded CLIs. Claude quotes paths with spaces, so use
	// glob patterns.
	if ghPath, ok := gh.ResolveAvailableBinary(rt); ok {
		args = append(args, "--allowedTools", "Bash(*"+ghPath+"*)")
		if !strings.Contains(ghPath, "gh-cli/gh") {
			args = append(args, "--allowedTools", "Bash(*gh-cli/gh*)")
		}
	}
	if glabPath, ok := glab.ResolveAvailableBinary(rt); ok {
		args = append(args, "--allowedTools", "Bash(*"+glabPath+"*)")
		if !strings.Contains(glabPath, "glab-cli/glab") {
			args = append(args, "--allowedTools", "Bash(*glab-cli/glab*)")
		}
	}
	if teaPath, ok := tea.ResolveAvailableBinary(rt); ok {
		// A bare "tea" (PATH fallback) would allow any command containing
		// "tea", such as "instead".
		if strings.ContainsAny(teaPath, `/\`) {
			args = append(args, "--allowedTools", "Bash(*"+teaPath+"*)")
		}
		if !strings.Contains(teaPath, "tea-cli/tea") {
			args = append(args, "--allowedTools", "Bash(*tea-cli/tea*)")
		}
	}
	args = append(args, "--allowedTools", "Bash(*claude-cli/claude*)")

	if in.Chrome {
		args = append(args, "--chrome")
	}
	promptArgs, promptEnv := permissionPromptArgs(in.ExecutionMode, in.Chrome, in.MCPConfig)
	args = append(args, promptArgs...)
	env = append(env, promptEnv...)

	// The CLI uses only the last --append-system-prompt, so the whole prompt
	// goes in one file.
	if in.SystemPrompt != "" {
		dir := filepath.Join(rt.DataDir, "combined-contexts")
		_ = os.MkdirAll(dir, 0o755)
		file := filepath.Join(dir, in.SessionID+"-combined.md")
		if err := os.WriteFile(file, []byte(in.SystemPrompt), 0o644); err != nil {
			log.Printf("Failed to write combined context file: %v", err)
		} else {
			args = append(args, "--append-system-prompt-file", file)
		}
	}

	if in.ResumeID != "" {
		args = append(args, "--resume", in.ResumeID)
	}

	// Claude replays the first turn's system prompt on every resume. Jean's
	// appended prompt changes between turns, so render it fresh. Older CLIs
	// reject unknown flags, so probe first.
	if cliSupportsFlag(in.CLIPath, systemPromptSnapshotFlag) {
		args = append(args, systemPromptSnapshotFlag, "off")
	}
	if prefs, err := preferences.Load(rt); err == nil {
		if prefs.ClaudeAutoCompactWindow != nil && isValidAutoCompactWindow(*prefs.ClaudeAutoCompactWindow) &&
			cliSupportsFlag(in.CLIPath, autocompactFlag) {
			args = append(args, autocompactFlag, *prefs.ClaudeAutoCompactWindow)
		}
		env = append(env, maxConcurrentSubagentsEnv(prefs.ClaudeMaxConcurrentSubagents)...)
	}

	// Background tasks die with --print; force Task subagents to the
	// foreground (they still run in parallel within one message).
	env = append(env, "CLAUDE_CODE_DISABLE_BACKGROUND_TASKS=1")
	env = append(env, mcpauth.SessionEnv(in.SessionID)...)
	env = append(env,
		agentbrowser.SessionEnv+"="+agentbrowser.SessionName(in.SessionID),
		"JEAN_WORKTREE_ID="+in.WorktreeID,
	)
	depthKey, depthValue := proc.ChildDepthEnv()
	env = append(env, depthKey+"="+depthValue)
	modelName := in.Model
	if modelName == "" {
		modelName = "default"
	}
	env = append(env, "JEAN_MODEL="+modelName, "JEAN_EXECUTION_MODE="+orBuild(in.ExecutionMode))
	if in.ResumeID != "" {
		env = append(env, "JEAN_CLAUDE_SESSION_ID="+in.ResumeID)
	}
	return args, env
}

// useHost reports whether a new run goes through the steerable detached
// host: Unix only, controlled by claude_auto_steer_enabled, and only for
// CLIs that support --replay-user-messages.
func useHost(rt *core.Runtime, cliPath string) bool {
	if runtime.GOOS == "windows" {
		return false
	}
	prefs, err := preferences.Load(rt)
	return err == nil && prefs.ClaudeAutoSteerEnabled && cliSupportsFlag(cliPath, replayUserMessagesFlag)
}

func sortedKeys(m map[string]any) []string {
	return slices.Sorted(maps.Keys(m))
}

// maxConcurrentSubagentsEnv sets CLAUDE_CODE_MAX_CONCURRENT_SUBAGENTS; nil or
// 0 keeps Claude's own limit (20, or higher from its server config).
func maxConcurrentSubagentsEnv(limit *uint32) []string {
	if limit == nil || *limit == 0 {
		return nil
	}
	return []string{"CLAUDE_CODE_MAX_CONCURRENT_SUBAGENTS=" + strconv.FormatUint(uint64(*limit), 10)}
}
