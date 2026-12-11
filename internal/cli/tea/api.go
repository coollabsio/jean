package tea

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

// This package must not import internal/cli/gh: gh imports tea for its
// system prompt.

// CLIDirName is the directory under the app data dir that holds the
// Jean-managed tea binary.
const CLIDirName = "tea-cli"

// binaryNameUnix is the binary name inside a WSL distro.
const binaryNameUnix = "tea"

// BinaryName is the tea binary file name on this OS.
var BinaryName = func() string {
	if runtime.GOOS == "windows" {
		return "tea.exe"
	}
	return "tea"
}()

// CLIDir is <app data>/tea-cli.
func CLIDir(rt *core.Runtime) string { return filepath.Join(rt.DataDir, CLIDirName) }

// ManagedBinaryPath is the Jean-managed tea binary.
func ManagedBinaryPath(rt *core.Runtime) string { return filepath.Join(CLIDir(rt), BinaryName) }

// wslBinaryPath is the Unix path of the Jean-managed tea inside a WSL distro.
func wslBinaryPath(distro string) (string, error) {
	home, err := platform.GetWSLHomeDir(distro)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s/.local/share/jean/%s/%s", home, CLIDirName, binaryNameUnix), nil
}

// sourceIsPath reports whether the tea_cli_source preference is "path". It
// parses preferences.json directly, without migrations, and treats any read
// or parse failure as "jean".
func sourceIsPath(rt *core.Runtime) bool {
	data, err := os.ReadFile(filepath.Join(rt.DataDir, "preferences.json"))
	if err != nil {
		return false
	}
	var p preferences.AppPreferences
	return json.Unmarshal(data, &p) == nil && p.TeaCLISource == "path"
}

// ResolveBinary returns tea from PATH when the tea_cli_source preference is
// "path" and one is found, else the Jean-managed binary (its Unix path
// inside the distro in WSL mode).
func ResolveBinary(rt *core.Runtime) string {
	wsl := platform.GetWSLConfig()
	if sourceIsPath(rt) {
		var pathBinary string
		var found bool
		if wsl.Enabled {
			managed, _ := wslBinaryPath(wsl.Distro)
			pathBinary, found = platform.WSLWhich(wsl.Distro, "tea", managed)
		} else {
			pathBinary, found = platform.FindCLIInHostPath("tea", "")
		}
		if found {
			return pathBinary
		}
		log.Printf("tea_cli_source is 'path' but could not find tea in PATH, falling back to Jean-managed binary")
	}
	if wsl.Enabled {
		if p, err := wslBinaryPath(wsl.Distro); err == nil {
			return p
		}
		return binaryNameUnix
	}
	return ManagedBinaryPath(rt)
}

// ResolveAvailableBinary returns the binary to run, or ok=false when it is
// not installed.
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

// UnavailableNote is the system prompt block for a missing tea.
const UnavailableNote = "## Gitea CLI\n" +
	"- Gitea CLI (`tea`) is not installed in this environment.\n" +
	"- Do NOT run `tea` or other Gitea CLI commands; they will fail.\n" +
	"- For Gitea, Forgejo, or Codeberg repositories, use local git unless the user provides another way to access the server."

// AppendPrompt adds the Gitea CLI guidance. path/ok is the result of
// ResolveAvailableBinary: a full path adds an instruction to use it, a bare
// "tea" adds nothing, and a missing binary adds UnavailableNote.
func AppendPrompt(parts *[]string, path string, ok bool) {
	switch {
	case ok && path != "tea":
		*parts = append(*parts, fmt.Sprintf(
			"When running Gitea CLI commands for Gitea, Forgejo, or Codeberg remotes, use the full path to the binary: %s\n"+
				"Do NOT use bare `tea` — always use the full path above.\n"+
				"Use `tea` for issues, pull requests (`pulls`), and `tea api` for anything else. Do not use `gh` or `glab` for Gitea remotes.", path))
	case ok:
	default:
		*parts = append(*parts, UnavailableNote)
	}
}
