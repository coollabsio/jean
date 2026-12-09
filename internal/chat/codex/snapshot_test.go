package codex

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/chat/codex/internal/jv"
)

func tree(t *testing.T, s string) any {
	t.Helper()
	v, ok := jv.DecodeString(s)
	if !ok {
		t.Fatalf("bad JSON %s", s)
	}
	return v
}

func TestClassifyResume(t *testing.T) {
	for _, c := range []struct {
		snapshot, turn string
		want           resumeDisposition
	}{
		{`{"thread":{"status":{"type":"active"},"turns":[{"id":"turn-1","status":"inProgress"}]}}`, "turn-1", dispositionActive},
		{`{"thread":{"status":{"type":"idle"},"turns":[{"id":"turn-1","status":"completed"}]}}`, "turn-1", dispositionIdle},
		// The persisted turn's status wins over newer turns and the thread.
		{`{"thread":{"status":{"type":"active"},"turns":[{"id":"old-turn","status":"completed"},{"id":"new-turn","status":"inProgress"}]}}`, "old-turn", dispositionIdle},
		{`{"thread":{"status":{"type":"idle"},"turns":[{"id":"turn-1","status":"failed"}]}}`, "turn-1", dispositionFailed},
		{`{"thread":{"status":{"type":"idle"},"turns":[{"id":"turn-1","status":"interrupted"}]}}`, "turn-1", dispositionInterrupted},
		{`{"thread":{"status":{"type":"active"},"turns":[]}}`, "", dispositionActive},
	} {
		if got := classifyResume(tree(t, c.snapshot), c.turn, true); got != c.want {
			t.Errorf("classifyResume(%s) = %v, want %v", c.snapshot, got, c.want)
		}
	}
	if got := classifyResume(tree(t, `{"thread":{"status":{"type":"active"},"turns":[]}}`), "", false); got != dispositionIdle {
		t.Errorf("no active turn: %v", got)
	}
}

func TestSnapshotHistoryLinesNormalizeAndSkipUserItems(t *testing.T) {
	snapshot := tree(t, `{"thread":{"status":{"type":"idle"},"turns":[{"id":"turn-1","status":"completed","items":[
		{"id":"user-1","type":"userMessage","text":"prompt"},
		{"id":"cmd-1","type":"commandExecution","command":"rtk git status","aggregatedOutput":"clean"},
		{"id":"msg-1","type":"agentMessage","text":"done"}]}]}}`)
	lines := snapshotHistoryLines(snapshot, "turn-1", true)
	if len(lines) != 5 || lines[4] != `{"type":"result"}` || slices.ContainsFunc(lines, func(l string) bool { return strings.Contains(l, "userMessage") }) {
		t.Fatalf("lines %q", lines)
	}
	first := tree(t, lines[0])
	if at(first, "type") != `"item.started"` || at(first, "item", "type") != `"command_execution"` || at(first, "item", "aggregated_output") != `"clean"` {
		t.Errorf("first line %s", lines[0])
	}
	agent := tree(t, lines[3])
	if at(agent, "type") != `"item.completed"` || at(agent, "item", "type") != `"agent_message"` || at(agent, "item", "text") != `"done"` {
		t.Errorf("agent line %s", lines[3])
	}
	if !snapshotHasConversationItems(snapshot, "turn-1") {
		t.Error("snapshot has a reply")
	}
	if snapshotHasConversationItems(tree(t, `{"thread":{"turns":[{"id":"t","items":[{"type":"userMessage"}]}]}}`), "t") {
		t.Error("user-only snapshot counted as a reply")
	}
}

func TestSnapshotAppendSkipsTextItemsWrittenUnderLiveIDs(t *testing.T) {
	out := filepath.Join(t.TempDir(), "run.jsonl")
	live := `{"type":"item.completed","item":{"id":"msg_abc","type":"agent_message","text":"Hello"}}` + "\n"
	if err := os.WriteFile(out, []byte(live), 0o644); err != nil {
		t.Fatal(err)
	}
	snapshot := tree(t, `{"thread":{"status":{"type":"active"},"turns":[{"id":"turn-1","status":"inProgress","items":[
		{"id":"item-2","type":"agentMessage","text":"Hello"},
		{"id":"item-3","type":"agentMessage","text":"New content"}]}]}}`)
	for range 2 { // a second append adds nothing (exact-line dedupe)
		if err := appendSnapshotToHistoryFile(out, snapshot, "turn-1", false); err != nil {
			t.Fatal(err)
		}
	}
	data, _ := os.ReadFile(out)
	if n := strings.Count(string(data), `"text":"Hello"`); n != 1 {
		t.Fatalf("Hello written %d times:\n%s", n, data)
	}
	if strings.Count(string(data), "New content") != 2 { // started + completed
		t.Fatalf("new content missing or duplicated:\n%s", data)
	}
}

