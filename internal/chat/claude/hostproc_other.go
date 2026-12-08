//go:build !unix

package claude

import "errors"

func runHost([]string) error {
	return errors.New("Claude host is only supported on Unix-like systems")
}
