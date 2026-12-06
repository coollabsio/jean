package model

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/core"
)

// The goldens in testdata come from the Rust code: testdata/rustdump/regen.sh
// compiles jean-core/src/chat/types.rs and writes what serde and the Rust
// methods produce for each input. These tests run the same inputs through Go.

func decodeAs[T any](data []byte) (any, error) {
	var v T
	err := json.Unmarshal(data, &v)
	return v, err
}

// decoders lists every type Rust can deserialize, by Rust name.
var decoders = map[string]func([]byte) (any, error){
	"LabelData": decodeAs[LabelData], "CompactMetadata": decodeAs[CompactMetadata], "UsageData": decodeAs[UsageData],
	"SessionUsageTotals": decodeAs[SessionUsageTotals], "DevinLocation": decodeAs[DevinLocation], "Backend": decodeAs[Backend],
	"MessageRole": decodeAs[MessageRole], "ThinkingLevel": decodeAs[ThinkingLevel], "EffortLevel": decodeAs[EffortLevel],
	"ToolCall": decodeAs[ToolCall], "SubagentUsage": decodeAs[SubagentUsage], "PermissionDenial": decodeAs[PermissionDenial],
	"CodexPermissionRequest": decodeAs[CodexPermissionRequest], "CodexCommandAction": decodeAs[CodexCommandAction],
	"CodexNetworkApprovalContext": decodeAs[CodexNetworkApprovalContext], "CodexNetworkPolicyAmendment": decodeAs[CodexNetworkPolicyAmendment],
	"CodexCommandApprovalRequest": decodeAs[CodexCommandApprovalRequest], "CodexUserInputRequest": decodeAs[CodexUserInputRequest],
	"CodexMcpElicitationRequest": decodeAs[CodexMcpElicitationRequest], "CodexDynamicToolCallRequest": decodeAs[CodexDynamicToolCallRequest],
	"OpenCodePermissionRequest": decodeAs[OpenCodePermissionRequest], "PinnedTable": decodeAs[PinnedTable],
	"DeniedMessageContext": decodeAs[DeniedMessageContext], "ContentBlock": decodeAs[ContentBlock], "ChatMessage": decodeAs[ChatMessage],
	"ClaudeContext": decodeAs[ClaudeContext], "SaveImageResponse": decodeAs[SaveImageResponse], "SaveTextResponse": decodeAs[SaveTextResponse],
	"ReadTextResponse": decodeAs[ReadTextResponse], "Session": decodeAs[Session], "SessionDelegation": decodeAs[SessionDelegation],
	"DelegationStatus": decodeAs[DelegationStatus], "DelegationOutcome": decodeAs[DelegationOutcome],
	"SessionDelegatedBy": decodeAs[SessionDelegatedBy], "ScheduledWakeup": decodeAs[ScheduledWakeup], "LoadedMessages": decodeAs[LoadedMessages],
	"SessionUnreadSummary": decodeAs[SessionUnreadSummary], "SessionIndexEntry": decodeAs[SessionIndexEntry],
	"WorktreeIndex": decodeAs[WorktreeIndex], "WorktreeSessions": decodeAs[WorktreeSessions], "SavedContext": decodeAs[SavedContext],
	"SavedContextsMetadata": decodeAs[SavedContextsMetadata], "SavedContextsResponse": decodeAs[SavedContextsResponse],
	"SaveContextResponse": decodeAs[SaveContextResponse], "AllSessionsEntry": decodeAs[AllSessionsEntry],
	"AllSessionsResponse": decodeAs[AllSessionsResponse], "RunStatus": decodeAs[RunStatus], "UserTurnOutcome": decodeAs[UserTurnOutcome],
	"OpenCodeTurnRef": decodeAs[OpenCodeTurnRef], "RunEntry": decodeAs[RunEntry], "SessionMetadata": decodeAs[SessionMetadata],
	"RunStateStatus": decodeAs[RunStateStatus], "RunState": decodeAs[RunState], "RunLogFileInfo": decodeAs[RunLogFileInfo],
	"SessionDebugInfo": decodeAs[SessionDebugInfo], "AcpPermissionRequest": decodeAs[AcpPermissionRequest],
	"Value": decodeAs[Value], "F64": decodeAs[F64],
}

var rustPosition = regexp.MustCompile(` at line \d+ column \d+$`)

