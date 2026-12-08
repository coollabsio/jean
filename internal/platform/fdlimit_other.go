//go:build !darwin && !linux

package platform

// RaiseFDLimit is a no-op: Windows has no per-process fd limit to raise.
func RaiseFDLimit() {}
