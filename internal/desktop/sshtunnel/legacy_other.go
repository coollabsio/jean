//go:build !windows

package sshtunnel

import (
	"errors"
	"syscall"
)

// macOS: the Rust keyring entries already use MyGo's service and account.
// Linux: Rust kept tokens in secrets.json only.
func legacyKeyringGet(string) (string, bool) { return "", false }
func legacyKeyringDelete(string)             {}

func isAddrInUse(err error) bool { return errors.Is(err, syscall.EADDRINUSE) }
