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
