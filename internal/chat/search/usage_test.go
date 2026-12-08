package search

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
)

func usageSession(t *testing.T, backend string, runs ...map[string]any) *model.SessionMetadata {
	t.Helper()
	data, err := json.Marshal(map[string]any{
		"id": "s", "worktree_id": "w", "name": "Session 1", "order": 0, "created_at": 0,
		"backend": backend, "runs": runs,
	})
	must(t, err)
	var m model.SessionMetadata
	must(t, json.Unmarshal(data, &m))
	return &m
}

func usageRun(startedAt uint64, m string, usage map[string]any) map[string]any {
	return map[string]any{
		"run_id": "r", "user_message_id": "m", "user_message": "hi", "model": m,
		"started_at": startedAt, "status": "completed", "usage": usage,
	}
}

func TestSumsRunsPerBackendAndModel(t *testing.T) {
	claude := usageSession(t, "claude",
		usageRun(100, "claude-opus-5-5", map[string]any{"input_tokens": 10, "output_tokens": 5, "cache_read_input_tokens": 100, "cache_creation_input_tokens": 1, "cost_usd": 0.5}),
		usageRun(200, "claude-opus-5-5", map[string]any{"input_tokens": 3, "output_tokens": 2}),
		usageRun(300, "claude-sonnet-5", map[string]any{"input_tokens": 1, "output_tokens": 1, "cost_usd": 0.25}),
	)
	codex := usageSession(t, "codex",
		usageRun(400, "gpt-5.5", map[string]any{"input_tokens": 7, "output_tokens": 8}),
		map[string]any{"run_id": "no-usage", "user_message_id": "m", "user_message": "hi", "started_at": 500, "status": "cancelled"},
	)

	rows := SummarizeUsage([]*model.SessionMetadata{claude, codex}, nil)

	want := []UsageSummaryRow{
		{Backend: model.BackendClaude, Model: ptr("claude-opus-5-5"), RunCount: 2, InputTokens: 13, OutputTokens: 7, CacheReadInputTokens: 100, CacheCreationInputTokens: 1, ReportedCostUSD: 0.5, ReportedCostRuns: 1},
		{Backend: model.BackendClaude, Model: ptr("claude-sonnet-5"), RunCount: 1, InputTokens: 1, OutputTokens: 1, ReportedCostUSD: 0.25, ReportedCostRuns: 1},
		{Backend: model.BackendCodex, Model: ptr("gpt-5.5"), RunCount: 1, InputTokens: 7, OutputTokens: 8},
	}
	if !reflect.DeepEqual(rows, want) {
		t.Fatalf("rows = %+v", rows)
	}
	data, err := model.MarshalCompact(rows[2])
	must(t, err)
	if string(data) != `{"backend":"codex","model":"gpt-5.5","runCount":1,"inputTokens":7,"outputTokens":8,"cacheReadInputTokens":0,"cacheCreationInputTokens":0,"reportedCostUsd":0.0,"reportedCostRuns":0}` {
		t.Fatalf("json = %s", data)
	}
}

func TestSkipsRunsStartedBeforeSince(t *testing.T) {
	claude := usageSession(t, "claude",
		usageRun(100, "claude-opus-5-5", map[string]any{"input_tokens": 10, "output_tokens": 5}),
		usageRun(200, "claude-opus-5-5", map[string]any{"input_tokens": 3, "output_tokens": 2}),
	)
	rows := SummarizeUsage([]*model.SessionMetadata{claude}, ptr(uint64(200)))
	if len(rows) != 1 || rows[0].RunCount != 1 || rows[0].InputTokens != 3 {
		t.Fatalf("rows = %+v", rows)
	}
}

func TestRunBackendOverridesSessionBackendAndNilModelIsItsOwnRow(t *testing.T) {
	run := usageRun(100, "gpt-5.5", map[string]any{"input_tokens": 1, "output_tokens": 1})
	run["backend"] = "codex"
	noModel := usageRun(100, "", map[string]any{"input_tokens": 1, "output_tokens": 1})
	delete(noModel, "model")
	rows := SummarizeUsage([]*model.SessionMetadata{usageSession(t, "claude", run, noModel)}, nil)
	if len(rows) != 2 || rows[0].Backend != model.BackendCodex || rows[1].Backend != model.BackendClaude || rows[1].Model != nil {
		t.Fatalf("rows = %+v", rows)
	}
	data, err := model.MarshalCompact(rows[1])
	must(t, err)
	if !json.Valid(data) || !strings.Contains(string(data), `"model":null`) {
		t.Fatalf("json = %s", data)
	}
}

func TestGetUsageSummaryCommandReadsAllSessions(t *testing.T) {
	rt, err := core.NewRuntime(t.TempDir(), "")
	must(t, err)
	m := model.NewSessionMetadata("s1", "wt", "Session", 0)
	m.Runs = []model.RunEntry{{RunID: "r", UserMessageID: "u", UserMessage: "hi", Model: ptr("opus"), StartedAt: 1, Status: model.RunCompleted, Usage: &model.UsageData{InputTokens: 4, OutputTokens: 2}}}
	must(t, store.SaveMetadata(rt, &m))

	raw, err := core.Dispatch(context.Background(), rt, "get_usage_summary", json.RawMessage(`{}`))
	must(t, err)
	if string(raw) != `[{"backend":"claude","model":"opus","runCount":1,"inputTokens":4,"outputTokens":2,"cacheReadInputTokens":0,"cacheCreationInputTokens":0,"reportedCostUsd":0.0,"reportedCostRuns":0}]` {
		t.Fatalf("all = %s", raw)
	}
	// The run started in 1970, so it is outside the last 30 days.
	raw, err = core.Dispatch(context.Background(), rt, "get_usage_summary", json.RawMessage(`{"days":30}`))
	must(t, err)
	if string(raw) != `[]` {
		t.Fatalf("days 30 = %s", raw)
	}
}
