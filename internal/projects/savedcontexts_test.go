package projects

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/platform"
)

const contextsInvalidated = `cache:invalidate {"keys":["contexts"]}`

func TestSessionReferenceSlugIsStable(t *testing.T) {
	if got := SessionReferenceSlug("abc-123"); got != "session-ref-abc-123" {
		t.Fatal(got)
	}
}

func TestSessionReferenceContentPointsAtMCPNotFullHistory(t *testing.T) {
	content := BuildSessionReferenceContent("sess-42", "Fix login bug", "jean", "issue-596")
	for _, want := range []string{"# Session: Fix login bug", "`sess-42`", "read_session_messages", "sessionId",
		"get_session_status", "Do **not** consume the entire session at once", "project: jean", "worktree: issue-596"} {
		if !strings.Contains(content, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(content, "User:") || strings.Contains(content, "Assistant:") {
		t.Fatal("must not embed conversation content")
	}
}

func TestSavedContextLifecycle(t *testing.T) {
	h := newHarness(t)
	source := filepath.Join(t.TempDir(), "ctx.md")
	os.WriteFile(source, []byte("# Auth notes\r\nbody\n"), 0o644)

	if out := h.mustCall("list_attached_saved_contexts", `{"session_id":"s1"}`); out != `[]` {
		t.Fatalf("empty list %s", out)
	}
	// The command answers null and invalidates "contexts".
	if out := h.mustCall("attach_saved_context", argsJSON(t, map[string]string{"sessionId": "s1", "sourcePath": source, "slug": "auth"})); out != "null" {
		t.Fatal(out)
	}
	if ev := h.takeEvents(); !reflect.DeepEqual(ev, []string{contextsInvalidated}) {
		t.Fatalf("events %v", ev)
	}
	dest := filepath.Join(h.rt.DataDir, "session-context", "s1-context-auth.md")
	if b, _ := os.ReadFile(dest); string(b) != "# Auth notes\r\nbody\n" {
		t.Fatalf("copy %q", b)
	}
	// Attaching again keeps the first copy.
	os.WriteFile(source, []byte("# Changed\n"), 0o644)
	h.mustCall("attach_saved_context", argsJSON(t, map[string]string{"session_id": "s1", "source_path": source, "context_slug": "auth"}))
	if b, _ := os.ReadFile(dest); !strings.HasPrefix(string(b), "# Auth notes") {
		t.Fatalf("re-attach overwrote: %q", b)
	}

	var list []AttachedSavedContext
	json.Unmarshal([]byte(h.mustCall("list_attached_saved_contexts", `{"sessionId":"s1"}`)), &list)
	if len(list) != 1 || list[0].Slug != "auth" || deref(list[0].Name) != "Auth notes" || list[0].Size != 19 || list[0].CreatedAt == 0 {
		t.Fatalf("list %+v", list)
	}
	if out := h.mustCall("list_attached_saved_contexts", `{"sessionId":"s1"}`); !strings.Contains(out, `"createdAt"`) {
		t.Fatal(out)
	}
	if got := h.mustCall("get_saved_context_content", `{"sessionId":"s1","slug":"auth"}`); got != `"# Auth notes\r\nbody\n"` {
		t.Fatal(got)
	}

	h.takeEvents()
	h.mustCall("remove_saved_context", `{"sessionId":"s1","slug":"auth"}`)
	if platform.Exists(dest) {
		t.Fatal("not removed")
	}
	if ev := h.takeEvents(); !reflect.DeepEqual(ev, []string{contextsInvalidated}) {
		t.Fatalf("events %v", ev)
	}
	// Removing a missing context is fine.
	h.mustCall("remove_saved_context", `{"sessionId":"s1","slug":"auth"}`)
	if _, err := h.call("get_saved_context_content", `{"sessionId":"s1","slug":"auth"}`); err == nil || err.Error() != "Saved context file not found for slug 'auth'" {
		t.Fatal(err)
	}
}

func TestSavedContextErrors(t *testing.T) {
	h := newHarness(t)
	if _, err := h.call("attach_saved_context", `{"sessionId":"s","sourcePath":"/x"}`); err == nil || err.Error() != "Missing field: context_slug" {
		t.Fatal(err)
	}
	if _, err := h.call("attach_saved_context", `{"sessionId":"s","sourcePath":"/nope/x.md","slug":"a"}`); err == nil || err.Error() != "Source context file not found: /nope/x.md" {
		t.Fatal(err)
	}
	if _, err := h.call("attach_session_reference", `{"targetSessionId":"a","sourceSessionId":"a","sessionName":"n","projectName":"p","worktreeName":"w"}`); err == nil || err.Error() != "Cannot inject a session into itself" {
		t.Fatal(err)
	}
	if _, err := h.call("attach_session_reference", `{"targetSessionId":"a","sourceSessionId":" ","sessionName":"n","projectName":"p","worktreeName":"w"}`); err == nil || err.Error() != "Source session id is required" {
		t.Fatal(err)
	}
}

func TestAttachSessionReferenceAndCleanup(t *testing.T) {
	h := newHarness(t)
	var ctx AttachedSavedContext
	json.Unmarshal([]byte(h.mustCall("attach_session_reference",
		`{"targetSessionId":"t","sourceSessionId":"src","sessionName":"Fix bug","projectName":"jean","worktreeName":"w1"}`)), &ctx)
	if ctx.Slug != "session-ref-src" || deref(ctx.Name) != "Session: Fix bug" || ctx.Size == 0 {
		t.Fatalf("%+v", ctx)
	}
	if ev := h.takeEvents(); !reflect.DeepEqual(ev, []string{contextsInvalidated}) {
		t.Fatalf("events %v", ev)
	}
	content := h.mustCall("get_saved_context_content", `{"sessionId":"t","slug":"session-ref-src"}`)
	if !strings.Contains(content, "read_session_messages") {
		t.Fatal(content)
	}

	other := filepath.Join(h.rt.DataDir, "session-context", "t2-context-keep.md")
	os.WriteFile(other, []byte("x"), 0o644)
	CleanupSavedContextsForSession(h.rt, "t")
	if len(ListAttachedSavedContexts(h.rt, "t")) != 0 || !platform.Exists(other) {
		t.Fatal("cleanup must drop only the session's files")
	}
}
