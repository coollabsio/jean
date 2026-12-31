package store

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

func startRun(t *testing.T, rt *core.Runtime, sessionID string, backend model.Backend) *RunLogWriter {
	t.Helper()
	w, err := StartRun(rt, StartRunArgs{
		SessionID: sessionID, WorktreeID: "wt", SessionName: "Session", UserMessageID: "u1",
		UserMessage: "hello", Model: core.Ptr("opus"), ExecutionMode: core.Ptr("plan"), Backend: core.Ptr(backend),
	})
	must(t, err)
	t.Cleanup(func() { _ = w.Close() })
	return w
}

func TestStartRunWritesSortedHeaderAndCrashesOrphans(t *testing.T) {
	rt := newRuntime(t)
	w := startRun(t, rt, "s1", model.BackendClaude)

	lines, err := ReadRunLog(rt, "s1", w.RunID())
	must(t, err)
	if len(lines) != 1 {
		t.Fatalf("lines = %v", lines)
	}
	// Keys are sorted; unset fields are null.
	var header map[string]any
	must(t, json.Unmarshal([]byte(lines[0]), &header))
	want := `{"_run_meta":true,"execution_mode":"plan","model":"opus","run_id":"` + w.RunID() +
		`","session_id":"s1","started_at":` + jsonLine(header["started_at"]) +
		`,"thinking_level":null,"user_message_id":"u1","worktree_id":"wt"}`
	if lines[0] != want {
		t.Fatalf("header\n got %s\nwant %s", lines[0], want)
	}

	m := mustLoad(t, rt, "s1")
	if len(m.Runs) != 1 || m.Runs[0].Status != model.RunRunning || m.Backend != model.BackendClaude {
		t.Fatalf("metadata = %+v", m)
	}
	// No pid recorded: the process is gone, so the stale run crashes instead
	// of blocking the next one.
	second := startRun(t, rt, "s1", model.BackendClaude)
	m = mustLoad(t, rt, "s1")
	if first := m.FindRun(w.RunID()); first.Status != model.RunCrashed || !first.Recovered {
		t.Fatalf("first = %+v", first)
	}
	if m.FindRun(second.RunID()).Status != model.RunRunning {
		t.Fatal("second not running")
	}
}

func TestStartRunCrashesOrphanAndCompletesRunWithResult(t *testing.T) {
	rt := newRuntime(t)
	orphan := startRun(t, rt, "s1", model.BackendClaude)
	must(t, orphan.SetPID(uint32(os.Getpid()))) // alive: blocks
	if _, err := StartRun(rt, StartRunArgs{SessionID: "s1", WorktreeID: "wt", SessionName: "Session"}); err == nil ||
		err.Error() != "Session s1 already has a Running run — refusing to create duplicate" {
		t.Fatalf("err = %v", err)
	}

	must(t, orphan.WriteLine(`{"type":"result","subtype":"success","session_id":"claude-1"}`))
	second := startRun(t, rt, "s1", model.BackendClaude)
	m := mustLoad(t, rt, "s1")
	first := m.FindRun(orphan.RunID())
	if first.Status != model.RunCompleted || !first.Recovered || *m.ClaudeSessionID != "claude-1" {
		t.Fatalf("first = %+v claude=%v", first, m.ClaudeSessionID)
	}
	if m.FindRun(second.RunID()).Status != model.RunRunning {
		t.Fatal("second not running")
	}
}

