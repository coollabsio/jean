package window

import (
	"context"
	"iter"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/egoist/mygo"
)

// assetFixture lays out an allowed root with an image, a text file, a
// symlink out of the root, and an image outside it.
type assetFixture struct {
	root, outside string
}

func newAssetFixture(t *testing.T) assetFixture {
	t.Helper()
	base := t.TempDir()
	f := assetFixture{root: filepath.Join(base, "data"), outside: filepath.Join(base, "outside")}
	for _, dir := range []string{filepath.Join(f.root, "pasted-images"), f.root + "-other", f.outside} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write := func(path string) {
		if err := os.WriteFile(path, []byte("\x89PNG\r\n\x1a\nimage"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(f.root, "pasted-images", "a b.png"))
	write(filepath.Join(f.root, "notes.txt"))
	write(filepath.Join(f.outside, "secret.png"))
	write(filepath.Join(f.root+"-other", "a.png"))
	if runtime.GOOS != "windows" {
		if err := os.Symlink(f.outside, filepath.Join(f.root, "link-out")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(f.outside, "secret.png"), filepath.Join(f.root, "pasted-images", "evil.png")); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

func (f assetFixture) roots() []string {
	c, err := filepath.EvalSymlinks(f.root)
	if err != nil {
		panic(err)
	}
	return []string{c}
}

func TestResolveAsset(t *testing.T) {
	f := newAssetFixture(t)
	sep := string(filepath.Separator)
	type assetCase struct {
		name   string
		path   string
		status int
	}
	cases := []assetCase{
		{"image inside root", filepath.Join(f.root, "pasted-images", "a b.png"), http.StatusOK},
		{"relative path", filepath.Join("pasted-images", "a b.png"), http.StatusBadRequest},
		{"dot-dot out of root", f.root + sep + ".." + sep + "outside" + sep + "secret.png", http.StatusForbidden},
		{"dot-dot back into root", f.root + sep + "pasted-images" + sep + ".." + sep + "pasted-images" + sep + "a b.png", http.StatusOK},
		{"absolute path outside root", filepath.Join(f.outside, "secret.png"), http.StatusForbidden},
		{"sibling with root as name prefix", filepath.Join(f.root+"-other", "a.png"), http.StatusForbidden},
		{"non-image inside root", filepath.Join(f.root, "notes.txt"), http.StatusForbidden},
		{"missing file", filepath.Join(f.root, "nope.png"), http.StatusNotFound},
		{"directory", filepath.Join(f.root, "pasted-images"), http.StatusForbidden},
	}
	if runtime.GOOS != "windows" {
		cases = append(cases,
			assetCase{"symlinked dir out of root", filepath.Join(f.root, "link-out", "secret.png"), http.StatusForbidden},
			assetCase{"symlinked image out of root", filepath.Join(f.root, "pasted-images", "evil.png"), http.StatusForbidden},
		)
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, status := resolveAsset(tc.path, slices.Values(f.roots()))
			if status != tc.status {
				t.Fatalf("resolveAsset(%q) = %d, want %d", tc.path, status, tc.status)
			}
		})
	}
}

func TestAssetHandler(t *testing.T) {
	f := newAssetFixture(t)
	handler := func(fromMain bool) *assetHandler {
		return &assetHandler{
			mainPage: func(*mygo.Page) bool { return fromMain },
			roots:    func() iter.Seq[string] { return slices.Values(f.roots()) },
		}
	}
	get := func(h *assetHandler, path string) *httptest.ResponseRecorder {
		// The URL convertFileSrc builds: the absolute path, URL-encoded.
		req := httptest.NewRequestWithContext(context.Background(), http.MethodGet,
			"asset://localhost/"+url.PathEscape(path), nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	image := filepath.Join(f.root, "pasted-images", "a b.png")

	rec := get(handler(true), image)
	if rec.Code != http.StatusOK {
		t.Fatalf("main page: status %d, body %q", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); got != "image/png" {
		t.Errorf("Content-Type = %q, want image/png", got)
	}
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q, want nosniff", got)
	}
	if rec.Body.String() != "\x89PNG\r\n\x1a\nimage" {
		t.Errorf("body = %q", rec.Body.String())
	}

	if rec := get(handler(false), image); rec.Code != http.StatusForbidden {
		t.Errorf("other page (embedded browser tab): status %d, want 403", rec.Code)
	}
	if rec := get(handler(true), filepath.Join(f.outside, "secret.png")); rec.Code != http.StatusForbidden {
		t.Errorf("outside root: status %d, want 403", rec.Code)
	}
}
