package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/naming"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/chat/sessions"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
)

// End-to-end tests of send_chat_message and the other chat-send commands,
// driven through core.Dispatch with fake backends registered for this test
// binary (the root package imports no backend).

type fakeRunFunc func(ctx context.Context, rt *core.Runtime, req *backend.TurnRequest) (*backend.TurnResult, error)

type fakeResumeFunc func(ctx context.Context, rt *core.Runtime, req backend.ResumeRequest) (backend.ResumeOutcome, error)

var (
	fakeMu     sync.Mutex
	fakeRuns   = map[model.Backend]fakeRunFunc{}
	fakeResume fakeResumeFunc
)

type fakeBackend struct{ b model.Backend }

func (f fakeBackend) Run(ctx context.Context, rt *core.Runtime, req *backend.TurnRequest) (*backend.TurnResult, error) {
	fakeMu.Lock()
	run := fakeRuns[f.b]
	fakeMu.Unlock()
	return run(ctx, rt, req)
}

func (f fakeBackend) Resume(ctx context.Context, rt *core.Runtime, req backend.ResumeRequest) (backend.ResumeOutcome, error) {
	fakeMu.Lock()
	resume := fakeResume
	fakeMu.Unlock()
	return resume(ctx, rt, req)
}

func init() {
	for _, b := range []model.Backend{model.BackendClaude, model.BackendCodex, model.BackendOpencode,
		model.BackendDevin, model.BackendAntigravity, model.BackendCommandcode} {
		backend.Register(b, fakeBackend{b})
	}
}

func setFakeRun(t *testing.T, b model.Backend, run fakeRunFunc) {
	t.Helper()
	fakeMu.Lock()
	fakeRuns[b] = run
	fakeMu.Unlock()
	t.Cleanup(func() {
		fakeMu.Lock()
		delete(fakeRuns, b)
		fakeMu.Unlock()
	})
}

type sendHarness struct {
	t      *testing.T
	rt     *core.Runtime
	wtPath string

	mu      sync.Mutex
	events  []event
	queue   []string
	namings []backend.NamingRequest
}

type event struct {
	name    string
	payload string
}

// The harness is the installed queue and namer: they record calls instead
// of draining queues and spawning naming in the background.
func (h *sendHarness) TriggerQueueSteer(*core.Runtime, model.Backend, string, string, string) {}
func (h *sendHarness) ScheduleWakeup(*core.Runtime, string, string, string, json.RawMessage) error {
	return nil
}
func (h *sendHarness) DrainQueue(_ *core.Runtime, _, _, sessionID string) {
	h.record(&h.queue, "drain:"+sessionID)
}
func (h *sendHarness) ReportRunEnd(_ *core.Runtime, sessionID string, errMsg *string) {
	h.record(&h.queue, "report:"+sessionID+":"+debugOpt(errMsg))
}

func (h *sendHarness) record(list *[]string, entry string) {
	h.mu.Lock()
	*list = append(*list, entry)
	h.mu.Unlock()
}

func newSendHarness(t *testing.T) *sendHarness {
	t.Helper()
	h := &sendHarness{t: t, rt: newTestRuntime(t), wtPath: t.TempDir()}
	h.rt.Subscribe(func(name string, payload json.RawMessage) {
		h.mu.Lock()
		h.events = append(h.events, event{name, string(payload)})
		h.mu.Unlock()
	})
	previousQueue := backend.QueueService()
	backend.SetQueue(h)
	backend.SetNamer(func(_ *core.Runtime, req backend.NamingRequest) {
		h.mu.Lock()
		h.namings = append(h.namings, req)
		h.mu.Unlock()
	})
	t.Cleanup(func() {
		childStops.Wait() // it reads the data dir the test is about to remove
		backend.SetQueue(previousQueue)
		backend.SetNamer(naming.SpawnNaming)
	})
	return h
}

func (h *sendHarness) createSession(backendName string) model.Session {
	h.t.Helper()
	args := sessions.CreateSessionArgs{WorktreeID: "wt-1", WorktreePath: h.wtPath}
	if backendName != "" {
		args.Backend = &backendName
	}
	session, err := sessions.CreateSession(context.Background(), h.rt, args)
	if err != nil {
		h.t.Fatal(err)
	}
	h.takeEvents()
	return session
}

func (h *sendHarness) dispatch(name string, args map[string]any) (json.RawMessage, error) {
	h.t.Helper()
	raw, _ := json.Marshal(args)
	return core.Dispatch(context.Background(), h.rt, name, raw)
}

func (h *sendHarness) send(sessionID, message string, extra map[string]any) (model.ChatMessage, error) {
	h.t.Helper()
	args := map[string]any{"sessionId": sessionID, "worktreeId": "wt-1", "worktreePath": h.wtPath, "message": message}
	for k, v := range extra {
		args[k] = v
	}
	raw, err := h.dispatch("send_chat_message", args)
	var reply model.ChatMessage
	if err == nil {
		if decodeErr := json.Unmarshal(raw, &reply); decodeErr != nil {
			h.t.Fatalf("decode %s: %v", raw, decodeErr)
		}
	}
	return reply, err
}

func (h *sendHarness) takeEvents() []event {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := h.events
	h.events = nil
	return out
}

