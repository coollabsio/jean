package grok

import (
	"encoding/json"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// Port of jean-core/src/grok_cli/config.rs.

// CLIDirName is the directory under the app data dir that holds the
// Jean-managed npm install of Grok.
const CLIDirName = "grok-cli"

// cliBinaryName is the bare Grok binary name, also the last-resort fallback.
var cliBinaryName = onWindows("grok.exe", "grok")

// managedBinaryName is the npm shim Jean installs under node_modules/.bin.
var managedBinaryName = onWindows("grok.cmd", cliBinaryName)

var managedBinaryCandidates = func() []string {
	if runtime.GOOS == "windows" {
		return []string{"grok.cmd", "grok.exe", "grok.bat"}
	}
	return []string{cliBinaryName}
}()

func onWindows(windows, other string) string {
	if runtime.GOOS == "windows" {
		return windows
	}
	return other
}

// cliToolCandidates are the names searched on the user's PATH.
var cliToolCandidates = []string{"grok"}

// sourcePreference is the stored grok_cli_source preference.
type sourcePreference int

const (
	sourceMissing sourcePreference = iota
	sourceExplicitJean
	sourceExplicitPath
)

func cliDir(rt *core.Runtime) string { return filepath.Join(rt.DataDir, CLIDirName) }

func managedBinDir(dir string) string { return filepath.Join(dir, "node_modules", ".bin") }

func managedBinaryPathFromDir(dir string) string {
	return filepath.Join(managedBinDir(dir), managedBinaryName)
}

// cliBinaryPath is <app data>/grok-cli/node_modules/.bin/<grok shim>.
func cliBinaryPath(rt *core.Runtime) string { return managedBinaryPathFromDir(cliDir(rt)) }

func findManagedBinary(rt *core.Runtime) (string, bool) {
	bin := managedBinDir(cliDir(rt))
	for _, candidate := range managedBinaryCandidates {
		if path := filepath.Join(bin, candidate); platform.Exists(path) {
			return path, true
		}
	}
	return "", false
}

// readSourcePreference reads grok_cli_source from the raw preferences file,
// so a missing key is distinguishable from the "jean" default.
func readSourcePreference(rt *core.Runtime) sourcePreference {
	data, err := os.ReadFile(filepath.Join(rt.DataDir, "preferences.json"))
	if err != nil {
		return sourceMissing
	}
	return sourcePreferenceFromJSON(data)
}

func sourcePreferenceFromJSON(data []byte) sourcePreference {
	var prefs map[string]json.RawMessage
	if json.Unmarshal(data, &prefs) != nil {
		return sourceMissing
	}
	raw, ok := prefs["grok_cli_source"]
	if !ok {
		return sourceMissing
	}
	var source string
	if json.Unmarshal(raw, &source) == nil && source == "path" {
		return sourceExplicitPath
	}
	return sourceExplicitJean
}

func shouldUseSystemPath(pref sourcePreference, systemFound bool) bool {
	switch pref {
	case sourceExplicitJean:
		return false
	default:
		// Missing is migration-safe: old preferences lacked a Grok source
		// field and used PATH-only installs.
		return systemFound
	}
}

func findSystemBinary(rt *core.Runtime) (string, bool) {
	managed, ok := findManagedBinary(rt)
	if !ok {
		managed = cliBinaryPath(rt)
	}
	jeanManaged := canonicalPath(managed)
	for _, candidate := range cliToolCandidates {
		if d := platform.DetectCLIInPath(candidate, jeanManaged, ""); d.Found && d.Path != "" {
			return d.Path, true
		}
	}
	return "", false
}

// ResolveBinary resolves the Grok binary (Rust resolve_cli_binary). With
// grok_cli_source "path" (or no stored source) a system PATH binary wins;
// otherwise it is the Jean-managed npm install under app data.
func ResolveBinary(rt *core.Runtime) string {
	if wsl := platform.GetWSLConfig(); wsl.Enabled {
		if unixPath, ok := platform.WSLWhich(wsl.Distro, "grok", ""); ok {
			return unixPath
		}
		return cliBinaryName
	}

	pref := readSourcePreference(rt)
	systemPath, systemFound := findSystemBinary(rt)
	if shouldUseSystemPath(pref, systemFound) {
		return systemPath
	}
	if pref == sourceExplicitPath {
		log.Printf("grok_cli_source is 'path' but Grok was not found in PATH; falling back to Jean-managed binary")
	}
	if managed, ok := findManagedBinary(rt); ok {
		return managed
	}
	return cliBinaryPath(rt)
}

// BinaryExists reports whether a resolved Grok path or tool name exists. A
// bare name is looked up on PATH, inside the WSL distro in WSL mode.
func BinaryExists(path string) bool {
	if filepath.IsAbs(path) {
		return platform.Exists(path)
	}
	if wsl := platform.GetWSLConfig(); wsl.Enabled {
		return platform.CheckWSLTool(wsl.Distro, path)
	}
	_, err := exec.LookPath(path)
	return err == nil
}

// canonicalPath resolves symlinks like std::fs::canonicalize, or returns ""
// when path does not exist.
func canonicalPath(path string) string {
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
