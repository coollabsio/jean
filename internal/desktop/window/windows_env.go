package window

import (
	"os"
	"path/filepath"
	"runtime"

	"github.com/coollabsio/jean/internal/core"
)

// ApplyWindowsWebView2Env keeps WebView2's data where Jean 1.0 (Tauri) kept
// it, %LOCALAPPDATA%\<DataDirName> (WebView2 adds EBWebView), so the page's
// localStorage (remote hosts, themes, client settings) survives the update
// to the Go app. MyGo's own folder is %LOCALAPPDATA%\Jean\WebView2, which is
// also where Jean 1.0's NSIS installer put the app. Call it before the
// first window. A WEBVIEW2_USER_DATA_FOLDER the user set stays.
func ApplyWindowsWebView2Env() {
	if runtime.GOOS != "windows" {
		return
	}
	if dir := webView2UserDataFolder(os.LookupEnv); dir != "" {
		_ = os.Setenv("WEBVIEW2_USER_DATA_FOLDER", dir)
	}
}

// webView2UserDataFolder returns the folder to set, or "" to leave it.
func webView2UserDataFolder(lookup func(string) (string, bool)) string {
	if _, set := lookup("WEBVIEW2_USER_DATA_FOLDER"); set {
		return ""
	}
	localAppData, _ := lookup("LOCALAPPDATA")
	if localAppData == "" {
		return ""
	}
	return filepath.Join(localAppData, core.DataDirName)
}
