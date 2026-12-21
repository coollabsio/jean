//go:build !windows

package platform

import "golang.org/x/sys/unix"

// AvailableBytes reports space available to the current user, excluding reserved blocks.
func AvailableBytes(dir string) (uint64, error) {
	var stat unix.Statfs_t
	if err := unix.Statfs(dir, &stat); err != nil {
		return 0, err
	}
	return uint64(stat.Bavail) * uint64(stat.Bsize), nil
}