// serde error kinds whose text Go reproduces exactly.
var exactErrorKinds = []string{"missing field", "duplicate field", "unknown variant"}

func TestDecodeMatchesSerde(t *testing.T) {
	inputs, _ := filepath.Glob("testdata/decode/*.json")
	if len(inputs) == 0 {
		t.Fatal("no decode fixtures")
	}
	for _, in := range inputs {
		name := strings.TrimSuffix(filepath.Base(in), ".json")
		t.Run(name, func(t *testing.T) {
			typ, _, _ := strings.Cut(name, "__")
			decode := decoders[typ]
			if decode == nil {
				t.Fatalf("no Go decoder for %s", typ)
			}
			data := readFile(t, in)
			want := strings.TrimSuffix(string(readFile(t, strings.TrimSuffix(in, ".json")+".rust.out")), "\n")
			got, err := decode(data)
			if rustErr, isErr := strings.CutPrefix(want, "ERROR: "); isErr {
				if err == nil {
					out, _ := MarshalPretty(got)
					t.Fatalf("serde rejects this input (%s), Go accepted it:\n%s", rustErr, out)
				}
				rustErr = rustPosition.ReplaceAllString(rustErr, "")
				for _, kind := range exactErrorKinds {
					if strings.HasPrefix(rustErr, kind) && err.Error() != rustErr {
						t.Errorf("error text: got %q, serde %q", err, rustErr)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("serde accepts this input, Go: %v", err)
			}
			out, err := MarshalPretty(got)
			if err != nil {
				t.Fatal(err)
			}
			if string(out) != want {
				t.Errorf("encoding differs from serde\n--- go\n%s\n--- rust\n%s", out, want)
			}
		})
	}
}

// TestEveryDecoderHasFixture keeps the fixture set complete: every generated
// UnmarshalJSON, and every hand-written decoder, needs a golden.
func TestEveryDecoderHasFixture(t *testing.T) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "types_gen.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "UnmarshalJSON" {
			continue
		}
		names = append(names, fn.Recv.List[0].Type.(*ast.StarExpr).X.(*ast.Ident).Name)
	}
	for name := range decoders {
		names = append(names, name)
	}
	for _, name := range names {
		if decoders[name] == nil {
			t.Errorf("%s has UnmarshalJSON but no entry in decoders", name)
		}
		if m, _ := filepath.Glob("testdata/decode/" + name + "__*.json"); len(m) == 0 {
			t.Errorf("%s has no fixture in testdata/decode", name)
		}
	}
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// sections parses the `=== name` blocks the Rust dumper prints.
func sections(t *testing.T, path string) map[string]string {
	t.Helper()
	out := map[string]string{}
	var name string
	var body []string
	flush := func() {
		if name != "" {
			out[name] = strings.Join(body, "\n")
		}
	}
	for _, line := range strings.Split(strings.TrimSuffix(string(readFile(t, path)), "\n"), "\n") {
		if n, ok := strings.CutPrefix(line, "=== "); ok {
			flush()
			name, body = n, nil
			continue
		}
		body = append(body, line)
	}
	flush()
	return out
}

func compareSections(t *testing.T, want map[string]string, got map[string]any) {
	t.Helper()
	var keys []string
	for k := range want {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v, ok := got[k]
		if !ok {
			t.Errorf("section %s: no Go value", k)
			continue
		}
		out, err := MarshalPretty(v)
		if err != nil {
			t.Errorf("section %s: %v", k, err)
			continue
		}
		if string(out) != want[k] {
			t.Errorf("section %s differs\n--- go\n%s\n--- rust\n%s", k, out, want[k])
		}
	}
	if len(got) != len(want) {
		t.Errorf("Go has %d sections, Rust %d", len(got), len(want))
	}
}