func TestCompleteStoresOnlyTheRunsOwnClaudeCost(t *testing.T) {
	type run struct {
		session     string
		total, want float64
		restored    bool // the CLI's total includes the session's earlier runs
	}
	for name, runs := range map[string][]run{
		"resumed":                     {{"c1", 0.25, 0.25, true}, {"c1", 0.75, 0.5, true}, {"c1", 1, 0.25, true}},
		"another session between":     {{"c1", 0.25, 0.25, true}, {"c2", 0.5, 0.5, true}, {"c1", 0.75, 0.5, true}},
		"older CLI":                   {{"c1", 0.25, 0.25, false}, {"c1", 0.75, 0.75, false}},
		"saved before this was fixed": {{"c1", 0.25, 0.25, false}, {"c1", 0.75, 0.5, true}},
		"CLI started over":            {{"c1", 0.75, 0.75, true}, {"c1", 0.25, 0.25, true}},
		"nothing spent":               {{"c1", 0.75, 0.75, true}, {"c1", 0.75, 0, true}},
	} {
		t.Run(name, func(t *testing.T) {
			rt := newRuntime(t)
			for i, r := range runs {
				usage := &model.UsageData{CostUSD: core.Ptr(model.F64(r.total))}
				if r.restored {
					usage.SessionCostUSD = core.Ptr(model.F64(r.total))
				}
				w := startRun(t, rt, "s1", model.BackendClaude)
				must(t, w.Complete("a", core.Ptr(r.session), usage))
				got := mustLoad(t, rt, "s1").FindRun(w.RunID()).Usage
				if got == nil || got.CostUSD == nil || float64(*got.CostUSD) != r.want {
					t.Fatalf("run %d: %+v, want %v", i+1, got, r.want)
				}
			}
		})
	}
}

func TestRunWriterTransitions(t *testing.T) {
	rt := newRuntime(t)
	w := startRun(t, rt, "s1", model.BackendClaude)
	must(t, w.WriteLine(`{"type":"assistant","message":{"content":[{"type":"text","text":"Hi"}]}}`))
	must(t, w.Complete("a1", core.Ptr("claude-1"), &model.UsageData{InputTokens: 3}))
	m := mustLoad(t, rt, "s1")
	run := m.FindRun(w.RunID())
	if run.Status != model.RunCompleted || *run.AssistantMessageID != "a1" || run.Usage.InputTokens != 3 || *m.ClaudeSessionID != "claude-1" {
		t.Fatalf("run = %+v", run)
	}
	msgs, err := LoadSessionMessages(rt, "s1")
	must(t, err)
	if len(msgs) != 2 || msgs[0].Content != "hello" || msgs[1].Content != "Hi" || msgs[1].ID != "a1" {
		t.Fatalf("messages = %+v", msgs)
	}

	w2 := startRun(t, rt, "s1", model.BackendClaude)
	must(t, w2.RejectWithoutOutput())
	run = mustLoad(t, rt, "s1").FindRun(w2.RunID())
	if run.Status != model.RunCancelled || !run.Cancelled || !run.ProviderRejected || run.AssistantMessageID != nil {
		t.Fatalf("rejected = %+v", run)
	}
}

func TestWriteInputFileFormat(t *testing.T) {
	rt := newRuntime(t)
	path, err := WriteInputFile(rt, "s1", "r1", "say \"hi\"")
	must(t, err)
	got, _ := os.ReadFile(path)
	if string(got) != `{"message":{"content":"say \"hi\"","role":"user"},"type":"user"}`+"\n" {
		t.Fatalf("got %q", got)
	}
	must(t, DeleteInputFile(rt, "s1", "r1"))
	must(t, DeleteInputFile(rt, "s1", "r1"))
	if platform.Exists(path) {
		t.Fatal("not deleted")
	}
}

func writeRunLog(t *testing.T, rt *core.Runtime, sessionID, runID string, lines ...string) {
	t.Helper()
	path, err := RunLogPath(rt, sessionID, runID)
	must(t, err)
	must(t, os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644))
}

