package files

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestReadFileContent(t *testing.T) {
	h := newHarness(t)
	dir := t.TempDir()
	text := writeFile(t, filepath.Join(dir, "a.go"), "package a\n")
	if got := h.mustCall("read_file_content", map[string]any{"path": text}); got != `"package a\n"` {
		t.Fatal(got)
	}
	bin := writeFile(t, filepath.Join(dir, "a.bin"), "\x00\xff")
	h.wantErr("read_file_content", map[string]any{"path": bin}, "Binary file cannot be previewed")
	missing := filepath.Join(dir, "nope")
	h.wantErr("read_file_content", map[string]any{"path": missing}, "File not found: "+missing)
	h.wantErr("read_file_base64", map[string]any{"path": missing}, "File not found: "+missing)

	huge := filepath.Join(dir, "huge")
	if err := os.WriteFile(huge, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(huge, maxPreviewSize+1); err != nil {
		t.Fatal(err)
	}
	h.wantErr("read_file_content", map[string]any{"path": huge}, "File too large: 10485761 bytes (max 10485760 bytes)")
	h.wantErr("read_file_base64", map[string]any{"path": huge}, "File too large: 10485761 bytes (max 10485760 bytes)")
}

// /dev/zero reports size 0, so a size check alone passes and the read never
// ends. The capped read refuses it instead.
func TestReadFileContentStopsAtCapOnEndlessFiles(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no /dev/zero")
	}
	h := newHarness(t)
	h.wantErr("read_file_base64", map[string]any{"path": "/dev/zero"}, "File too large: 10485761 bytes (max 10485760 bytes)")
}

// read_file_content, read_file_base64 and write_file_content take any path
// (no base directory). These tests pin that contract.
func TestFilePreviewCommandsAcceptAnyPath(t *testing.T) {
	h := newHarness(t)
	dir := t.TempDir()
	target := writeFile(t, filepath.Join(dir, "outside.txt"), "secret")
	traversal := rawPath(h.rt.DataDir, "..", filepath.Base(dir), "outside.txt")
	if filepath.Dir(h.rt.DataDir) != filepath.Dir(dir) {
		t.Skip("temp dirs not siblings")
	}
	if got := h.mustCall("read_file_content", map[string]any{"path": traversal}); got != `"secret"` {
		t.Fatal(got)
	}
	link := symlink(t, target, filepath.Join(h.rt.DataDir, "link"))
	h.mustCall("write_file_content", map[string]any{"path": link, "content": "over"})
	if readFile(t, target) != "over" {
		t.Fatal("write must follow the symlink like std::fs::write")
	}
}

func TestWriteFileContent(t *testing.T) {
	h := newHarness(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "new.txt")
	if got := h.mustCall("write_file_content", map[string]any{"path": path, "content": "hi"}); got != "null" {
		t.Fatal(got)
	}
	if readFile(t, path) != "hi" {
		t.Fatal("not written")
	}
	// The write does not create parent folders.
	if _, err := h.call("write_file_content", map[string]any{"path": filepath.Join(dir, "no", "x"), "content": ""}); err == nil ||
		!strings.HasPrefix(err.Error(), "Failed to write file: ") {
		t.Fatalf("got %v", err)
	}
	h.wantErr("write_file_content", map[string]any{"path": path, "content": strings.Repeat("x", maxPreviewSize+1)},
		"Content too large: 10485761 bytes (max 10485760 bytes)")
}

func TestReadPlanFile(t *testing.T) {
	h := newHarness(t)
	home := t.TempDir()
	plan := writeFile(t, filepath.Join(home, ".claude", "plans", "p.md"), "# Plan")
	if got := h.mustCall("read_plan_file", map[string]any{"path": plan}); got != `"# Plan"` {
		t.Fatal(got)
	}
	outside := writeFile(t, filepath.Join(home, "secret.md"), "secret")
	h.wantErr("read_plan_file", map[string]any{"path": outside}, "Invalid path: must be within ~/.claude/plans/ directory")
	notMD := writeFile(t, filepath.Join(home, ".claude", "plans", "p.txt"), "x")
	h.wantErr("read_plan_file", map[string]any{"path": notMD}, "Invalid path: must be a .md file")
	h.wantErr("read_plan_file", map[string]any{"path": filepath.Join(home, ".claude", "plans-evil", "p.md")},
		"Invalid path: must be within ~/.claude/plans/ directory")

	// Known gap: the check is a substring test, so ".." escapes it for .md files.
	escape := rawPath(home, ".claude", "plans", "..", "..", "secret.md")
	if got := h.mustCall("read_plan_file", map[string]any{"path": escape}); got != `"secret"` {
		t.Fatal(got)
	}
}

func TestFileExists(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "shot.png")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]bool{file: true, dir: false, filepath.Join(dir, "gone.png"): false} {
		if got, err := fileExistsCmd(t.Context(), nil, pathArgs{Path: path}); err != nil || got != want {
			t.Errorf("%s = %v, %v; want %v", path, got, err, want)
		}
	}
}
