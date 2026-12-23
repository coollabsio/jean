package window

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/egoist/mygo"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/projects"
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
			_, _, status := resolveAsset(tc.path, assetScope{roots: slices.Values(f.roots())})
			if status != tc.status {
				t.Fatalf("resolveAsset(%q) = %d, want %d", tc.path, status, tc.status)
			}
		})
	}
}

func TestAssetMediaRange(t *testing.T) {
	f := newAssetFixture(t)
	h := &assetHandler{
		mainPage: func(*mygo.Page) bool { return true },
		scope:    func() assetScope { return assetScope{roots: slices.Values(f.roots())} },
	}
	for name, mime := range map[string]string{"clip.MP4": "video/mp4", "song.mp3": "audio/mpeg"} {
		path := filepath.Join(f.root, name)
		if err := os.WriteFile(path, []byte("0123456789"), 0600); err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodGet, "asset://localhost/"+url.PathEscape(path), nil)
		req.Header.Set("Range", "bytes=4-6")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusPartialContent || rec.Header().Get("Content-Type") != mime || rec.Body.String() != "456" {
			t.Errorf("%s: got %d %v %q", name, rec.Code, rec.Header(), rec.Body.String())
		}
	}
}

func TestAssetHandler(t *testing.T) {
	f := newAssetFixture(t)
	handler := func(fromMain bool) *assetHandler {
		return &assetHandler{
			mainPage: func(*mygo.Page) bool { return fromMain },
			scope:    func() assetScope { return assetScope{roots: slices.Values(f.roots())} },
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

func writeImage(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("\x89PNG\r\n\x1a\nimage"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func canonical(t *testing.T, path string) string {
	t.Helper()
	c, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// Images pasted by old Jean versions into <dir>/.jean/images/ load from
// anywhere below home, and nothing else there does.
func TestResolveAssetLegacyImagesDir(t *testing.T) {
	base := canonical(t, t.TempDir())
	home := filepath.Join(base, "home")
	outside := filepath.Join(base, "outside")
	images := filepath.Join(home, "code", "app", ".jean", "images")
	writeImage(t, filepath.Join(images, "a.png"))
	writeImage(t, filepath.Join(images, "sub", "b.png"))
	writeImage(t, filepath.Join(home, ".jean", "images", "c.png"))
	writeImage(t, filepath.Join(images, "notes.txt"))
	writeImage(t, filepath.Join(home, "code", ".jean", "imagesX", "a.png"))
	writeImage(t, filepath.Join(home, "code", ".jeanX", "images", "a.png"))
	writeImage(t, filepath.Join(home, "code", ".jean", "images.png"))
	writeImage(t, filepath.Join(home, "code", "images", ".jean", "a.png"))
	writeImage(t, filepath.Join(outside, ".jean", "images", "a.png"))
	writeImage(t, filepath.Join(outside, "secret.png"))

	type assetCase struct {
		name   string
		path   string
		home   string
		status int
	}
	cases := []assetCase{
		{"image in .jean/images", filepath.Join(images, "a.png"), home, http.StatusOK},
		{"image nested in .jean/images", filepath.Join(images, "sub", "b.png"), home, http.StatusOK},
		{"image in ~/.jean/images", filepath.Join(home, ".jean", "images", "c.png"), home, http.StatusOK},
		{"no home serves none", filepath.Join(images, "a.png"), "", http.StatusForbidden},
		{"non-image in .jean/images", filepath.Join(images, "notes.txt"), home, http.StatusForbidden},
		{".jean/imagesX", filepath.Join(home, "code", ".jean", "imagesX", "a.png"), home, http.StatusForbidden},
		{".jeanX/images", filepath.Join(home, "code", ".jeanX", "images", "a.png"), home, http.StatusForbidden},
		{"file named images.png in .jean", filepath.Join(home, "code", ".jean", "images.png"), home, http.StatusForbidden},
		{"images/.jean reversed", filepath.Join(home, "code", "images", ".jean", "a.png"), home, http.StatusForbidden},
		{".jean/images outside home", filepath.Join(outside, ".jean", "images", "a.png"), home, http.StatusForbidden},
		{"dot-dot out of .jean/images", filepath.Join(images, "..", "..", "..", "..", "..", "outside", "secret.png"), home, http.StatusForbidden},
	}
	if runtime.GOOS != "windows" {
		if err := os.Symlink(filepath.Join(outside, "secret.png"), filepath.Join(images, "evil.png")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(images, "link-out")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(home, "link-out")); err != nil {
			t.Fatal(err)
		}
		cases = append(cases,
			assetCase{"symlinked image out of home", filepath.Join(images, "evil.png"), home, http.StatusForbidden},
			assetCase{"symlinked dir out of home", filepath.Join(images, "link-out", "secret.png"), home, http.StatusForbidden},
			assetCase{"symlink to an outside .jean/images", filepath.Join(home, "link-out", ".jean", "images", "a.png"), home, http.StatusForbidden},
		)
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, status := resolveAsset(tc.path, assetScope{roots: slices.Values([]string{}), home: tc.home})
			if status != tc.status {
				t.Fatalf("resolveAsset(%q) = %d, want %d", tc.path, status, tc.status)
			}
		})
	}
}

// The directory each project's new worktrees go in is served, under ~/jean
// or the project's worktrees_dir, and no other directory there.
func TestAssetRootsServeProjectWorktreesDirs(t *testing.T) {
	base := canonical(t, t.TempDir())
	home := filepath.Join(base, "home")
	custom := filepath.Join(base, "custom")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	rt, err := core.NewRuntime(filepath.Join(base, "data"), "")
	if err != nil {
		t.Fatal(err)
	}
	project := filepath.Join(base, "src", "app")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	data := &projects.ProjectsData{
		Projects: []projects.Project{
			{ID: "p1", Name: "My App", Path: project},
			{ID: "p2", Name: "api", Path: project, WorktreesDir: &custom},
			{ID: "f1", Name: "group", Path: project, IsFolder: true},
		},
	}
	if err := projects.SaveProjectsData(rt, data); err != nil {
		t.Fatal(err)
	}
	jean := filepath.Join(home, "jean")
	cases := []struct {
		name   string
		path   string
		status int
	}{
		{"default worktrees dir", filepath.Join(jean, "My-App", "old-wt", "a.png"), http.StatusOK},
		{"custom worktrees dir", filepath.Join(custom, "api", "old-wt", "a.png"), http.StatusOK},
		{"other dir in ~/jean", filepath.Join(jean, "other", "a.png"), http.StatusForbidden},
		{"file directly in ~/jean", filepath.Join(jean, "a.png"), http.StatusForbidden},
		{"other dir in custom base", filepath.Join(custom, "other", "a.png"), http.StatusForbidden},
		{"custom project not under ~/jean", filepath.Join(jean, "api", "a.png"), http.StatusForbidden},
		{"folder entries have no worktrees dir", filepath.Join(jean, "group", "a.png"), http.StatusForbidden},
		{"sibling with worktrees dir as prefix", filepath.Join(jean, "My-App-other", "a.png"), http.StatusForbidden},
	}
	for _, tc := range cases {
		writeImage(t, tc.path)
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, status := resolveAsset(tc.path, assetScope{roots: assetRoots(rt)})
			if status != tc.status {
				t.Fatalf("resolveAsset(%q) = %d, want %d", tc.path, status, tc.status)
			}
		})
	}
}

func TestExternalAudioRange(t *testing.T) {
	rt, err := core.NewRuntime(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "track.mp3")
	if err := os.WriteFile(path, []byte("0123456789"), 0600); err != nil {
		t.Fatal(err)
	}
	args, _ := json.Marshal(map[string]string{"path": path})
	raw, err := core.Dispatch(t.Context(), rt, "open_media_preview", args)
	if err != nil {
		t.Fatal(err)
	}
	var id string
	if err := json.Unmarshal(raw, &id); err != nil {
		t.Fatal(err)
	}
	for _, main := range []bool{false, true} {
		h := &assetHandler{rt: rt, mainPage: func(*mygo.Page) bool { return main }}
		req := httptest.NewRequest(http.MethodGet, "asset://localhost/"+url.PathEscape("media-preview/"+id), nil)
		req.Header.Set("Range", "bytes=5-7")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if !main && rec.Code != http.StatusForbidden {
			t.Fatalf("child page returned %d", rec.Code)
		}
		if main && (rec.Code != http.StatusPartialContent || rec.Body.String() != "567" || rec.Header().Get("Content-Type") != "audio/mpeg") {
			t.Fatalf("main page returned %d %v %q", rec.Code, rec.Header(), rec.Body.String())
		}
	}
}
