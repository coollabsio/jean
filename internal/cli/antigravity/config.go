package antigravity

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

// CLIDirName is the Jean-managed install directory under the app data dir.
const CLIDirName = "antigravity-cli"

// ManagedCLIBinaryName is the official binary name, agy.
var ManagedCLIBinaryName = func() string {
	if runtime.GOOS == "windows" {
		return "agy.exe"
	}
	return "agy"
}()

func cliDir(rt *core.Runtime) string { return filepath.Join(rt.DataDir, CLIDirName) }

func ensureCLIDir(rt *core.Runtime) (string, error) {
	dir := cliDir(rt)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("Failed to create Antigravity CLI directory: %v", err)
	}
	return dir, nil
}

// CLIBinaryPath is the Jean-managed agy binary.
func CLIBinaryPath(rt *core.Runtime) string {
	return filepath.Join(cliDir(rt), ManagedCLIBinaryName)
}

type sourcePreference int

const (
	sourceMissing sourcePreference = iota
	sourceJean
	sourcePath
)

// readSourcePreference reads antigravity_cli_source (legacy key
// gemini_cli_source) straight from preferences.json. Any present value other
// than "path" means Jean.
func readSourcePreference(rt *core.Runtime) sourcePreference {
	data, err := os.ReadFile(filepath.Join(rt.DataDir, "preferences.json"))
	if err != nil {
		return sourceMissing
	}
	var prefs map[string]json.RawMessage
	if json.Unmarshal(data, &prefs) != nil {
		return sourceMissing
	}
	value, ok := prefs["antigravity_cli_source"]
	if !ok {
		if value, ok = prefs["gemini_cli_source"]; !ok {
			return sourceMissing
		}
	}
	var source string
	if json.Unmarshal(value, &source) == nil && source == "path" {
		return sourcePath
	}
	return sourceJean
}

// FindSystemBinary finds agy (or antigravity) on PATH, skipping the
// Jean-managed binary.
func FindSystemBinary(rt *core.Runtime) (string, bool) {
	managed, _ := filepath.EvalSymlinks(CLIBinaryPath(rt))
	for _, name := range []string{"agy", "antigravity"} {
		if found := platform.DetectCLIInPath(name, managed, ""); found.Path != "" {
			return found.Path, true
		}
	}
	return "", false
}

// ResolveBinary mirrors antigravity_cli::resolve_cli_binary. In WSL mode it
// is the distro's agy. Otherwise an explicit "path" source uses PATH, a
// missing source prefers PATH, and "jean" uses the managed binary. It falls
// back to the bare name "agy".
func ResolveBinary(rt *core.Runtime) string {
	if wsl := platform.GetWSLConfig(); wsl.Enabled {
		if path, ok := platform.WSLWhich(wsl.Distro, "agy", ""); ok {
			return path
		}
		return "agy"
	}
	system, systemFound := FindSystemBinary(rt)
	switch readSourcePreference(rt) {
	case sourcePath:
		if systemFound {
			return system
		}
		return "agy"
	case sourceMissing:
		if systemFound {
			return system
		}
	}
	if managed := CLIBinaryPath(rt); platform.Exists(managed) {
		return managed
	}
	return "agy"
}

// BinaryExists reports whether an absolute path exists or a bare name is on
// PATH.
func BinaryExists(path string) bool {
	if filepath.IsAbs(path) {
		return platform.Exists(path)
	}
	_, err := exec.LookPath(path)
	return err == nil
}
