package agentbrowser

import (
	"bytes"
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/coollabsio/jean/internal/appcmds"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

const (
	// MCPServerName is the MCP server key written into CLI configs.
	MCPServerName = "agent-browser"
	// NPMPackage is the npm package name.
	NPMPackage = "agent-browser"
	// CLIDirName is the Jean-managed npm install directory under app data.
	CLIDirName = "agent-browser-cli"
	// SessionEnv selects the agent-browser session (one daemon + browser each).
	SessionEnv = "AGENT_BROWSER_SESSION"

	// One restore key for all sessions keeps logins shared between them.
	restoreEnv = "AGENT_BROWSER_RESTORE"
	restoreKey = "jean"

	// An idle session's browser closes after 15 minutes; restore state is
	// saved on this shutdown too.
	idleTimeoutEnv = "AGENT_BROWSER_IDLE_TIMEOUT_MS"
	idleTimeoutMS  = "900000"

	// Screenshots taken without a path go under app data, so chat galleries
	// can load them; Jean deletes old ones on startup.
	screenshotDirEnv  = "AGENT_BROWSER_SCREENSHOT_DIR"
	screenshotDirName = "browser-screenshots"
	screenshotMaxAge  = 30 * 24 * time.Hour

	installHint = "Turn on Agent Browser in Settings to install it. Manual fallback: npm install -g agent-browser@latest && agent-browser install"
)

// SessionName is the agent-browser session name for a Jean session.
func SessionName(jeanSessionID string) string { return "jean-" + jeanSessionID }

// Status is AgentBrowserStatus.
type Status struct {
	Installed      bool    `json:"installed"`
	BinaryPath     *string `json:"binaryPath"`
	Version        *string `json:"version"`
	ManagedDir     string  `json:"managedDir"`
	ManagedInstall bool    `json:"managedInstall"`
	ClaudeSnippet  string  `json:"claudeSnippet"`
	CodexSnippet   string  `json:"codexSnippet"`
	InstallHint    string  `json:"installHint"`
}

// InstallResult is AgentBrowserInstallResult, one per backend config.
type InstallResult struct {
	Backend    string  `json:"backend"`
	Status     string  `json:"status"`
	Path       *string `json:"path"`
	BackupPath *string `json:"backupPath"`
	ServerName string  `json:"serverName"`
	Message    string  `json:"message"`
}

// UpdateStatus is AgentBrowserUpdateStatus.
type UpdateStatus struct {
	ManagedInstall  bool    `json:"managedInstall"`
	Installed       bool    `json:"installed"`
	CurrentVersion  *string `json:"currentVersion"`
	LatestVersion   *string `json:"latestVersion"`
	UpdateAvailable bool    `json:"updateAvailable"`
}

// ResolvedBinary is the agent-browser binary Jean would run. Empty strings
// mean unknown.
type ResolvedBinary struct {
	Installed bool
	Path      string
	Version   string
	Managed   bool
}

// managedCLIDir is the Jean-managed npm prefix.
func managedCLIDir(rt *core.Runtime) string { return filepath.Join(rt.DataDir, CLIDirName) }

func screenshotDir(rt *core.Runtime) string { return filepath.Join(rt.DataDir, screenshotDirName) }

// legacyProfilePath is the shared profile Jean used before per-session
// browsers. It is only read once to import its logins.
func legacyProfilePath(rt *core.Runtime) string {
	return filepath.Join(rt.DataDir, "agent-browser", "profile")
}

func managedBinPath(cliDir string) string {
	if runtime.GOOS == "windows" {
		return windowsBinPath(cliDir, runtime.GOARCH == "arm64")
	}
	return filepath.Join(cliDir, "node_modules", ".bin", "agent-browser")
}

// windowsBinPath picks the native exe over npm's .cmd shim, so MCP clients
// start no cmd.exe or Node. The order matches the package's scripts/native.js.
func windowsBinPath(cliDir string, arm64 bool) string {
	modules := filepath.Join(cliDir, "node_modules")
	packageBin := filepath.Join(modules, NPMPackage, "bin")
	var candidates []string
	if arm64 {
		candidates = append(candidates, filepath.Join(packageBin, "agent-browser-win32-arm64.exe"))
	}
	candidates = append(candidates,
		filepath.Join(packageBin, "agent-browser-win32-x64.exe"),
		filepath.Join(modules, "@agent-browser", "cli-win32-x64-msvc", "bin", "agent-browser.exe"),
	)
	for _, path := range candidates {
		// A zero-byte exe is a failed download, never a runnable binary.
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() && info.Size() > 0 {
			return path
		}
	}
	return filepath.Join(modules, ".bin", "agent-browser.cmd")
}

// Resolve finds agent-browser: the Jean-managed install first, then PATH.
func Resolve(rt *core.Runtime) ResolvedBinary {
	if path := managedBinPath(managedCLIDir(rt)); platform.IsFile(path) {
		return ResolvedBinary{Installed: true, Path: path, Version: readBinaryVersion(path), Managed: true}
	}
	d := platform.DetectCLIInPath("agent-browser", "", "")
	return ResolvedBinary{Installed: d.Found, Path: d.Path, Version: d.Version}
}

func readBinaryVersion(path string) string {
	out, _, ok, _ := run(platform.HostCLICommand(path, "", "--version"))
	if !ok {
		return ""
	}
	line, _, _ := strings.Cut(string(out), "\n")
	return strings.TrimSpace(line)
}

// run collects a command's output. ok reports a zero exit; err is set only
// when the process could not start.
func run(cmd *exec.Cmd) (stdout, stderr []byte, ok bool, err error) {
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err = cmd.Run()
	if _, exited := err.(*exec.ExitError); exited {
		return out.Bytes(), errOut.Bytes(), false, nil
	}
	return out.Bytes(), errOut.Bytes(), err == nil, err
}

// mcpEntry is the agent-browser MCP server Jean writes into each backend.
type mcpEntry struct {
	command       string
	screenshotDir string
}

func buildEntry(rt *core.Runtime) mcpEntry {
	return newEntry(Resolve(rt).Path, rt)
}

func newEntry(binary string, rt *core.Runtime) mcpEntry {
	if binary == "" {
		binary = "agent-browser"
	}
	return mcpEntry{command: binary, screenshotDir: screenshotDir(rt)}
}

type envVar struct{ key, value string }

// env is written into every backend's entry. AGENT_BROWSER_SESSION is not:
// Jean sets it on each run.
func (e mcpEntry) env() []envVar {
	env := []envVar{{restoreEnv, restoreKey}, {idleTimeoutEnv, idleTimeoutMS}}
	if e.screenshotDir != "" {
		env = append(env, envVar{screenshotDirEnv, e.screenshotDir})
	}
	return env
}

func (e mcpEntry) envMap() map[string]any {
	m := map[string]any{}
	for _, v := range e.env() {
		m[v.key] = v.value
	}
	return m
}

// claudeServer is also the Cursor, Kimi, Devin and Antigravity shape.
func (e mcpEntry) claudeServer() map[string]any {
	return map[string]any{"type": "stdio", "command": e.command, "args": []any{"mcp"}, "env": e.envMap()}
}

func (e mcpEntry) museServer() map[string]any {
	return map[string]any{"transport": "stdio", "command": e.command, "args": []any{"mcp"}, "env": e.envMap(), "enabled": true}
}

func (e mcpEntry) opencodeServer() map[string]any {
	return map[string]any{"type": "local", "command": []any{e.command, "mcp"}, "enabled": true, "environment": e.envMap()}
}

// opencodeV2Server is the 1.x entry minus `enabled` (2.x uses `disabled`).
func (e mcpEntry) opencodeV2Server() map[string]any {
	server := e.opencodeServer()
	delete(server, "enabled")
	return server
}

func (e mcpEntry) claudeSnippet() string {
	data, _ := model.MarshalPretty(map[string]any{"mcpServers": map[string]any{MCPServerName: e.claudeServer()}})
	return string(data)
}

func (e mcpEntry) codexSnippet() string {
	env := make([]string, 0, 3)
	for _, v := range e.env() {
		env = append(env, fmt.Sprintf("%s = \"%s\"", v.key, escapeTOMLString(v.value)))
	}
	return fmt.Sprintf("[mcp_servers.%s]\ncommand = \"%s\"\nargs = [\"mcp\"]\nenv = { %s }\nenabled = true\n",
		MCPServerName, escapeTOMLString(e.command), strings.Join(env, ", "))
}

func escapeTOMLString(value string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(value)
}

// RuntimeMCPEntry is the per-run MCP entry, the same server as the installed
// one. Devin adds it to its session config.
func RuntimeMCPEntry(rt *core.Runtime) map[string]any {
	return buildEntry(rt).claudeServer()
}

// CodexSessionConfigOverride is the per-thread Codex config override that
// sets the agent-browser session. Codex runs one app-server for all Jean
// sessions, so the env cannot be set per run; Codex starts MCP servers per
// thread instead. ok is false when the Codex config has no agent-browser
// server: the override alone would create a partial table without `command`,
// which Codex rejects.
func CodexSessionConfigOverride(jeanSessionID string) (key, value string, ok bool) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", "", false
	}
	return codexSessionConfigOverrideAt(filepath.Join(home, ".codex", "config.toml"), jeanSessionID)
}

