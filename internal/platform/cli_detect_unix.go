//go:build unix

package platform

// FindCLIInHostPath finds tool with `which`, then with `command -v` in the
// user's login shell, skipping jeanManaged ("" skips nothing).
func FindCLIInHostPath(tool, jeanManaged string) (string, bool) {
	return findCLIInUnixPath(tool, jeanManaged)
}

func detectHostCLI(tool, jeanManaged string) (string, bool) {
	return findCLIInUnixPath(tool, jeanManaged)
}

func findCLIInUnixPath(tool, jeanManaged string) (string, bool) {
	if out, err := SilentCommand("which", tool).Output(); err == nil {
		if path, ok := SelectCLICandidate(string(out), false, jeanManaged); ok && Exists(path) {
			return path, true
		}
	}
	return findCLIInUnixLoginShell(tool, GetDefaultShell(), jeanManaged)
}

// findCLIInUnixLoginShell asks an interactive login shell for tool, so PATH
// entries from shell startup files (bun, mise, nvm) count. Startup notices
// may precede the answer, so the last non-empty line is the path.
func findCLIInUnixLoginShell(tool, shell, jeanManaged string) (string, bool) {
	out, err := SilentCommand(shell, "-l", "-i", "-c", `command -v "$1"`, "jean-cli-lookup", tool).Output()
	if err != nil {
		return "", false
	}
	path := lastNonEmptyLine(string(out))
	if path == "" || !IsFile(path) || isJeanManagedCandidate(path, jeanManaged) {
		return "", false
	}
	return path, true
}
