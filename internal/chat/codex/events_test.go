package codex

import (
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/chat/backend"
)

func TestItemEventsReportCompaction(t *testing.T) {
	rt, rec := fakeCodex(t)
	s := newTurnState(rt, "s1", "w1", "r1", "t1", false)
	item := map[string]any{"type": "context_compaction", "id": "i1"}
	s.itemStarted(item)
	s.itemCompleted(item)
	got := rec.find(backend.EventCompacting)
	if len(got) != 2 || !strings.Contains(got[0], `"active":true`) || !strings.Contains(got[1], `"active":false`) {
		t.Fatalf("%q", got)
	}
}
