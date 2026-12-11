package projects

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestProjectEnvFilesCopy(t *testing.T) {
	h := newHarness(t)
	src := initRepo(t, filepath.Join(t.TempDir(), "src"))
	dst := initRepo(t, filepath.Join(t.TempDir(), "dst"))
	writeFile := func(dir, name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(src, ".env", "A=1\n")
	writeFile(src, ".env.local", "B=2\n")
	writeFile(src, ".envrc", "not allowlisted\n")
	if err := os.Symlink(filepath.Join(src, ".env"), filepath.Join(src, ".env.test")); err != nil {
		t.Fatal(err)
	}
	writeFile(dst, ".env.local", "KEEP=1\n")
	h.save(&ProjectsData{Projects: []Project{
		{ID: "src", Name: "src", Path: src},
		{ID: "dst", Name: "dst", Path: dst},
		{ID: "f1", Name: "folder", IsFolder: true},
	}})

	if got, want := h.mustCall("list_project_env_files", `{"projectId":"src"}`), `[".env",".env.local"]`; got != want {
		t.Fatalf("list = %s, want %s", got, want)
	}
	read := h.mustCall("read_project_env_files", `{"projectId":"src"}`)
	if want := `[{"name":".env","content":"A=1\n"},{"name":".env.local","content":"B=2\n"}]`; read != want {
		t.Fatalf("read = %s, want %s", read, want)
	}

	got := h.mustCall("write_project_env_files", `{"projectId":"dst","files":`+read+`}`)
	if want := `{"written":[".env"],"skipped":[".env.local"]}`; got != want {
		t.Fatalf("write = %s, want %s", got, want)
	}
	if b, _ := os.ReadFile(filepath.Join(dst, ".env.local")); string(b) != "KEEP=1\n" {
		t.Fatalf("existing file was replaced: %q", b)
	}
	info, err := os.Stat(filepath.Join(dst, ".env"))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v, want 0600", info.Mode().Perm())
	}

	for _, bad := range []string{
		`{"projectId":"dst","files":[{"name":"../.env","content":"x"}]}`,
		`{"projectId":"dst","files":[{"name":".bashrc","content":"x"}]}`,
		`{"projectId":"f1","files":[]}`,
		`{"projectId":"missing"}`,
	} {
		cmd := "write_project_env_files"
		if bad == `{"projectId":"missing"}` {
			cmd = "list_project_env_files"
		}
		if _, err := h.call(cmd, bad); err == nil {
			t.Fatalf("%s %s: want error", cmd, bad)
		}
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(dst), ".env")); err == nil {
		t.Fatal("wrote outside the project root")
	}
}
