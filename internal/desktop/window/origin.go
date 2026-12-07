package window

import (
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
	return mygo.Protocol.Handle(PageScheme, mygo.FileServer(jean.Frontend()))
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
