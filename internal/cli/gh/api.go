package gh

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode"

	"github.com/coollabsio/jean/internal/cli/glab"
	"github.com/coollabsio/jean/internal/cli/tea"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/preferences"
)

// Package direction: gh imports glab and tea (AppendSystemPrompt adds the
// GitLab and Gitea guidance too); neither imports gh.

// CLIDirName is the directory under the app data dir that holds the
// Jean-managed gh binary.
const CLIDirName = "gh-cli"

// binaryNameUnix is the binary name inside a WSL distro.
const binaryNameUnix = "gh"

// BinaryName is the gh binary file name on this OS.
var BinaryName = func() string {
	if runtime.GOOS == "windows" {
		return "gh.exe"
	}
	return "gh"
}()

// CLIDir is <app data>/gh-cli.
func CLIDir(rt *core.Runtime) string { return filepath.Join(rt.DataDir, CLIDirName) }

// ManagedBinaryPath is the Jean-managed gh binary.
func ManagedBinaryPath(rt *core.Runtime) string { return filepath.Join(CLIDir(rt), BinaryName) }

// wslBinaryPath is the Unix path of the Jean-managed gh inside a WSL distro.
func wslBinaryPath(distro string) (string, error) {
	home, err := platform.GetWSLHomeDir(distro)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s/.local/share/jean/%s/%s", home, CLIDirName, binaryNameUnix), nil
}

// sourceIsPath reports whether the gh_cli_source preference is "path". It
// parses preferences.json directly, without migrations, and treats any read
// or parse failure as "jean".
func sourceIsPath(rt *core.Runtime) bool {
	data, err := os.ReadFile(filepath.Join(rt.DataDir, "preferences.json"))
	if err != nil {
		return false
	}
	var p preferences.AppPreferences
	return json.Unmarshal(data, &p) == nil && p.GHCLISource == "path"
}

// ResolveBinary returns gh from PATH when the
// gh_cli_source preference is "path" and one is found, else the Jean-managed
// binary (its Unix path inside the distro in WSL mode).
func ResolveBinary(rt *core.Runtime) string {
	wsl := platform.GetWSLConfig()
	if sourceIsPath(rt) {
		if wsl.Enabled {
			managed, _ := wslBinaryPath(wsl.Distro)
			if p, ok := platform.WSLWhich(wsl.Distro, "gh", managed); ok {
				return p
			}
		} else if p, ok := platform.FindCLIInHostPath("gh", ""); ok {
			return p
		}
		log.Printf("gh_cli_source is 'path' but could not find gh in PATH, falling back to Jean-managed binary")
	}
	if wsl.Enabled {
		if p, err := wslBinaryPath(wsl.Distro); err == nil {
			return p
		}
		return binaryNameUnix
	}
	return ManagedBinaryPath(rt)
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

// ResolveAvailableBinary returns the binary to run, or ok=false when it is
// not installed.
func ResolveAvailableBinary(rt *core.Runtime) (path string, ok bool) {
	path = ResolveBinary(rt)
	if !installed(path) {
		return "", false
	}
	return path, true
}

// UnavailableInstruction is the system prompt block for a missing gh.
const UnavailableInstruction = "## GitHub CLI\n" +
	"- GitHub CLI (`gh`) is not installed in this environment.\n" +
	"- Do NOT run `gh` or other GitHub CLI commands; they will fail.\n" +
	"- Skip GitHub issue, PR, discussion, and Actions discovery unless the user provides that context another way.\n" +
	"- Prefer local git for remotes/branches. For GitLab or other hosts, use that host's tools if available."

// GitHubDiscoverySectionMarker is the heading older global system prompts use
// for post-change GitHub discovery.
const GitHubDiscoverySectionMarker = "## GitHub Issue and Discussion Discovery"

// StripGitHubDiscoverySection removes the GitHub Issue/Discussion Discovery
// section (up to the next H2) from prompt.
func StripGitHubDiscoverySection(prompt string) string {
	start := strings.Index(prompt, GitHubDiscoverySectionMarker)
	if start < 0 {
		return prompt
	}
	afterMarker := prompt[start+len(GitHubDiscoverySectionMarker):]
	sectionEnd := len(afterMarker)
	if i := strings.Index(afterMarker, "\n## "); i >= 0 {
		sectionEnd = i + 1
	}
	end := start + len(GitHubDiscoverySectionMarker) + sectionEnd

	before := strings.TrimRightFunc(prompt[:start], unicode.IsSpace)
	after := strings.TrimLeftFunc(prompt[end:], unicode.IsSpace)
	switch {
	case before == "":
		return after
	case after == "":
		return before
	}
	return before + "\n\n" + after
}

// AppendSystemPrompt adds GitHub, GitLab and Gitea CLI guidance based on
// which binaries are installed.
func AppendSystemPrompt(rt *core.Runtime, parts *[]string) {
	path, ok := ResolveAvailableBinary(rt)
	appendGHPrompt(parts, path, ok)
	glabPath, glabOK := glab.ResolveAvailableBinary(rt)
	glab.AppendPrompt(parts, glabPath, glabOK)
	teaPath, teaOK := tea.ResolveAvailableBinary(rt)
	tea.AppendPrompt(parts, teaPath, teaOK)
}

func appendGHPrompt(parts *[]string, path string, ok bool) {
	switch {
	case ok && path != "gh":
		*parts = append(*parts, fmt.Sprintf(
			"When running GitHub CLI commands for GitHub remotes, use the full path to the embedded binary: %s\n"+
				"Do NOT use bare `gh` — always use the full path above.\n"+
				"Do not use `gh` for GitLab or Gitea remotes.", path))
	case ok:
	default:
		for i, part := range *parts {
			(*parts)[i] = StripGitHubDiscoverySection(part)
		}
		*parts = append(*parts, UnavailableInstruction)
	}
}
