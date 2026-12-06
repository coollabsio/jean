package commandcode

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"runtime"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// Port of jean-core/src/commandcode_cli/config.rs.

// CLIDirName is the directory under the app data dir that holds Jean's npm
// install of Command Code.
const CLIDirName = "commandcode-cli"

// legacyCLIBinaryName is the binary name of older Command Code releases.
const legacyCLIBinaryName = "command-code"

// CLIBinaryName is the Command Code binary on PATH: cmd, or cmdc on Windows
// where cmd is the shell.
func CLIBinaryName() string {
	if runtime.GOOS == "windows" {
		return "cmdc"
	}
	return "cmd"
}

// ManagedCLIBinaryName is the npm shim name in node_modules/.bin.
func ManagedCLIBinaryName() string {
	if runtime.GOOS == "windows" {
		return "cmdc.cmd"
	}
	return CLIBinaryName()
}

func managedCLIBinaryCandidates() []string {
	if runtime.GOOS == "windows" {
		return []string{"cmdc.cmd", "cmdc.exe", "cmdc.bat", "cmd.cmd", "cmd.exe", "command-code.cmd", "command-code.exe"}
	}
	return []string{CLIBinaryName(), legacyCLIBinaryName, "cmdc"}
}

func cliToolCandidates() []string {
	if runtime.GOOS == "windows" {
		return []string{"cmdc", "cmd", legacyCLIBinaryName}
	}
	return []string{CLIBinaryName(), legacyCLIBinaryName, "cmdc"}
}

type sourcePreference int

const (
	sourceMissing sourcePreference = iota
	sourceExplicitJean
	sourceExplicitPath
)

// CLIDir is <app data>/commandcode-cli.
func CLIDir(rt *core.Runtime) string { return filepath.Join(rt.DataDir, CLIDirName) }

func managedBinDir(cliDir string) string { return filepath.Join(cliDir, "node_modules", ".bin") }

func managedBinaryPathFromDir(cliDir string) string {
	return filepath.Join(managedBinDir(cliDir), ManagedCLIBinaryName())
}

// BinaryPath is where npm puts the Jean-managed Command Code shim.
func BinaryPath(rt *core.Runtime) string { return managedBinaryPathFromDir(CLIDir(rt)) }

func findManagedBinary(rt *core.Runtime) (string, bool) {
	dir := managedBinDir(CLIDir(rt))
	for _, name := range managedCLIBinaryCandidates() {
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

// sourcePreferenceFromValue reads commandcode_cli_source from the stored
// preferences object: "path" is explicit PATH, any other stored value is
// explicit Jean, and a missing key is Missing.
func sourcePreferenceFromValue(prefs map[string]json.RawMessage) sourcePreference {
	raw, ok := prefs["commandcode_cli_source"]
	if !ok {
		return sourceMissing
	}
	var value string
	if json.Unmarshal(raw, &value) == nil && value == "path" {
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
	return sourcePreferenceFromValue(prefs)
}

// shouldUseSystemPath keeps migration safe for old preferences that lack the
// field: a PATH install is used unless Jean was chosen explicitly.
func shouldUseSystemPath(pref sourcePreference, systemFound bool) bool {
	return pref != sourceExplicitJean && systemFound
}

// FindSystemBinary finds Command Code on PATH under any of its names
// (cmd, command-code, cmdc), skipping Jean's own install.
func FindSystemBinary(rt *core.Runtime) (string, bool) {
	managed, err := filepath.EvalSymlinks(managedOrDefaultPath(rt))
	if err != nil {
		managed = ""
	}
	for _, candidate := range cliToolCandidates() {
		if detection := platform.DetectCLIInPath(candidate, managed, ""); detection.Found && detection.Path != "" {
			return detection.Path, true
		}
	}
	return "", false
}

// ResolveBinary resolves the Command Code binary from commandcode_cli_source.
// "path" (or no saved source) uses a PATH binary when one exists; otherwise
// it is the Jean-managed npm install under app data.
func ResolveBinary(rt *core.Runtime) string {
	pref := readSourcePreference(rt)
	if system, found := FindSystemBinary(rt); shouldUseSystemPath(pref, found) {
		return system
	}
	if pref == sourceExplicitPath {
		log.Printf("commandcode_cli_source is 'path' but Command Code was not found in PATH; falling back to Jean-managed binary")
	}
	return managedOrDefaultPath(rt)
}