func codexSessionConfigOverrideAt(path, jeanSessionID string) (string, string, bool) {
	doc, err := readTOMLMap(path)
	if err != nil || doc == nil {
		return "", "", false
	}
	servers, _ := doc["mcp_servers"].(map[string]any)
	if _, ok := servers[MCPServerName]; !ok {
		return "", "", false
	}
	return fmt.Sprintf("mcp_servers.%s.env.%s", MCPServerName, SessionEnv), SessionName(jeanSessionID), true
}

func statusFor(rt *core.Runtime, resolved ResolvedBinary, managedDir string) Status {
	entry := newEntry(resolved.Path, rt)
	return Status{
		Installed:      resolved.Installed,
		BinaryPath:     core.OptionalString(resolved.Path),
		Version:        core.OptionalString(resolved.Version),
		ManagedDir:     managedDir,
		ManagedInstall: resolved.Managed,
		ClaudeSnippet:  entry.claudeSnippet(),
		CodexSnippet:   entry.codexSnippet(),
		InstallHint:    installHint,
	}
}

// GetStatus is get_agent_browser_status.
func GetStatus(rt *core.Runtime) Status {
	return statusFor(rt, Resolve(rt), managedCLIDir(rt))
}

// CheckUpdate is check_agent_browser_update: the newest settled npm release
// against the installed version.
func CheckUpdate(rt *core.Runtime) (UpdateStatus, error) {
	resolved := Resolve(rt)
	if !resolved.Installed {
		return UpdateStatus{}, nil
	}
	npmPath, err := appcmds.RequireNPM("agent-browser update check")
	if err != nil {
		return UpdateStatus{}, err
	}
	latest, err := fetchSettledRelease(npmPath)
	if err != nil {
		return UpdateStatus{}, err
	}
	return UpdateStatus{
		ManagedInstall:  resolved.Managed,
		Installed:       true,
		CurrentVersion:  core.OptionalString(resolved.Version),
		LatestVersion:   &latest,
		UpdateAvailable: resolved.Version != "" && isNewerVersion(latest, resolved.Version),
	}, nil
}

