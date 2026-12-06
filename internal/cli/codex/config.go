package codex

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

// Port of jean-core/src/codex_cli/config.rs.

const (
	cliDirName = "codex-cli"
	// binaryNameUnix is the binary name when Jean manages Codex inside WSL.
	binaryNameUnix = "codex"
)

func binaryName() string {
	if runtime.GOOS == "windows" {
		return "codex.exe"
	}
	return "codex"
}

// wslBinaryPath is the Unix path of the Jean-managed Codex inside a WSL distro.
func wslBinaryPath(distro string) (string, error) {
	home, err := platform.GetWSLHomeDir(distro)
	if err != nil {
		return "", err
	}
	return home + "/.local/share/jean/" + cliDirName + "/" + binaryNameUnix, nil
}

// CLIDir is where Jean installs Codex: <data dir>/codex-cli.
func CLIDir(rt *core.Runtime) string { return filepath.Join(rt.DataDir, cliDirName) }

// BinaryPath is the Jean-managed Codex binary (Rust get_cli_binary_path).
func BinaryPath(rt *core.Runtime) string { return filepath.Join(CLIDir(rt), binaryName()) }

func ensureCLIDir(rt *core.Runtime) (string, error) {
	dir := CLIDir(rt)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("Failed to create CLI directory: %v", err)
	}
	return dir, nil
}

func jeanManagedInstalled(rt *core.Runtime) bool {
	if wsl := platform.GetWSLConfig(); wsl.Enabled {
		path, err := wslBinaryPath(wsl.Distro)
		return err == nil && platform.WSLFileExecutable(wsl.Distro, path)
	}
	return platform.Exists(BinaryPath(rt))
}

// findSystemBinary finds codex on PATH, skipping the Jean-managed binary.
func findSystemBinary(rt *core.Runtime) (string, bool) {
	if wsl := platform.GetWSLConfig(); wsl.Enabled {
		managed, _ := wslBinaryPath(wsl.Distro)
		return platform.WSLWhich(wsl.Distro, "codex", managed)
	}
	return platform.FindCLIInHostPath("codex", canonicalize(BinaryPath(rt)))
}

// ShouldAutoUseSystem reports that Jean-managed Codex is missing and a system
// PATH install exists (issue #387). Registered as the codex_cli_source detector.
func ShouldAutoUseSystem(rt *core.Runtime) bool {
	if jeanManagedInstalled(rt) {
		return false
	}
	_, found := findSystemBinary(rt)
	return found
}

func jeanManagedPath(rt *core.Runtime) (string, error) {
	if wsl := platform.GetWSLConfig(); wsl.Enabled {
		return wslBinaryPath(wsl.Distro)
	}
	return BinaryPath(rt), nil
}

// prefersPathSource reads codex_cli_source straight from preferences.json, as
// Rust does: a missing or unparsable file means "jean".
func prefersPathSource(rt *core.Runtime) bool {
	data, err := os.ReadFile(filepath.Join(rt.DataDir, "preferences.json"))
	if err != nil {
		return false
	}
	var prefs preferences.AppPreferences
	if err := json.Unmarshal(data, &prefs); err != nil {
		return false
	}
	return prefs.CodexCLISource == "path"
}

// resolveBinary mirrors resolve_cli_binary. "path" prefers the PATH binary;
// "jean" prefers the managed binary and falls back to PATH when it is missing.
// It fails only when the WSL home directory cannot be resolved.
func resolveBinary(rt *core.Runtime) (string, error) {
	if prefersPathSource(rt) {
		if path, ok := findSystemBinary(rt); ok {
			return path, nil
		}
		log.Printf("codex_cli_source is 'path' but could not find codex in PATH, falling back to Jean-managed binary")
		return jeanManagedPath(rt)
	}
	if jeanManagedInstalled(rt) {
		return jeanManagedPath(rt)
	}
	if path, ok := findSystemBinary(rt); ok {
		log.Printf("Jean-managed Codex CLI not installed; using system PATH binary at %s", path)
		return path, nil
	}
	return jeanManagedPath(rt)
}

// ResolveBinary is the Codex binary to run (Rust resolve_cli_binary). When the
// WSL home directory cannot be resolved it returns the host managed path.
func ResolveBinary(rt *core.Runtime) string {
	path, err := resolveBinary(rt)
	if err != nil {
		return BinaryPath(rt)
	}
	return path
}

// canonicalize mirrors fs::canonicalize: "" when the path does not resolve.
func canonicalize(path string) string {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return ""
	}
	abs, err := filepath.Abs(resolved)
	if err != nil {
		return ""
	}
	return abs
}
