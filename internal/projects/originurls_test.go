package projects

import (
	"path/filepath"
	"testing"
)

func TestGetProjectOriginURLs(t *testing.T) {
	h := newHarness(t)
	withOrigin := initRepo(t, filepath.Join(t.TempDir(), "with-origin"))
	noOrigin := initRepo(t, filepath.Join(t.TempDir(), "no-origin"))
	remoteServer := initRepo(t, filepath.Join(t.TempDir(), "server"))
	gitT(t, withOrigin, "remote", "add", "origin", "https://user:tok@github.com/owner/repo.git")
	gitT(t, remoteServer, "remote", "add", "origin", "git@github.com:owner/other.git")
	h.save(&ProjectsData{Projects: []Project{
		{ID: "p1", Name: "with-origin", Path: withOrigin},
		{ID: "p2", Name: "no-origin", Path: noOrigin},
		{ID: "f1", Name: "folder", IsFolder: true},
		{ID: "p3", Name: "server", Path: remoteServer, Server: &ProjectServer{}},
		{ID: "p4", Name: "missing", Path: filepath.Join(t.TempDir(), "gone")},
	}})

	if got := h.mustCall("get_project_origin_urls", `{}`); got != `{"p1":"https://user:tok@github.com/owner/repo.git"}` {
		t.Fatalf("first = %s", got)
	}

	// Changing a remote rewrites .git/config, so the cached URL is dropped.
	gitT(t, noOrigin, "remote", "add", "origin", "git@gitlab.com:group/app.git")
	gitT(t, withOrigin, "remote", "set-url", "origin", "https://github.com/owner/renamed-repository.git")
	want := `{"p1":"https://github.com/owner/renamed-repository.git","p2":"git@gitlab.com:group/app.git"}`
	if got := h.mustCall("get_project_origin_urls", `{}`); got != want {
		t.Fatalf("after remote changes = %s", got)
	}
	if got := h.mustCall("get_project_origin_urls", `null`); got != want {
		t.Fatalf("cached = %s", got)
	}
}
