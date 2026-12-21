package files

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/platform"
)

func TestSanitizeForFilename(t *testing.T) {
	for in, want := range map[string]string{
		"My Project!!":     "my-project",
		"/home/me/repo":    "home-me-repo",
		"--a--b--":         "a-b",
		"Café Ünïcode":     "café-Ünïcode",
		"../../etc/passwd": "etc-passwd",
		"":                 "",
		"v2_final.md":      "v2-final-md",
	} {
		if got := sanitizeForFilename(in); got != want {
			t.Errorf("%q -> %q, want %q", in, got, want)
		}
	}
}

func TestSaveAndListSavedContexts(t *testing.T) {
	h := newHarness(t)
	if got := h.mustCall("list_saved_contexts", nil); got != `{"contexts":[]}` {
		t.Fatal(got)
	}
	// The command uses worktreePath as the project name and answers null.
	if got := h.mustCall("save_context_file", map[string]any{"worktreePath": "/w/My Repo", "slug": "Auth Flow", "content": "# ctx"}); got != "null" {
		t.Fatal(got)
	}
	if ev := h.takeEvents(); !reflect.DeepEqual(ev, []string{contextsInvalidated}) {
		t.Fatalf("events %v", ev)
	}
	dir := filepath.Join(h.rt.DataDir, "session-context")
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 || !regexp.MustCompile(`^w-my-repo-\d{10}-auth-flow\.md$`).MatchString(entries[0].Name()) {
		t.Fatalf("saved %v", entries)
	}
	saved := entries[0].Name()

	writeFile(t, filepath.Join(dir, "jean-v1-1700000000-old-notes.md"), "older")
	writeFile(t, filepath.Join(dir, "proj-+123456789-plus.md"), "u64 parse accepts +")
	odd := writeFile(t, filepath.Join(dir, "freeform.md"), "x")
	mtime := time.Unix(1600000000, 0)
	os.Chtimes(odd, mtime, mtime)
	writeFile(t, filepath.Join(dir, "0f8fad5b-d9cb-469f-a165-70867728950e-context-auth.md"), "attached copy")
	writeFile(t, filepath.Join(dir, "notes.txt"), "not md")
	writeFile(t, filepath.Join(dir, ".md"), "dotfile")
	meta := model.SavedContextsMetadata{
		Names:    map[string]string{"jean-v1-1700000000-old-notes.md": "Old notes"},
		Sessions: map[string]string{"sess-1": saved},
	}
	if err := SaveSavedContextsMetadata(h.rt, &meta); err != nil {
		t.Fatal(err)
	}

	list := decodeJSON[model.SavedContextsResponse](t, h.mustCall("list_saved_contexts", nil))
	type row struct {
		Filename, Project, Slug string
		CreatedAt               uint64
		Name, Session           string
	}
	var got []row
	for _, c := range list.Contexts {
		r := row{Filename: c.Filename, Project: c.ProjectName, Slug: c.Slug, CreatedAt: c.CreatedAt}
		if c.Name != nil {
			r.Name = *c.Name
		}
		if c.SourceSessionID != nil {
			r.Session = *c.SourceSessionID
		}
		if c.Path != filepath.Join(dir, c.Filename) || len(c.ID) != 36 {
			t.Errorf("path/id %+v", c)
		}
		got = append(got, r)
	}
	if len(got) != 4 {
		t.Fatalf("contexts %+v", got)
	}
	want := []row{
		{Filename: "jean-v1-1700000000-old-notes.md", Project: "jean-v1", Slug: "old-notes", CreatedAt: 1700000000, Name: "Old notes"},
		{Filename: "freeform.md", Project: "Unknown", Slug: "freeform", CreatedAt: 1600000000},
		{Filename: "proj-+123456789-plus.md", Project: "proj", Slug: "plus", CreatedAt: 123456789},
	}
	if got[0].Filename != saved || got[0].Project != "w-my-repo" || got[0].Slug != "auth-flow" || got[0].Session != "sess-1" {
		t.Fatalf("newest %+v", got[0])
	}
	if !reflect.DeepEqual(got[1:], want) {
		t.Fatalf("got %+v", got[1:])
	}
}

func TestRenameSavedContext(t *testing.T) {
	h := newHarness(t)
	dir := h.dir("session-context")
	writeFile(t, filepath.Join(dir, "p-1700000000-s.md"), "x")
	h.mustCall("rename_saved_context", map[string]any{"filename": "p-1700000000-s.md", "newName": "  Nice name  "})
	if ev := h.takeEvents(); !reflect.DeepEqual(ev, []string{contextsInvalidated}) {
		t.Fatalf("events %v", ev)
	}
	if m := LoadSavedContextsMetadata(h.rt); m.Names["p-1700000000-s.md"] != "Nice name" {
		t.Fatalf("metadata %+v", m)
	}
	// The file is pretty JSON, as earlier Jean versions wrote it.
	if got := readFile(t, filepath.Join(dir, "session-context-metadata.json")); got != "{\n  \"names\": {\n    \"p-1700000000-s.md\": \"Nice name\"\n  },\n  \"sessions\": {}\n}" {
		t.Fatalf("file %q", got)
	}
	h.mustCall("rename_saved_context", map[string]any{"filename": "p-1700000000-s.md", "new_name": " "})
	if m := LoadSavedContextsMetadata(h.rt); len(m.Names) != 0 {
		t.Fatalf("empty name must clear: %+v", m)
	}
	h.wantErr("rename_saved_context", map[string]any{"filename": "missing.md", "newName": "x"}, "Context file not found: missing.md")
	if ev := h.takeEvents(); len(ev) != 1 {
		t.Fatalf("failed rename must not invalidate: %v", ev)
	}
}

