package store

import (
	"testing"

	"github.com/coollabsio/jean/internal/chat/model"
)

func TestRecordLiveTextDropsStaleRunChunk(t *testing.T) {
	const sid = "live-reply-stale-run"
	BeginLiveReply(sid, "old")
	RecordLiveText(sid, "old", "old text")
	BeginLiveReply(sid, "new")
	defer EndLiveReply(sid, "new")

	RecordLiveText(sid, "old", "late old chunk")
	RecordLiveText(sid, "new", "new ")
	RecordLiveText(sid, "", "text")

	var msg model.ChatMessage
	fillFromLiveReply(sid, "new", &msg)
	if msg.Content != "new text" {
		t.Fatalf("content = %q, want %q", msg.Content, "new text")
	}
}
