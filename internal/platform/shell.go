package platform

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// ExecutableExists reports whether name resolves on PATH.
func ExecutableExists(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

// mergeLoginShellPath returns the login-shell PATH entries first, then the
// current entries it does not contain, without empty or duplicate entries.
func mergeLoginShellPath(loginPath, currentPath string) string {
	var entries []string
	for _, entry := range strings.Split(loginPath+":"+currentPath, ":") {
		if entry != "" && !slices.Contains(entries, entry) {
			entries = append(entries, entry)
		}
	}
	return strings.Join(entries, ":")
}

// lastNonEmptyLine returns the last non-blank line of out, trimmed. Shell
// startup files may print notices before the command's own output.
func lastNonEmptyLine(out string) string {
	lines := strings.Split(out, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if line := strings.TrimSpace(lines[i]); line != "" {
			return line
		}
	}
	return ""
}

// withoutVolumesEntries drops PATH entries under /Volumes/ so subprocesses do
// not trigger macOS TCC prompts for removable volumes (mounted DMGs, USB
// drives, network shares).
func withoutVolumesEntries(path string) string {
	entries := strings.Split(path, ":")
	entries = slices.DeleteFunc(entries, func(e string) bool { return strings.Contains(e, "/Volumes/") })
	return strings.Join(entries, ":")
}

// AddFnmNodeToPath appends fnm's default Node.js directory to PATH on
// Windows when PATH has no node.exe. fnm puts Node on PATH only from shell
// profiles, so Jean started from the Start menu cannot find node/npm
// (issue #797). No-op on other platforms, where the login-shell PATH is
// loaded instead.
func AddFnmNodeToPath() {
	if runtime.GOOS != "windows" {
		return
	}
	var fnmDirs []string
	if dir := os.Getenv("FNM_DIR"); dir != "" {
		fnmDirs = append(fnmDirs, dir)
	}
	if dir := os.Getenv("APPDATA"); dir != "" {
		fnmDirs = append(fnmDirs, filepath.Join(dir, "fnm"))
	}
	if dir := os.Getenv("USERPROFILE"); dir != "" {
		fnmDirs = append(fnmDirs, filepath.Join(dir, ".fnm"))
	}
	if path, ok := pathWithFnmDefaultNode(os.Getenv("PATH"), fnmDirs); ok {
		os.Setenv("PATH", path)
	}
}

// pathWithFnmDefaultNode returns path with fnm's default Node.js directory
// appended, or false when path already has node.exe or no fnm default
// version exists.
func pathWithFnmDefaultNode(path string, fnmDirs []string) (string, bool) {
	entries := filepath.SplitList(path)
	for _, dir := range entries {
		if IsFile(filepath.Join(dir, "node.exe")) {
			return "", false
		}
	}
	for _, fnmDir := range fnmDirs {
		nodeDir := filepath.Join(fnmDir, "aliases", "default")
		if IsFile(filepath.Join(nodeDir, "node.exe")) {
			return strings.Join(append(entries, nodeDir), string(os.PathListSeparator)), true
		}
	}
	return "", false
}