func TestJSONLResultChecksOnDisk(t *testing.T) {
	rt := newRuntime(t)
	header := `{"_run_meta":true,"session_id":"s1"}`
	result := `{"type":"result","subtype":"success","session_id":"claude-9"}`
	writeRunLog(t, rt, "s1", "plain", header, result)
	writeRunLog(t, rt, "s1", "host", header, `{"type":"jean_claude_host_start"}`, result)
	writeRunLog(t, rt, "s1", "host-exit", header, `{"type":"jean_claude_host_start"}`, result, `{"type":"jean_claude_host_exit","code":0}`)
	writeRunLog(t, rt, "s1", "cancel", header, `{"type":"result","cancelled":true}`)

	for run, want := range map[string]bool{"plain": true, "host": false, "host-exit": true, "cancel": false, "missing": false} {
		if ClaudeHostExited(rt, "s1", run) != (run == "host-exit") {
			t.Errorf("%s: wrong Claude host exit state", run)
		}
		if got := JSONLHasResultLine(rt, "s1", run); got != want {
			t.Errorf("%s: %v", run, got)
		}
	}
	if !JSONLHasCancelledResultLine(rt, "s1", "cancel") || JSONLHasCancelledResultLine(rt, "s1", "plain") {
		t.Error("cancelled result")
	}
	if sid := ExtractSessionIDFromJSONL(rt, "s1", "plain"); sid == nil || *sid != "claude-9" {
		t.Errorf("sid = %v", sid)
	}

	// Only the last 8 KiB counts.
	writeRunLog(t, rt, "s1", "long", header, result, `{"pad":"`+strings.Repeat("x", tailWindow)+`"}`)
	if JSONLHasResultLine(rt, "s1", "long") {
		t.Error("result outside the tail window")
	}
}

func TestReadRunLogRejectsInvalidUTF8(t *testing.T) {
	rt := newRuntime(t)
	path, err := RunLogPath(rt, "s1", "r1")
	must(t, err)
	must(t, os.WriteFile(path, []byte("{}\r\n\xff\n"), 0o644))
	if _, err := ReadRunLog(rt, "s1", "r1"); err == nil || err.Error() != "Failed to read run log: stream did not contain valid UTF-8" {
		t.Fatalf("err = %v", err)
	}
	must(t, os.WriteFile(path, []byte("a\r\nb\r"), 0o644))
	lines, err := ReadRunLog(rt, "s1", "r1")
	must(t, err)
	if strings.Join(lines, "|") != "a|b\r" {
		t.Fatalf("lines = %q", lines)
	}
	if got, _ := ReadRunLog(rt, "s1", "none"); got != nil {
		t.Fatal("missing log")
	}
}

func saveRuns(t *testing.T, rt *core.Runtime, sessionID string, backend model.Backend, runs ...model.RunEntry) {
	t.Helper()
	m := model.NewSessionMetadata(sessionID, "wt", "Session", 0)
	m.Backend = backend
	m.Runs = runs
	must(t, SaveMetadata(rt, &m))
}

func TestRecoverIncompleteRuns(t *testing.T) {
	rt := newRuntime(t)
	completed := runningRun("completed")
	crashed := runningRun("crashed")
	codex := runningRun("codex")
	codex.CodexThreadID = core.Ptr("thread")
	cancelled := runningRun("cancelled")
	saveRuns(t, rt, "s1", model.BackendClaude, completed, crashed, codex, cancelled)
	writeRunLog(t, rt, "s1", "completed", `{"_run_meta":true}`, `{"type":"result","session_id":"c-1"}`)
	writeRunLog(t, rt, "s1", "cancelled", `{"_run_meta":true}`, `{"type":"result","cancelled":true}`)
	saveRuns(t, rt, "s2", model.BackendClaude, model.RunEntry{RunID: "done", Status: model.RunCompleted})

	recovered, err := RecoverIncompleteRuns(rt)
	must(t, err)
	got := map[string]bool{}
	for _, r := range recovered {
		if r.SessionID != "s1" || r.WorktreeID != "wt" {
			t.Fatalf("recovered = %+v", r)
		}
		got[r.RunID] = r.Resumable
	}
	if len(got) != 4 || !got["codex"] || got["completed"] || got["crashed"] || got["cancelled"] {
		t.Fatalf("recovered = %v", got)
	}
	m := mustLoad(t, rt, "s1")
	for id, want := range map[string]model.RunStatus{"completed": model.RunCompleted, "crashed": model.RunCrashed, "codex": model.RunResumable, "cancelled": model.RunCancelled} {
		if run := m.FindRun(id); run.Status != want {
			t.Errorf("%s = %v", id, run.Status)
		}
	}
	if *m.ClaudeSessionID != "c-1" || !m.FindRun("crashed").Recovered || m.FindRun("crashed").AssistantMessageID == nil {
		t.Fatalf("metadata = %+v", m)
	}
	// RecoveredRun serializes with snake_case keys and execution_mode null.
	raw, err := model.MarshalCompact(recovered[0])
	must(t, err)
	if got := string(raw); !strings.Contains(got, `"execution_mode":null`) || !strings.Contains(got, `"started_at":1`) {
		t.Fatalf("json = %s", raw)
	}

	// Idempotent: the Resumable run is reported again, nothing else changes.
	again, err := RecoverIncompleteRuns(rt)
	must(t, err)
	if len(again) != 1 || again[0].RunID != "codex" || !again[0].Resumable {
		t.Fatalf("again = %+v", again)
	}
}