// pruneOldScreenshots deletes screenshots older than screenshotMaxAge.
func pruneOldScreenshots(rt *core.Runtime) int {
	return pruneFilesOlderThan(screenshotDir(rt), screenshotMaxAge)
}

func pruneFilesOlderThan(dir string, maxAge time.Duration) int {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	cutoff := time.Now().Add(-maxAge)
	removed := 0
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() || !info.ModTime().Before(cutoff) {
			continue
		}
		if os.Remove(filepath.Join(dir, entry.Name())) == nil {
			removed++
		}
	}
	return removed
}

// importLegacyProfile imports logins from the legacy shared profile into the
// shared restore key once: opening the profile with --restore and closing it
// saves its cookies. The profile is then renamed so this does not run again.
// It fails (and retries next launch) while a legacy browser holds the lock.
func importLegacyProfile(rt *core.Runtime) error {
	profile := legacyProfilePath(rt)
	if info, err := os.Stat(profile); err != nil || !info.IsDir() {
		return nil
	}
	binary := Resolve(rt).Path
	if binary == "" {
		return nil
	}
	runAB := func(args ...string) error {
		cmd := platform.HostCLICommand(binary, "", append([]string{"--session", "jean-profile-import"}, args...)...)
		_, stderr, ok, err := run(cmd)
		if err != nil {
			return fmt.Errorf("Failed to run agent-browser: %v", err)
		}
		if !ok {
			return fmt.Errorf("%s", strings.TrimSpace(string(stderr)))
		}
		return nil
	}
	if err := runAB("--profile", profile, "--restore", restoreKey, "open", "about:blank"); err != nil {
		return fmt.Errorf("Failed to open legacy agent-browser profile: %v", err)
	}
	if err := runAB("close"); err != nil {
		return fmt.Errorf("Failed to save legacy agent-browser logins: %v", err)
	}
	if err := os.Rename(profile, filepath.Join(filepath.Dir(profile), "profile-imported")); err != nil {
		return fmt.Errorf("Imported legacy agent-browser logins, but failed to rename %s: %v", profile, err)
	}
	return nil
}

