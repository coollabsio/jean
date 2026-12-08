package platform

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// userCLILinkPath is in WindowsApps, which is on the standard per-user PATH.
// A .cmd launcher needs neither Developer Mode nor administrator access,
// unlike a symlink.
func userCLILinkPath(tool string) (string, error) {
	local := os.Getenv("LOCALAPPDATA")
	if local == "" {
		return "", errors.New("LOCALAPPDATA is not set")
	}
	return filepath.Join(local, "Microsoft", "WindowsApps", tool+".cmd"), nil
}

func createOrReplaceLauncher(link, managedBinary string) error {
	parent := filepath.Dir(link)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return fmt.Errorf("Failed to create %s: %w", parent, err)
	}
	target := strings.ReplaceAll(managedBinary, "%", "%%")
	contents := "@echo off\r\n\"" + target + "\" %*\r\n"
	if err := os.WriteFile(link, []byte(contents), 0o666); err != nil {
		return fmt.Errorf("Failed to write %s: %w", link, err)
	}
	return nil
}

// EnsureManagedCLILinkInWSL symlinks managedBinary to ~/.local/bin/<tool>
// inside distro when the distro has no other installation of tool. It
// reports whether it created the link.
func EnsureManagedCLILinkInWSL(distro, tool, managedBinary string) (bool, error) {
	if _, found := WSLWhich(distro, tool, managedBinary); found {
		return false, nil
	}
	script := `test -x "$1" && mkdir -p "$HOME/.local/bin" && ln -sfn "$1" "$HOME/.local/bin/$2"`
	_, err := SilentCommand("wsl.exe", "-d", distro, "--", "bash", "-lc", script, "jean-cli-link", managedBinary, tool).Output()
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			return false, errors.New(strings.TrimSpace(string(exitErr.Stderr)))
		}
		return false, fmt.Errorf("Failed to run WSL: %w", err)
	}
	return true, nil
}
