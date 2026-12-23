package platform

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteFileAtomicallyReplacesAnExistingFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	if err := WriteFileAtomically(path, []byte(`{"version":1}`)); err != nil {
		t.Fatal(err)
	}
	if err := WriteFileAtomically(path, []byte(`{"version":2}`)); err != nil {
		t.Fatal(err)
	}
	assertFileContent(t, path, `{"version":2}`)
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "state.json.tmp-") {
			t.Fatalf("temp file left behind: %s", e.Name())
		}
	}
}

func TestWriteFileAtomicallyCreatesParentDirectories(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a", "b", "c.json")
	if err := WriteFileAtomically(path, []byte("x")); err != nil {
		t.Fatal(err)
	}
	assertFileContent(t, path, "x")
}

func TestWriteBinaryFileReplacesTheFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "claude")
	for _, content := range []string{"v1", "v2"} {
		if err := WriteBinaryFrom(path, strings.NewReader(content), nil); err != nil {
			t.Fatal(err)
		}
	}
	assertFileContent(t, path, "v2")
	if Exists(filepath.Join(dir, "claude.tmp")) {
		t.Fatal("claude.tmp left behind")
	}
}

func TestWithExtensionPathRules(t *testing.T) {
	cases := map[string]string{
		"dir/claude":     "dir/claude.tmp",
		"dir/claude.exe": "dir/claude.tmp",
		"dir/a.tar.gz":   "dir/a.tar.tmp",
		"dir/.bashrc":    "dir/.bashrc.tmp",
	}
	for in, want := range cases {
		if got := withExtension(in, "tmp"); got != want {
			t.Errorf("withExtension(%q) = %q, want %q", in, got, want)
		}
	}
}

func assertFileContent(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Fatalf("%s = %q, want %q", path, got, want)
	}
}

func TestCopyFileAtomicallyPreservesDestinationOnShortRead(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "video.mp4")
	if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := CopyFileAtomically(path, strings.NewReader("short"), 100); err == nil {
		t.Fatal("short read accepted")
	}
	assertFileContent(t, path, "original")
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Fatal("partial copy left behind", entries, err)
	}
}