// Startup prunes old screenshots and installs or removes the agent-browser
// MCP entries to match enabled. It blocks (npm and Chromium downloads); run it in a goroutine after the Jean
// MCP config install, because both edit the same CLI config files.
// writeConfigs false leaves those files alone.
func Startup(rt *core.Runtime, enabled, writeConfigs bool) {
	if pruned := pruneOldScreenshots(rt); pruned > 0 {
		log.Printf("Removed %d old agent-browser screenshots", pruned)
	}
	// When the user turns Agent Browser off, remove the entries Jean wrote so
	// CLIs do not start it.
	if !enabled {
		if !writeConfigs {
			return
		}
		for _, r := range RemoveMCP() {
			if r.Status == "error" {
				log.Printf("Failed to remove agent-browser MCP for %s: %s", r.Backend, r.Message)
			}
		}
		return
	}
	if !Resolve(rt).Installed {
		if _, err := Install(rt); err != nil {
			log.Printf("Failed to install agent-browser: %v", err)
			return
		}
		log.Printf("Installed agent-browser integration")
	}
	if writeConfigs {
		for _, r := range InstallMCP(rt, nil) {
			if r.Status == "error" {
				log.Printf("Failed to activate agent-browser for %s: %s", r.Backend, r.Message)
			}
		}
	}
	if err := importLegacyProfile(rt); err != nil {
		log.Printf("%v", err)
	}
}

func init() {
	core.Command("get_agent_browser_status", func(_ context.Context, rt *core.Runtime, _ struct{}) (Status, error) {
		return GetStatus(rt), nil
	})
	core.Command("check_agent_browser_update", func(_ context.Context, rt *core.Runtime, _ struct{}) (UpdateStatus, error) {
		return CheckUpdate(rt)
	})
	core.Command("install_agent_browser", func(_ context.Context, rt *core.Runtime, _ struct{}) (Status, error) {
		status, err := Install(rt)
		if err != nil {
			return Status{}, err
		}
		rt.EmitCacheInvalidation("agent-browser")
		return status, nil
	})
	core.Command("install_agent_browser_mcp", func(_ context.Context, rt *core.Runtime, args struct {
		Backends []string `json:"backends"`
	}) ([]InstallResult, error) {
		results := InstallMCP(rt, args.Backends)
		rt.EmitCacheInvalidation("mcp", "agent-browser", "preferences")
		return results, nil
	})
	core.Command("remove_agent_browser_mcp", func(_ context.Context, rt *core.Runtime, _ struct{}) ([]InstallResult, error) {
		results := RemoveMCP()
		rt.EmitCacheInvalidation("mcp", "agent-browser")
		return results, nil
	})
}
