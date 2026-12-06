package platform

import (
	"log"
	"os"
	"os/exec"
)

// FixLinuxPath loads the user's interactive login-shell PATH.
//
// systemd services and desktop launchers start Jean with a minimal PATH that
// misses entries added by shell startup files (~/.bun/bin, mise, nvm). Entries
// already on PATH (such as tools bundled in an AppImage) are kept after the
// login-shell entries.
func FixLinuxPath() {
	shell := GetDefaultShell()
	out, err := exec.Command(shell, "-l", "-i", "-c", "/usr/bin/printenv PATH").Output()
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			log.Printf("Could not load PATH from login shell %s: %v", shell, exitErr.ProcessState)
		} else {
			log.Printf("Could not start login shell %s to load PATH: %v", shell, err)
		}
		return
	}
	// printenv is the final command, so its last non-empty line is PATH.
	if path := lastNonEmptyLine(string(out)); path != "" {
		os.Setenv("PATH", mergeLoginShellPath(path, os.Getenv("PATH")))
	}
}

// FixMacOSPath is a no-op off macOS.
func FixMacOSPath() {}

// EnsureMacOSPath is a no-op off macOS.
func EnsureMacOSPath() {}

func ensureLoginPath() {}
