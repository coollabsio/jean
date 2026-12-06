// Package platform holds OS helpers shared by all modules. It mirrors
// jean-core/src/platform.
package platform

import (
	"fmt"
	"sync/atomic"
)

// allowNativeOpen is the explicit opt-in for native open actions over the
// HTTP/WebSocket transport. Set via --allow-native-open /
// JEAN_ALLOW_NATIVE_OPEN=1, or automatically when the desktop app hosts Web
// Access (GUI-capable process).
var allowNativeOpen atomic.Bool

// SetAllowNativeOpen enables or disables the native-open opt-in for the
// headless/web transport.
func SetAllowNativeOpen(enabled bool) { allowNativeOpen.Store(enabled) }

// AllowNativeOpenEnabled reports whether native open was explicitly enabled
// (CLI/env or desktop host).
func AllowNativeOpenEnabled() bool { return allowNativeOpen.Load() }

// NativeOpenAllowed reports whether HTTP dispatch may spawn local file
// managers, editors, or terminals: when explicitly enabled, or when Jean runs
// under WSL (it can launch Windows host tools such as explorer.exe).
func NativeOpenAllowed() bool { return AllowNativeOpenEnabled() || IsRunningInWSL() }

// EnsureNativeOpenAllowed rejects native open commands unless NativeOpenAllowed.
func EnsureNativeOpenAllowed(action string) error {
	if NativeOpenAllowed() {
		return nil
	}
	return fmt.Errorf("Opening %s is only available in the desktop app, under WSL, or with --allow-native-open", action)
}
