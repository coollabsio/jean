//go:build !windows

package proc

import "os"

func openForTail(path string) (*os.File, error) { return os.Open(path) }
