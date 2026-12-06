package files

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/platform"
)

func TestSavePastedTextUsesSanitizedCustomFilename(t *testing.T) {
	filename := pastedTextFilename("DOM: Button Save!")
	if !strings.HasPrefix(filename, "dom-button-save-") || !strings.HasSuffix(filename, ".txt") ||
		strings.ContainsAny(filename, "/:") {
		t.Fatal(filename)
	}
	for in, prefix := range map[string]string{
		"":                       "paste-",
		"../../etc/passwd":       "passwd-",
		`C:\Users\me\notes.txt`:  "notes-",
		"---":                    "paste-",
		"a.txt.txt":              "a-",
		"Ünïcode name":           "n-code-name-",
		strings.Repeat("x", 100): strings.Repeat("x", 80) + "-",
	} {
		if got := pastedTextFilename(in); !strings.HasPrefix(got, prefix) {
			t.Errorf("%q -> %q, want prefix %q", in, got, prefix)
		}
	}
}

func TestPastedTextLifecycle(t *testing.T) {
	h := newHarness(t)
	resp := decodeJSON[struct {
		ID, Filename, Path string
		Size               uint64
	}](t, h.mustCall("save_pasted_text", map[string]any{"content": "héllo", "filename": "../../etc/passwd"}))
	if filepath.Dir(resp.Path) != filepath.Join(h.rt.DataDir, "pasted-texts") || !strings.HasPrefix(resp.Filename, "passwd-") || resp.Size != 6 {
		t.Fatalf("save %+v", resp)
	}
	if got := h.mustCall("read_pasted_text", map[string]any{"path": resp.Path}); got != `{"content":"héllo","size":6}` {
		t.Fatalf("read %s", got)
	}
	if got := h.mustCall("update_pasted_text", map[string]any{"path": resp.Path, "content": "bye"}); got != "3" {
		t.Fatalf("update %s", got)
	}
	if readFile(t, resp.Path) != "bye" {
		t.Fatal("update not written")
	}
	h.mustCall("delete_pasted_text", map[string]any{"path": resp.Path})
	if platform.Exists(resp.Path) {
		t.Fatal("not deleted")
	}
	h.wantErr("read_pasted_text", map[string]any{"path": resp.Path}, "Text file not found: "+resp.Path)
	h.wantErr("update_pasted_text", map[string]any{"path": resp.Path, "content": ""}, "Text file not found: "+resp.Path)
	h.mustCall("delete_pasted_text", map[string]any{"path": resp.Path}) // missing is fine

	big := strings.Repeat("x", maxTextSize+1)
	h.wantErr("save_pasted_text", map[string]any{"content": big}, "Text too large: 10485761 bytes. Maximum size: 10485760 bytes (10MB)")
	h.wantErr("update_pasted_text", map[string]any{"path": "x", "content": big}, "Text too large: 10485761 bytes. Maximum size: 10485760 bytes (10MB)")

	legacy := writeFile(t, filepath.Join(t.TempDir(), ".jean", "pastes", "old.txt"), "legacy")
	if got := h.mustCall("read_pasted_text", map[string]any{"path": legacy}); got != `{"content":"legacy","size":6}` {
		t.Fatalf("legacy read %s", got)
	}
}

