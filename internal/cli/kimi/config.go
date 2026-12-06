package kimi

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// Port of jean-core/src/kimi_cli/config.rs.

// CLIDirName is the directory under the app data dir that holds the
// Jean-managed npm install of Kimi Code.
const CLIDirName = "kimi-code-cli"

// fallbackBinary is the bare tool name used when nothing resolves.
const fallbackBinary = "kimi"

var managedBinaryName, managedCandidates = func() (string, []string) {
	if runtime.GOOS == "windows" {
		return "kimi.cmd", []string{"kimi.cmd", "kimi.exe", "kimi.bat"}
	}
	return "kimi", []string{"kimi"}
}()

type sourcePreference int

const (
	sourceMissing sourcePreference = iota
	sourceJean
	sourcePath
)

func cliDir(rt *core.Runtime) string { return filepath.Join(rt.DataDir, CLIDirName) }

func managedBinDir(rt *core.Runtime) string {
	return filepath.Join(cliDir(rt), "node_modules", ".bin")
}

// cliBinaryPath is <app data>/kimi-code-cli/node_modules/.bin/<kimi shim>.
func cliBinaryPath(rt *core.Runtime) string {
	return filepath.Join(managedBinDir(rt), managedBinaryName)
}

func findManagedBinary(rt *core.Runtime) (string, bool) {
	for _, name := range managedCandidates {
		if path := filepath.Join(managedBinDir(rt), name); platform.Exists(path) {
			return path, true
		}
	}
	return "", false
}

// readSourcePreference reads kimi_cli_source from the raw preferences file,
// so a missing key is distinguishable from the "jean" default.
func readSourcePreference(rt *core.Runtime) sourcePreference {
	data, err := os.ReadFile(filepath.Join(rt.DataDir, "preferences.json"))
	if err != nil {
		return sourceMissing
	}
	var prefs map[string]json.RawMessage
	if json.Unmarshal(data, &prefs) != nil {
		return sourceMissing
	}
	raw, ok := prefs["kimi_cli_source"]
	if !ok {
		return sourceMissing
	}
	var source string
	if json.Unmarshal(raw, &source) == nil && source == "path" {
		return sourcePath
	}
	return sourceJean
}

func findSystemBinary(rt *core.Runtime) (string, bool) {
	managed, ok := findManagedBinary(rt)
	if !ok {
		managed = cliBinaryPath(rt)
	}
	d := platform.DetectCLIInPath("kimi", canonicalPath(managed), "")
	return d.Path, d.Path != ""
}

// ResolveBinary resolves the Kimi Code binary (Rust resolve_cli_binary).
// kimi_cli_source "path" uses the system PATH binary; with no stored source a
// system binary wins when present; otherwise the Jean-managed npm install.
func ResolveBinary(rt *core.Runtime) string {
	if wsl := platform.GetWSLConfig(); wsl.Enabled {
		if unixPath, ok := platform.WSLWhich(wsl.Distro, "kimi", ""); ok {
			return unixPath
		}
		return fallbackBinary
	}

	system, systemFound := findSystemBinary(rt)
	switch pref := readSourcePreference(rt); {
	case pref == sourcePath && systemFound, pref == sourceMissing && systemFound:
		return system
	case pref == sourcePath:
		return fallbackBinary
	}
	if managed, ok := findManagedBinary(rt); ok {
		return managed
	}
	return cliBinaryPath(rt)
}

// BinaryExists reports whether a resolved Kimi path exists, looking bare
// names up on PATH.
func BinaryExists(path string) bool {
	if filepath.IsAbs(path) {
		return platform.Exists(path)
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
