package window

import (
	"os"
	"runtime"
	"strings"
)

// ApplyLinuxWebKitEnv sets the WebKitGTK environment of src-tauri
// platform/linux_webkit.rs before the web view starts (issues #100, #129).
// Variables the user set stay as they are. MyGo already turns the DMA-BUF
// renderer off unless WEBKIT_DISABLE_DMABUF_RENDERER is set, as Rust did.
//
//   - JEAN_SAFE_GRAPHICS=1: WEBKIT_DISABLE_COMPOSITING_MODE=1 (software
//     compositing, slow on low-power CPUs, so opt-in).
//   - JEAN_FORCE_X11=1: GDK_BACKEND=x11, except in an AppImage, whose AppRun
//     hooks choose the backend.
func ApplyLinuxWebKitEnv() {
	if runtime.GOOS != "linux" {
		return
	}
	for key, value := range linuxWebKitEnv(os.LookupEnv) {
		_ = os.Setenv(key, value)
	}
}

// linuxWebKitEnv returns the variables to set.
func linuxWebKitEnv(lookup func(string) (string, bool)) map[string]string {
	get := func(key string) string { v, _ := lookup(key); return v }
	unset := func(key string) bool { _, ok := lookup(key); return !ok }
	set := map[string]string{}

	if isTruthyEnv(get("JEAN_SAFE_GRAPHICS")) && unset("WEBKIT_DISABLE_COMPOSITING_MODE") {
		set["WEBKIT_DISABLE_COMPOSITING_MODE"] = "1"
	}
	isAppImage := !unset("APPIMAGE") || !unset("APPDIR")
	if get("JEAN_FORCE_X11") == "1" && !isAppImage && unset("GDK_BACKEND") {
		set["GDK_BACKEND"] = "x11"
	}
	return set
}

// isTruthyEnv accepts 1, true and yes, in any case.
func isTruthyEnv(value string) bool {
	switch strings.ToLower(value) {
	case "1", "true", "yes":
		return true
	}
	return false
}