// Known gap: rename joins the filename without a check, so "../x" or an
// absolute path that exists anywhere is accepted and
// stored as a metadata key. Only the existence of the path leaks; no file
// is read or written.
func TestRenameSavedContextAcceptsPathsOutside(t *testing.T) {
	h := newHarness(t)
	h.dir("session-context")
	outside := writeFile(t, filepath.Join(h.rt.DataDir, "outside.md"), "x")
	h.mustCall("rename_saved_context", map[string]any{"filename": "../outside.md", "newName": "a"})
	h.mustCall("rename_saved_context", map[string]any{"filename": outside, "newName": "b"})
	m := LoadSavedContextsMetadata(h.rt)
	if m.Names["../outside.md"] != "a" || m.Names[outside] != "b" {
		t.Fatalf("metadata %+v", m)
	}
	if readFile(t, outside) != "x" {
		t.Fatal("outside file changed")
	}
	h.wantErr("rename_saved_context", map[string]any{"filename": "/nonexistent/y.md", "newName": "c"}, "Context file not found: /nonexistent/y.md")
}

func TestReadAndDeleteContextFile(t *testing.T) {
	h := newHarness(t)
	dir := h.dir("session-context")
	path := writeFile(t, filepath.Join(dir, "p-1700000000-s.md"), "# body")
	meta := model.SavedContextsMetadata{
		Names:    map[string]string{"p-1700000000-s.md": "N", "other.md": "O"},
		Sessions: map[string]string{"s1": "p-1700000000-s.md", "s2": "other.md"},
	}
	SaveSavedContextsMetadata(h.rt, &meta)

	if got := h.mustCall("read_context_file", map[string]any{"path": path}); got != `"# body"` {
		t.Fatal(got)
	}
	h.mustCall("delete_context_file", map[string]any{"path": path})
	if platform.Exists(path) {
		t.Fatal("not deleted")
	}
	if ev := h.takeEvents(); !reflect.DeepEqual(ev, []string{contextsInvalidated}) {
		t.Fatalf("events %v", ev)
	}
	want := model.SavedContextsMetadata{Names: map[string]string{"other.md": "O"}, Sessions: map[string]string{"s2": "other.md"}}
	if m := LoadSavedContextsMetadata(h.rt); !reflect.DeepEqual(m, want) {
		t.Fatalf("metadata %+v", m)
	}
	// A missing file is fine and still invalidates, as the dispatch arm did.
	h.mustCall("delete_context_file", map[string]any{"path": path})
	if ev := h.takeEvents(); len(ev) != 1 {
		t.Fatalf("events %v", ev)
	}
	if _, err := h.call("read_context_file", map[string]any{"path": path}); err == nil {
		t.Fatal("reading a missing file must fail")
	}
}

// read_context_file and delete_context_file resolve symlinks and require the
// real path to be inside session-context.
func TestContextFileCommandsRejectPathsOutside(t *testing.T) {
	h := newHarness(t)
	dir := h.dir("session-context")
	outsideDir := t.TempDir()
	victim := writeFile(t, filepath.Join(outsideDir, "victim.md"), "secret")
	sibling := writeFile(t, filepath.Join(h.rt.DataDir, "session-context-evil", "x.md"), "secret")
	inDataDir := writeFile(t, filepath.Join(h.rt.DataDir, "preferences.json"), "secret")
	paths := map[string]string{
		"absolute outside":     victim,
		"dotdot":               rawPath(dir, "..", "preferences.json"),
		"deep dotdot":          rawPath(dir, "..", "..", filepath.Base(outsideDir), "victim.md"),
		"sibling prefix":       sibling,
		"symlink pointing out": symlink(t, victim, filepath.Join(dir, "link.md")),
		"symlinked folder":     filepath.Join(symlink(t, outsideDir, filepath.Join(dir, "linkdir")), "victim.md"),
	}
	if filepath.Dir(h.rt.DataDir) != filepath.Dir(outsideDir) {
		delete(paths, "deep dotdot")
	}
	for name, path := range paths {
		for _, cmd := range []string{"read_context_file", "delete_context_file"} {
			h.wantErr(cmd, map[string]any{"path": path}, "Invalid context file path")
		}
		if !platform.Exists(path) {
			t.Fatalf("%s: %s removed", name, path)
		}
	}
	for _, p := range []string{victim, sibling, inDataDir} {
		if readFile(t, p) != "secret" {
			t.Fatalf("%s changed", p)
		}
	}
	if !platform.Exists(filepath.Join(dir, "link.md")) {
		t.Fatal("symlink removed")
	}
	// A dangling path outside is "not found", which delete treats as success.
	h.mustCall("delete_context_file", map[string]any{"path": filepath.Join(outsideDir, "gone.md")})
}

func TestLoadSavedContextsMetadataToleratesCorruptFile(t *testing.T) {
	h := newHarness(t)
	writeFile(t, filepath.Join(h.dir("session-context"), "session-context-metadata.json"), "{not json")
	if m := LoadSavedContextsMetadata(h.rt); len(m.Names) != 0 || m.Names == nil {
		t.Fatalf("%+v", m)
	}
	writeFile(t, filepath.Join(h.rt.DataDir, "session-context", "session-context-metadata.json"), `{"names":{"a.md":"A"}}`)
	if m := LoadSavedContextsMetadata(h.rt); m.Names["a.md"] != "A" || m.Sessions == nil {
		t.Fatalf("sessions default %+v", m)
	}
}

func TestOversizedContextPreservesLastReadableCopy(t *testing.T) {
	path := writeFile(t, filepath.Join(t.TempDir(), "summary.md"), "original")
	if err := WriteContextFile(path, string(make([]byte, maxPreviewSize+1))); err == nil || readFile(t, path) != "original" {
		t.Fatal("oversized summary replaced readable context")
	}
}
