package devin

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

// Port of jean-core/src/devin_cli/config.rs.

// CLIDirName is the directory under the app data dir that holds the
// Jean-managed Devin binary.
const CLIDirName = "devin-cli"

// cliBinaryNameUnix is the binary name of Jean-managed installs inside WSL.
const cliBinaryNameUnix = "devin"

// ManagedCLIBinaryName is the official binary name for this OS (bin/devin.exe
// inside the Windows zip).
func ManagedCLIBinaryName() string {
	if runtime.GOOS == "windows" {
		return "devin.exe"
	}
	return "devin"
}

func managedCandidates() []string {
	if runtime.GOOS == "windows" {
		return []string{"devin.exe", "devin.cmd", "devin.bat"}
	}
	return []string{"devin"}
}

type sourcePreference int

const (
	sourceMissing sourcePreference = iota
	sourceJean
	sourcePath
)

// CLIDir is <app data>/devin-cli.
func CLIDir(rt *core.Runtime) string { return filepath.Join(rt.DataDir, CLIDirName) }

func ensureCLIDir(rt *core.Runtime) (string, error) {
	dir := CLIDir(rt)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("Failed to create Devin CLI directory: %v", err)
	}
	return dir, nil
}

// BinaryPath is where Jean installs the managed Devin binary.
func BinaryPath(rt *core.Runtime) string {
	return filepath.Join(CLIDir(rt), ManagedCLIBinaryName())
}

// wslBinaryPath is the Unix path of the Jean-managed Devin CLI inside a WSL distro.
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

// FindSystemBinary finds a Devin CLI on PATH (inside the distro in WSL
// mode), skipping Jean's own binary. Mirrors find_system_devin_binary.
func FindSystemBinary(rt *core.Runtime) (string, bool) {
	if wsl := platform.GetWSLConfig(); wsl.Enabled {
		managed, _ := wslBinaryPath(wsl.Distro)
		return platform.WSLWhich(wsl.Distro, "devin", managed)
	}
	managed, err := filepath.EvalSymlinks(managedOrDefaultPath(rt))
	if err != nil {
		managed = ""
	}
	detection := platform.DetectCLIInPath("devin", managed, "")
	return detection.Path, detection.Path != ""
}

// readSourcePreference reads devin_cli_source from preferences.json as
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
	raw, ok := prefs["devin_cli_source"]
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

// ResolveBinary resolves the Devin binary from devin_cli_source.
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

// BinaryExists reports whether a resolved Devin path (or bare tool name) can
// be run. Mirrors config::binary_exists.
func BinaryExists(path string) bool {
	if filepath.IsAbs(path) || platform.IsWSLUnixPath(path) {
		return platform.ResolvedCLIExists(path)
	}
	_, err := exec.LookPath(path)
	return err == nil
}
