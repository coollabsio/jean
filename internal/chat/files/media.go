package files

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/coollabsio/jean/internal/core"
)

// A preview grants range reads of one image, video or audio file. Keep only
// metadata between requests, so a closed player cannot leak a file handle.
type mediaPreview struct {
	rt      *core.Runtime
	path    string
	info    os.FileInfo
	expires time.Time
}

var previewMu sync.Mutex
var previews = make(map[string]mediaPreview)

const previewLifetime = 12 * time.Hour

func openMediaPreview(_ context.Context, rt *core.Runtime, a pathArgs) (string, error) {
	if !filepath.IsAbs(a.Path) || mimeTypeFromPath(a.Path) == "application/octet-stream" {
		return "", errors.New("Expected an absolute media file path")
	}
	path, err := filepath.EvalSymlinks(a.Path)
	if err != nil || mimeTypeFromPath(path) == "application/octet-stream" {
		return "", errors.New("Invalid media file")
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return "", errors.New("Not a regular media file")
	}
	previewMu.Lock()
	defer previewMu.Unlock()
	now := time.Now()
	var oldest string
	for id, p := range previews {
		if !p.expires.After(now) {
			delete(previews, id)
			continue
		}
		if oldest == "" || p.expires.Before(previews[oldest].expires) {
			oldest = id
		}
	}
	if len(previews) >= 256 {
		delete(previews, oldest)
	}
	id := rand.Text()
	previews[id] = mediaPreview{rt, path, info, now.Add(previewLifetime)}
	return id, nil
}

// ServeMediaPreview runs after the main-window or Web Access auth check.
// The request supplies only an opaque ID. Never open a path from the URL.
func ServeMediaPreview(rt *core.Runtime, w http.ResponseWriter, r *http.Request, id string) {
	previewMu.Lock()
	p, ok := previews[id]
	if ok && p.rt == rt && time.Now().Before(p.expires) {
		p.expires = time.Now().Add(previewLifetime)
		previews[id] = p
	} else {
		ok = false
	}
	previewMu.Unlock()
	if !ok {
		http.Error(w, "Invalid media preview", http.StatusForbidden)
		return
	}
	f, err := os.Open(p.path)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || !os.SameFile(info, p.info) {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", mimeTypeFromPath(p.path))
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	http.ServeContent(w, r, "", info.ModTime(), f)
}
