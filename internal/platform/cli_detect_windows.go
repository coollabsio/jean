package platform

// FindCLIInHostPath finds tool with `where` on the Windows host, preferring a
// launchable .exe/.cmd/.bat shim and skipping jeanManaged ("" skips nothing).
// WSL callers use WSLWhich instead.
func FindCLIInHostPath(tool, jeanManaged string) (string, bool) {
	path, ok := detectHostCLI(tool, jeanManaged)
	if !ok || !Exists(path) {
		return "", false
	}
	return path, true
}

func detectHostCLI(tool, jeanManaged string) (string, bool) {
	out, err := SilentCommand("where", tool).Output()
	if err != nil {
		return "", false
	}
	return SelectCLICandidate(string(out), true, jeanManaged)
}
