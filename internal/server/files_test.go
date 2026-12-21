package server

import (
	"context"
	"encoding/json"
	"github.com/coollabsio/jean/internal/platform"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/coollabsio/jean"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/projects"
)

// rawGet sends path to the server unmodified (no client-side dot-segment
// or escape normalization), with the test token.
func rawGet(t *testing.T, srv *Server, rawPath string) (int, http.Header, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, srv.URL(), nil)
	if err != nil {
		t.Fatal(err)
	}
	path, query, _ := strings.Cut(rawPath, "?")
	req.URL.Opaque = path
	req.URL.RawQuery = query
	req.Header.Set("Authorization", "Bearer secret")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	return res.StatusCode, res.Header, string(body)
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestAppDataFileRouteStaysInsideAppDataDir(t *testing.T) {
	srv := startTestServer(t)
	dataDir := srv.rt.DataDir
	outside := t.TempDir()
	writeFile(t, filepath.Join(dataDir, "pasted-images", "a b.png"), "png")
	writeFile(t, filepath.Join(filepath.Dir(dataDir), "sibling-secret.txt"), "secret")
	writeFile(t, filepath.Join(outside, "secret.txt"), "secret")
	if err := os.Symlink(outside, filepath.Join(dataDir, "link-out")); err != nil {
		t.Fatal(err)
	}
	escapedAbs := url.PathEscape(filepath.Join(dataDir, "pasted-images", "a b.png"))

	cases := []struct {
		name   string
		path   string
		status int
		body   string
	}{
		{"relative file", "/api/files/pasted-images/a%20b.png", 200, "png"},
		{"persisted absolute path inside app data", "/api/files/" + escapedAbs, 200, "png"},
		{"dot-dot", "/api/files/../sibling-secret.txt", 403, "Access denied"},
		{"encoded dot-dot", "/api/files/%2e%2e/sibling-secret.txt", 403, "Access denied"},
		{"encoded slash dot-dot", "/api/files/pasted-images%2F..%2F..%2Fsibling-secret.txt", 403, "Access denied"},
		{"absolute path outside app data", "/api/files/" + url.PathEscape(filepath.Join(outside, "secret.txt")), 404, "File not found"},
		{"symlink out of app data", "/api/files/link-out/secret.txt", 403, "Access denied"},
		{"missing file", "/api/files/nope.png", 404, "File not found"},
		{"directory", "/api/files/pasted-images", 404, "Not a file"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			status, header, body := rawGet(t, srv, c.path)
			if status != c.status || body != c.body {
				t.Fatalf("GET %s = %d %q, want %d %q", c.path, status, body, c.status, c.body)
			}
			if status == 200 && (header.Get("Content-Type") != "image/png" || header.Get("Cache-Control") != "private, max-age=3600") {
				t.Fatalf("headers = %v", header)
			}
		})
	}
}

func TestFileRoutesRequireAuth(t *testing.T) {
	srv := startTestServer(t)
	writeFile(t, filepath.Join(srv.rt.DataDir, "x.txt"), "x")
	for _, p := range []string{"/api/files/x.txt", "/api/project-files/%2Ftmp%2Fx", "/api/init"} {
		res, err := http.Get(srv.URL() + p)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode != 401 || string(body) != "Invalid token" {
			t.Errorf("GET %s without token = %d %q", p, res.StatusCode, body)
		}
	}
}

