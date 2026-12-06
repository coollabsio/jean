//go:build !windows

package platform

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

func keepMode(f *os.File, mode fs.FileMode) error { return f.Chmod(mode.Perm()) }

func replaceFileAtomically(tmp, path string) error { return os.Rename(tmp, path) }

// syncParentDirectory flushes the directory entry update.
func syncParentDirectory(path string) error {
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

// installBinary renames tmp over path. The old inode stays alive for any
// process that still runs it.
func installBinary(tmp, path string) error {
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("Failed to install new file: %w", err)
	}
	return nil
}
