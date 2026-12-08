package opinionated

// Jean no longer integrates CLIProxyAPI: routing Claude/Codex subscription
// OAuth through a third-party proxy risks account bans. This retires what an
// earlier Jean version set up, including its install folder (OAuth logins).

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/coollabsio/jean/internal/appcmds"
	"github.com/coollabsio/jean/internal/cli/pi"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/preferences"
)

const cliProxyProfileName = "CLIProxyAPI"

// RetireCLIProxyAPIOnStartup stops the old sidecar, deletes its install
// folder, and drops the Jean-created CLIProxyAPI providers. It does nothing
// once retired. Mirrors cliproxyapi::retire_on_startup.
func RetireCLIProxyAPIOnStartup(ctx context.Context, rt *core.Runtime) {
	if home, err := homeDir(); err == nil {
		dir := filepath.Join(home, ".jean", "opinionated", "cliproxyapi")
		if isDir(dir) {
			stopSidecar(filepath.Join(dir, "cliproxyapi.pid"))
			removeInstallDir(dir)
		}
	}
	if path, err := appcmds.CLIProfilePath(cliProxyProfileName); err == nil && platform.Exists(path) {
		if err := os.Remove(path); err != nil {
			log.Printf("Failed to delete %s: %v", path, err)
		}
	}
	if err := detachSavedProfiles(ctx, rt); err != nil {
		log.Printf("Failed to remove CLIProxyAPI providers: %v", err)
	}
}

func detachSavedProfiles(ctx context.Context, rt *core.Runtime) error {
	prefs, err := preferences.Load(rt)
	if err != nil {
		return err
	}
	// PI reads providers from its own models.json, which Jean also wrote.
	if slices.ContainsFunc(prefs.CustomPiProviders, func(p preferences.PiProviderProfile) bool { return p.Name == cliProxyProfileName }) {
		if err := pi.DeleteProvider(cliProxyProfileName); err != nil {
			log.Printf("Failed to remove CLIProxyAPI from PI models.json: %v", err)
		}
	}
	if detachProfiles(&prefs) {
		return preferences.Save(ctx, rt, prefs)
	}
	return nil
}

// detachProfiles removes the CLIProxyAPI providers and clears every default
// or magic-prompt override that names them. It reports whether anything
// changed.
func detachProfiles(prefs *preferences.AppPreferences) bool {
	before := len(prefs.CustomCLIProfiles) + len(prefs.CustomCodexProviders) + len(prefs.CustomPiProviders)
	prefs.CustomCLIProfiles = slices.DeleteFunc(prefs.CustomCLIProfiles, func(p preferences.CustomCliProfile) bool { return p.Name == cliProxyProfileName })
	prefs.CustomCodexProviders = slices.DeleteFunc(prefs.CustomCodexProviders, func(p preferences.CodexProviderProfile) bool { return p.Name == cliProxyProfileName })
	prefs.CustomPiProviders = slices.DeleteFunc(prefs.CustomPiProviders, func(p preferences.PiProviderProfile) bool { return p.Name == cliProxyProfileName })
	changed := len(prefs.CustomCLIProfiles)+len(prefs.CustomCodexProviders)+len(prefs.CustomPiProviders) != before

	for _, provider := range []**string{&prefs.DefaultProvider, &prefs.DefaultCodexProvider} {
		if *provider != nil && **provider == cliProxyProfileName {
			*provider = nil
			changed = true
		}
	}

	// Each magic prompt has its own provider field; clear any that names the proxy.
	raw, err := json.Marshal(prefs.MagicPromptProviders)
	if err != nil {
		return changed
	}
	var overrides map[string]any
	if json.Unmarshal(raw, &overrides) != nil {
		return changed
	}
	overridesChanged := false
	for key, value := range overrides {
		if value == cliProxyProfileName {
			overrides[key] = nil
			overridesChanged = true
		}
	}
	if overridesChanged {
		raw, _ = json.Marshal(overrides)
		var cleared preferences.MagicPromptProviders
		if json.Unmarshal(raw, &cleared) == nil {
			prefs.MagicPromptProviders = cleared
			changed = true
		}
	}
	return changed
}

// removeInstallDir deletes the Jean-made install folder (binary, config,
// OAuth logins). A symlink is left alone so Jean never deletes outside its
// own folder.
func removeInstallDir(dir string) {
	info, err := os.Lstat(dir)
	if err != nil {
		return
	}
	if info.Mode()&os.ModeSymlink != 0 {
		log.Printf("Not deleting %s: it is a symlink. Remove it by hand.", dir)
		return
	}
	if err := os.RemoveAll(dir); err != nil {
		log.Printf("Failed to delete %s: %v", dir, err)
		return
	}
	log.Printf("CLIProxyAPI support was removed. Deleted %s", dir)
}

// stopSidecar kills the process in the old pid file only when it is still
// the sidecar, then drops the pid file so a reused pid is never checked again.
func stopSidecar(pidPath string) {
	data, err := os.ReadFile(pidPath)
	if err != nil {
		return
	}
	pid, err := strconv.ParseUint(strings.TrimSpace(string(data)), 10, 32)
	if err != nil {
		return
	}
	if pid != 0 && platform.IsProcessAlive(int(pid)) && strings.Contains(commandLine(int(pid)), "cli-proxy-api") {
		if err := platform.KillProcessTree(int(pid)); err != nil {
			log.Printf("Failed to stop the CLIProxyAPI sidecar: %v", err)
		} else {
			log.Printf("Stopped the CLIProxyAPI sidecar (pid %d)", pid)
		}
	}
	_ = os.Remove(pidPath)
}

func commandLine(pid int) string {
	if runtime.GOOS == "linux" {
		data, _ := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
		return string(data)
	}
	cmd := platform.SilentCommand("ps", "-o", "command=", "-p", strconv.Itoa(pid))
	if runtime.GOOS == "windows" {
		cmd = platform.SilentCommand("tasklist", "/FI", fmt.Sprintf("PID eq %d", pid), "/NH")
	}
	out, _ := cmd.Output()
	return string(out)
}
