package opencode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/store"
)

// v1HistoryMessage is a 1.x GET /session/{id}/message entry.
func v1HistoryMessage(role string, created uint64, completed bool, parts string) string {
	finished := ""
	if completed {
		finished = fmt.Sprintf(`,"completed":%d`, created+1)
	}
	return fmt.Sprintf(`{"info":{"role":%q,"time":{"created":%d%s}},"parts":[%s]}`, role, created, finished, parts)
}

func shortIdlePoll(t *testing.T) {
	prev := v1IdlePollInterval
	v1IdlePollInterval = 20 * time.Millisecond
	t.Cleanup(func() { v1IdlePollInterval = prev })
}

var v1ResumeTurn = model.OpenCodeTurnRef{SessionID: "ses_1", API: v1TurnAPI, StartedAtMs: 1000}

// A turn still running after a Jean restart: the reply so far is shown, the
// rest streams, and the saved reply is the whole turn (#1021). Messages of
// earlier turns are not part of it.
func TestResumeTurnV1FollowsTheTurnToTheEnd(t *testing.T) {
	fake, rt, log := turnFake(t)
	older := v1HistoryMessage("assistant", 500, true, `{"type":"text","text":"Task A done"}`)
	prompt := v1HistoryMessage("user", 1001, false, `{"type":"text","text":"Do task B"}`)
	before := `{"id":"p1","type":"text","text":"Before"}`
	var fetches atomic.Int32
	fake.handle("GET /session/ses_1/message", func(w http.ResponseWriter, _ *http.Request) {
		if fetches.Add(1) == 1 {
			io.WriteString(w, "["+older+","+prompt+","+v1HistoryMessage("assistant", 1002, false, before)+"]")
			go func() {
				waitFor(t, "replayed chunk", func() bool { return len(log.named("chat:chunk")) == 1 })
				fake.send(`{"payload":{"type":"message.part.updated","properties":{"part":{"id":"p1","sessionID":"ses_1","type":"text","text":"Before"}}}}`)
				fake.send(`{"payload":{"type":"message.part.delta","properties":{"sessionID":"ses_1","partID":"p2","field":"text","delta":"After"}}}`)
				waitFor(t, "streamed chunk", func() bool { return len(log.named("chat:chunk")) == 2 })
				fake.send(`{"payload":{"type":"session.idle","properties":{"sessionID":"ses_1"}}}`)
			}()
			return
		}
		io.WriteString(w, "["+older+","+prompt+","+v1HistoryMessage("assistant", 1002, true,
			before+`,{"id":"p2","type":"text","text":"After"},{"type":"step-finish","tokens":{"input":10,"output":2}}`)+"]")
	})

	// Asked while Jean was closed: only the turn's own request shows again.
	fake.json("GET /permission", 200, `[
		{"id":"per_1","sessionID":"ses_1","permission":"bash","patterns":["rm"]},
		{"id":"per_2","sessionID":"ses_other","permission":"bash","patterns":["ls"]}]`)

	req := turnRequestFor(t, "build")
	req.Prompt = ""
	resp, err := resumeTurnV1(context.Background(), rt, fake.server(), req, v1ResumeTurn)
	if err != nil {
		t.Fatal(err)
	}
	want := []model.ContentBlock{model.TextBlock("Before"), model.TextBlock("After")}
	if resp.Cancelled || resp.SessionID != "ses_1" || fmt.Sprint(resp.ContentBlocks) != fmt.Sprint(want) {
		t.Fatalf("response %+v", resp)
	}
	if resp.Usage == nil || resp.Usage.OutputTokens != 2 {
		t.Errorf("usage %+v", resp.Usage)
	}
	if chunks := log.named("chat:chunk"); len(chunks) != 2 {
		t.Errorf("chunks %v: the replayed text must not stream twice", chunks)
	}
	if asks := log.named("chat:opencode_permission_request"); len(asks) != 1 {
		t.Errorf("permission requests %v", asks)
	}
	if len(log.named("chat:done")) != 0 {
		t.Error("the caller emits chat:done after it saved the reply")
	}
}

// A turn whose server stopped ends idle without a completed reply: it is
// lost, and what it produced is returned with the error.
func TestResumeTurnV1ReportsALostTurnWithItsPartialReply(t *testing.T) {
	shortIdlePoll(t)
	fake, rt, _ := turnFake(t)
	fake.json("GET /session/status", 200, `{}`)
	fake.json("GET /session/ses_1/message", 200,
		"["+v1HistoryMessage("assistant", 1002, false, `{"id":"p1","type":"text","text":"Half done"}`)+"]")

	resp, err := resumeTurnV1(context.Background(), rt, fake.server(), turnRequestFor(t, "build"), v1ResumeTurn)
	if !errors.Is(err, errV1TurnLost) {
		t.Fatalf("err %v", err)
	}
	if resp.Content != "Half done" {
		t.Errorf("partial reply %+v", resp)
	}
}