func TestFinishOrphanedRunsAndCancel(t *testing.T) {
	rt := newRuntime(t)
	saveRuns(t, rt, "s1", model.BackendClaude, runningRun("r1"), runningRun("r2"))
	writeRunLog(t, rt, "s1", "r1", `{"type":"result"}`)
	changed, err := FinishOrphanedRuns(rt, "s1")
	must(t, err)
	m := mustLoad(t, rt, "s1")
	if !changed || m.FindRun("r1").Status != model.RunCompleted || m.FindRun("r2").Status != model.RunCancelled || !m.FindRun("r2").Recovered {
		t.Fatalf("runs = %+v", m.Runs)
	}
	if changed, _ := FinishOrphanedRuns(rt, "s1"); changed {
		t.Fatal("second pass changed")
	}

	saveRuns(t, rt, "s2", model.BackendClaude, runningRun("r3"))
	must(t, MarkRunningRunCancelled(rt, "s2"))
	run := mustLoad(t, rt, "s2").FindRun("r3")
	if run.Status != model.RunCancelled || *run.AssistantMessageID != "pending-r3" {
		t.Fatalf("run = %+v", run)
	}
	must(t, PersistPartialCancelledContent(rt, "s2", "partial", nil, nil))
	lines, _ := ReadRunLog(rt, "s2", "r3")
	if len(lines) != 1 || lines[0] != `{"message":{"content":[{"text":"partial","type":"text"}]},"type":"assistant"}` {
		t.Fatalf("lines = %v", lines)
	}
}

func TestRunStateIndexLoadsOnceAndTracksSaves(t *testing.T) {
	rt := newRuntime(t)
	saveRuns(t, rt, "s1", model.BackendClaude, runningRun("r1"))
	// A fresh runtime over the same disk starts with an empty index.
	rt2, err := core.NewRuntime(rt.DataDir, "")
	must(t, err)
	index := RunStateIndexFor(rt2)
	if index.IsLoaded() {
		t.Fatal("loaded before scan")
	}
	claim := index.ClaimLoad()
	if claim == nil || index.ClaimLoad() != nil {
		t.Fatal("claim")
	}
	claim.Release() // not finished: the next caller scans
	ids, err := UnfinishedSessionIDs(rt2)
	must(t, err)
	if len(ids) != 1 || ids[0] != "s1" || !index.IsLoaded() || index.ClaimLoad() != nil {
		t.Fatalf("ids = %v", ids)
	}
	saveRuns(t, rt2, "s1", model.BackendClaude, model.RunEntry{RunID: "r1", Status: model.RunCompleted})
	if ids := index.UnfinishedSessionIDs(); len(ids) != 0 {
		t.Fatalf("after save = %v", ids)
	}
	if snap := index.Snapshot([]string{"missing", "s1"}); len(snap) != 1 || snap[0].SessionID != "s1" {
		t.Fatalf("snapshot = %+v", snap)
	}
}

