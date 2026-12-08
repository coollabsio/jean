package cursor

import (
	"os"
	"path/filepath"
	"runtime"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// Cursor's current CLI entrypoint is `agent`; `cursor-agent` is the
// backwards-compatible, unambiguous alias. Resolution prefers `cursor-agent`
// so an unrelated binary named `agent` (e.g. grok builds) is not picked up.
const (
	cliToolName       = "agent"
	legacyCLIToolName = "cursor-agent"
)

// cliToolCandidates are the bare tool names for PATH and WSL lookups, in
// preference order.
var cliToolCandidates = [2]string{legacyCLIToolName, cliToolName}

func exeName(tool string) string {
	if runtime.GOOS == "windows" {
		return tool + ".exe"
	}
	return tool
}

// localInstallCandidates is the official installer's ~/.local/bin layout.
func localInstallCandidates(home string) []string {
	bin := filepath.Join(home, ".local", "bin")
	return []string{filepath.Join(bin, exeName(legacyCLIToolName)), filepath.Join(bin, exeName(cliToolName))}
}

// windowsInstallDirCandidates is the native Windows installer layout
// (%LOCALAPPDATA%\cursor-agent). Jean's PATH is not refreshed until restart,
// so the directory is checked directly.
func windowsInstallDirCandidates(localAppData string) []string {
	dir := filepath.Join(localAppData, "cursor-agent")
	return []string{
		filepath.Join(dir, "cursor-agent.exe"),
		filepath.Join(dir, "cursor-agent.cmd"),
		filepath.Join(dir, "agent.exe"),
		filepath.Join(dir, "agent.cmd"),
	}
}

// ResolveBinary mirrors resolve_cli_binary: the Cursor Agent binary on the
// system PATH (inside the distro in WSL mode), then the installer's known
// directories, else the bare `agent` name, which does not exist.
func ResolveBinary(*core.Runtime) string {
	if wsl := platform.GetWSLConfig(); wsl.Enabled {
		for _, tool := range cliToolCandidates {
			if unixPath, ok := platform.WSLWhich(wsl.Distro, tool, ""); ok {
				return unixPath
			}
		}
		return cliToolName
	}

	for _, tool := range cliToolCandidates {
		if path, ok := platform.FindCLIInHostPath(tool, ""); ok {
			return path
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		if path, ok := firstFile(localInstallCandidates(home)); ok {
			return path
		}
	}
	if runtime.GOOS == "windows" {
		if localAppData, err := os.UserCacheDir(); err == nil {
			if path, ok := firstFile(windowsInstallDirCandidates(localAppData)); ok {
				return path
			}
		}
	}
	return exeName(cliToolName)
}

func firstFile(paths []string) (string, bool) {
	for _, p := range paths {
		if info, err := os.Stat(p); err == nil && info.Mode().IsRegular() {
			return p, true
		}
	}
	return "", false
}
