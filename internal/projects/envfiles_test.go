package projects

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func TestEnvFileCopyBetweenProjects(t *testing.T) {
	h := newHarness(t)
	src, dst := t.TempDir(), t.TempDir()
	h.save(&ProjectsData{Projects: []Project{
		{ID: "src", Name: "a", Path: src},
		{ID: "dst", Name: "a", Path: dst},
		{ID: "folder", Name: "f", IsFolder: true},
	}})
	os.WriteFile(filepath.Join(src, ".env"), []byte("TOKEN=1"), 0o644)
	os.WriteFile(filepath.Join(src, ".env.local"), []byte("LOCAL=1"), 0o644)
	os.WriteFile(filepath.Join(src, ".env.backup"), []byte("nope"), 0o644)
	os.Mkdir(filepath.Join(src, "nested"), 0o755)
	os.WriteFile(filepath.Join(src, "nested", ".env"), []byte("nested"), 0o644)
	if runtime.GOOS != "windows" {
		os.Symlink("/etc/passwd", filepath.Join(src, ".env.production"))
	}

	listed := h.mustCall("list_project_env_files", `{"projectId":"src"}`)
	if listed != `[".env",".env.local"]` {
		t.Fatal(listed)
	}
	if out := h.mustCall("list_project_env_files", `{"projectId":"dst"}`); out != `[]` {
		t.Fatal(out)
	}

	for _, names := range []string{`["../.env"]`, `["nested/.env"]`, `[".env.backup"]`} {
		if _, err := h.call("read_project_env_files", `{"projectId":"src","names":`+names+`}`); err == nil || !strings.HasPrefix(err.Error(), "Refusing to copy") {
			t.Fatal(names, err)
		}
	}
	if runtime.GOOS != "windows" {
		if _, err := h.call("read_project_env_files", `{"projectId":"src","names":[".env.production"]}`); err == nil {
			t.Fatal("symlink read")
		}
	}
	for _, id := range []string{"nope", "folder"} {
		if _, err := h.call("list_project_env_files", `{"projectId":"`+id+`"}`); err == nil || err.Error() != "Project not found: "+id {
			t.Fatal(id, err)
		}
	}

	files := h.mustCall("read_project_env_files", `{"projectId":"src","names":`+listed+`}`)
	// An env file already in the target is kept, not replaced.
	os.WriteFile(filepath.Join(dst, ".env.local"), []byte("KEEP=1"), 0o644)
	written := h.mustCall("write_project_env_files", `{"projectId":"dst","files":`+files+`}`)
	if written != `[".env"]` {
		t.Fatal(written)
	}
	got := map[string]string{}
	for _, name := range []string{".env", ".env.local"} {
		b, _ := os.ReadFile(filepath.Join(dst, name))
		got[name] = string(b)
	}
	if !reflect.DeepEqual(got, map[string]string{".env": "TOKEN=1", ".env.local": "KEEP=1"}) {
		t.Fatal(got)
	}
	if runtime.GOOS != "windows" {
		if info, _ := os.Stat(filepath.Join(dst, ".env")); info.Mode().Perm() != 0o600 {
			t.Fatal(info.Mode())
		}
	}

	if _, err := h.call("write_project_env_files", `{"projectId":"dst","files":[{"name":"../x","contents":"x"}]}`); err == nil || !strings.HasPrefix(err.Error(), "Refusing to copy") {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(dst), "x")); err == nil {
		t.Fatal("wrote outside the project")
	}
}
