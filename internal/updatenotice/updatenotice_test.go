package updatenotice

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/coollabsio/jean/internal/core"
)

func TestClientGetsOnlyMissedNotices(t *testing.T) {
	dir := t.TempDir()
	rt, err := core.NewRuntime(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	var live []Notice
	rt.Subscribe(func(event string, payload json.RawMessage) {
		var n Notice
		if event == Event && json.Unmarshal(payload, &n) == nil {
			live = append(live, n)
		}
	})
	Publish(rt, "claude", "one", false)
	first := Since(rt, nil)
	if len(first.Notices) != 0 || first.LatestID == 0 {
		t.Fatalf("a new client must get the latest id only: %+v", first)
	}
	Publish(rt, "codex", "two", true)
	Publish(rt, "pi", "three", false)
	// The server restarted meanwhile.
	rt, err = core.NewRuntime(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	missed := Since(rt, &first.LatestID)
	if len(missed.Notices) != 2 || missed.Notices[0].Message != "two" || !missed.Notices[0].Failed || missed.LatestID != missed.Notices[1].ID {
		t.Fatalf("missed = %+v", missed)
	}
	if again := Since(rt, &missed.LatestID); len(again.Notices) != 0 {
		t.Fatalf("shown again: %+v", again)
	}
	if len(live) != 3 || live[2].ID != missed.LatestID {
		t.Fatalf("live = %+v", live)
	}
}

func TestOldNoticesAreDropped(t *testing.T) {
	rt, err := core.NewRuntime(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	for i := range maxNotices + 5 {
		Publish(rt, "pi", fmt.Sprint(i), false)
	}
	var zero int64
	got := Since(rt, &zero).Notices
	if len(got) != maxNotices || got[0].Message != "5" {
		t.Fatalf("kept %d, first %q", len(got), got[0].Message)
	}
}