func TestProjectFileRouteOnlyServesKnownRootsUnlessDownloading(t *testing.T) {
	srv := startTestServer(t)
	base := t.TempDir()
	project := filepath.Join(base, "project")
	worktree := filepath.Join(base, "worktrees", "wt1")
	folder := filepath.Join(base, "folder")
	writeFile(t, filepath.Join(project, "public", "favicon.png"), "png")
	writeFile(t, filepath.Join(worktree, "logo.svg"), "svg")
	writeFile(t, filepath.Join(project, "track.M4A"), "audio")
	writeFile(t, filepath.Join(worktree, "clip.webm"), "video")
	writeFile(t, filepath.Join(base, "project-other", "favicon.png"), "other")
	writeFile(t, filepath.Join(base, "secret my\"file.txt"), "secret")
	writeFile(t, filepath.Join(folder, "f.png"), "folder")
	if err := os.Symlink(base, filepath.Join(project, "link-out")); err != nil {
		t.Fatal(err)
	}
	data := &projects.ProjectsData{
		Projects: []projects.Project{
			{ID: "p1", Name: "project", Path: project},
			{ID: "f1", Name: "folder", Path: folder, IsFolder: true},
		},
		Worktrees: []projects.Worktree{{ID: "w1", ProjectID: "p1", Name: "wt1", Path: worktree}},
	}
	if err := projects.SaveProjectsData(srv.rt, data); err != nil {
		t.Fatal(err)
	}
	enc := func(p string) string { return "/api/project-files/" + url.PathEscape(p) }

	cases := []struct {
		name   string
		path   string
		status int
		body   string
	}{
		{"audio/mp4", enc(filepath.Join(project, "track.M4A")), 200, "audio"},
		{"video/webm", enc(filepath.Join(worktree, "clip.webm")), 200, "video"},
		{"project file", enc(filepath.Join(project, "public", "favicon.png")), 200, "png"},
		{"worktree file", enc(filepath.Join(worktree, "logo.svg")), 200, "svg"},
		{"relative path", "/api/project-files/" + url.PathEscape("public/favicon.png"), 400, "Expected absolute file path"},
		{"sibling with project prefix", enc(filepath.Join(base, "project-other", "favicon.png")), 403, "Access denied"},
		{"dot-dot out of project", enc(project + "/../secret my\"file.txt"), 403, "Access denied"},
		{"raw dot-dot after encoded root", enc(project) + "/../secret%20my%22file.txt", 403, "Access denied"},
		{"symlink out of project", enc(filepath.Join(project, "link-out", "secret my\"file.txt")), 403, "Access denied"},
		{"folder entries are not roots", enc(filepath.Join(folder, "f.png")), 403, "Access denied"},
		{"directory", enc(project), 404, "Not a file"},
		{"missing", enc(filepath.Join(project, "nope.png")), 404, "File not found"},
		{"download any file", enc(filepath.Join(base, "secret my\"file.txt")) + "?download=true", 200, "secret"},
		{"download must be a bool", enc(filepath.Join(project, "public", "favicon.png")) + "?download=1", 400, "Failed to deserialize query string: download: provided string was not `true` or `false`"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			status, header, body := rawGet(t, srv, c.path)
			if status != c.status || body != c.body {
				t.Fatalf("GET %s = %d %q, want %d %q", c.path, status, body, c.status, c.body)
			}
			if (c.body == "audio" || c.body == "video") && header.Get("Content-Type") != c.name {
				t.Errorf("unexpected media type %q", header.Get("Content-Type"))
			}
			if c.name == "download any file" {
				if got := header.Get("Content-Disposition"); got != "attachment; filename*=UTF-8''secret%20my%22file.txt" {
					t.Fatalf("Content-Disposition = %q", got)
				}
			} else if header.Get("Content-Disposition") != "" {
				t.Fatalf("unexpected Content-Disposition on %s", c.path)
			}
		})
	}
}

func TestPathHelpers(t *testing.T) {
	if !platform.PathWithin("/a/project/x", "/a/project") || platform.PathWithin("/a/project-other/x", "/a/project") || !platform.PathWithin("/x", "/") {
		t.Fatal("pathWithin")
	}
	base := "/tmp/com.jean.desktop"
	if got := resolveAppDataFilePath(base, "/pasted-images/image.png"); got != filepath.Join(base, "pasted-images/image.png") {
		t.Errorf("wildcard path = %s", got)
	}
	if got := resolveAppDataFilePath(base, "/tmp/com.jean.desktop/pasted-images/image.png"); got != filepath.Join(base, "pasted-images/image.png") {
		t.Errorf("persisted absolute path = %s", got)
	}
	if got := attachmentDisposition("/tmp/out/my show\"reel.mp4"); got != "attachment; filename*=UTF-8''my%20show%22reel.mp4" {
		t.Errorf("attachmentDisposition = %s", got)
	}
}

func TestStaticFilesAndSPAFallback(t *testing.T) {
	srv := startTestServer(t)
	cases := []struct {
		path, body, cache string
		status            int
	}{
		{"/", "<html>", "no-store", 200},
		{"/projects/abc", "<html>", "no-store", 200},
		{"/projects/", "<html>", "no-store", 200},
		{"/docs", "docs", "no-cache", 200},
		{"/assets/app-1.js", "js", "public, max-age=31536000, immutable", 200},
		{"/logo.png", "png", "no-cache", 200},
		{"/jean-build.json", `{"webBuildId":"w1","appVersion":"1.0.0"}`, "no-store", 200},
		{"/assets/../logo.png", "Access denied", "", 403},
	}
	for _, c := range cases {
		status, header, body := rawGet(t, srv, c.path)
		if status != c.status || body != c.body || header.Get("Cache-Control") != c.cache {
			t.Errorf("GET %s = %d %q cache %q", c.path, status, body, header.Get("Cache-Control"))
		}
	}
	if status, _, body := rawGet(t, srv, "/api/version"); status != 200 || body != `{"webBuildId":"w1","appVersion":"1.0.0"}` {
		t.Errorf("GET /api/version = %d %s", status, body)
	}
}

