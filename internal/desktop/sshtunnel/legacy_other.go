//go:build !windows

package sshtunnel

import (
	"errors"
	"syscall"
)

// macOS: entries from earlier Jean versions already use MyGo's service and
// account. Linux: earlier versions kept tokens in secrets.json only.
func legacyKeyringGet(string) (string, bool) { return "", false }
func legacyKeyringDelete(string)             {}

func isAddrInUse(err error) bool { return errors.Is(err, syscall.EADDRINUSE) }
