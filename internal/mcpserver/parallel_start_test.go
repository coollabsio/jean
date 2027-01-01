package mcpserver

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/chat/store"
)

func (f *fixture) startParallel(args string) (int, error) {
	v, err := startParallelTasks(context.Background(), f.rt, json.RawMessage(args))
	if err != nil {
		return 0, err
	}
	return v.(map[string]any)["started"].(int), nil
}

func TestStartParallelTasksStartsLinkedChildrenWithoutALeadTurn(t *testing.T) {
	f := newFixture(t)
	f.addSession(t, "lead", "wt-1", inMode("plan"))
	w, err := store.StartRun(f.rt, store.StartRunArgs{SessionID: "lead", WorktreeID: "wt-1", SessionName: "Lead", Order: 1,
		UserMessageID: "user-1", UserMessage: "review"})
	if err != nil {
		t.Fatal(err)
	}
	line, _ := json.Marshal(map[string]any{"type": "assistant", "message": map[string]any{"content": []any{
		map[string]any{"type": "text", "text": "The lease leaks.\n\n```parallel\n[x] F1: fix it\n[x] F2: other\n```"}}}})
	if err := w.WriteLine(string(line)); err != nil {
		t.Fatal(err)
	}
	if err := w.Complete("asst-1", nil, nil); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()

	rec := fakeDispatch(t, f.delegateCommands(t))
	// The mode of the composer counts, not the saved mode of the lead.
	n, err := f.startParallel(`{"sessionId":"lead","executionMode":"build","note":"Review all.","targets":[
		{"name":"F1","task":"F1: fix it","model":"claude-opus-5-6","files":["a.go"]},
		{"name":"R1","task":"R1: read it","model":"claude-opus-5-6","readOnly":true}]}`)
	if err != nil || n != 2 {
		t.Fatalf("started %d, %v", n, err)
	}
	rec.waitFor(t, "send_chat_message", 2)
	modes := map[string]string{}
	for _, a := range rec.all("send_chat_message") {
		if a["sessionId"] == "lead" {
			t.Error("the lead must not run")
		}
		message := a["message"].(string)
		if !strings.Contains(message, "<last_message>\nThe lease leaks.\n</last_message>") || !strings.Contains(message, "sessionId lead") {
			t.Errorf("no background: %q", message)
		}
		if strings.Contains(message, "```parallel") {
			t.Error("a child must not see the tasks of the others")
		}
		modes[message[:2]] = a["executionMode"].(string)
		m, _ := store.LoadMetadata(f.rt, a["sessionId"].(string))
		if m.DelegatedBy == nil || m.DelegatedBy.OriginSessionID != "lead" || m.DelegatedBy.Note != "Review all." {
			t.Errorf("link %+v", m.DelegatedBy)
		}
	}
	if modes["F1"] != "build" || modes["R1"] != "plan" {
		t.Errorf("modes %v", modes)
	}

	lead, _ := store.LoadMetadata(f.rt, "lead")
	last := lead.Runs[len(lead.Runs)-1]
	if last.Status != model.RunCompleted || !strings.HasPrefix(last.UserMessage, parallelStartHeader+"\n- ") || strings.Count(last.UserMessage, "\n- ") != 2 {
		t.Errorf("recorded start = %+v", last)
	}
	if registry.IsSessionActivelyManaged("lead") {
		t.Error("the lead stays busy after the start")
	}
}

func TestStartParallelTasksStartsNothing(t *testing.T) {
	f := newFixture(t)
	f.addSession(t, "lead", "wt-1", inMode("build"))
	rec := fakeDispatch(t, f.delegateCommands(t))
	const overlap = `{"sessionId":"lead","executionMode":"build","targets":[
		{"task":"A","model":"claude-opus-5-6","files":["src"]},
		{"task":"B","model":"claude-opus-5-6","files":["src/b.go"]}]}`
	if n, err := f.startParallel(overlap); err != nil || n != 0 {
		t.Errorf("shared files: started %d, %v", n, err)
	}
	claim, _ := registry.TryAcquireSendClaim("lead")
	if _, err := f.startParallel(overlap); err == nil || !strings.Contains(err.Error(), "is working") {
		t.Errorf("busy lead: %v", err)
	}
	claim.Release()
	if _, err := f.startParallel(strings.Replace(overlap, `"lead"`, `"missing"`, 1)); err == nil {
		t.Error("unknown session accepted")
	}
	if rec.last("create_session") != nil {
		t.Error("a child was created")
	}
	if lead, _ := store.LoadMetadata(f.rt, "lead"); len(lead.Runs) != 0 {
		t.Error("a start was recorded")
	}
}
