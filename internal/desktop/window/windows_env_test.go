package window

import (
	"path/filepath"
	"testing"

	"github.com/coollabsio/jean/internal/core"
)

func TestWebView2UserDataFolder(t *testing.T) {
	lookup := func(vars map[string]string) func(string) (string, bool) {
		return func(key string) (string, bool) { v, ok := vars[key]; return v, ok }
	}
	cases := []struct {
		name string
		vars map[string]string
		want string
	}{
		{"Jean 1.0 folder", map[string]string{"LOCALAPPDATA": `C:\Users\a\AppData\Local`}, filepath.Join(`C:\Users\a\AppData\Local`, core.DataDirName)},
		{"user value stays", map[string]string{"LOCALAPPDATA": `C:\x`, "WEBVIEW2_USER_DATA_FOLDER": `D:\wv`}, ""},
		{"no LOCALAPPDATA", map[string]string{}, ""},
	}
	for _, tc := range cases {
		if got := webView2UserDataFolder(lookup(tc.vars)); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}
