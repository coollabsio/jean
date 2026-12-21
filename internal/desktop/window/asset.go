package window

import (
	"iter"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"

	"github.com/coollabsio/jean/internal/chat/files"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/projects"
)

// AssetScheme serves local media to the main window:
// asset://localhost/<URL-encoded absolute path> (on Windows,
// http://asset.localhost/<path>, where WebView2 serves custom schemes).
// convertFileSrc in src/lib/transport.ts builds these URLs.
const AssetScheme = "asset"

// assetTypes lists allowed images. Audio and video use platform.MediaType.
// Never serve HTML or scripts from this trusted scheme.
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
		rt: rt,
		mainPage: func(p *mygo.Page) bool {
			w := mainWindow.Load()
			return p != nil && w != nil && p == w.Page()
		},
		scope: func() assetScope {
			return assetScope{roots: assetRoots(rt), home: canonicalHome()}
		},
	})
}

type assetHandler struct {
	rt *core.Runtime
	// mainPage reports whether the requesting page is the main window's.
	// Embedded browser tabs (other sites) are child windows and fail it.
	mainPage func(*mygo.Page) bool
	// scope says where files may be served from.
	scope func() assetScope
}

// assetScope is where the asset scheme serves media from.
type assetScope struct {
	// roots yields canonical directories whose whole tree is served.
	roots iter.Seq[string]
	// home is the canonical home directory. Images in a .jean/images
	// directory below it are served; "" serves none.
	home string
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
	if id, ok := strings.CutPrefix(r.URL.Path, "/media-preview/"); ok {
		files.ServeMediaPreview(h.rt, w, r, id)
		return
	}
	// r.URL.Path is decoded: "//home/u/a.png", or "/C:\Users\u\a.png".
	path, contentType, status := resolveAsset(strings.TrimPrefix(r.URL.Path, "/"), h.scope())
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

// resolveAsset returns the canonical path of the media file the page asks
// for, and its content type, or the status that refuses it. The path must
// be absolute, an allowed type, and a regular file whose canonical path
// (symlinks and ".." resolved) is inside one of the scope's roots or a
// .jean/images directory below its home. The roots are only read once the
// path names an existing media file outside such a directory.
func resolveAsset(path string, scope assetScope) (canonical, contentType string, status int) {
	if !filepath.IsAbs(path) {
		return "", "", http.StatusBadRequest
	}
	canonical, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", "", http.StatusNotFound
	}
	contentType, image := assetTypes[strings.ToLower(filepath.Ext(canonical))]
	if !image {
		contentType = platform.MediaType(canonical)
	}
	if contentType == "" {
		return "", "", http.StatusForbidden
	}
	if info, err := os.Stat(canonical); err != nil || !info.Mode().IsRegular() {
		return "", "", http.StatusNotFound
	}
	if image && inLegacyImagesDir(canonical, scope.home) {
		return canonical, contentType, http.StatusOK
	}
	for root := range scope.roots {
		if platform.PathWithin(canonical, root) {
			return canonical, contentType, http.StatusOK
		}
	}
	return "", "", http.StatusForbidden
}

// inLegacyImagesDir reports whether canonical is a file in a .jean/images
// directory below home. Jean saved pasted images there before they moved to
// the app data dir, and old chats still show them. The Rust app allowed
// **/.jean/images/** anywhere; home bounds it, as Jean made these
// directories in projects and worktrees. Known roots are served whole
// already, so bounding by them would allow nothing more.
func inLegacyImagesDir(canonical, home string) bool {
	if home == "" || !platform.PathWithin(canonical, home) {
		return false
	}
	rel, err := filepath.Rel(home, canonical)
	if err != nil {
		return false
	}
	parts := strings.Split(rel, string(filepath.Separator))
	// The last part is the file, so .jean/images must come before it.
	for i := 0; i+2 < len(parts); i++ {
		if parts[i] == ".jean" && parts[i+1] == "images" {
			return true
		}
	}
	return false
}

// canonicalHome is the canonical home directory, or "" when unknown.
func canonicalHome() string {
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return ""
	}
	c, err := filepath.EvalSymlinks(home)
	if err != nil {
		return ""
	}
	return c
}

// assetRoots yields the canonical directories served whole: the app data
// dir and every project and worktree, as web access serves them
// (/api/files and /api/project-files, see internal/server/files.go), then
// the directory of each project's new worktrees. The Rust app allowed
// these: $APPDATA, every project path, every worktrees_dir and ~/jean.
// Projects load only if the data dir did not match.
func assetRoots(rt *core.Runtime) iter.Seq[string] {
	return func(yield func(string) bool) {
		if c, err := filepath.EvalSymlinks(rt.DataDir); err == nil && !yield(c) {
			return
		}
		for _, load := range []func(*core.Runtime) ([]string, error){projects.KnownRoots, projects.ProjectWorktreesRoots} {
			dirs, err := load(rt)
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
}
