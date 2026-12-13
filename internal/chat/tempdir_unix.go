//go:build !windows

package chat

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"syscall"
)

// agentTempRoot is the folder the global system prompt tells agents to use
// for their temporary files, in a subfolder named after the worktree folder.
const agentTempRoot = "/tmp/jean"

// ensureAgentTempRoot creates root with mode 0700 when Jean starts, so other
// users cannot read the agents' temporary files. /tmp is shared: a root that
// is a symlink or that another user owns is refused.
func ensureAgentTempRoot(root string) error {
	if err := os.Mkdir(root, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	info, err := os.Lstat(root)
	if err != nil {
		return err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !info.IsDir() || !ok || int(stat.Uid) != os.Getuid() {
		return fmt.Errorf("%s is not a folder owned by this user", root)
	}
	return os.Chmod(root, 0o700)
}
