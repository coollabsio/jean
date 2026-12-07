package window

import (
	"net/http"
	"os"

	"github.com/egoist/mygo"

	"github.com/coollabsio/jean"
)

// PageScheme serves the main window's page. Jean 1.0 (Tauri) loaded its page
// at tauri://localhost (http://tauri.localhost on Windows, where MyGo serves
// custom schemes the same way). The page keeps remote hosts, themes and other
// client settings in localStorage, which belongs to the page's origin, so the
// window keeps that origin to keep them.
const PageScheme = "tauri"

// HandlePageScheme serves the embedded frontend on PageScheme. Call it before
// the main window is created: MyGo gives a window only the schemes
// registered then.
func HandlePageScheme() error {
	return mygo.Protocol.Handle(PageScheme, withPageCSP(mygo.FileServer(jean.Frontend())))
}

// pageCSP is the main page's Content Security Policy, the one Jean 1.0 had
// without Tauri's ipc: sources. MyGo's bridge (native message handlers and
// script evaluation) is not subject to it. The page connects to remote Jean
// servers (http:, ws:) and shows remote and local images (asset:, which
// WebView2 serves as http://asset.localhost).
const pageCSP = "default-src 'self' 'unsafe-inline' 'unsafe-eval'; " +
	"connect-src 'self' http: https: ws: wss:; " +
	"img-src 'self' asset: http://asset.localhost data: blob: http: https:; " +
	"script-src 'self' 'unsafe-inline' 'unsafe-eval'; " +
	"style-src 'self' 'unsafe-inline'"

func withPageCSP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", pageCSP)
		next.ServeHTTP(w, r)
	})
}

// pageURL is the main window's URL: the dev server's under `mygo dev`, else
// the PageScheme page.
func pageURL(devServer string) string {
	if devServer != "" {
		return "/"
	}
	return PageScheme + "://localhost/"
}

// devServer is the URL `mygo dev` points the app at, or "".
func devServer() string {
	if !mygo.IsDev() {
		return ""
	}
	return os.Getenv("MYGO_DEV_URL")
}