func TestReadPastedTextRejectsBinaryAndHugeFiles(t *testing.T) {
	h := newHarness(t)
	dir := h.dir("pasted-texts")
	bin := writeFile(t, filepath.Join(dir, "bin.txt"), "\xff\xfe")
	h.wantErr("read_pasted_text", map[string]any{"path": bin}, "Failed to read text file: stream did not contain valid UTF-8")
	huge := filepath.Join(dir, "huge.txt")
	if err := os.WriteFile(huge, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(huge, maxTextSize+1); err != nil {
		t.Fatal(err)
	}
	h.wantErr("read_pasted_text", map[string]any{"path": huge}, "Text file too large: 10485761 bytes. Maximum size: 10485760 bytes (10MB)")
}

// Every pasted image/text command keeps Rust's check: the raw path must
// contain ".jean/<legacy>/" or "<app data>/<dir>/". A path elsewhere is
// refused and left untouched.
func TestPastedCommandsRejectPathsOutsideAllowedDirs(t *testing.T) {
	h := newHarness(t)
	h.dir("pasted-images")
	h.dir("pasted-texts")
	outside := t.TempDir()
	// "pasted-texts-evil" shares a prefix with the real folder.
	sibling := h.dir("pasted-texts-evil")
	for _, cmd := range []string{"delete_pasted_image", "read_pasted_text", "update_pasted_text", "delete_pasted_text"} {
		for _, path := range []string{
			writeFile(t, filepath.Join(outside, cmd+".txt"), "secret"),
			writeFile(t, filepath.Join(sibling, cmd+".txt"), "secret"),
			writeFile(t, filepath.Join(outside, "jean", "pastes", cmd+".txt"), "secret"), // no leading dot
		} {
			h.wantErr(cmd, map[string]any{"path": path, "content": "pwned"}, "Invalid path: must be within allowed directories")
			if readFile(t, path) != "secret" {
				t.Fatalf("%s touched %s", cmd, path)
			}
		}
	}
	// Images and texts do not accept each other's folder.
	text := writeFile(t, filepath.Join(h.rt.DataDir, "pasted-texts", "t.txt"), "t")
	h.wantErr("delete_pasted_image", map[string]any{"path": text}, "Invalid path: must be within allowed directories")
}

// Rust gap, kept for parity (see the port report): the location check is a
// substring test, so ".." after the allowed folder escapes it, and a symlink
// inside the folder is followed.
func TestPastedCommandsFollowRustSubstringCheck(t *testing.T) {
	h := newHarness(t)
	texts := h.dir("pasted-texts")
	victim := writeFile(t, filepath.Join(h.rt.DataDir, "victim.txt"), "secret")
	escape := rawPath(texts, "..", "victim.txt")
	if got := h.mustCall("read_pasted_text", map[string]any{"path": escape}); got != `{"content":"secret","size":6}` {
		t.Fatalf("traversal read %s", got)
	}
	link := symlink(t, victim, filepath.Join(texts, "link.txt"))
	h.mustCall("update_pasted_text", map[string]any{"path": link, "content": "changed"})
	if readFile(t, victim) != "changed" {
		t.Fatal("update through symlink did not write the target, unlike Rust")
	}
	// Deleting the symlink removes the link, not its target.
	h.mustCall("delete_pasted_text", map[string]any{"path": link})
	if platform.Exists(link) || readFile(t, victim) != "changed" {
		t.Fatal("delete must unlink only the symlink")
	}
	h.mustCall("delete_pasted_text", map[string]any{"path": escape})
	if platform.Exists(victim) {
		t.Fatal("traversal delete")
	}
}

func TestPastedDeleteNeverRemovesDirectories(t *testing.T) {
	h := newHarness(t)
	dir := filepath.Join(h.dir("pasted-images"), "sub")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := h.call("delete_pasted_image", map[string]any{"path": dir}); err == nil || !strings.HasPrefix(err.Error(), "Failed to delete image: ") {
		t.Fatalf("got %v", err)
	}
	if !platform.Exists(dir) {
		t.Fatal("directory removed")
	}
}

func TestSavePastedFile(t *testing.T) {
	h := newHarness(t)
	pastes := filepath.Join(h.rt.DataDir, "pasted-texts")
	cases := []struct{ in, filename, onDisk string }{
		{"report.pdf", "report.pdf", "report.pdf"},
		{"../../evil.sh", "evil.sh", "evil.sh"},
		{"/etc/passwd", "passwd", "passwd"},
		{"..", "attachment", "attachment"},
		{"", "attachment", "attachment"},
		{"a b+ü.txt", "a b+ü.txt", "a-b--.txt"},
		{`x\..\y`, `x\..\y`, "x-..-y"},
	}
	for _, c := range cases {
		resp := decodeJSON[struct {
			Filename, Path string
			Size           uint64
		}](t, h.mustCall("save_pasted_file", map[string]any{"data": base64.StdEncoding.EncodeToString([]byte("abc")), "filename": c.in}))
		rel, err := filepath.Rel(pastes, resp.Path)
		if err != nil || !regexp.MustCompile(`^[0-9a-f]{8}/`).MatchString(filepath.ToSlash(rel)) {
			t.Fatalf("%q saved outside its upload folder: %s", c.in, resp.Path)
		}
		if resp.Filename != c.filename || filepath.Base(resp.Path) != c.onDisk || resp.Size != 3 || readFile(t, resp.Path) != "abc" {
			t.Errorf("%q: %+v", c.in, resp)
		}
	}
	long := strings.Repeat("é", 200)
	resp := decodeJSON[struct{ Path string }](t, h.mustCall("save_pasted_file", map[string]any{"data": "", "filename": long}))
	if filepath.Base(resp.Path) != strings.Repeat("-", 160) {
		t.Fatalf("long name %q", filepath.Base(resp.Path))
	}
	if _, err := h.call("save_pasted_file", map[string]any{"data": "%%", "filename": "x"}); err == nil || !strings.HasPrefix(err.Error(), "Invalid base64 data: ") {
		t.Fatalf("bad base64: %v", err)
	}
	if _, err := SavePastedFileBytes(h.rt, make([]byte, MaxFileSize+1), "x"); err == nil ||
		err.Error() != "File too large: 52428801 bytes. Maximum size: 52428800 bytes (50MB)" {
		t.Fatalf("too large: %v", err)
	}
}
