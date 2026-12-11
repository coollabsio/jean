package copilot

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// CLIDirName is the directory under the app data dir that holds the
// Jean-managed Copilot binary.
const CLIDirName = "copilot-cli"

// cliBinaryNameUnix is the binary name of Jean-managed installs inside WSL.
const cliBinaryNameUnix = "copilot"

// ManagedCLIBinaryName is the official binary name for this OS.
func ManagedCLIBinaryName() string {
	if runtime.GOOS == "windows" {
		return "copilot.exe"
	}
	return "copilot"
}

func managedCandidates() []string {
	if runtime.GOOS == "windows" {
		return []string{"copilot.exe", "copilot.cmd", "copilot.bat"}
	}
	return []string{"copilot"}
}

type sourcePreference int

const (
	sourceMissing sourcePreference = iota
	sourceJean
	sourcePath
)

// CLIDir is <app data>/copilot-cli.
func CLIDir(rt *core.Runtime) string { return filepath.Join(rt.DataDir, CLIDirName) }

func ensureCLIDir(rt *core.Runtime) (string, error) {
	dir := CLIDir(rt)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("Failed to create Copilot CLI directory: %v", err)
	}
	return dir, nil
}

// BinaryPath is where Jean installs the managed Copilot binary.
func BinaryPath(rt *core.Runtime) string {
	return filepath.Join(CLIDir(rt), ManagedCLIBinaryName())
}

// wslBinaryPath is the Unix path of the Jean-managed Copilot CLI inside a WSL distro.
func wslBinaryPath(distro string) (string, error) {
	home, err := platform.GetWSLHomeDir(distro)
	if err != nil {
		return "", err
	}
	return home + "/.local/share/jean/" + CLIDirName + "/" + cliBinaryNameUnix, nil
}

func findManagedBinary(rt *core.Runtime) (string, bool) {
	dir := CLIDir(rt)
	for _, name := range managedCandidates() {
		path := filepath.Join(dir, name)
		if _, err := os.Stat(path); err == nil {
			return path, true
		}
	}
	return "", false
}

func managedOrDefaultPath(rt *core.Runtime) string {
	if path, ok := findManagedBinary(rt); ok {
		return path
	}
	return BinaryPath(rt)
}

// FindSystemBinary finds a Copilot CLI on PATH (inside the distro in WSL
// mode), skipping Jean's own binary.
func FindSystemBinary(rt *core.Runtime) (string, bool) {
	if wsl := platform.GetWSLConfig(); wsl.Enabled {
		managed, _ := wslBinaryPath(wsl.Distro)
		return platform.WSLWhich(wsl.Distro, "copilot", managed)
	}
	managed, err := filepath.EvalSymlinks(managedOrDefaultPath(rt))
	if err != nil {
		managed = ""
	}
	detection := platform.DetectCLIInPath("copilot", managed, "")
	return detection.Path, detection.Path != ""
}

// readSourcePreference reads copilot_cli_source from preferences.json as
// stored, so a missing key differs from an explicit "jean".
func readSourcePreference(rt *core.Runtime) sourcePreference {
	data, err := os.ReadFile(filepath.Join(rt.DataDir, "preferences.json"))
	if err != nil {
		return sourceMissing
	}
	var prefs map[string]json.RawMessage
	if json.Unmarshal(data, &prefs) != nil {
		return sourceMissing
	}
	raw, ok := prefs["copilot_cli_source"]
	if !ok {
		return sourceMissing
	}
	var value string
	if json.Unmarshal(raw, &value) == nil && value == "jean" {
		return sourceJean
	}
	return sourcePath
}

func jeanManagedPath(rt *core.Runtime) string {
	if wsl := platform.GetWSLConfig(); wsl.Enabled {
		if path, err := wslBinaryPath(wsl.Distro); err == nil {
			return path
		}
		return cliBinaryNameUnix
	}
	return managedOrDefaultPath(rt)
}

func jeanManagedInstalled(rt *core.Runtime) bool {
	if wsl := platform.GetWSLConfig(); wsl.Enabled {
		path, err := wslBinaryPath(wsl.Distro)
		return err == nil && platform.WSLFileExecutable(wsl.Distro, path)
	}
	_, ok := findManagedBinary(rt)
	return ok
}

// ResolveBinary resolves the Copilot binary from copilot_cli_source.
// "jean" (the default) uses the app-managed binary, then a PATH install.
// "path" uses the system binary, then the managed one.
func ResolveBinary(rt *core.Runtime) string {
	system, found := FindSystemBinary(rt)
	if readSourcePreference(rt) == sourcePath || !jeanManagedInstalled(rt) {
		if found {
			return system
		}
	}
	return jeanManagedPath(rt)
}

// BinaryExists reports whether a resolved Copilot path (or bare tool name) can
// be run.
func BinaryExists(path string) bool {
	if filepath.IsAbs(path) || platform.IsWSLUnixPath(path) {
		return platform.ResolvedCLIExists(path)
	}
	_, err := exec.LookPath(path)
	return err == nil
}
