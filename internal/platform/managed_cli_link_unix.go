//go:build unix

package platform

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

func userCLILinkPath(tool string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", errors.New("Could not determine the home directory")
	}
	return filepath.Join(home, ".local", "bin", tool), nil
}

// createOrReplaceLauncher points the symlink link at managedBinary. It never
// replaces a regular file the user put there.
func createOrReplaceLauncher(link, managedBinary string) error {
	target, readErr := os.Readlink(link)
	if readErr == nil && target == managedBinary {
		return nil
	}
	parent := filepath.Dir(link)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return fmt.Errorf("Failed to create %s: %w", parent, err)
	}
	if _, err := os.Lstat(link); err == nil {
		if readErr != nil {
			return fmt.Errorf("Refusing to replace non-symlink launcher %s", link)
		}
		if err := os.Remove(link); err != nil {
			return fmt.Errorf("Failed to replace %s: %w", link, err)
		}
	}
	if err := os.Symlink(managedBinary, link); err != nil {
		return fmt.Errorf("Failed to link %s: %w", link, err)
	}
	return nil
}
