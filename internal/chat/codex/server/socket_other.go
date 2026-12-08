//go:build !unix

package server

import (
	"errors"
	"time"

	"github.com/coollabsio/jean/internal/core"
)

// Windows has no detached socket transport: the stdio child is used.
const socketTransportSupported = false

func waitForSocketReconnect(time.Duration) {}

func ensureRunningSocket(*core.Runtime, string, []string, *activeSessions) error {
	return errors.New("codex app-server socket transport is not supported on this platform")
}
