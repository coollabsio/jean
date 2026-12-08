package platform

import "golang.org/x/sys/unix"

// darwinOpenMax is Darwin's historical OPEN_MAX. The kernel rejects
// RLIM_INFINITY, and values above kern.maxfilesperproc, for RLIMIT_NOFILE.
const darwinOpenMax uint64 = 10240

// nofileTarget picks a soft limit macOS accepts: the hard limit clamped to
// kern.maxfilesperproc, or to OPEN_MAX when the sysctl is unavailable.
func nofileTarget(max uint64) uint64 {
	if n, err := unix.SysctlUint32("kern.maxfilesperproc"); err == nil && n > 0 {
		return min(max, uint64(n))
	}
	if max == 0 || max == unix.RLIM_INFINITY {
		return darwinOpenMax
	}
	return min(max, darwinOpenMax)
}

func nofileFallback(target, oldCur uint64) (uint64, bool) {
	return darwinOpenMax, target > darwinOpenMax && oldCur < darwinOpenMax
}