func (h *sendHarness) sessionsIndex() model.WorktreeSessions {
	h.t.Helper()
	index, err := store.LoadSessions(h.rt, "wt-1")
	if err != nil {
		h.t.Fatal(err)
	}
	return index
}

func (h *sendHarness) session(sessionID string) model.Session {
	h.t.Helper()
	index := h.sessionsIndex()
	s := index.FindSession(sessionID)
	if s == nil {
		h.t.Fatalf("session %s missing", sessionID)
	}
	return *s
}

func (h *sendHarness) runs(sessionID string) []model.RunEntry {
	h.t.Helper()
	metadata, err := store.LoadMetadata(h.rt, sessionID)
	if err != nil || metadata == nil {
		h.t.Fatalf("metadata of %s: %v", sessionID, err)
	}
	return metadata.Runs
}

func eventNamed(events []event, name string) (map[string]any, bool) {
	for _, e := range events {
		if e.name == name {
			var payload map[string]any
			_ = json.Unmarshal([]byte(e.payload), &payload)
			return payload, true
		}
	}
	return nil, false
}

func writeOutput(t *testing.T, path string, lines ...string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for _, line := range lines {
		if _, err := f.WriteString(line + "\n"); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRecapProposesParallelWorkOnlyWhenTheUserCanStartIt(t *testing.T) {
	for name, tc := range map[string]struct {
		args map[string]any
		want bool
	}{
		"user send":                {map[string]any{"parallelExecutionPrompt": "Use sub-agents."}, true},
		"no recap":                 {map[string]any{"parallelExecutionPrompt": "Use sub-agents.", "includeRecap": false}, false},
		"sub-agents off, or child": {map[string]any{}, false},
	} {
		t.Run(name, func(t *testing.T) {
			h := newSendHarness(t)
			session := h.createSession("")
			var prompt string
			setFakeRun(t, model.BackendClaude, func(_ context.Context, _ *core.Runtime, req *backend.TurnRequest) (*backend.TurnResult, error) {
				prompt = req.SystemPrompt
				return &backend.TurnResult{Content: "Done."}, nil
			})
			if _, err := h.send(session.ID, "go", tc.args); err != nil {
				t.Fatal(err)
			}
			if got := strings.Contains(prompt, parallelPlanInstruction); got != tc.want {
				t.Errorf("proposes = %t, want %t", got, tc.want)
			}
		})
	}
}

func TestSendChatMessageRunsTheTurnAndPersistsIt(t *testing.T) {
	h := newSendHarness(t)
	session := h.createSession("")

	var requests []backend.TurnRequest
	var inputDuringRun string
	setFakeRun(t, model.BackendClaude, func(_ context.Context, rt *core.Runtime, req *backend.TurnRequest) (*backend.TurnResult, error) {
		requests = append(requests, *req)
		data, _ := os.ReadFile(req.InputFile)
		inputDuringRun = string(data)
		if !registry.HasActiveSend(req.SessionID) {
			t.Error("the send claim must be held while the turn runs")
		}
		req.OnPID(4242)
		writeOutput(t, req.OutputFile,
			`{"type":"assistant","session_id":"claude-abc","message":{"content":[{"type":"text","text":"Hi there, all done."}]}}`,
			`{"type":"result","session_id":"claude-abc"}`)
		return &backend.TurnResult{Content: "Hi there, all done.", ResumeID: "claude-abc"}, nil
	})

	reply, err := h.send(session.ID, "hello world", map[string]any{"executionMode": "build"})
	if err != nil {
		t.Fatal(err)
	}
	if reply.Content != "Hi there, all done." || reply.Role != model.RoleAssistant || reply.Cancelled || reply.SessionID != session.ID {
		t.Fatalf("reply %+v", reply)
	}

	req := requests[0]
	if req.Message != "hello world" || req.ResumeID != "" || req.ExecutionMode != "build" || req.WorkingDir != h.wtPath {
		t.Fatalf("turn request %+v", req)
	}
	if req.Model == "" || req.Model != deref(session.SelectedModel) {
		t.Errorf("model %q, want the session's %v", req.Model, debugOpt(session.SelectedModel))
	}
	if !strings.Contains(req.SystemPrompt, recapInstruction) || !strings.Contains(req.SystemPrompt, claudeBuildModeInstruction) {
		t.Errorf("system prompt lacks recap or build instruction:\n%s", req.SystemPrompt)
	}
	if !strings.Contains(inputDuringRun, "hello world") {
		t.Errorf("input file during the run: %q", inputDuringRun)
	}
	if _, err := os.Stat(req.InputFile); !os.IsNotExist(err) {
		t.Errorf("input file must be deleted after the turn: %v", err)
	}

	runs := h.runs(session.ID)
	if len(runs) != 1 {
		t.Fatalf("runs %+v", runs)
	}
	run := runs[0]
	if run.Status != model.RunCompleted || deref(run.AssistantMessageID) != reply.ID || deref(run.ClaudeSessionID) != "claude-abc" ||
		run.UserMessage != "hello world" || deref(run.ExecutionMode) != "build" || run.Backend == nil || *run.Backend != model.BackendClaude ||
		run.PID == nil || *run.PID != 4242 {
		t.Fatalf("run %+v", run)
	}
	saved := h.session(session.ID)
	if deref(saved.ClaudeSessionID) != "claude-abc" || saved.WaitingForInput || !saved.SessionNamingCompleted {
		t.Fatalf("session %+v", saved)
	}

	events := h.takeEvents()
	sending, ok := eventNamed(events, "chat:sending")
	if !ok || sending["user_message"] != "hello world" || sending["execution_mode"] != "build" || sending["session_id"] != session.ID {
		t.Errorf("chat:sending %v", sending)
	}
	done, ok := eventNamed(events, "chat:done")
	if !ok || done["run_id"] != run.RunID || done["waiting_for_plan"] != false || done["status_version"] == nil {
		t.Errorf("chat:done %v", done)
	}
	if _, ok := eventNamed(events, "chat:user-turn"); ok {
		t.Error("a successful turn emits no chat:user-turn")
	}
	recent := false
	for _, e := range events {
		recent = recent || (e.name == "cache:invalidate" && strings.Contains(e.payload, "recent-worktrees") && strings.Contains(e.payload, "unread-sessions"))
	}
	if !recent {
		t.Error("missing recent-worktrees/unread-sessions invalidation")
	}
	if want := []string{"report:" + session.ID + ":None", "drain:" + session.ID}; !slices.Equal(h.queue, want) {
		t.Errorf("queue calls %v, want %v", h.queue, want)
	}
	if len(h.namings) != 1 || !h.namings[0].GenerateSessionName || h.namings[0].FirstMessage != "hello world" {
		t.Errorf("naming requests %+v", h.namings)
	}

	// The next turn resumes the conversation and does not name again.
	if _, err := h.send(session.ID, "and again", nil); err != nil {
		t.Fatal(err)
	}
	if requests[1].ResumeID != "claude-abc" {
		t.Errorf("second turn resume id %q", requests[1].ResumeID)
	}
	if len(h.namings) != 1 {
		t.Errorf("naming ran again: %+v", h.namings)
	}
}

func TestPlanModeReplyWaitsForApproval(t *testing.T) {
	h := newSendHarness(t)
	session := h.createSession("")
	setFakeRun(t, model.BackendClaude, func(context.Context, *core.Runtime, *backend.TurnRequest) (*backend.TurnResult, error) {
		return &backend.TurnResult{Content: "Here is the plan.", ResumeID: "c-1"}, nil
	})
	reply, err := h.send(session.ID, "plan it", map[string]any{"executionMode": "plan"})
	if err != nil {
		t.Fatal(err)
	}
	saved := h.session(session.ID)
	if !saved.WaitingForInput || deref(saved.WaitingForInputType) != "plan" || deref(saved.PendingPlanMessageID) != reply.ID {
		t.Fatalf("session %+v", saved)
	}
	if done, _ := eventNamed(h.takeEvents(), "chat:done"); done["waiting_for_plan"] != true {
		t.Errorf("chat:done %v", done)
	}

	// mark_plan_approved clears the wait and records the message.
	if _, err := h.dispatch("mark_plan_approved", map[string]any{
		"sessionId": session.ID, "worktreeId": "wt-1", "worktreePath": h.wtPath, "messageId": reply.ID,
	}); err != nil {
		t.Fatal(err)
	}
	saved = h.session(session.ID)
	if saved.WaitingForInput || saved.PendingPlanMessageID != nil || !slices.Contains(saved.ApprovedPlanMessageIDs, reply.ID) {
		t.Fatalf("after approval %+v", saved)
	}
}

func TestInstantCancelWithdrawsThePromptAndKeepsTheResumeID(t *testing.T) {
	h := newSendHarness(t)
	session := h.createSession("codex")
	setFakeRun(t, model.BackendCodex, func(context.Context, *core.Runtime, *backend.TurnRequest) (*backend.TurnResult, error) {
		return &backend.TurnResult{Cancelled: true, ResumeID: "thread-1"}, nil
	})
	reply, err := h.send(session.ID, "do it", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !reply.Cancelled || reply.Content != "" {
		t.Fatalf("reply %+v", reply)
	}
	if run := h.runs(session.ID)[0]; run.Status != model.RunCancelled || run.AssistantMessageID != nil {
		t.Fatalf("run %+v", run)
	}
	if got := deref(h.session(session.ID).CodexThreadID); got != "thread-1" {
		t.Errorf("codex thread id %q", got)
	}
	events := h.takeEvents()
	turn, ok := eventNamed(events, "chat:user-turn")
	if !ok || turn["user_turn"] != "withdrawn" || turn["restore_draft"] != true {
		t.Errorf("chat:user-turn %v", turn)
	}
	if _, ok := eventNamed(events, "chat:done"); ok {
		t.Error("a cancelled turn emits no chat:done")
	}
}

func TestProviderErrorKeepsTheFailedPromptButAuthFailureWithdrawsIt(t *testing.T) {
	h := newSendHarness(t)
	startAuthFailureListener(h.rt)
	session := h.createSession("")
	message := "API Error: overloaded"
	setFakeRun(t, model.BackendClaude, func(_ context.Context, rt *core.Runtime, req *backend.TurnRequest) (*backend.TurnResult, error) {
		backend.NewEvents(rt, req.SessionID, req.WorktreeID).Error(message)
		return &backend.TurnResult{ErrorEmitted: true}, nil
	})

	reply, err := h.send(session.ID, "first", nil)
	if err != nil || !reply.Cancelled {
		t.Fatalf("reply %+v err %v", reply, err)
	}
	run := h.runs(session.ID)[0]
	if !run.ProviderRejected || run.Status != model.RunCancelled {
		t.Fatalf("rejected run %+v", run)
	}
	events := h.takeEvents()
	if turn, _ := eventNamed(events, "chat:user-turn"); turn["user_turn"] != "persisted" || turn["failed"] != true {
		t.Errorf("chat:user-turn %v", turn)
	}
	// chat:error went out while the run was still "running" on disk: clients
	// must refetch after the final status.
	if last := events[len(events)-1]; last.name != "cache:invalidate" || !strings.Contains(last.payload, `"sessions"`) {
		t.Errorf("last event %+v, want a sessions refresh", last)
	}

	message = "Invalid API key · Please run /login"
	if _, err := h.send(session.ID, "second", nil); err != nil {
		t.Fatal(err)
	}
	run = h.runs(session.ID)[1]
	if run.ProviderRejected || run.Status != model.RunCancelled {
		t.Fatalf("auth-failed run %+v", run)
	}
	if turn, _ := eventNamed(h.takeEvents(), "chat:user-turn"); turn["user_turn"] != "withdrawn" {
		t.Errorf("chat:user-turn %v", turn)
	}
}

func TestBackendErrorAfterTheCLIFinishedSalvagesTheRun(t *testing.T) {
	h := newSendHarness(t)
	session := h.createSession("")
	setFakeRun(t, model.BackendClaude, func(_ context.Context, _ *core.Runtime, req *backend.TurnRequest) (*backend.TurnResult, error) {
		writeOutput(t, req.OutputFile, `{"type":"result","session_id":"claude-xyz","result":"done"}`)
		return nil, errors.New("tail timed out")
	})
	_, err := h.send(session.ID, "go", nil)
	if err == nil || err.Error() != "tail timed out" {
		t.Fatalf("err %v", err)
	}
	run := h.runs(session.ID)[0]
	if run.Status != model.RunCompleted || deref(run.ClaudeSessionID) != "claude-xyz" {
		t.Fatalf("run %+v", run)
	}
	if got := deref(h.session(session.ID).ClaudeSessionID); got != "claude-xyz" {
		t.Errorf("session resume id %q", got)
	}
	if turn, _ := eventNamed(h.takeEvents(), "chat:user-turn"); turn["user_turn"] != "persisted" {
		t.Errorf("chat:user-turn %v", turn)
	}
	if want := "report:" + session.ID + `:Some("tail timed out")`; h.queue[0] != want {
		t.Errorf("queue %v, want first %s", h.queue, want)
	}
}

func TestBackendPanicCrashesTheRun(t *testing.T) {
	h := newSendHarness(t)
	session := h.createSession("")
	setFakeRun(t, model.BackendClaude, func(context.Context, *core.Runtime, *backend.TurnRequest) (*backend.TurnResult, error) {
		panic("boom")
	})
	_, err := h.send(session.ID, "go", nil)
	if err == nil || err.Error() != "CLI execution thread closed unexpectedly (possible crash or panic)" {
		t.Fatalf("err %v", err)
	}
	if run := h.runs(session.ID)[0]; run.Status != model.RunCrashed {
		t.Fatalf("run %+v", run)
	}
	if registry.HasActiveSend(session.ID) {
		t.Error("send claim leaked")
	}
}

func TestFullAccessOfAnEarlierTurnDoesNotCarryOver(t *testing.T) {
	h := newSendHarness(t)
	session := h.createSession("")
	t.Cleanup(func() { registry.SetYoloAutoApprove(session.ID, false) })
	registry.SetYoloAutoApprove(session.ID, true)
	for _, mode := range []string{"supervised", "yolo", "supervised"} {
		setFakeRun(t, model.BackendClaude, func(_ context.Context, _ *core.Runtime, req *backend.TurnRequest) (*backend.TurnResult, error) {
			if got := registry.IsYoloAutoApprove(req.SessionID); got != (mode == "yolo") {
				t.Errorf("%s turn: auto-approve %t", mode, got)
			}
			return &backend.TurnResult{Content: "ok"}, nil
		})
		if _, err := h.send(session.ID, "go", map[string]any{"executionMode": mode}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestBusySessionRejectsTheSend(t *testing.T) {
	h := newSendHarness(t)
	session := h.createSession("")
	claim, ok := registry.TryAcquireSendClaim(session.ID)
	if !ok {
		t.Fatal("claim")
	}
	defer claim.Release()
	_, err := sendChatMessage(context.Background(), h.rt, backend.SendRequest{
		SessionID: session.ID, WorktreeID: "wt-1", WorktreePath: h.wtPath, Message: "hi",
	})
	var sendErr *backend.SendError
	if !errors.As(err, &sendErr) || !sendErr.Busy || sendErr.UserTurn != model.TurnNotAccepted ||
		sendErr.Message != "Session already has an active request" {
		t.Fatalf("err %#v", err)
	}
	if metadata, _ := store.LoadMetadata(h.rt, session.ID); metadata != nil && len(metadata.Runs) > 0 {
		t.Error("a rejected send must not start a run")
	}
}

func TestSendRejectsDeletedAndUnknownSessions(t *testing.T) {
	h := newSendHarness(t)
	session := h.createSession("")
	if err := store.WithSessionsMut(h.rt, "wt-1", func(w *model.WorktreeSessions) error {
		w.FindSession(session.ID).ArchivedAt = core.Ptr(uint64(1))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	_, err := h.send(session.ID, "hi", nil)
	want := "Session was deleted and cannot run (sessionId: " + session.ID + ")."
	if err == nil || err.Error() != want {
		t.Fatalf("err %v", err)
	}
	if e, ok := eventNamed(h.takeEvents(), "chat:error"); !ok || e["error"] != want {
		t.Errorf("chat:error %v", e)
	}

	_, err = h.send("missing", "hi", nil)
	if err == nil || !strings.HasPrefix(err.Error(), "Session not found: missing. Available sessions: [\"") || !strings.Contains(err.Error(), "\""+session.ID+"\"]") {
		t.Fatalf("err %v", err)
	}
	if e, _ := eventNamed(h.takeEvents(), "chat:error"); e["error"] != sessionNotFoundUserError {
		t.Errorf("chat:error %v", e)
	}
	if _, err := h.send(session.ID, "   ", nil); err == nil || err.Error() != "Message cannot be empty" {
		t.Errorf("empty message: %v", err)
	}
	if _, err := h.dispatch("send_chat_message", map[string]any{"sessionId": session.ID, "worktreeId": "wt-1", "worktreePath": h.wtPath}); err == nil || err.Error() != "Missing field: message" {
		t.Errorf("missing message: %v", err)
	}
}

func TestBackendSwitchInjectsHandoffAndStartsAFreshThread(t *testing.T) {
	h := newSendHarness(t)
	session := h.createSession("")
	setFakeRun(t, model.BackendClaude, func(_ context.Context, _ *core.Runtime, req *backend.TurnRequest) (*backend.TurnResult, error) {
		writeOutput(t, req.OutputFile, `{"type":"assistant","message":{"content":[{"type":"text","text":"Claude answer"}]}}`)
		return &backend.TurnResult{Content: "Claude answer", ResumeID: "c-1"}, nil
	})
	if _, err := h.send(session.ID, "first question", nil); err != nil {
		t.Fatal(err)
	}
	// A stale Codex thread from an earlier switch must not be resumed.
	if err := mutateSession(h.rt, "wt-1", session.ID, func(s *model.Session) { s.CodexThreadID = core.Ptr("old-thread") }); err != nil {
		t.Fatal(err)
	}
	var codexReq backend.TurnRequest
	setFakeRun(t, model.BackendCodex, func(_ context.Context, _ *core.Runtime, req *backend.TurnRequest) (*backend.TurnResult, error) {
		codexReq = *req
		return &backend.TurnResult{Content: "Codex answer", ResumeID: "thread-2"}, nil
	})
	if _, err := h.send(session.ID, "second question", map[string]any{"backend": "codex", "model": "gpt-5.2-codex"}); err != nil {
		t.Fatal(err)
	}
	if codexReq.ResumeID != "" {
		t.Errorf("codex resumed %q on a provider switch", codexReq.ResumeID)
	}
	if !strings.HasPrefix(codexReq.Message, handoffOpenTag) || !strings.HasSuffix(codexReq.Message, "\n\nsecond question") ||
		!strings.Contains(codexReq.Message, "User: first question") || !strings.Contains(codexReq.Message, "Assistant: Claude answer") {
		t.Errorf("handoff message:\n%s", codexReq.Message)
	}
	saved := h.session(session.ID)
	if saved.Backend != model.BackendCodex || deref(saved.CodexThreadID) != "thread-2" {
		t.Errorf("session backend %s thread %v", saved.Backend, debugOpt(saved.CodexThreadID))
	}
	// The visible user message is the plain prompt.
	if run := h.runs(session.ID)[1]; run.UserMessage != "second question" {
		t.Errorf("run user message %q", run.UserMessage)
	}
}

func TestOpenCodeTurnGetsACancelFlagAndASyntheticReply(t *testing.T) {
	h := newSendHarness(t)
	session := h.createSession("opencode")
	setFakeRun(t, model.BackendOpencode, func(ctx context.Context, _ *core.Runtime, req *backend.TurnRequest) (*backend.TurnResult, error) {
		if !registry.IsSessionActivelyManaged(req.SessionID) || ctx.Err() != nil {
			t.Error("OpenCode turn must run with a registered, live cancel flag")
		}
		output := "file contents"
		return &backend.TurnResult{
			Content:       "the answer",
			ResumeID:      "ses_1",
			ContentBlocks: []model.ContentBlock{model.TextBlock(req.Message), model.TextBlock("the answer"), model.ToolUseBlock("t1")},
			ToolCalls:     []model.ToolCall{{ID: "t1", Name: "read", Input: model.Value(`{"path":"a"}`), Output: &output}},
		}, nil
	})
	if _, err := h.send(session.ID, "read a", nil); err != nil {
		t.Fatal(err)
	}
	if registry.IsSessionActivelyManaged(session.ID) {
		t.Error("cancel flag not cleaned up")
	}
	run := h.runs(session.ID)[0]
	lines, err := store.ReadRunLog(h.rt, session.ID, run.RunID)
	if err != nil {
		t.Fatal(err)
	}
	tail := lines[len(lines)-2:]
	wantAssistant := `{"message":{"content":[{"text":"the answer","type":"text"},{"id":"t1","input":{"path":"a"},"name":"read","type":"tool_use"}]},"type":"assistant"}`
	wantResult := `{"message":{"content":[{"content":"file contents","tool_use_id":"t1","type":"tool_result"}]},"type":"user"}`
	if tail[0] != wantAssistant || tail[1] != wantResult {
		t.Errorf("synthetic lines:\n%s\n%s", tail[0], tail[1])
	}
	if got := deref(h.session(session.ID).OpencodeSessionID); got != "ses_1" {
		t.Errorf("opencode session id %q", got)
	}
}

func TestCheckpointIsAttachedInAGitWorktree(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	h := newSendHarness(t)
	for _, args := range [][]string{
		{"init", "-q"}, {"config", "user.email", "t@example.com"}, {"config", "user.name", "t"},
		{"commit", "-q", "--allow-empty", "-m", "init"},
	} {
		if out, err := exec.Command("git", append([]string{"-C", h.wtPath}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	if err := os.WriteFile(filepath.Join(h.wtPath, "a.txt"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	session := h.createSession("")
	setFakeRun(t, model.BackendClaude, func(context.Context, *core.Runtime, *backend.TurnRequest) (*backend.TurnResult, error) {
		return &backend.TurnResult{Content: "changed the files", ResumeID: "c"}, nil
	})
	if _, err := h.send(session.ID, "edit", nil); err != nil {
		t.Fatal(err)
	}
	run := h.runs(session.ID)[0]
	created, ok := eventNamed(h.takeEvents(), "checkpoint:created")
	if !ok || run.CheckpointID == nil || created["checkpoint_id"] != *run.CheckpointID || created["run_id"] != run.RunID {
		t.Fatalf("checkpoint event %v run %+v", created, run)
	}
}

func TestCancelIdleSessionFinishesOrphanedRuns(t *testing.T) {
	h := newSendHarness(t)
	session := h.createSession("")
	writer, err := store.StartRun(h.rt, store.StartRunArgs{SessionID: session.ID, WorktreeID: "wt-1", SessionName: session.Name, UserMessageID: "u", UserMessage: "hi"})
	if err != nil {
		t.Fatal(err)
	}
	writer.Close()
	raw, err := h.dispatch("cancel_chat_message", map[string]any{"sessionId": session.ID, "worktreeId": "wt-1"})
	if err != nil || string(raw) != "false" {
		t.Fatalf("cancel: %s %v", raw, err)
	}
	if run := h.runs(session.ID)[0]; run.Status == model.RunRunning {
		t.Fatalf("orphaned run still running: %+v", run)
	}
	if _, ok := eventNamed(h.takeEvents(), "chat:cancelled"); !ok {
		t.Error("missing chat:cancelled")
	}
}

func TestClearSessionHistoryResetsTheConversation(t *testing.T) {
	h := newSendHarness(t)
	session := h.createSession("")
	if err := mutateSession(h.rt, "wt-1", session.ID, func(s *model.Session) {
		s.Name = "Renamed"
		s.ClaudeSessionID = core.Ptr("c")
		s.CodexThreadID = core.Ptr("t")
		s.SessionNamingCompleted = true
	}); err != nil {
		t.Fatal(err)
	}
	dir, _ := store.SessionDir(h.rt, session.ID)
	runLog := filepath.Join(dir, "run-1.jsonl")
	if err := os.WriteFile(runLog, []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	defaultName := fmt.Sprintf("Session %d", len(h.sessionsIndex().Sessions))
	if _, err := h.dispatch("clear_session_history", map[string]any{"sessionId": session.ID, "worktreeId": "wt-1", "worktreePath": h.wtPath}); err != nil {
		t.Fatal(err)
	}
	saved := h.session(session.ID)
	if saved.ClaudeSessionID != nil || saved.CodexThreadID != nil || saved.SessionNamingCompleted || saved.Name != defaultName ||
		saved.MessageCount == nil || *saved.MessageCount != 0 {
		t.Fatalf("session %+v", saved)
	}
	if _, err := os.Stat(runLog); !os.IsNotExist(err) {
		t.Errorf("run log not deleted: %v", err)
	}
	events := h.takeEvents()
	if renamed, ok := eventNamed(events, "session-renamed"); !ok || renamed["old_name"] != "Renamed" || renamed["new_name"] != defaultName {
		t.Errorf("session-renamed %v", renamed)
	}
	if _, ok := eventNamed(events, "cache:invalidate"); !ok {
		t.Error("missing sessions invalidation")
	}

	// A traversal id never reaches the file system.
	victim := filepath.Join(h.rt.DataDir, "sessions", "keep")
	if err := os.MkdirAll(victim, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := h.dispatch("clear_session_history", map[string]any{"sessionId": "../keep", "worktreeId": "wt-1", "worktreePath": h.wtPath}); err == nil {
		t.Error("traversal id accepted")
	}
	if _, err := os.Stat(victim); err != nil {
		t.Errorf("directory outside the session data was touched: %v", err)
	}
}

func TestSaveCancelledMessageIgnoresEmptyContent(t *testing.T) {
	h := newSendHarness(t)
	if _, err := h.dispatch("save_cancelled_message", map[string]any{
		"sessionId": "s", "worktreeId": "wt-1", "worktreePath": h.wtPath, "content": "",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.dispatch("save_cancelled_message", map[string]any{
		"sessionId": "s", "worktreeId": "wt-1", "worktreePath": h.wtPath,
	}); err == nil || err.Error() != "Missing field: content" {
		t.Errorf("missing content: %v", err)
	}
}

func TestResumeSessionDispatchesToTheBackendResumer(t *testing.T) {
	h := newSendHarness(t)
	session := h.createSession("")
	writer, err := store.StartRun(h.rt, store.StartRunArgs{SessionID: session.ID, WorktreeID: "wt-1", SessionName: session.Name, UserMessageID: "u", UserMessage: "hi"})
	if err != nil {
		t.Fatal(err)
	}
	writer.Close()
	if err := store.WithExistingMetadataMut(h.rt, session.ID, func(m *model.SessionMetadata) {
		m.Runs[0].Status = model.RunResumable
		m.Runs[0].PID = core.Ptr(uint32(99999))
	}); err != nil {
		t.Fatal(err)
	}

	var got []backend.ResumeRequest
	outcome := backend.ResumeStarted
	fakeMu.Lock()
	fakeResume = func(_ context.Context, _ *core.Runtime, req backend.ResumeRequest) (backend.ResumeOutcome, error) {
		got = append(got, req)
		req.Done()
		req.Done()
		return outcome, nil
	}
	fakeMu.Unlock()
	t.Cleanup(func() { fakeMu.Lock(); fakeResume = nil; fakeMu.Unlock() })

	args := map[string]any{"sessionId": session.ID, "worktreeId": "wt-1"}
	raw, err := h.dispatch("resume_session", args)
	if err != nil || string(raw) != `{"resumed":true,"run_count":1}` {
		t.Fatalf("resume: %s %v", raw, err)
	}
	wantOutput, _ := store.RunLogPath(h.rt, session.ID, writer.RunID())
	if len(got) != 1 || got[0].Run.RunID != writer.RunID() || got[0].OutputFile != wantOutput || got[0].WorktreeID != "wt-1" {
		t.Fatalf("resume requests %+v", got)
	}
	if want := []string{"report:" + session.ID + ":None"}; !slices.Equal(h.queue, want) {
		t.Errorf("Done must report the run end once: %v", h.queue)
	}

	outcome = backend.ResumeRefused
	if raw, _ := h.dispatch("resume_session", args); string(raw) != `{"resumed":false,"run_count":0}` {
		t.Errorf("refused resume: %s", raw)
	}
	if _, err := h.dispatch("resume_session", map[string]any{"sessionId": "..", "worktreeId": "wt-1"}); err == nil {
		t.Error("traversal id accepted")
	}
}

func TestCheckResumableSessionsAndRunningSessions(t *testing.T) {
	h := newSendHarness(t)
	raw, err := h.dispatch("check_resumable_sessions", nil)
	if err != nil || string(raw) != "[]" {
		t.Fatalf("check: %s %v", raw, err)
	}
	raw, err = h.dispatch("has_running_sessions", nil)
	if err != nil || string(raw) != "false" {
		t.Fatalf("has_running_sessions: %s %v", raw, err)
	}
}

func TestStartupScanFinishesTheRunStateLoad(t *testing.T) {
	h := newSendHarness(t)
	startStartupScan(h.rt)
	if err := (initChat{}).StartupScanFinished(context.Background(), h.rt); err != nil {
		t.Fatal(err)
	}
}

func TestHooksAreInstalled(t *testing.T) {
	h := newSendHarness(t)
	session := h.createSession("")
	_, err := backend.Send(context.Background(), h.rt, backend.SendRequest{SessionID: session.ID, WorktreeID: "wt-1", WorktreePath: h.wtPath, Message: " "})
	if err == nil || err.Error() != "Message cannot be empty" {
		t.Errorf("Send seam: %v", err)
	}
}

// A turn that dies mid-run keeps its partial reply in history, and the next
// prompt tells the model which request was interrupted, so "continue"
// resumes it and not an older finished task (#1021).
func TestInterruptedOpenCodeTurnKeepsItsReplyAndIsNamedInTheNextPrompt(t *testing.T) {
	h := newSendHarness(t)
	session := h.createSession("opencode")
	var messages []string
	fail := true
	setFakeRun(t, model.BackendOpencode, func(_ context.Context, _ *core.Runtime, req *backend.TurnRequest) (*backend.TurnResult, error) {
		messages = append(messages, req.Message)
		if fail {
			return &backend.TurnResult{
				Content: "Linted 3 of 5 files", ResumeID: "ses_1",
				ContentBlocks: []model.ContentBlock{model.TextBlock("Linted 3 of 5 files")},
			}, errors.New("Lost the OpenCode 2.x event stream: EOF")
		}
		return &backend.TurnResult{Content: "done", ResumeID: "ses_1"}, nil
	})
	if _, err := h.send(session.ID, "task B: lint all files", nil); err == nil {
		t.Fatal("the turn must fail")
	}
	if run := h.runs(session.ID)[0]; run.Status != model.RunCrashed {
		t.Fatalf("run %+v", run)
	}
	loaded, err := store.LoadSessionMessages(h.rt, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if last := loaded[len(loaded)-1]; last.Content != "Linted 3 of 5 files" {
		t.Errorf("crashed reply %q", last.Content)
	}

	fail = false
	if _, err := h.send(session.ID, "Continue where you stopped", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := h.send(session.ID, "thanks", nil); err != nil {
		t.Fatal(err)
	}
	if messages[0] != "task B: lint all files" {
		t.Errorf("first prompt %q", messages[0])
	}
	if !strings.HasPrefix(messages[1], "<jean_interrupted_turn>") || !strings.Contains(messages[1], "\ntask B: lint all files\n") ||
		!strings.HasSuffix(messages[1], "</jean_interrupted_turn>\n\nContinue where you stopped") {
		t.Errorf("resume prompt:\n%s", messages[1])
	}
	if messages[2] != "thanks" {
		t.Errorf("a prompt after a finished turn gets no note: %q", messages[2])
	}
	if run := h.runs(session.ID)[1]; run.UserMessage != "Continue where you stopped" {
		t.Errorf("the visible user message is the plain prompt: %q", run.UserMessage)
	}
}

func TestOpenCodeAnsweredQuestionDoesNotHidePlan(t *testing.T) {
	h := newSendHarness(t)
	session := h.createSession("opencode")
	setFakeRun(t, model.BackendOpencode, func(context.Context, *core.Runtime, *backend.TurnRequest) (*backend.TurnResult, error) {
		return &backend.TurnResult{
			Content:   "Proposed plan",
			ToolCalls: []model.ToolCall{{ID: "q", Name: "question", Input: model.Value(`{}`), Output: core.Ptr("yes")}},
		}, nil
	})
	if _, err := h.send(session.ID, "plan it", map[string]any{"executionMode": "plan"}); err != nil {
		t.Fatal(err)
	}
	if s := h.session(session.ID); !s.WaitingForInput || deref(s.WaitingForInputType) != "plan" || s.PendingPlanMessageID == nil {
		t.Fatal("expected plan approval after answering the question")
	}
}

func TestSessionScreenshotsSurviveSourceCleanup(t *testing.T) {
	h := newSendHarness(t)
	session := h.createSession("opencode")
	source := filepath.Join(t.TempDir(), "card.png")
	browser := filepath.Join(h.rt.DataDir, "browser-screenshots", "card.png")
	if err := os.MkdirAll(filepath.Dir(browser), 0700); err != nil {
		t.Fatal(err)
	}
	text := "Preview\n```screenshots\n" + source + "\n" + browser + "\nhttps://example.com/image.png\n```"
	setFakeRun(t, model.BackendOpencode, func(context.Context, *core.Runtime, *backend.TurnRequest) (*backend.TurnResult, error) {
		return &backend.TurnResult{Content: text, ContentBlocks: []model.ContentBlock{model.TextBlock(text)}}, nil
	})
	var replies []string
	for _, version := range []string{"first", "second"} {
		for _, path := range []string{source, browser} {
			if err := os.WriteFile(path, []byte("\x89PNG\r\n\x1a\n"+version+path), 0600); err != nil {
				t.Fatal(err)
			}
		}
		reply, err := h.send(session.ID, "show preview", nil)
		if err != nil {
			t.Fatal(err)
		}
		if reply.Content != reply.ContentBlocks[0].Text || !strings.Contains(reply.Content, "https://example.com/image.png") {
			t.Fatal(reply.Content)
		}
		replies = append(replies, reply.Content)
	}
	for _, path := range []string{source, browser} {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	msgs, err := store.LoadSessionMessages(h.rt, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	for i, version := range []string{"first", "second"} {
		msg := msgs[2*i+1]
		if msg.Content != replies[i] || msg.ContentBlocks[0].Text != replies[i] {
			t.Fatalf("history changed: %q", msg.Content)
		}
		paths := strings.Split(msg.Content, "\n")
		for j, path := range []string{source, browser} {
			data, err := os.ReadFile(paths[2+j])
			if err != nil || string(data) != "\x89PNG\r\n\x1a\n"+version+path {
				t.Fatalf("lost screenshot %s: %v", path, err)
			}
		}
	}
	shot := strings.Split(replies[0], "\n")[2]
	if _, err := sessions.CloseSession(context.Background(), h.rt, "wt-1", h.wtPath, session.ID); err != nil {
		t.Fatal(err)
	}
	if err := sessions.RestoreSession(h.rt, "wt-1", session.ID, false); err != nil {
		t.Fatal(err)
	}
	if err := clearSessionHistory(h.rt, "wt-1", session.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(shot); err != nil {
		t.Fatalf("screenshot removed before purge: %v", err)
	}
	if err := sessions.PurgeSession(h.rt, "wt-1", session.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(shot); !os.IsNotExist(err) {
		t.Fatalf("screenshot after purge: %v", err)
	}

}
