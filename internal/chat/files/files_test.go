package files

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/coollabsio/jean/internal/core"
)

const contextsInvalidated = `cache:invalidate {"keys":["contexts"]}`

type harness struct {
	t      *testing.T
	rt     *core.Runtime
	mu     sync.Mutex
	events []string
}

func newHarness(t *testing.T) *harness {
	rt, err := core.NewRuntime(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{t: t, rt: rt}
	rt.Subscribe(func(event string, payload json.RawMessage) {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.events = append(h.events, event+" "+string(payload))
	})
	return h
}

func (h *harness) call(cmd string, args any) (string, error) {
	h.t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		h.t.Fatal(err)
	}
	out, err := core.Dispatch(context.Background(), h.rt, cmd, raw)
	return string(out), err
}

func (h *harness) mustCall(cmd string, args any) string {
	h.t.Helper()
	out, err := h.call(cmd, args)
	if err != nil {
		h.t.Fatalf("%s %v: %v", cmd, args, err)
	}
	return out
}

// wantErr asserts the command fails with exactly msg.
func (h *harness) wantErr(cmd string, args any, msg string) {
	h.t.Helper()
	out, err := h.call(cmd, args)
	if err == nil || err.Error() != msg {
		h.t.Fatalf("%s %v: got (%s, %v), want error %q", cmd, args, out, err, msg)
	}
}

func (h *harness) takeEvents() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	ev := h.events
	h.events = nil
	return ev
}

func (h *harness) dir(name string) string {
	h.t.Helper()
	dir := filepath.Join(h.rt.DataDir, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		h.t.Fatal(err)
	}
	return dir
}

func writeFile(t *testing.T, path, content string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// rawPath joins with the separator but keeps "..", unlike filepath.Join.
func rawPath(parts ...string) string { return strings.Join(parts, string(os.PathSeparator)) }

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func symlink(t *testing.T, target, link string) string {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	return link
}

func decodeJSON[T any](t *testing.T, s string) T {
	t.Helper()
	var v T
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatalf("decode %s: %v", s, err)
	}
	return v
}

func TestMissingFieldsUseRustSnakeNames(t *testing.T) {
	h := newHarness(t)
	cases := []struct {
		cmd  string
		args map[string]any
		want string
	}{
		{"save_pasted_image", map[string]any{"data": ""}, "Missing field: mime_type"},
		{"save_pasted_file", map[string]any{"data": ""}, "Missing field: filename"},
		{"update_pasted_text", map[string]any{"path": "x"}, "Missing field: content"},
		{"read_file_content", map[string]any{}, "Missing field: path"},
		{"write_file_content", map[string]any{"path": nil, "content": ""}, "Missing field: path"},
		{"save_context_file", map[string]any{"slug": "s", "content": ""}, "Missing field: worktree_path"},
		{"rename_saved_context", map[string]any{"filename": "f"}, "Missing field: new_name"},
	}
	for _, c := range cases {
		h.wantErr(c.cmd, c.args, c.want)
	}
	// snake_case keys work too: dispatch camelizes them.
	if _, err := h.call("save_context_file", map[string]any{"worktree_path": "p", "slug": "s", "content": "c"}); err != nil {
		t.Fatal(err)
	}
}

func TestRustPathHelpers(t *testing.T) {
	for in, want := range map[string]string{"a/b.md": "b.md", "a/b/": "b", "a/b/.": "b", "x": "x"} {
		if got, ok := rustFileName(in); !ok || got != want {
			t.Errorf("rustFileName(%q) = %q, %v", in, got, ok)
		}
	}
	for _, in := range []string{"", "/", "..", "a/..", "."} {
		if got, ok := rustFileName(in); ok {
			t.Errorf("rustFileName(%q) = %q, want none", in, got)
		}
	}
	for in, want := range map[string]string{"a/b.md": "md", ".md": "", "a/.bashrc": "", "x.tar.gz": "gz", "noext": ""} {
		if got := rustExtension(in); got != want {
			t.Errorf("rustExtension(%q) = %q, want %q", in, got, want)
		}
	}
	if got := rustJoin("/base", "/etc/passwd"); got != "/etc/passwd" {
		t.Errorf("absolute join %q", got)
	}
	if got := rustJoin("/base", "../x"); got != "/base/../x" {
		t.Errorf("relative join %q", got)
	}
	if !startsWith("/a/b/c", "/a/b") || startsWith("/a/bc", "/a/b") || !startsWith("/a/b", "/a/b") {
		t.Error("startsWith must compare whole components")
	}
}
