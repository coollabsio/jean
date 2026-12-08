package platform

import (
	"os/exec"
	"runtime"
	"slices"
	"strings"
)

// CLIDetection is the result of DetectCLIInPath. Per-CLI commands map it into
// their own wire structs. Empty strings mean unknown.
type CLIDetection struct {
	Found          bool
	Path           string
	Version        string
	PackageManager string
}

// DetectCLIInPath finds tool on the user's PATH.
//
// In WSL mode it resolves the Unix path inside the distro and reads the
// version there; jeanManagedWSL is the Unix path of Jean's own binary, which
// is skipped. Otherwise it uses Windows `where` / Unix `which` (falling back
// to the login shell on Unix); jeanManaged is the canonical path of Jean's
// own binary, which is skipped. Pass "" for either to skip nothing.
func DetectCLIInPath(tool, jeanManaged, jeanManagedWSL string) CLIDetection {
	if wsl := GetWSLConfig(); wsl.Enabled {
		unixPath, ok := WSLWhich(wsl.Distro, tool, jeanManagedWSL)
		if !ok {
			return CLIDetection{}
		}
		version, _ := WSLToolVersion(wsl.Distro, unixPath)
		return CLIDetection{
			Found:          true,
			Path:           unixPath,
			Version:        version,
			PackageManager: WSLDetectPackageManager(unixPath),
		}
	}

	path, ok := detectHostCLI(tool, jeanManaged)
	if !ok {
		return CLIDetection{}
	}
	version := ""
	if out, err := CLICommand(path, "", "--version").Output(); err == nil {
		version = strings.TrimSpace(string(out))
	}
	return CLIDetection{
		Found:          true,
		Path:           path,
		Version:        version,
		PackageManager: DetectPackageManager(path),
	}
}

// PathToolCommand builds a command for a tool Jean expects on PATH (npm, npx,
// node, git) or an already-resolved CLI path.
//
// On Windows a bare npm resolves to an npm.cmd shim, which needs batch-safe
// argument escaping (issue #675), so the name is resolved with `where` and
// launched through HostCLICommand. Paths stay on the Windows host, never in
// WSL, because callers pass host directories (npm install --prefix <app data>).
// Elsewhere the tool is spawned directly.
func PathToolCommand(tool string, args ...string) *exec.Cmd {
	if runtime.GOOS != "windows" {
		return SilentCommand(tool, args...)
	}
	resolved, ok := tool, true
	if !hasDirComponent(tool) {
		resolved, ok = FindCLIInHostPath(tool, "")
	}
	if !ok {
		// Nothing on PATH: spawn bare so callers still surface the OS
		// "not found" error and their own install hint.
		return SilentCommand(tool, args...)
	}
	return HostCLICommand(resolved, "", args...)
}

// SelectCLICandidate picks the path Jean should use from `where`/`which`
// output, skipping jeanManaged ("" skips nothing).
//
// Windows npm installs produce several shims for one command, and the
// extensionless one (for Unix shells) can come first, but CreateProcessW
// cannot run it (os error 193). With preferWindowsExecutable the candidates
// are ranked .exe, .cmd, .bat, extensionless, .ps1, other, and an
// extensionless winner is swapped for an executable sibling when one exists.
func SelectCLICandidate(output string, preferWindowsExecutable bool, jeanManaged string) (string, bool) {
	var candidates []string
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if line != "" && !isJeanManagedCandidate(line, jeanManaged) {
			candidates = append(candidates, line)
		}
	}
	if len(candidates) == 0 {
		return "", false
	}
	if !preferWindowsExecutable {
		return candidates[0], true
	}
	slices.SortStableFunc(candidates, func(a, b string) int {
		return windowsCLICandidateRank(a) - windowsCLICandidateRank(b)
	})
	return PreferWindowsExecutableSibling(candidates[0]), true
}

// PreferWindowsExecutableSibling returns the .exe, .cmd, or .bat sibling of
// an extensionless path when one exists (issues #265, #415).
func PreferWindowsExecutableSibling(path string) string {
	if pathExtension(path) != "" {
		return path
	}
	for _, ext := range []string{"exe", "cmd", "bat"} {
		if candidate := path + "." + ext; IsFile(candidate) {
			return candidate
		}
	}
	return path
}

func isJeanManagedCandidate(path, jeanManaged string) bool {
	if jeanManaged == "" {
		return false
	}
	if path == jeanManaged {
		return true
	}
	canonical, err := canonicalize(path)
	return err == nil && canonical == jeanManaged
}

func windowsCLICandidateRank(path string) int {
	switch strings.ToLower(pathExtension(path)) {
	case "exe":
		return 0
	case "cmd":
		return 1
	case "bat":
		return 2
	case "":
		return 3
	case "ps1":
		return 4
	default:
		return 5
	}
}
