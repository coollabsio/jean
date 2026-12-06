package coderabbit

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

// CLIDirName is the Jean-managed install directory under the app data dir.
const CLIDirName = "coderabbit-cli"

// BinaryName is the installer's binary name.
var BinaryName = func() string {
	if runtime.GOOS == "windows" {
		return "coderabbit.exe"
	}
	return "coderabbit"
}()

func init() {
	// load_preferences switches coderabbit_cli_source to "path" when only a
	// system install exists (maybe_auto_select_system_coderabbit).
	preferences.RegisterCLISourceDetector("coderabbit_cli_source", ShouldAutoUseSystem)
}

func cliDir(rt *core.Runtime) string { return filepath.Join(rt.DataDir, CLIDirName) }

// BinaryPath is the Jean-managed coderabbit binary.
func BinaryPath(rt *core.Runtime) string { return filepath.Join(cliDir(rt), BinaryName) }

func ensureCLIDir(rt *core.Runtime) (string, error) {
	dir := cliDir(rt)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("Failed to create CodeRabbit CLI directory: %v", err)
	}
	return dir, nil
}

type sourcePreference int

const (
	sourceMissing sourcePreference = iota
	sourceExplicitJean
	sourceExplicitPath
)

// sourcePreferenceFromJSON reads coderabbit_cli_source without serde
// defaults: absent is missing, "path" is path, any other value is Jean.
func sourcePreferenceFromJSON(prefs map[string]json.RawMessage) sourcePreference {
	value, ok := prefs["coderabbit_cli_source"]
	if !ok {
		return sourceMissing
	}
	var source string
	if json.Unmarshal(value, &source) == nil && source == "path" {
		return sourceExplicitPath
	}
	return sourceExplicitJean
}

func readSourcePreference(rt *core.Runtime) sourcePreference {
	data, err := os.ReadFile(filepath.Join(rt.DataDir, "preferences.json"))
	if err != nil {
		return sourceMissing
	}
	var prefs map[string]json.RawMessage
	if json.Unmarshal(data, &prefs) != nil {
		return sourceMissing
	}
	return sourcePreferenceFromJSON(prefs)
}

func shouldUseSystemPath(source sourcePreference, managedInstalled, systemFound bool) bool {
	switch source {
	case sourceExplicitPath:
		return systemFound
	case sourceExplicitJean:
		return false
	}
	return !managedInstalled && systemFound
}

// FindSystemBinary finds coderabbit on PATH (inside the distro in WSL mode),
// skipping the Jean-managed binary.
func FindSystemBinary(rt *core.Runtime) (string, bool) {
	if wsl := platform.GetWSLConfig(); wsl.Enabled {
		return platform.WSLWhich(wsl.Distro, "coderabbit", "")
	}
	managed, _ := filepath.EvalSymlinks(BinaryPath(rt))
	return platform.FindCLIInHostPath("coderabbit", managed)
}

func managedInstalled(rt *core.Runtime) bool {
	_, err := os.Stat(BinaryPath(rt))
	return err == nil
}

// ShouldAutoUseSystem mirrors should_auto_use_system_coderabbit: no
// Jean-managed install, but one on PATH.
func ShouldAutoUseSystem(rt *core.Runtime) bool {
	if managedInstalled(rt) {
		return false
	}
	_, found := FindSystemBinary(rt)
	return found
}

// ResolveBinary mirrors resolve_coderabbit_binary: the system binary when the
// source says so (or is unset and no managed install exists), else the
// Jean-managed path, which may not exist.
func ResolveBinary(rt *core.Runtime) string {
	source := readSourcePreference(rt)
	system, systemFound := FindSystemBinary(rt)
	if shouldUseSystemPath(source, managedInstalled(rt), systemFound) {
		return system
	}
	if source == sourceExplicitPath {
		log.Printf("coderabbit_cli_source is 'path' but coderabbit was not found in PATH; falling back to Jean-managed binary")
	}
	return BinaryPath(rt)
}