func TestSnapshotLinesMatchLiveNotificationLines(t *testing.T) {
	item := `{"id":"msg-1","type":"agentMessage","text":"done"}`
	live := notificationToHistoryLine("item/completed", tree(t, `{"item":`+item+`}`))
	lines := snapshotHistoryLines(tree(t, `{"thread":{"status":{"type":"active"},"turns":[{"id":"turn-1","status":"inProgress","items":[`+item+`]}]}}`), "turn-1", false)
	if !slices.Contains(lines, live) {
		t.Fatalf("snapshot lines %q lack live line %s", lines, live)
	}
}

func TestNotificationHistoryLines(t *testing.T) {
	for _, c := range []struct{ method, params, want string }{
		{"item/completed", `{"item":{"id":"p1","type":"plan","text":"x"},"turnId":"turn-1"}`, `{"item":{"id":"p1","text":"x","type":"plan"},"turn_id":"turn-1","type":"item.completed"}`},
		{"thread/started", `{"thread":{"id":"thr"}}`, `{"thread_id":"thr","type":"thread.started"}`},
		{"turn/started", `{}`, `{"type":"turn.started"}`},
		{"turn/completed", `{"turn":{"status":"failed","error":{"message":"boom"}}}`, `{"error":{"message":"boom"},"type":"turn.failed"}`},
		{"turn/completed", `{"turn":{"status":"completed"}}`, `{"type":"turn.completed"}`},
		{"turn/plan/updated", `{"turnId":"t"}`, `{"explanation":null,"plan":[],"turn_id":"t","type":"turn.plan_updated"}`},
		{"item/fileChange/patchUpdated", `{"itemId":"f"}`, `{"changes":[],"item_id":"f","type":"item.file_change.patch_updated"}`},
		{"item/plan/delta", `{"itemId":"p","delta":"d"}`, `{"delta":"d","item_id":"p","turn_id":null,"type":"item.plan.delta"}`},
		{"item/agentMessage/delta", `{"delta":"x"}`, ``},
		{"turn/completed", `{}`, ``},
	} {
		if got := notificationToHistoryLine(c.method, tree(t, c.params)); got != c.want {
			t.Errorf("%s %s\n got %s\nwant %s", c.method, c.params, got, c.want)
		}
	}
}

func TestSteerInputFromQueuedMessage(t *testing.T) {
	queued := tree(t, `{"message":"","pendingImages":[{"path":"/data/pasted-images/a.png"}],
		"pendingFiles":[{"relativePath":"src/main.go","sourceRootPath":"/repo/"}],
		"pendingSkills":[{"path":"/skills/review/SKILL.md"}],
		"pendingTextFiles":[{"path":"/data/pasted-texts/t.txt","filename":""}]}`)
	input, err := steerInputFromQueuedMessage(queued)
	if err != nil {
		t.Fatal(err)
	}
	want := `[{"text":"Please check this image and tell me what is wrong.","text_elements":[],"type":"text"},` +
		`{"name":"main.go","path":"/repo/src/main.go","type":"mention"},` +
		`{"name":"SKILL.md","path":"/skills/review/SKILL.md","type":"skill"},` +
		`{"path":"/data/pasted-images/a.png","type":"localImage"},` +
		`{"name":"t.txt","path":"/data/pasted-texts/t.txt","type":"mention"}]`
	if got := jv.Marshal(input); got != want {
		t.Fatalf("input\n got %s\nwant %s", got, want)
	}
	if _, err := steerInputFromQueuedMessage(tree(t, `{"message":"  "}`)); err == nil || err.Error() != "queued message is empty" {
		t.Errorf("empty message err = %v", err)
	}
	if _, err := steerInputFromQueuedMessage(tree(t, `{"message":"x","pendingFiles":[{}]}`)); err == nil || err.Error() != "pendingFiles item missing relativePath/path" {
		t.Errorf("bad file err = %v", err)
	}
}

// The run log is streamed: dedupe still works after a line of several MB,
// with CRLF line ends and no final newline.
func TestSnapshotAppendDedupesInALogWithHugeLines(t *testing.T) {
	out := filepath.Join(t.TempDir(), "run.jsonl")
	snapshot := tree(t, `{"thread":{"status":{"type":"active"},"turns":[{"id":"turn-1","status":"inProgress","items":[
		{"id":"cmd-1","type":"commandExecution","command":"ls","aggregatedOutput":"ok"},
		{"id":"item-2","type":"agentMessage","text":"Hello"}]}]}}`)
	lines := snapshotHistoryLines(snapshot, "turn-1", false)
	huge := `{"type":"item.completed","item":{"id":"cmd-0","type":"command_execution","aggregated_output":"` + strings.Repeat("x", 20<<20) + `"}}`
	live := `{"type":"item.completed","item":{"id":"msg_abc","type":"agent_message","text":"Hello"}}`
	existing := huge + "\r\n" + lines[0] + "\r\n" + live + "\r\n  " + lines[1]
	if err := os.WriteFile(out, []byte(existing), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := appendSnapshotToHistoryFile(out, snapshot, "turn-1", false); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(out)
	if got := strings.TrimPrefix(string(data), existing); got != "" {
		t.Fatalf("appended lines already in the log: %.300s", got)
	}
}
