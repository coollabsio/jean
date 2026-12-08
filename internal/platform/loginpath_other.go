//go:build !darwin && !linux

package platform

// FixLinuxPath is a no-op off Linux.
func FixLinuxPath() {}

// FixMacOSPath is a no-op off macOS.
func FixMacOSPath() {}

// EnsureMacOSPath is a no-op off macOS.
func EnsureMacOSPath() {}

func ensureLoginPath() {}
