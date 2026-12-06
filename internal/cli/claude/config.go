package claude

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/preferences"
)

// CLIDirName is the directory under the app data dir that holds the
// Jean-managed Claude CLI.
const CLIDirName = "claude-cli"

// cliBinaryNameUnix is the binary name inside a WSL distro (always Linux).
const cliBinaryNameUnix = "claude"

// CLIBinaryName is the Jean-managed binary name on this host.
func CLIBinaryName() string {
	if runtime.GOOS == "windows" {
		return "claude.exe"
	}
	return "claude"
}

func init() {
	preferences.RegisterCLISourceDetector("claude_cli_source", ShouldAutoUseSystem)
}

// CLIDir is <app data>/claude-cli (Rust get_cli_dir).
func CLIDir(rt *core.Runtime) string { return filepath.Join(rt.DataDir, CLIDirName) }

// BinaryPath is the Jean-managed binary path (Rust get_cli_binary_path).
func BinaryPath(rt *core.Runtime) string { return filepath.Join(CLIDir(rt), CLIBinaryName()) }

// EnsureCLIDir creates CLIDir and returns it (Rust ensure_cli_dir).
func EnsureCLIDir(rt *core.Runtime) (string, error) {
	dir := CLIDir(rt)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("Failed to create CLI directory: %v", err)
	}
	return dir, nil
}

// wslCLIDir is where Jean installs the CLI inside a WSL distro.
func wslCLIDir(distro string) (string, error) {
	home, err := platform.GetWSLHomeDir(distro)
	if err != nil {
		return "", err
	}
	return home + "/.local/share/jean/" + CLIDirName, nil
}

func wslBinaryPath(distro string) (string, error) {
	dir, err := wslCLIDir(distro)
	if err != nil {
		return "", err
	}
	return dir + "/" + cliBinaryNameUnix, nil
}

// JeanManagedInstalled reports whether the Jean-managed binary is present
// (inside the distro in WSL mode).
func JeanManagedInstalled(rt *core.Runtime) bool {
	if wsl := platform.GetWSLConfig(); wsl.Enabled {
		path, err := wslBinaryPath(wsl.Distro)
		return err == nil && platform.WSLFileExecutable(wsl.Distro, path)
	}
	return platform.Exists(BinaryPath(rt))
}

// FindSystemBinary finds claude on the system PATH, skipping the
// Jean-managed binary.
func FindSystemBinary(rt *core.Runtime) (string, bool) {
	if wsl := platform.GetWSLConfig(); wsl.Enabled {
		managed, _ := wslBinaryPath(wsl.Distro)
		return platform.WSLWhich(wsl.Distro, "claude", managed)
	}
	return platform.FindCLIInHostPath("claude", canonicalize(BinaryPath(rt)))
}

// ShouldAutoUseSystem is true when the Jean-managed CLI is missing but a
// system PATH install exists, so load_preferences switches
// claude_cli_source to "path" (issue #387).
func ShouldAutoUseSystem(rt *core.Runtime) bool {
	if JeanManagedInstalled(rt) {
		return false
	}
	_, found := FindSystemBinary(rt)
	return found
}

func jeanManagedPath(rt *core.Runtime) string {
	if wsl := platform.GetWSLConfig(); wsl.Enabled {
		if path, err := wslBinaryPath(wsl.Distro); err == nil {
			return path
		}
		return cliBinaryNameUnix
	}
	return BinaryPath(rt)
}

// prefersPathSource reads claude_cli_source from preferences.json without
// migrations or writes, like Rust's direct serde read. Any read or parse
// failure means "jean".
func prefersPathSource(rt *core.Runtime) bool {
	data, err := os.ReadFile(filepath.Join(rt.DataDir, "preferences.json"))
	if err != nil {
		return false
	}
	var prefs preferences.AppPreferences
	if err := json.Unmarshal(data, &prefs); err != nil {
		return false
	}
	return prefs.ClaudeCLISource == "path"
}

// ResolveBinary picks the Claude binary to run (Rust resolve_cli_binary).
// With claude_cli_source "path" it uses the PATH install. Otherwise it uses
// the Jean-managed binary when installed, then a PATH install, then the
// Jean-managed location (which does not exist).
func ResolveBinary(rt *core.Runtime) string {
	if prefersPathSource(rt) {
		if path, ok := FindSystemBinary(rt); ok {
			return path
		}
		log.Printf("claude_cli_source is 'path' but could not find claude in PATH, falling back to Jean-managed binary")
		return jeanManagedPath(rt)
	}
	if JeanManagedInstalled(rt) {
		return jeanManagedPath(rt)
	}
	if path, ok := FindSystemBinary(rt); ok {
		log.Printf("Jean-managed Claude CLI not installed; using system PATH binary at %s", path)
		return path
	}
	return jeanManagedPath(rt)
}

// canonicalize mirrors std::fs::canonicalize, returning "" on failure.
func canonicalize(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return ""
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return ""
	}
	return resolved
}
