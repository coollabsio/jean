package glab

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/preferences"
)

// Port of jean-core/src/glab_cli/config.rs. This package must not import
// internal/cli/gh: gh imports glab for its system prompt.

// CLIDirName is the directory under the app data dir that holds the
// Jean-managed glab binary.
const CLIDirName = "glab-cli"

// binaryNameUnix is the binary name inside a WSL distro.
const binaryNameUnix = "glab"

// BinaryName is the glab binary file name on this OS.
var BinaryName = func() string {
	if runtime.GOOS == "windows" {
		return "glab.exe"
	}
	return "glab"
}()

// CLIDir is <app data>/glab-cli.
func CLIDir(rt *core.Runtime) string { return filepath.Join(rt.DataDir, CLIDirName) }

// ManagedBinaryPath is the Jean-managed glab binary (get_glab_cli_binary_path).
func ManagedBinaryPath(rt *core.Runtime) string { return filepath.Join(CLIDir(rt), BinaryName) }

// wslBinaryPath is the Unix path of the Jean-managed glab inside a WSL distro.
func wslBinaryPath(distro string) (string, error) {
	home, err := platform.GetWSLHomeDir(distro)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s/.local/share/jean/%s/%s", home, CLIDirName, binaryNameUnix), nil
}

// sourceIsPath reports whether the glab_cli_source preference is "path". Like
// Rust it parses preferences.json directly, without migrations, and treats
// any read or parse failure as "jean".
func sourceIsPath(rt *core.Runtime) bool {
	data, err := os.ReadFile(filepath.Join(rt.DataDir, "preferences.json"))
	if err != nil {
		return false
	}
	var p preferences.AppPreferences
	return json.Unmarshal(data, &p) == nil && p.GlabCLISource == "path"
}

// ResolveBinary mirrors resolve_glab_binary(): glab from PATH when the
// glab_cli_source preference is "path" and one is found, else the
// Jean-managed binary (its Unix path inside the distro in WSL mode).
func ResolveBinary(rt *core.Runtime) string {
	wsl := platform.GetWSLConfig()
	usePath := sourceIsPath(rt)
	pathBinary, found := "", false
	if usePath {
		if wsl.Enabled {
			managed, _ := wslBinaryPath(wsl.Distro)
			pathBinary, found = platform.WSLWhich(wsl.Distro, "glab", managed)
		} else {
			pathBinary, found = platform.FindCLIInHostPath("glab", "")
		}
		if !found {
			log.Printf("glab_cli_source is 'path' but could not find glab in PATH, falling back to Jean-managed binary")
		}
	}

	managed := ManagedBinaryPath(rt)
	if wsl.Enabled {
		managed = binaryNameUnix
		if p, err := wslBinaryPath(wsl.Distro); err == nil {
			managed = p
		}
	}
	if usePath && found {
		return pathBinary
	}
	return managed
}

// ResolveAvailableBinary mirrors resolve_available_glab_binary(): the binary
// to run, or ok=false when it is not installed.
func ResolveAvailableBinary(rt *core.Runtime) (path string, ok bool) {
	path = ResolveBinary(rt)
	if !installed(path) {
		return "", false
	}
	return path, true
}

// installed reports whether a resolved binary exists (and, in WSL mode, is
// executable inside the distro).
func installed(path string) bool {
	if wsl := platform.GetWSLConfig(); wsl.Enabled {
		if strings.HasPrefix(path, "/") {
			return platform.WSLFileExecutable(wsl.Distro, path)
		}
		return platform.CheckWSLTool(wsl.Distro, path)
	}
	_, err := os.Stat(path)
	return err == nil
}

// UnavailableNote is the system prompt block for a missing glab.
const UnavailableNote = "## GitLab CLI\n" +
	"- GitLab CLI (`glab`) is not installed in this environment.\n" +
	"- Do NOT run `glab` or other GitLab CLI commands; they will fail.\n" +
	"- For GitLab repositories, use local git unless the user provides another way to access GitLab."

// AppendPrompt mirrors append_glab_cli_prompt. path/ok is the result of
// ResolveAvailableBinary: a full path adds an instruction to use it, a bare
// "glab" adds nothing, and a missing binary adds UnavailableNote.
func AppendPrompt(parts *[]string, path string, ok bool) {
	switch {
	case ok && path != "glab":
		*parts = append(*parts, fmt.Sprintf(
			"When running GitLab CLI commands for GitLab remotes, use the full path to the binary: %s\n"+
				"Do NOT use bare `glab` — always use the full path above.\n"+
				"Use `glab` for issues, merge requests (`mr`), and CI. Do not use `gh` for GitLab remotes.", path))
	case ok:
	default:
		*parts = append(*parts, UnavailableNote)
	}
}
