package opencode

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
)

func TestOpenCodeIsRegisteredWithItsCapabilities(t *testing.T) {
	if _, err := backend.Lookup(model.BackendOpencode); err != nil {
		t.Fatal(err)
	}
	if _, err := backend.Capability[backend.OneShotter](model.BackendOpencode); err != nil {
		t.Fatal(err)
	}
	if _, err := backend.Capability[backend.NamingOneShotter](model.BackendOpencode); err != nil {
		t.Fatal(err)
	}
	if _, err := backend.Capability[backend.Steerer](model.BackendOpencode); err != nil {
		t.Fatal(err)
	}
	if _, err := backend.Capability[backend.Resumer](model.BackendOpencode); err != nil {
		t.Fatal(err)
	}
}

func TestListModelVariants(t *testing.T) {
	rt, _ := newTestRuntime(t)
	fake := newFakeV2(t)
	useServer(t, fake.opencodeServer())
	fake.models = []any{
		mustJSON(t, `{"id":"flash","providerID":"opencode","variants":[{"id":"low"},{"id":"max"}]}`),
		mustJSON(t, `{"id":"plain","providerID":"opencode"}`),
	}
	got, err := listModelVariants(rt)
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"opencode/flash":["low","max"],"opencode/plain":[]}`; jsonOf(t, got) != want {
		t.Fatalf("got %s", jsonOf(t, got))
	}
}

func TestRunRoutesA2xServerAndMapsTheResult(t *testing.T) {
	rt, _ := newTestRuntime(t)
	fake := newFakeV2(t)
	useServer(t, fake.opencodeServer())
	fake.onPrompt = scriptTurn("session.execution.succeeded",
		ev("session.text.delta", map[string]any{"assistantMessageID": "a", "ordinal": 0, "delta": "plan text"}))
	effort := model.EffortLevel("max")
	result, err := openCode{}.Run(context.Background(), rt, &backend.TurnRequest{
		SessionID: "jean-1", WorktreeID: "wt-1", RunID: "run-1", WorkingDir: "/repo",
		Message: "go", Model: "anthropic/claude", ExecutionMode: "plan", Effort: &effort,
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Content != "plan text" || result.ResumeID != "ses_1" || !result.WaitingForPlan || result.PID != 0 {
		t.Fatalf("result %+v", result)
	}
	if variant := fake.got("POST /api/session")[0]["model"].(map[string]any)["variant"]; variant != "max" {
		t.Fatalf("variant %v", variant)
	}
}

func TestRunCancelledBeforeStartTouchesNoServer(t *testing.T) {
	rt, _ := newTestRuntime(t)
	fake := newFakeV2(t)
	useServer(t, fake.opencodeServer())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	result, err := openCode{}.Run(ctx, rt, &backend.TurnRequest{SessionID: "s", ResumeID: "ses_old", Message: "go"})
	if err != nil || !result.Cancelled || result.ResumeID != "ses_old" {
		t.Fatalf("result %+v err %v", result, err)
	}
	if fake.saw("POST /api/session") {
		t.Fatal("server used after cancel")
	}
}

func TestOneShotRejectsABadSchemaAndExtractsJSONOn2x(t *testing.T) {
	rt, _ := newTestRuntime(t)
	if _, err := (openCode{}).OneShot(context.Background(), rt, backend.OneShotRequest{Prompt: "p", JSONSchema: "{"}); err == nil || !strings.HasPrefix(err.Error(), "Invalid JSON schema: ") {
		t.Fatalf("err %v", err)
	}
	fake := newFakeV2(t)
	useServer(t, fake.opencodeServer())
	fake.onPrompt = scriptTurn("session.execution.succeeded",
		ev("session.text.delta", map[string]any{"assistantMessageID": "a", "ordinal": 0, "delta": "Sure: {\"title\":\"t\"} done"}))
	text, err := (openCode{}).OneShot(context.Background(), rt, backend.OneShotRequest{Prompt: "p", Model: "a/b", JSONSchema: `{"type":"object"}`})
	if err != nil || text != `{"title":"t"}` {
		t.Fatalf("text %q err %v", text, err)
	}
	if dir := fake.got("POST /api/session")[0]["location"].(map[string]any)["directory"]; dir != "." {
		t.Fatalf("directory %v", dir)
	}
}

// startOpenCodeRun creates session metadata with a running OpenCode run.
func startOpenCodeRun(t *testing.T, rt *core.Runtime, sessionID string) *store.RunLogWriter {
	t.Helper()
	b := model.BackendOpencode
	writer, err := store.StartRun(rt, store.StartRunArgs{SessionID: sessionID, WorktreeID: "wt-1", SessionName: "S", UserMessageID: "u", UserMessage: "hi", Backend: &b})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = writer.Close() })
	return writer
}

func TestSteerNeedsARunningOpenCodeRun(t *testing.T) {
	rt, _ := newTestRuntime(t)
	steer := func() error {
		return openCode{}.Steer(context.Background(), rt, backend.SteerRequest{SessionID: "jean-1", WorktreeID: "wt-1", Text: "more"})
	}
	if err := steer(); err == nil || err.Error() != "No metadata found for session: jean-1" {
		t.Fatalf("err %v", err)
	}
	writer := startOpenCodeRun(t, rt, "jean-1")
	if err := steer(); err == nil || err.Error() != "No OpenCode session id for session: jean-1" {
		t.Fatalf("err %v", err)
	}
	_ = writer.Complete("a", nil, nil)
	id := "ses_1"
	_ = store.WithExistingMetadataMut(rt, "jean-1", func(m *model.SessionMetadata) { m.OpencodeSessionID = &id })
	if err := steer(); err == nil || err.Error() != "No running OpenCode run for session: jean-1" {
		t.Fatalf("err %v", err)
	}
}

func TestSteerOn2xLogsTheMessageAndAnnouncesIt(t *testing.T) {
	rt, events := newTestRuntime(t)
	fake := newFakeV2(t)
	useServer(t, fake.opencodeServer())
	writer := startOpenCodeRun(t, rt, "jean-1")
	flag := registry.NewCancelFlag(context.Background())
	if !registry.RegisterCancelFlag("jean-1", flag) {
		t.Fatal("flag refused")
	}
	t.Cleanup(func() { registry.CleanupOwnedSessionRegistrations("jean-1", 0, flag) })
	registry.UpdateCancelFlagContext("jean-1", "ses_live", "/repo")
	defer v2RegisterTurn("ses_live")()

	err := openCode{}.Steer(context.Background(), rt, backend.SteerRequest{SessionID: "jean-1", WorktreeID: "wt-1", Text: "a <b> & c"})
	if err != nil {
		t.Fatal(err)
	}
	if got := fake.got("POST /api/session/ses_live/prompt"); len(got) != 1 || got[0]["text"] != "a <b> & c" {
		t.Fatalf("prompt %v", got)
	}
	lines, err := store.ReadRunLog(rt, "jean-1", writer.RunID())
	if err != nil {
		t.Fatal(err)
	}
	if last := lines[len(lines)-1]; last != `{"text":"a <b> & c","type":"steered_user_message"}` {
		t.Fatalf("run log line %s", last)
	}
	// core.Runtime.Emit HTML-escapes; clients decode the JSON.
	if got := events.named("chat:steered"); len(got) != 1 || payloadField(t, got[0], "text") != "a <b> & c" || payloadField(t, got[0], "worktree_id") != "wt-1" {
		t.Fatalf("steered %s", got)
	}
}

func TestResumeRebuildsTheTurnAndCompletesTheRun(t *testing.T) {
	rt, events := newTestRuntime(t)
	fake := newFakeV2(t)
	useServer(t, fake.opencodeServer())
	fake.history = mustJSON(t, `[{"id":"msg_idle","type":"idle","outcome":"succeeded"},
		{"id":"msg_a","type":"assistant","content":[{"type":"text","text":"the plan"},
			{"type":"tool","id":"c1","name":"read","state":{"status":"completed","input":{"path":"x"},"content":[{"type":"text","text":"out"}]}}]},
		{"id":"msg_p","type":"user"}]`).([]any)
	writer := startOpenCodeRun(t, rt, "jean-1")
	runID := writer.RunID()
	output, _ := writer.OutputFilePath()
	mode := "plan"
	turn := model.OpenCodeTurnRef{SessionID: "ses_9", PromptID: "msg_p"}
	done := make(chan struct{})
	outcome, err := openCode{}.Resume(context.Background(), rt, backend.ResumeRequest{
		SessionID: "jean-1", WorktreeID: "wt-1", OutputFile: output, Done: func() { close(done) },
		Run: model.RunEntry{RunID: runID, OpencodeTurn: &turn, ExecutionMode: &mode},
	})
	if err != nil || outcome != backend.ResumeStarted {
		t.Fatalf("outcome %v err %v", outcome, err)
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("resume did not finish")
	}
	if got := events.named("chat:done"); len(got) != 1 || payloadField(t, got[0], "waiting_for_plan") != true {
		t.Fatalf("done %s", got)
	}
	meta, _ := store.LoadMetadata(rt, "jean-1")
	if meta.OpencodeSessionID == nil || *meta.OpencodeSessionID != "ses_9" || meta.FindRun(runID).Status != model.RunCompleted {
		t.Fatalf("metadata %+v", meta)
	}
	data, _ := os.ReadFile(output)
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	want := []string{
		`{"message":{"content":[{"text":"the plan","type":"text"},{"id":"c1","input":{"file_path":"x"},"name":"Read","type":"tool_use"}]},"type":"assistant"}`,
		`{"message":{"content":[{"content":"out","tool_use_id":"c1","type":"tool_result"}]},"type":"user"}`,
	}
	if got := lines[len(lines)-2:]; strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("synthetic lines\n%s", strings.Join(got, "\n"))
	}
	if registry.IsSessionActivelyManaged("jean-1") {
		t.Fatal("cancel flag left registered")
	}
}

func TestResumeIsRefusedWhenTheSessionWasCancelled(t *testing.T) {
	rt, _ := newTestRuntime(t)
	writer := startOpenCodeRun(t, rt, "jean-2")
	// A cancel with nothing registered becomes pending.
	if _, err := registry.CancelProcess(rt, "jean-2", "wt-1"); err != nil {
		t.Fatal(err)
	}
	turn := model.OpenCodeTurnRef{SessionID: "ses_9", PromptID: "msg_p"}
	outcome, err := openCode{}.Resume(context.Background(), rt, backend.ResumeRequest{
		SessionID: "jean-2", WorktreeID: "wt-1", Done: func() { t.Error("Done called") },
		Run: model.RunEntry{RunID: writer.RunID(), OpencodeTurn: &turn},
	})
	if err != nil || outcome != backend.ResumeRefused {
		t.Fatalf("outcome %v err %v", outcome, err)
	}
	meta, _ := store.LoadMetadata(rt, "jean-2")
	if status := meta.FindRun(writer.RunID()).Status; status != model.RunCancelled {
		t.Fatalf("status %v", status)
	}
}

func dispatch(t *testing.T, rt *core.Runtime, name string, args any) error {
	t.Helper()
	raw, _ := json.Marshal(args)
	_, err := core.Dispatch(context.Background(), rt, name, raw)
	return err
}

func TestCommandsCheckTheirArguments(t *testing.T) {
	rt, _ := newTestRuntime(t)
	cases := []struct {
		name string
		args map[string]any
		want string
	}{
		{"answer_opencode_question", map[string]any{"toolCallId": "c", "answers": [][]string{}}, "Missing field: worktree_path"},
		{"answer_opencode_question", map[string]any{"worktreePath": "/r", "toolCallId": "c"}, "Missing field: answers"},
		{"respond_opencode_permission", map[string]any{"worktreePath": "/r", "requestId": "r"}, "Missing field: reply"},
		{"respond_opencode_permission", map[string]any{"worktree_path": "/r", "request_id": "r", "reply": "maybe"}, "Invalid OpenCode permission reply 'maybe' (expected once|always|reject)"},
		{"respond_opencode_permission", map[string]any{"worktreePath": "/r", "requestId": "  ", "reply": " once "}, "OpenCode permission request_id is required"},
	}
	for _, c := range cases {
		if err := dispatch(t, rt, c.name, c.args); err == nil || err.Error() != c.want {
			t.Errorf("%s %v: err %v, want %q", c.name, c.args, err, c.want)
		}
	}
}

func TestCommandsReachA2xServer(t *testing.T) {
	rt, _ := newTestRuntime(t)
	fake := newFakeV2(t)
	useServer(t, fake.opencodeServer())
	err := dispatch(t, rt, "respond_opencode_permission", map[string]any{"worktreePath": "/r", "requestId": "per_1", "reply": "once"})
	if err == nil || err.Error() != "OpenCode 2.x permission reply requires opencode_session_id" {
		t.Fatalf("err %v", err)
	}
	err = dispatch(t, rt, "respond_opencode_permission", map[string]any{"worktreePath": "/r", "requestId": "per_1", "reply": "reject", "message": " no ", "opencodeSessionId": "ses_1"})
	if err != nil {
		t.Fatal(err)
	}
	if got := fake.got("POST /api/session/ses_1/permission/per_1/reply"); len(got) != 1 || got[0]["message"] != "no" || got[0]["decision"] != "reject" {
		t.Fatalf("reply %v", got)
	}
	fake.forms = mustJSON(t, `[{"id":"frm_1","sessionID":"ses_1","metadata":{"tool":{"id":"call_q"}},"fields":[{"key":"q0","type":"string"}]}]`).([]any)
	if err := dispatch(t, rt, "answer_opencode_question", map[string]any{"worktreePath": "/r", "toolCallId": "call_q", "answers": [][]string{{"Yes"}}}); err != nil {
		t.Fatal(err)
	}
	if !fake.saw("POST /api/session/ses_1/form/frm_1/reply") {
		t.Fatal("form not answered")
	}
}

func TestAbortSessionInterruptsA2xTurn(t *testing.T) {
	fake := newFakeV2(t)
	useServer(t, fake.opencodeServer())
	abortSession("ses_1", "/repo")
	if !fake.saw("POST /api/session/ses_1/interrupt") {
		t.Fatal("no interrupt")
	}
}
