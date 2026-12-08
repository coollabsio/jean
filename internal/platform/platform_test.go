package platform

import (
	"strings"
	"testing"
)

func withNativeOpen(t *testing.T, enabled bool) {
	previous := AllowNativeOpenEnabled()
	SetAllowNativeOpen(enabled)
	t.Cleanup(func() { SetAllowNativeOpen(previous) })
}

func TestNativeOpenRespectsExplicitFlag(t *testing.T) {
	withNativeOpen(t, false)
	if got := NativeOpenAllowed(); got != IsRunningInWSL() {
		t.Fatalf("without the flag, NativeOpenAllowed() = %v, want IsRunningInWSL() = %v", got, IsRunningInWSL())
	}
	SetAllowNativeOpen(true)
	if !NativeOpenAllowed() {
		t.Fatal("NativeOpenAllowed() = false with the flag set")
	}
	if err := EnsureNativeOpenAllowed("an editor"); err != nil {
		t.Fatal(err)
	}
}

func TestEnsureNativeOpenMentionsDesktopAppWhenBlocked(t *testing.T) {
	withNativeOpen(t, false)
	if IsRunningInWSL() {
		t.Skip("native open is always allowed under WSL")
	}
	err := EnsureNativeOpenAllowed("a file manager")
	if err == nil || !strings.Contains(err.Error(), "desktop app") || !strings.Contains(err.Error(), "allow-native-open") {
		t.Fatalf("err = %v", err)
	}
}
