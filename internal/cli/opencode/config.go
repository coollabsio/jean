package opencode

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/preferences"
)

// cliDirName is the Jean-managed install directory under the app data dir.
const cliDirName = "opencode-cli"

// cliBinaryNameUnix is the binary name inside a WSL distro.
const cliBinaryNameUnix = "opencode"

func cliBinaryName() string {
	if runtime.GOOS == "windows" {
		return "opencode.exe"
	}
	return "opencode"
}

func init() {
	preferences.RegisterCLISourceDetector("opencode_cli_source", ShouldAutoUseSystem)
}

// wslCLIBinaryPath is the Unix path of the Jean-managed binary inside a WSL
// distro, so detection does not confuse a PATH `opencode` with Jean's own.
func wslCLIBinaryPath(distro string) (string, error) {
	home, err := platform.GetWSLHomeDir(distro)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s/.local/share/jean/%s/%s", home, cliDirName, cliBinaryNameUnix), nil
}

func cliDir(rt *core.Runtime) string { return filepath.Join(rt.DataDir, cliDirName) }

func cliBinaryPath(rt *core.Runtime) string { return filepath.Join(cliDir(rt), cliBinaryName()) }

func ensureCLIDir(rt *core.Runtime) (string, error) {
	dir := cliDir(rt)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("Failed to create CLI directory: %v", err)
	}
	return dir, nil
}

func jeanManagedInstalled(rt *core.Runtime) bool {
	if wsl := platform.GetWSLConfig(); wsl.Enabled {
		path, err := wslCLIBinaryPath(wsl.Distro)
		return err == nil && platform.WSLFileExecutable(wsl.Distro, path)
	}
	return platform.Exists(cliBinaryPath(rt))
}

// canonicalManagedPath is the canonical Jean-managed binary path, or "" when
// it does not exist.
func canonicalManagedPath(rt *core.Runtime) string {
	abs, err := filepath.Abs(cliBinaryPath(rt))
	if err != nil {
		return ""
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return ""
	}
	return resolved
}

// findSystemBinary finds `opencode` on the PATH, skipping Jean's own binary.
func findSystemBinary(rt *core.Runtime) (string, bool) {
	if wsl := platform.GetWSLConfig(); wsl.Enabled {
		managed, _ := wslCLIBinaryPath(wsl.Distro)
		return platform.WSLWhich(wsl.Distro, "opencode", managed)
	}
	return platform.FindCLIInHostPath("opencode", canonicalManagedPath(rt))
}

// ShouldAutoUseSystem reports that the Jean-managed OpenCode is missing and a
// system PATH install exists (issue #387).
func ShouldAutoUseSystem(rt *core.Runtime) bool {
	if jeanManagedInstalled(rt) {
		return false
	}
	_, ok := findSystemBinary(rt)
	return ok
}

func jeanManagedPath(rt *core.Runtime) string {
	if wsl := platform.GetWSLConfig(); wsl.Enabled {
		if path, err := wslCLIBinaryPath(wsl.Distro); err == nil {
			return path
		}
		return cliBinaryNameUnix
	}
	return cliBinaryPath(rt)
}

// preferPath reports whether preferences.json sets opencode_cli_source to
// "path". It reads the stored file only, like Rust, without migrations.
func preferPath(rt *core.Runtime) bool {
	data, err := os.ReadFile(filepath.Join(rt.DataDir, "preferences.json"))
	if err != nil {
		return false
	}
	var prefs struct {
		Source string `json:"opencode_cli_source"`
	}
	return json.Unmarshal(data, &prefs) == nil && prefs.Source == "path"
}

// ResolveBinary mirrors resolve_cli_binary. With opencode_cli_source "path"
// it uses the PATH install. Otherwise it uses the Jean-managed binary when
// present, then a PATH install (issue #387), then the managed path, which
// does not exist.
func ResolveBinary(rt *core.Runtime) string {
	if preferPath(rt) {
		if path, ok := findSystemBinary(rt); ok {
			return path
		}
		log.Printf("opencode_cli_source is 'path' but could not find opencode in PATH, falling back to Jean-managed binary")
		return jeanManagedPath(rt)
	}
	if jeanManagedInstalled(rt) {
		return jeanManagedPath(rt)
	}
	if path, ok := findSystemBinary(rt); ok {
		log.Printf("Jean-managed OpenCode CLI not installed; using system PATH binary at %s", path)
		return path
	}
	return jeanManagedPath(rt)
}

// IsV2 reports whether the resolved OpenCode CLI is 2.x or later. 2.x stores
// MCP servers under `mcp.servers` with a `disabled` flag; 1.x reads
// `mcp.<name>` with `enabled`. A missing CLI or unreadable version counts as 1.x.
func IsV2(rt *core.Runtime) bool {
	status := checkInstalled(rt)
	if status.Version == nil {
		return false
	}
	major, _, _ := strings.Cut(*status.Version, ".")
	n, err := strconv.ParseUint(major, 10, 32)
	return err == nil && n >= 2
}