func TestRegisteredParserAndPlaceholders(t *testing.T) {
	rt := newRuntime(t)
	t.Cleanup(func() {
		backendLogsMu.Lock()
		delete(backendLogs, model.BackendKimi)
		backendLogsMu.Unlock()
	})
	RegisterBackendLog(model.BackendKimi, BackendLog{Parse: func(lines []string, run *model.RunEntry) (model.ChatMessage, error) {
		return model.ChatMessage{ID: *run.AssistantMessageID, Role: model.RoleAssistant, Content: "parsed " + run.RunID, ToolCalls: []model.ToolCall{}, ContentBlocks: []model.ContentBlock{}}, nil
	}})
	done := model.RunEntry{RunID: "r1", UserMessageID: "u1", UserMessage: "q", StartedAt: 1, EndedAt: core.Ptr(uint64(2)), Status: model.RunCompleted, AssistantMessageID: core.Ptr("a1"), Backend: core.Ptr(model.BackendKimi)}
	empty := done
	empty.RunID, empty.UserMessageID, empty.AssistantMessageID, empty.Backend = "r2", "u2", core.Ptr("a2"), nil
	running := empty
	running.RunID, running.UserMessageID, running.Status, running.EndedAt = "r3", "u3", model.RunRunning, nil
	saveRuns(t, rt, "s1", model.BackendClaude, done, empty, running)
	writeRunLog(t, rt, "s1", "r1", `{}`)

	loaded, err := LoadSessionMessagesWindow(rt, "s1", core.Ptr(10), nil)
	must(t, err)
	var got []string
	for _, m := range loaded.Messages {
		got = append(got, string(m.Role)+":"+m.ID+":"+m.Content)
	}
	if len(loaded.Messages) < 5 || loaded.Messages[1].Content != "parsed r1" || loaded.Messages[1].ID != "a1" {
		t.Fatalf("messages = %q", got)
	}
	if loaded.Messages[3].ID != "a2" || loaded.Messages[3].Content == "" {
		t.Fatalf("empty completed run needs a placeholder: %q", got)
	}
	if !strings.HasPrefix(loaded.Messages[len(loaded.Messages)-1].ID, "running-") {
		t.Fatalf("running run: %q", got)
	}
}

func TestFindToolCallOutput(t *testing.T) {
	rt := newRuntime(t)
	t.Cleanup(func() {
		backendLogsMu.Lock()
		delete(backendLogs, model.BackendKimi)
		backendLogsMu.Unlock()
	})
	RegisterBackendLog(model.BackendKimi, BackendLog{Parse: func(lines []string, run *model.RunEntry) (model.ChatMessage, error) {
		out := "output of " + run.RunID
		return model.ChatMessage{ID: *run.AssistantMessageID, Role: model.RoleAssistant, ToolCalls: []model.ToolCall{{ID: "t-" + run.RunID, Name: "Bash", Output: &out}}, ContentBlocks: []model.ContentBlock{}}, nil
	}})
	r1 := model.RunEntry{RunID: "r1", UserMessageID: "u1", StartedAt: 1, EndedAt: core.Ptr(uint64(2)), Status: model.RunCompleted, AssistantMessageID: core.Ptr("a1"), Backend: core.Ptr(model.BackendKimi)}
	r2 := r1
	r2.RunID, r2.UserMessageID, r2.AssistantMessageID = "r2", "u2", core.Ptr("a2")
	saveRuns(t, rt, "s1", model.BackendKimi, r1, r2)
	writeRunLog(t, rt, "s1", "r1", `{}`)
	writeRunLog(t, rt, "s1", "r2", `{}`)

	if out, found, err := FindToolCallOutput(rt, "s1", "t-r1"); err != nil || !found || out != "output of r1" {
		t.Fatalf("older run: %q %v %v", out, found, err)
	}
	if _, found, err := FindToolCallOutput(rt, "s1", "missing"); err != nil || found {
		t.Fatalf("missing call: %v %v", found, err)
	}
	if _, found, err := FindToolCallOutput(rt, "nope", "t-r1"); err != nil || found {
		t.Fatalf("missing session: %v %v", found, err)
	}
}