// After a restart Jean has no child→parent links. A permission that a
// subagent (child or grandchild session) asked while Jean was closed still
// shows again; a permission of an unrelated session does not.
func TestResumeTurnV1ResurfacesChildPermissionsAfterARestart(t *testing.T) {
	shortIdlePoll(t)
	fake, rt, log := turnFake(t)
	fake.json("GET /session/status", 200, `{}`)
	fake.json("GET /session/ses_1/message", 200, "[]")
	fake.json("GET /session/ses_child", 200, `{"id":"ses_child","parentID":"ses_1"}`)
	fake.json("GET /session/ses_grandchild", 200, `{"id":"ses_grandchild","parentID":"ses_child"}`)
	fake.json("GET /session/ses_other", 200, `{"id":"ses_other"}`)
	fake.json("GET /permission", 200, `[
		{"id":"per_root","sessionID":"ses_1","permission":"bash","patterns":["rm"]},
		{"id":"per_child","sessionID":"ses_grandchild","permission":"edit","patterns":["a.go"]},
		{"id":"per_other","sessionID":"ses_other","permission":"bash","patterns":["ls"]}]`)

	_, _ = resumeTurnV1(context.Background(), rt, fake.server(), turnRequestFor(t, "build"), v1ResumeTurn)

	asks := fmt.Sprint(log.named("chat:opencode_permission_request"))
	for _, id := range []string{"per_root", "per_child"} {
		if !strings.Contains(asks, id) {
			t.Errorf("permission %s not shown again: %s", id, asks)
		}
	}
	if strings.Contains(asks, "per_other") {
		t.Errorf("unrelated permission shown: %s", asks)
	}
}

// A turn the server never answered (no assistant message) is lost too.
func TestResumeTurnV1WithoutAReplyIsLost(t *testing.T) {
	shortIdlePoll(t)
	fake, rt, _ := turnFake(t)
	fake.json("GET /session/status", 200, `{}`)
	fake.json("GET /session/ses_1/message", 200, "["+v1HistoryMessage("assistant", 10, true, `{"type":"text","text":"old"}`)+"]")

	resp, err := resumeTurnV1(context.Background(), rt, fake.server(), turnRequestFor(t, "build"), v1ResumeTurn)
	if !errors.Is(err, errV1TurnLost) || resp.Content != "" {
		t.Fatalf("resp %+v err %v", resp, err)
	}
}

// A 1.x turn is recorded on its run before the message POST, so a restarted
// Jean can re-attach to it.
func TestRunTurnV1RecordsTheTurnForRecovery(t *testing.T) {
	fake, rt, _ := turnFake(t)
	backendName := model.BackendOpencode
	writer, err := store.StartRun(rt, store.StartRunArgs{SessionID: "jean-1", WorktreeID: "wt-1", SessionName: "S", UserMessageID: "u", UserMessage: "hi", Backend: &backendName})
	if err != nil {
		t.Fatal(err)
	}
	_ = writer.Close()
	before := uint64(time.Now().UnixMilli())
	fake.json("POST /session/ses_1/message", 200, `{"info":{},"parts":[{"type":"text","text":"ok"}]}`)
	req := turnRequestFor(t, "build")
	req.RunID = writer.RunID()
	if _, err := runTurnV1(context.Background(), rt, fake.server(), req); err != nil {
		t.Fatal(err)
	}
	meta, err := store.LoadMetadata(rt, "jean-1")
	if err != nil || meta == nil {
		t.Fatalf("metadata %v", err)
	}
	turn := meta.Runs[len(meta.Runs)-1].OpencodeTurn
	if turn == nil || turn.SessionID != "ses_1" || turn.API != v1TurnAPI || turn.StartedAtMs < before {
		t.Fatalf("turn %+v", turn)
	}
}

// A 1.x turn lost with its server crashes after a restart, and keeps what it
// produced in history, so the next prompt can continue it (#1021).
func TestResumeCrashesALostV1TurnAndKeepsItsPartialReply(t *testing.T) {
	shortIdlePoll(t)
	fake, rt, events := turnFake(t)
	fake.json("GET /session/status", 200, `{}`)
	fake.json("GET /session/ses_1/message", 200,
		"["+v1HistoryMessage("assistant", 1002, false, `{"id":"p1","type":"text","text":"Half done"}`)+"]")
	writer := startOpenCodeRun(t, rt, "jean-1")
	runID := writer.RunID()
	output, _ := writer.OutputFilePath()
	turn := v1ResumeTurn
	done := make(chan struct{})
	outcome, err := openCode{}.Resume(context.Background(), rt, backend.ResumeRequest{
		SessionID: "jean-1", WorktreeID: "wt-1", OutputFile: output, Done: func() { close(done) },
		Run: model.RunEntry{RunID: runID, OpencodeTurn: &turn},
	})
	if err != nil || outcome != backend.ResumeStarted {
		t.Fatalf("outcome %v err %v", outcome, err)
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("resume did not finish")
	}
	if len(events.named("chat:error")) != 1 {
		t.Errorf("errors %v", events.named("chat:error"))
	}
	meta, _ := store.LoadMetadata(rt, "jean-1")
	if meta.FindRun(runID).Status != model.RunCrashed {
		t.Fatalf("run %+v", meta.FindRun(runID))
	}
	data, _ := os.ReadFile(output)
	if !strings.Contains(string(data), `"text":"Half done"`) {
		t.Fatalf("run log lacks the partial reply:\n%s", data)
	}
}

