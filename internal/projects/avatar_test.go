package projects

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/platform"
)

func TestProjectAvatarReplacementsGetAFreshFileName(t *testing.T) {
	first := avatarDestinationName("project-1", "png")
	second := avatarDestinationName("project-1", "png")
	if first == second || !isProjectAvatarFile(first, "project-1") || !isProjectAvatarFile("project-1.png", "project-1") || isProjectAvatarFile(first, "project-10") {
		t.Fatal(first, second)
	}
	if isProjectAvatarFile("project-1-notauuid.png", "project-1") {
		t.Fatal("non-uuid suffix matched")
	}
}

func TestSetAndRemoveProjectAvatar(t *testing.T) {
	h := newHarness(t)
	repo := t.TempDir()
	h.save(&ProjectsData{Projects: []Project{{ID: "p1", Name: "p", Path: repo}, {ID: "p10", Name: "q", Path: t.TempDir()}}})
	avatars := filepath.Join(h.rt.DataDir, "avatars")
	os.MkdirAll(avatars, 0o755)
	os.WriteFile(filepath.Join(avatars, "p1.png"), []byte("legacy"), 0o644)
	os.WriteFile(filepath.Join(avatars, "p10.png"), []byte("other"), 0o644)

	args := func(data, mime string) string {
		return argsJSON(t, map[string]string{"projectId": "p1", "data": data, "mimeType": mime})
	}
	png := base64.StdEncoding.EncodeToString([]byte("PNGDATA"))
	if _, err := h.call("set_project_avatar", args(png, "image/bmp")); err == nil || err.Error() != "Unsupported avatar image type: image/bmp" {
		t.Fatal(err)
	}
	if _, err := h.call("set_project_avatar", args("!!", "image/png")); err == nil || !strings.HasPrefix(err.Error(), "Failed to decode avatar image data: ") {
		t.Fatal(err)
	}
	if _, err := h.call("set_project_avatar", argsJSON(t, map[string]string{"projectId": "nope", "data": png, "mimeType": "image/png"})); err == nil || err.Error() != "Project not found: nope" {
		t.Fatal(err)
	}

	h.takeEvents()
	var p Project
	json.Unmarshal([]byte(h.mustCall("set_project_avatar", args(png, "image/png"))), &p)
	rel := deref(p.AvatarPath)
	if !strings.HasPrefix(rel, "avatars/p1-") || !strings.HasSuffix(rel, ".png") {
		t.Fatal(rel)
	}
	if b, _ := os.ReadFile(filepath.Join(h.rt.DataDir, rel)); string(b) != "PNGDATA" {
		t.Fatalf("%q", b)
	}
	if platform.Exists(filepath.Join(avatars, "p1.png")) || !platform.Exists(filepath.Join(avatars, "p10.png")) {
		t.Fatal("only p1's previous avatars are dropped")
	}
	if ev := h.takeEvents(); !reflect.DeepEqual(ev, []string{projectsInvalidated}) {
		t.Fatalf("events %v", ev)
	}

	// Removing falls back to the icon detected in the project.
	os.WriteFile(filepath.Join(repo, "favicon.png"), []byte("x"), 0o644)
	p = Project{}
	json.Unmarshal([]byte(h.mustCall("remove_project_avatar", `{"projectId":"p1"}`)), &p)
	if p.AvatarPath != nil || deref(p.DefaultAvatarPath) != filepath.Join(repo, "favicon.png") {
		t.Fatalf("%+v", p)
	}
	if platform.Exists(filepath.Join(h.rt.DataDir, rel)) || h.load().FindProject("p1").AvatarPath != nil {
		t.Fatal("avatar not removed")
	}
	if ev := h.takeEvents(); len(ev) != 0 {
		t.Fatalf("Rust remove_project_avatar emits nothing: %v", ev)
	}
}
