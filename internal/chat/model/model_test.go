package model

import (
	"encoding/json"
	"testing"

	"github.com/coollabsio/jean/internal/core"
)

func TestRunStateSignatureTracksOnlyRunState(t *testing.T) {
	m := NewSessionMetadata("s", "w", "n", 0)
	m.Runs = []RunEntry{{RunID: "r1", Status: RunRunning}}
	base := m.RunStateSignature()

	renamed := m
	renamed.Name = "other"
	renamed.SelectedModel = core.Ptr("opus")
	if renamed.RunStateSignature() != base {
		t.Error("a name or model change must not change the run-state signature")
	}
	for name, change := range map[string]func(*SessionMetadata){
		"pending codex request": func(m *SessionMetadata) {
			m.PendingCodexUserInputRequests = []CodexUserInputRequest{{RPCID: 1}}
		},
		"waiting flag": func(m *SessionMetadata) { m.WaitingForInput = true },
		"run status":   func(m *SessionMetadata) { m.Runs = []RunEntry{{RunID: "r1", Status: RunCompleted}} },
		"assistant id": func(m *SessionMetadata) {
			m.Runs = []RunEntry{{RunID: "r1", Status: RunRunning, AssistantMessageID: core.Ptr("a")}}
		},
		"approved plans": func(m *SessionMetadata) { m.ApprovedPlanMessageIDs = []string{"m"} },
	} {
		changed := m
		change(&changed)
		if changed.RunStateSignature() == base {
			t.Errorf("%s must change the run-state signature", name)
		}
		prior := m.RunStateStamp()
		if got := changed.NextStatusVersion(&prior); got != m.StatusVersion+1 {
			t.Errorf("%s: next status version %d, want %d", name, got, m.StatusVersion+1)
		}
	}
}

func TestToSessionDoesNotShareCollections(t *testing.T) {
	m := NewSessionMetadata("s", "w", "n", 0)
	m.AnsweredQuestions = make([]string, 1, 4)
	m.SubmittedAnswers = map[string]Value{"q": Value(`1`)}
	m.TableCheckedRows = map[string][]uint32{"t": {1}}
	m.SelectedModel = core.Ptr("opus")

	s := m.ToSession()
	s.AnsweredQuestions = append(s.AnsweredQuestions, "x")
	s.SubmittedAnswers["q2"] = Value(`2`)
	s.TableCheckedRows["t"][0] = 9
	*s.SelectedModel = "sonnet"
	sharedTail := m.AnsweredQuestions[:2][1] // where an append on a shared backing array would land
	if sharedTail != "" || len(m.SubmittedAnswers) != 1 ||
		m.TableCheckedRows["t"][0] != 1 || *m.SelectedModel != "opus" {
		t.Error("changing the Session changed the metadata it came from")
	}

	m.UpdateFromSession(&s)
	s.FixedFindings = append(s.FixedFindings, "f")
	s.SubmittedAnswers["q3"] = Value(`3`)
	if len(m.FixedFindings) != 0 || len(m.SubmittedAnswers) != 2 {
		t.Error("UpdateFromSession shares collections with the Session")
	}
}

func TestNewValueSortsKeysLikeSerde(t *testing.T) {
	v, err := NewValue(struct {
		Zeta  string `json:"zeta"`
		Alpha F64    `json:"alpha"`
		HTML  string `json:"html"`
	}{"z", 1, "<a&b>"})
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"alpha":1.0,"html":"<a&b>","zeta":"z"}`; string(v) != want {
		t.Errorf("NewValue = %s, want %s", v, want)
	}
	var got struct{ Zeta string }
	if err := v.Decode(&got); err != nil || got.Zeta != "z" {
		t.Errorf("Decode = %+v, %v", got, err)
	}
	if !Value(nil).IsNull() || !Value("null").IsNull() || Value("0").IsNull() {
		t.Error("IsNull")
	}
}

// Option<Value> keeps None (nil, omitted) apart from Some(Null) (written).
func TestOptionValueNoneVersusNull(t *testing.T) {
	for _, tc := range []struct {
		schema Value
		want   string
	}{
		{nil, `{"rpc_id":1,"server_name":"s","message":"m","mode":"form"}`},
		{Value("null"), `{"rpc_id":1,"server_name":"s","message":"m","mode":"form","requested_schema":null}`},
	} {
		out, err := MarshalCompact(CodexMcpElicitationRequest{RPCID: 1, ServerName: "s", Message: "m", Mode: "form", RequestedSchema: tc.schema})
		if err != nil {
			t.Fatal(err)
		}
		if string(out) != tc.want {
			t.Errorf("RequestedSchema=%q encodes as %s, want %s", tc.schema, out, tc.want)
		}
	}
}

func TestInvalidEnumZeroValuesFailToEncode(t *testing.T) {
	for _, v := range []any{RunStatus(""), RunStateStatus(""), DelegationStatus(""), UserTurnOutcome(""), Backend(200), ContentBlock{}} {
		if _, err := MarshalCompact(v); err == nil {
			t.Errorf("%#v encoded without error", v)
		}
	}
}

func TestPlainJSONMarshalRoundTrips(t *testing.T) {
	s := NewSession("n", 0, BackendGrok)
	s.Messages = []ChatMessage{{ID: "m", Role: RoleAssistant, ContentBlocks: []ContentBlock{TextBlock("<b>"), ToolUseBlock("t")}}}
	data, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	var back Session
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatal(err)
	}
	a, _ := MarshalCompact(s)
	b, _ := MarshalCompact(back)
	if string(a) != string(b) {
		t.Errorf("round trip changed the session\n%s\n%s", a, b)
	}
}

func TestFinders(t *testing.T) {
	m := NewSessionMetadata("s", "w", "n", 0)
	m.Runs = []RunEntry{{RunID: "a", ClaudeSessionID: core.Ptr("c1")}, {RunID: "b"}}
	m.FindRun("b").Status = RunCrashed
	if m.Runs[1].Status != RunCrashed || m.FindRun("x") != nil {
		t.Error("FindRun")
	}
	if id, ok := m.LatestClaudeSessionID(); !ok || id != "c1" {
		t.Errorf("LatestClaudeSessionID = %q, %v", id, ok)
	}
	idx := NewWorktreeIndex("w")
	if idx.FindSession(*idx.ActiveSessionID) == nil || idx.NextSessionNumber() != 2 {
		t.Error("WorktreeIndex finders")
	}
	ws := DefaultWorktreeSessions()
	ws.FindSession(*ws.ActiveSessionID).Name = "renamed"
	if ws.Sessions[0].Name != "renamed" || ws.NextSessionNumber() != 2 {
		t.Error("WorktreeSessions finders")
	}
}