func TestDefaultsMatchRust(t *testing.T) {
	session := NewSession("Named", 3, BackendCodex)
	session.ID, session.CreatedAt, session.UpdatedAt = "fixed-id", 1, 2
	defaultSession := DefaultSession()
	defaultSession.ID, defaultSession.CreatedAt, defaultSession.UpdatedAt = "fixed-id", 1, 2
	metadata := NewSessionMetadata("s", "w", "n", 4)
	metadata.CreatedAt = 5
	index := DefaultWorktreeIndex()
	index.ActiveSessionID, index.Sessions[0].ID = core.Ptr("fixed"), "fixed"
	indexNew := NewWorktreeIndex("w")
	indexNew.ActiveSessionID, indexNew.Sessions[0].ID = core.Ptr("fixed"), "fixed"
	sessions := DefaultWorktreeSessions()
	sessions.Sessions[0].ID, sessions.Sessions[0].CreatedAt, sessions.Sessions[0].UpdatedAt = "fixed", 1, 2
	sessions.ActiveSessionID = core.Ptr("fixed")
	mustValue := func(s string) Value {
		v, err := RawValue([]byte(s))
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	request := CodexPermissionRequest{RPCID: 1, ItemID: "i", Permissions: mustValue(`{"b": 1, "a": [true, null]}`), Reason: core.Ptr("r")}
	denial := PermissionDenial{ToolName: "Bash", ToolUseID: "t", ToolInput: mustValue(`{"command": "ls"}`)}
	got := map[string]any{
		"UsageData":                   UsageData{},
		"SessionUsageTotals":          SessionUsageTotals{},
		"ChatMessage":                 ChatMessage{},
		"SessionUnreadSummary":        SessionUnreadSummary{},
		"SavedContextsMetadata":       SavedContextsMetadata{},
		"ThinkingLevel":               DefaultThinkingLevel,
		"EffortLevel":                 DefaultEffortLevel,
		"Backend":                     Backend(0),
		"DevinLocation":               DevinLocation(0),
		"Session::new":                session,
		"Session::default_session":    defaultSession,
		"SessionMetadata::new":        metadata,
		"WorktreeIndex::default":      index,
		"WorktreeIndex::new":          indexNew,
		"WorktreeIndex::new_empty":    NewEmptyWorktreeIndex("w"),
		"WorktreeSessions::default":   sessions,
		"ClaudeContext::new":          NewClaudeContext("/p"),
		"PermissionDeniedEvent":       PermissionDeniedEvent{SessionID: "s", WorktreeID: "w", Denials: []PermissionDenial{denial}},
		"CodexPermissionRequestEvent": CodexPermissionRequestEvent{SessionID: "s", WorktreeID: "w", Request: request},
		"OpenCodePermissionRequestEvent": OpenCodePermissionRequestEvent{SessionID: "s", WorktreeID: "w",
			Request: OpenCodePermissionRequest{RequestID: "r", OpencodeSessionID: "o", Permission: "p", APIVersion: "v1"}},
		"CodexCommandApprovalRequestEvent": CodexCommandApprovalRequestEvent{SessionID: "s", WorktreeID: "w",
			Request: CodexCommandApprovalRequest{RPCID: 2, ItemID: "i", ThreadID: "t", TurnID: "u"}},
		"CodexUserInputRequestEvent": CodexUserInputRequestEvent{SessionID: "s", WorktreeID: "w",
			Request: CodexUserInputRequest{RPCID: 3, ItemID: "i", Questions: mustValue(`[]`)}},
		"CodexMcpElicitationRequestEvent": CodexMcpElicitationRequestEvent{SessionID: "s", WorktreeID: "w",
			Request: CodexMcpElicitationRequest{RPCID: 4, ServerName: "n", Message: "m", Mode: "form"}},
		"CodexDynamicToolCallRequestEvent": CodexDynamicToolCallRequestEvent{SessionID: "s", WorktreeID: "w",
			Request: CodexDynamicToolCallRequest{RPCID: 5, CallID: "c", Tool: "t", Arguments: mustValue(`{"z": 1, "y": 2}`)}},
	}
	compareSections(t, sections(t, "testdata/rust_defaults.txt"), got)
}

func optU32(v uint32, ok bool) any {
	if !ok {
		return nil
	}
	return v
}

func optStr(v string, ok bool) any {
	if !ok {
		return nil
	}
	return v
}

func TestEnumMethodsMatchRust(t *testing.T) {
	words := []string{"off", "adaptive", "think", "megathink", "ultrathink", "minimal", "low", "med", "medium",
		"high", "xhigh", "max", "ultracode", "", "4000", " MED ", "Max", "weird"}
	var thinking, effort []any
	for _, w := range words {
		tl := ThinkingLevel(w)
		thinking = append(thinking, map[string]any{
			"in": w, "json": tl, "thinking_value": tl.ThinkingValue(), "is_enabled": tl.IsEnabled(),
			"omits_thinking_settings": tl.OmitsThinkingSettings(), "thinking_tokens": optU32(tl.ThinkingTokens()),
		})
		e := EffortLevel(w)
		effort = append(effort, map[string]any{
			"in": w, "json": e, "as_str": e.String(), "effort_value": optStr(e.EffortValue()),
			"claude_effort_flag": optStr(e.ClaudeEffortFlag()), "is_claude_ultracode": e.IsClaudeUltracode(),
		})
	}
	var delegation, live, outcome, compaction []any
	for _, s := range delegationStatusNames {
		d := DelegationStatus(s)
		delegation = append(delegation, map[string]any{"in": s, "label": d.Label(), "needs_user": d.NeedsUser()})
	}
	for _, s := range runStateStatusNames {
		live = append(live, map[string]any{"in": s, "is_live": RunStateStatus(s).IsLive()})
	}
	for _, s := range userTurnOutcomeNames {
		outcome = append(outcome, map[string]any{"in": s, "restore_draft": UserTurnOutcome(s).RestoreDraft()})
	}
	for _, text := range []string{ClaudeCompactionSummaryPrefix, "  \n" + ClaudeCompactionSummaryPrefix + " more", "This session is being continued", ""} {
		compaction = append(compaction, map[string]any{"in": text, "is_summary": IsClaudeCompactionSummaryText(text)})
	}
	got, err := MarshalPretty(map[string]any{
		"thinking": thinking, "effort": effort, "delegation": delegation, "run_state_status": live,
		"user_turn_outcome": outcome, "compaction": compaction, "compaction_prefix": ClaudeCompactionSummaryPrefix,
	})
	if err != nil {
		t.Fatal(err)
	}
	want := strings.TrimSuffix(string(readFile(t, "testdata/rust_enums.json")), "\n")
	if string(got) != want {
		t.Errorf("enum methods differ\n--- go\n%s\n--- rust\n%s", got, want)
	}
}

func runFacts(r *RunEntry) map[string]any {
	return map[string]any{
		"run_id":                        r.RunID,
		"is_renderable_in_chat_history": r.IsRenderableInChatHistory(),
		"rendered_message_count":        r.RenderedMessageCount(),
		"user_turn_outcome":             r.UserTurnOutcome(),
		"user_turn_failed":              r.UserTurnFailed(),
		"renders_assistant_message":     r.RendersAssistantMessage(),
	}
}

func TestMetadataMethodsMatchRust(t *testing.T) {
	inputs, _ := filepath.Glob("testdata/methods/*.json")
	if len(inputs) == 0 {
		t.Fatal("no method fixtures")
	}
	for _, in := range inputs {
		t.Run(filepath.Base(in), func(t *testing.T) {
			var m SessionMetadata
			if err := json.Unmarshal(readFile(t, in), &m); err != nil {
				t.Fatal(err)
			}
			session := m.ToSession()
			updated := m
			updated.UpdateFromSession(&session)
			stamp := m.RunStateStamp()
			var runs []any
			for i := range m.Runs {
				runs = append(runs, runFacts(&m.Runs[i]))
			}
			p := m.PersistedRunState()
			var latest any
			if p.LatestRun != nil {
				latest = map[string]any{"run_id": p.LatestRun.RunID, "status": p.LatestRun.Status,
					"started_at": p.LatestRun.StartedAt, "execution_mode": p.LatestRun.ExecutionMode}
			}
			activity, activityOK := session.ActivityAt()
			facts := map[string]any{
				"has_pending_approval":             m.HasPendingApproval(),
				"has_pending_acp_approval":         m.HasPendingACPApproval(),
				"has_pending_plan_waiting":         m.HasPendingPlanWaiting(),
				"updated_at":                       m.UpdatedAt(),
				"latest_claude_session_id":         optStr(m.LatestClaudeSessionID()),
				"next_status_version_none":         m.NextStatusVersion(nil),
				"next_status_version_same":         m.NextStatusVersion(&stamp),
				"next_status_version_changed":      m.NextStatusVersion(&RunStateStamp{Version: stamp.Version, Signature: stamp.Signature + 1}),
				"next_status_version_higher_prior": m.NextStatusVersion(&RunStateStamp{Version: stamp.Version + 5, Signature: stamp.Signature}),
				"runs":                             runs,
				"session_activity_at":              map[bool]any{true: activity, false: nil}[activityOK],
				"session_unread_summary_is_unread": UnreadSummaryFromSession(&session).IsUnread(),
				"metadata_unread_is_unread":        m.ToUnreadSummary().IsUnread(),
				"devin_cloud_model":                session.DevinCloudModel(),
				"persisted_run_state": map[string]any{
					"session_id": p.SessionID, "worktree_id": p.WorktreeID, "status_version": p.StatusVersion,
					"latest_run": latest, "has_unfinished_run": p.HasUnfinishedRun,
					"waiting_for_input": p.WaitingForInput, "waiting_for_input_type": p.WaitingForInputType,
				},
			}
			if runs == nil {
				facts["runs"] = []any{}
			}
			compareSections(t, sections(t, strings.TrimSuffix(in, ".json")+".rust.out"), map[string]any{
				"facts":                  facts,
				"to_session":             session,
				"to_index_entry":         m.ToIndexEntry(),
				"to_unread_summary":      m.ToUnreadSummary(),
				"run_state_managed":      m.RunState(true),
				"run_state_unmanaged":    m.RunState(false),
				"session_unread_summary": UnreadSummaryFromSession(&session),
				"session_index_entry":    IndexEntryFromSession(&session),
				"update_from_session":    updated,
			})
		})
	}
}

func TestSessionOpsMatchRust(t *testing.T) {
	inputs, _ := filepath.Glob("testdata/sessionops/*.json")
	if len(inputs) == 0 {
		t.Fatal("no session-ops fixtures")
	}
	result := func(err error) string {
		if err != nil {
			return "err: " + err.Error()
		}
		return "ok"
	}
	decode := func(t *testing.T, path string) Session {
		var s Session
		if err := json.Unmarshal(readFile(t, path), &s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	for _, in := range inputs {
		t.Run(filepath.Base(in), func(t *testing.T) {
			s := decode(t, in)
			var ops []any
			policy := decode(t, in)
			for _, mode := range []*string{core.Ptr("plan"), core.Ptr("build"), core.Ptr("plan"), nil, core.Ptr("yolo")} {
				policy.SetExecutionPolicy(mode)
				label := "None"
				if mode != nil {
					label = fmt.Sprintf("Some(%q)", *mode)
				}
				ops = append(ops, map[string]any{"op": "set_execution_policy " + label,
					"selected_execution_mode": policy.SelectedExecutionMode, "selected_permission_mode": policy.SelectedPermissionMode})
			}
			for _, kv := range [][2]string{{"model", "claude"}, {"model", "nope"}, {"mode", "fast"}, {"effort", "high"}, {"missing", "x"}} {
				c := decode(t, in)
				err := c.SetDevinConfig(kv[0], kv[1])
				ops = append(ops, map[string]any{"op": "set_devin_config " + kv[0] + " " + kv[1], "result": result(err),
					"devin_config_overrides": nonNilMap(c.DevinConfigOverrides), "devin_cloud_model": c.DevinCloudModel()})
			}
			for _, loc := range []DevinLocation{DevinLocal, DevinCloud} {
				c := decode(t, in)
				err := c.SetDevinLocation(loc)
				name := map[DevinLocation]string{DevinLocal: "Local", DevinCloud: "Cloud"}[loc]
				ops = append(ops, map[string]any{"op": "set_devin_location " + name, "result": result(err),
					"devin_location": c.DevinLocation, "devin_config_options": c.DevinConfigOptions, "devin_config_overrides": nonNilMap(c.DevinConfigOverrides)})
			}
			activity, ok := s.ActivityAt()
			got, err := MarshalPretty(map[string]any{
				"activity_at": map[bool]any{true: activity, false: nil}[ok], "devin_cloud_model": s.DevinCloudModel(), "ops": ops,
			})
			if err != nil {
				t.Fatal(err)
			}
			want := strings.TrimSuffix(string(readFile(t, strings.TrimSuffix(in, ".json")+".rust.out")), "\n")
			if string(got) != want {
				t.Errorf("session ops differ\n--- go\n%s\n--- rust\n%s", got, want)
			}
		})
	}
}

func nonNilMap(m map[string]string) map[string]string {
	if m == nil {
		return map[string]string{}
	}
	return m
}
