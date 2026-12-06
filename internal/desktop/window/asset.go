package window

import (
	"iter"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/projects"
)

// AssetScheme serves local images to the main window:
// asset://localhost/<URL-encoded absolute path> (on Windows,
// http://asset.localhost/<path>, where WebView2 serves custom schemes).
// convertFileSrc in src/lib/transport.ts builds these URLs.
const AssetScheme = "asset"

// assetTypes are the file types the asset scheme serves: the images Jean
// shows (pasted images, avatars, diff previews). Nothing else, so no page
// HTML or script ever loads from this trusted scheme.
var assetTypes = map[string]string{
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".gif":  "image/gif",
	".webp": "image/webp",
	".svg":  "image/svg+xml",
	".bmp":  "image/bmp",
	".ico":  "image/x-icon",
	".avif": "image/avif",
}

// HandleAssetScheme registers the asset scheme. Call it before the main
// window is created: MyGo gives a window only the schemes registered then.
func HandleAssetScheme(rt *core.Runtime) error {
	return mygo.Protocol.Handle(AssetScheme, &assetHandler{
		mainPage: func(p *mygo.Page) bool {
			w := mainWindow.Load()
			return p != nil && w != nil && p == w.Page()
		},
		roots: func() iter.Seq[string] { return assetRoots(rt) },
	})
}

type assetHandler struct {
	// mainPage reports whether the requesting page is the main window's.
	// Embedded browser tabs (other sites) are child windows and fail it.
	mainPage func(*mygo.Page) bool
	// roots yields the directories files may be served from.
	roots func() iter.Seq[string]
}

func (h *assetHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !h.mainPage(mygo.CallerPage(r.Context())) {
		http.Error(w, "Access denied", http.StatusForbidden)
		return
	}
	// r.URL.Path is decoded: "//home/u/a.png", or "/C:\Users\u\a.png".
	path, contentType, status := resolveAsset(strings.TrimPrefix(r.URL.Path, "/"), h.roots())
	if status != http.StatusOK {
		http.Error(w, http.StatusText(status), status)
		return
	}
	f, err := os.Open(path)
	if err != nil {
		http.Error(w, "File not found", http.StatusNotFound)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		http.Error(w, "File not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	// An SVG opened as a document runs no script and loads nothing.
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeContent(w, r, "", info.ModTime(), f)
}

// resolveAsset returns the canonical path of the image file the page asks
// for, and its content type, or the status that refuses it. The path must
// be absolute, an image type, and a regular file whose canonical path
// (symlinks and ".." resolved) is inside one of the roots' canonical paths.
// roots is only read once the path names an existing image file.
func resolveAsset(path string, roots iter.Seq[string]) (canonical, contentType string, status int) {
	if !filepath.IsAbs(path) {
		return "", "", http.StatusBadRequest
	}
	canonical, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", "", http.StatusNotFound
	}
	contentType, ok := assetTypes[strings.ToLower(filepath.Ext(canonical))]
	if !ok {
		return "", "", http.StatusForbidden
	}
	if info, err := os.Stat(canonical); err != nil || !info.Mode().IsRegular() {
		return "", "", http.StatusNotFound
	}
	for root := range roots {
		if platform.PathWithin(canonical, root) {
			return canonical, contentType, http.StatusOK
		}
	}
	return "", "", http.StatusForbidden
}

// assetRoots yields the canonical directories web access serves files
// from: the app data dir (/api/files), then every project and worktree
// (/api/project-files), see internal/server/files.go. Projects load only if
// the data dir did not match.
func assetRoots(rt *core.Runtime) iter.Seq[string] {
	return func(yield func(string) bool) {
		if c, err := filepath.EvalSymlinks(rt.DataDir); err == nil && !yield(c) {
			return
		}
		dirs, err := projects.KnownRoots(rt)
		if err != nil {
			log.Printf("window: load projects for asset request: %v", err)
			return
		}
		for _, dir := range dirs {
			if !yield(dir) {
				return
			}
		}
	}
}