func TestJeanDistDirOverridesTheEmbeddedFrontend(t *testing.T) {
	dist := t.TempDir()
	writeFile(t, filepath.Join(dist, "index.html"), "<html>from disk")
	t.Setenv("JEAN_DIST_DIR", dist)
	if data, err := fs.ReadFile(resolveFrontend(), "index.html"); err != nil || string(data) != "<html>from disk" {
		t.Fatalf("override index.html = %q, %v", data, err)
	}

	// A directory without index.html falls back to the embedded frontend.
	t.Setenv("JEAN_DIST_DIR", t.TempDir())
	got, gotErr := fs.ReadFile(resolveFrontend(), "index.html")
	want, wantErr := fs.ReadFile(jean.Frontend(), "index.html")
	if string(got) != string(want) || (gotErr == nil) != (wantErr == nil) {
		t.Fatalf("fallback index.html = %q, %v; embedded %q, %v", got, gotErr, want, wantErr)
	}
}

func TestFrontendMissingAnswersNotFound(t *testing.T) {
	rt, err := core.NewRuntime(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	srv, err := Start(rt, Config{Host: "127.0.0.1", Port: 0, Token: "secret", TokenRequired: true, Frontend: fstest.MapFS{}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Shutdown(context.Background()) })
	if status, _, body := rawGet(t, srv, "/"); status != 404 || !strings.HasPrefix(body, "Frontend assets not found") {
		t.Fatalf("GET / = %d %q", status, body)
	}
}

func TestExternalMediaRange(t *testing.T) {
	srv := startTestServer(t)
	path := filepath.Join(t.TempDir(), "outside.mp4")
	writeFile(t, path, "")
	if err := os.Truncate(path, 1<<32); err != nil {
		t.Fatal(err)
	}
	args, _ := json.Marshal(map[string]string{"path": path})
	raw, err := core.Dispatch(t.Context(), srv.rt, "open_media_preview", args)
	if err != nil {
		t.Fatal(err)
	}
	var id string
	if err := json.Unmarshal(raw, &id); err != nil {
		t.Fatal(err)
	}
	route := "/api/project-files/" + url.PathEscape("media-preview/"+id)
	if status, _, _ := rawGet(t, startTestServer(t), route); status != http.StatusForbidden {
		t.Fatalf("other server returned %d", status)
	}
	req, err := http.NewRequest(http.MethodGet, srv.URL()+route, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Range", "bytes=-3")
	req.Header.Set("Authorization", "Bearer secret")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusPartialContent || res.ContentLength != 3 || res.Header.Get("Content-Range") != "bytes 4294967293-4294967295/4294967296" || res.Header.Get("Content-Type") != "video/mp4" {
		t.Fatalf("range response: %s %v", res.Status, res.Header)
	}
	if err := os.Rename(path, path+".old"); err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, "replacement")
	if status, _, _ := rawGet(t, srv, route); status != http.StatusNotFound {
		t.Fatalf("replacement returned %d", status)
	}
}

func TestStreamedAttachmentAboveLegacyLimit(t *testing.T) {
	srv := startTestServer(t)
	const size = 51 << 20
	// Send a body without a declared length and verify the bytes on disk.
	buf := strings.Repeat("x", 1<<20)
	readers := make([]io.Reader, 51)
	for i := range readers {
		readers[i] = strings.NewReader(buf)
	}
	req, err := http.NewRequest(http.MethodPost, srv.URL()+"/api/pasted-files?filename=clip.mp4", io.MultiReader(readers...))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer secret")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var saved struct {
		Path string
		Size int64
	}
	if err = json.NewDecoder(res.Body).Decode(&saved); err != nil || saved.Size != size || res.StatusCode != 200 {
		t.Fatal(res.Status, saved, err)
	}
	info, err := os.Stat(saved.Path)
	if err != nil || info.Size() != size {
		t.Fatal("incomplete upload", err)
	}
}

func TestLargeImagePreviewRange(t *testing.T) {
	srv := startTestServer(t)
	path := filepath.Join(t.TempDir(), "shot.png")
	writeFile(t, path, "image")
	if err := os.Truncate(path, 11<<20); err != nil {
		t.Fatal(err)
	}
	args, _ := json.Marshal(map[string]string{"path": path})
	raw, err := core.Dispatch(t.Context(), srv.rt, "open_media_preview", args)
	if err != nil {
		t.Fatal(err)
	}
	var id string
	if err = json.Unmarshal(raw, &id); err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodGet, srv.URL()+"/api/project-files/"+url.PathEscape("media-preview/"+id), nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Range", "bytes=0-4")
	req.Header.Set("Authorization", "Bearer secret")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 6))
	if err != nil || string(body) != "image" || res.StatusCode != 206 || res.Header.Get("Content-Type") != "image/png" {
		t.Fatal(res.Status, string(body), err)
	}
}
