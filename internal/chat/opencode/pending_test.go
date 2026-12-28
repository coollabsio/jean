package opencode

import (
	"testing"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/store"
)

// A client that missed the permission event loads the request from the
// session until OpenCode reports the reply.
func TestPermissionRequestIsSavedUntilReplied(t *testing.T) {
	rt, _ := newTestRuntime(t)
	if err := store.WithMetadataMut(rt, "s1", "w1", "S", 0, func(m *model.SessionMetadata) error {
		m.Runs = append(m.Runs, model.RunEntry{RunID: "r", Status: model.RunRunning})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	saved := func() []model.OpenCodePermissionRequest {
		m, err := store.LoadMetadata(rt, "s1")
		if err != nil {
			t.Fatal(err)
		}
		return m.PendingOpencodePermissionRequests
	}
	em := newEmitter(rt, "s1", "w1")
	request := model.OpenCodePermissionRequest{RequestID: "per_1", Permission: "edit"}
	em.permissionRequest(request)
	em.permissionRequest(request) // sent again after a restart
	if got := saved(); len(got) != 1 || got[0].RequestID != "per_1" {
		t.Fatalf("saved %+v", got)
	}
	em.permissionReplied("per_1", "once")
	if got := saved(); len(got) != 0 {
		t.Fatalf("replied request still saved: %+v", got)
	}
}

// An open question blocks the turn, so the session is saved as waiting for
// input while the question is open, and not waiting once it is answered.
func TestQuestionToolCallMarksSessionWaiting(t *testing.T) {
	rt, events := newTestRuntime(t)
	if err := store.WithMetadataMut(rt, "s1", "w1", "S", 0, func(m *model.SessionMetadata) error {
		m.Backend = model.BackendOpencode
		m.Runs = append(m.Runs, model.RunEntry{RunID: "r", Status: model.RunRunning})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	waiting := func() (bool, string) {
		m, err := store.LoadMetadata(rt, "s1")
		if err != nil {
			t.Fatal(err)
		}
		kind := ""
		if m.WaitingForInputType != nil {
			kind = *m.WaitingForInputType
		}
		return m.WaitingForInput, kind
	}
	store.BeginLiveReply("s1", "r")
	t.Cleanup(func() { store.EndLiveReply("s1", "r") })
	em := newEmitter(rt, "s1", "w1")
	em.toolUse("call_other", "bash", model.Value(`{}`), "")
	if on, _ := waiting(); on {
		t.Fatal("a bash call must not mark the session waiting")
	}
	em.toolUse("call_q", "question", model.Value(`{"questions":[]}`), "")
	if on, kind := waiting(); !on || kind != "question" {
		t.Fatalf("open question: waiting=%v type=%q", on, kind)
	}
	if len(events.named("cache:invalidate")) == 0 {
		t.Fatal("clients were not told to refetch")
	}
	em.toolResult("call_other", "done")
	em.toolUse("second", "question", model.Value(`{}`), "")
	em.toolResult("call_q", "answered")
	if on, _ := waiting(); !on {
		t.Fatal("another question is still open")
	}
	em.toolResult("second", "answered")
	if len(events.named("cache:invalidate")) != 2 {
		t.Fatal("expected one invalidation on open and one on final answer")
	}
	if on, kind := waiting(); on || kind != "" {
		t.Fatalf("answered question: waiting=%v type=%q", on, kind)
	}

	em.toolUse("third", "question", model.Value(`{}`), "")
	if err := store.WithExistingMetadataMut(rt, "s1", func(m *model.SessionMetadata) {
		m.Runs[0].Status = model.RunCancelled
	}); err != nil {
		t.Fatal(err)
	}
	if on, kind := waiting(); on || kind != "" {
		t.Fatalf("cancelled question: waiting=%v type=%q", on, kind)
	}
}
