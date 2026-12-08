//go:build !unix

package pi

import "errors"

// hostSupported: the PI RPC host needs Unix sockets. Elsewhere runs spawn
// `pi --mode json` directly and do not survive Jean quitting.
const hostSupported = false

func spawnHost(_, _, _, _, _, _ string, _ []string) (int, string, error) {
	return 0, "", errors.New("PI RPC host is only supported on Unix-like systems")
}

func runHost([]string) error {
	return errors.New("PI RPC host is only supported on Unix-like systems")
}

func abortHost(_, _, _ string) {}