// A part SSE streamed before the history GET replays only its unseen
// suffix; a part SSE never saw replays in full.
func TestReplayPartsEmitsOnlyUnseenText(t *testing.T) {
	v1ResetForTest(t)
	rt, log := newTestRuntime(t)
	sub := v1TestSubscriberOn(t, rt, "ses_r", "/tmp/r", "jean-r")

	v1ProcessEvent(partEvent(`{"id":"p1","sessionID":"ses_r","type":"text","text":""}`))
	v1ProcessEvent(deltaEvent("p1", "text", "Before"))
	v1ProcessEvent(partEvent(`{"id":"r1","sessionID":"ses_r","type":"reasoning","text":""}`))
	v1ProcessEvent(deltaEvent("r1", "text", "Plan"))

	parts, err := parseJSON([]byte(`[
		{"id":"r1","sessionID":"ses_r","type":"reasoning","text":"Plan more"},
		{"id":"p1","sessionID":"ses_r","type":"text","text":"BeforeAfter"},
		{"id":"p2","sessionID":"ses_r","type":"text","text":"New"}]`))
	if err != nil {
		t.Fatal(err)
	}
	v1ReplayParts(sub, parts.([]any), "/tmp/r")

	var chunks, thinking []string
	for _, p := range log.named("chat:chunk") {
		var e struct{ Content string }
		_ = json.Unmarshal(p, &e)
		chunks = append(chunks, e.Content)
	}
	for _, p := range log.named("chat:thinking") {
		var e struct{ Content string }
		_ = json.Unmarshal(p, &e)
		thinking = append(thinking, e.Content)
	}
	if got := strings.Join(chunks, ""); got != "BeforeAfterNew" {
		t.Errorf("chunks %q", chunks)
	}
	if got := strings.Join(thinking, ""); got != "Plan more" {
		t.Errorf("thinking %q", thinking)
	}
}

func shortFinalHistoryRetry(t *testing.T) {
	prev := v1FinalHistoryRetryWait
	v1FinalHistoryRetryWait = time.Millisecond
	t.Cleanup(func() { v1FinalHistoryRetryWait = prev })
}

// resumeWithFailingFinalHistory resumes a turn whose first history GET has
// "Before", SSE then streams "After", and the next `failures` GETs fail.
func resumeWithFailingFinalHistory(t *testing.T, failures int32) (response, error) {
	t.Helper()
	shortFinalHistoryRetry(t)
	fake, rt, log := turnFake(t)
	before := `{"id":"p1","type":"text","text":"Before"}`
	var fetches atomic.Int32
	fake.handle("GET /session/ses_1/message", func(w http.ResponseWriter, _ *http.Request) {
		n := fetches.Add(1)
		switch {
		case n == 1:
			io.WriteString(w, "["+v1HistoryMessage("assistant", 1002, false, before)+"]")
			go func() {
				waitFor(t, "replayed chunk", func() bool { return len(log.named("chat:chunk")) == 1 })
				fake.send(`{"payload":{"type":"message.part.delta","properties":{"sessionID":"ses_1","partID":"p2","field":"text","delta":"After"}}}`)
				waitFor(t, "streamed chunk", func() bool { return len(log.named("chat:chunk")) == 2 })
				fake.send(`{"payload":{"type":"session.idle","properties":{"sessionID":"ses_1"}}}`)
			}()
		case n <= 1+failures:
			w.WriteHeader(http.StatusInternalServerError)
		default:
			io.WriteString(w, "["+v1HistoryMessage("assistant", 1002, true, before+`,{"id":"p2","type":"text","text":"After"}`)+"]")
		}
	})
	fake.json("GET /permission", 200, `[]`)
	req := turnRequestFor(t, "build")
	req.Prompt = ""
	return resumeTurnV1(context.Background(), rt, fake.server(), req, v1ResumeTurn)
}

// A final history GET that fails once is retried, so a turn the server
// finished is recognized as finished.
func TestResumeTurnV1RetriesTheFinalHistoryFetch(t *testing.T) {
	resp, err := resumeWithFailingFinalHistory(t, 1)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Content != "Before\n\nAfter" {
		t.Errorf("reply %+v", resp)
	}
}

// When the final history stays unavailable, the reply keeps what SSE
// streamed after the first snapshot, and the turn is not reported done.
func TestResumeTurnV1KeepsTheSSEReplyWithoutFinalHistory(t *testing.T) {
	resp, err := resumeWithFailingFinalHistory(t, 100)
	if err == nil {
		t.Fatal("a turn without final history must not be reported done")
	}
	want := []model.ContentBlock{model.TextBlock("Before"), model.TextBlock("After")}
	if resp.Cancelled || fmt.Sprint(resp.ContentBlocks) != fmt.Sprint(want) {
		t.Fatalf("reply %+v", resp)
	}
}
