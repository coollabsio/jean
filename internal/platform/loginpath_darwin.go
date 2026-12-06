package platform

import (
	"os"
	"os/exec"
	"strings"
	"sync"
)

var macOSPathOnce sync.Once

// EnsureMacOSPath loads the login-shell PATH (FixMacOSPath) once. GUI apps on
// macOS do not inherit the shell PATH, so without it claude, codex, git from
// Homebrew, bun, and nvm are not found. SilentCommand calls it.
func EnsureMacOSPath() { macOSPathOnce.Do(FixMacOSPath) }

func ensureLoginPath() { EnsureMacOSPath() }

// FixMacOSPath sets PATH from a login (-l) + interactive (-i) shell, so
// .zprofile and .zshrc entries (bun, nvm) apply. It uses printenv because
// fish prints $PATH space-separated. It uses exec.Command directly, because
// SilentCommand calls back into EnsureMacOSPath.
func FixMacOSPath() {
	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "/bin/zsh"
	}
	out, err := exec.Command(shell, "-l", "-i", "-c", "/usr/bin/printenv PATH").Output()
	if err != nil {
		return
	}
	if path := strings.TrimSpace(string(out)); path != "" {
		os.Setenv("PATH", withoutVolumesEntries(path))
	}
}

// FixLinuxPath is a no-op on macOS.
func FixLinuxPath() {}
