package mcpserver

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/secrets"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/preferences"
	"github.com/coollabsio/jean/internal/projects"
)

func ok(v any) func(map[string]any) (any, error) {
	return func(map[string]any) (any, error) { return v, nil }
}

// --- ids are checked before any command runs ---

func TestUnknownIdsAreRejectedBeforeDispatch(t *testing.T) {
	f := newFixture(t)
	rec := fakeDispatch(t, nil)
	cases := map[string]string{
		"list_github_issues":        `{"projectId":"nope"}`,
		"list_security_issues":      `{"projectId":"nope"}`,
		"list_sessions":             `{"worktreeId":"nope"}`,
		"create_session":            `{"worktreeId":"nope"}`,
		"create_commit":             `{"worktreeId":"nope"}`,
		"push_worktree":             `{"worktreeId":"nope"}`,
		"merge_pull_request":        `{"worktreeId":"nope"}`,
		"run_review":                `{"worktreeId":"nope"}`,
		"link_worktree_pr":          `{"worktreeId":"nope","prNumber":1}`,
		"request_coderabbit_review": `{"worktreeId":"nope","prNumber":1}`,
		"create_pull_request":       `{"worktreeId":"nope"}`,
		"detect_open_pr":            `{"worktreeId":"nope"}`,
		"start_run_environment":     `{"worktreeId":"nope"}`,
		"send_chat_message":         `{"sessionId":"nope","message":"hi"}`,
		"get_session_status":        `{"sessionId":"nope"}`,
		"delete_session":            `{"sessionId":"nope"}`,
		"reopen_session":            `{"sessionId":"nope"}`,
		"read_session_messages":     `{"sessionId":"nope"}`,
		"set_session_model":         `{"sessionId":"nope","model":"opus"}`,
		"set_session_settings":      `{"sessionId":"nope","model":"opus"}`,
		"cancel_session_run":        `{"sessionId":"nope"}`,
		"link_session_issue":        `{"sessionId":"nope","issueNumber":1}`,
		"move_session":              `{"sessionId":"nope","targetWorktreeId":"wt-1"}`,
	}
	for name, a := range cases {
		terr := f.mustFail(t, "anon", name, a)
		if terr.Code != codeInvalidParams || !strings.Contains(terr.Message, "Unknown ") {
			t.Errorf("%s: %d %s", name, terr.Code, terr.Message)
		}
	}
	if cmds := rec.commands(); len(cmds) != 0 {
		t.Fatalf("commands ran for unknown ids: %v", cmds)
	}
}

func TestMutationsOnArchivedWorktreeAreRejected(t *testing.T) {
	f := newFixture(t)
	rec := fakeDispatch(t, nil)
	for name, a := range map[string]string{
		"create_session":            `{"worktreeId":"wt-old"}`,
		"create_commit":             `{"worktreeId":"wt-old"}`,
		"push_worktree":             `{"worktreeId":"wt-old"}`,
		"unlink_worktree_pr":        `{"worktreeId":"wt-old"}`,
		"start_run_environment":     `{"worktreeId":"wt-old"}`,
		"link_worktree_pr":          `{"worktreeId":"wt-old","prNumber":2}`,
		"request_coderabbit_review": `{"worktreeId":"wt-old","prNumber":2}`,
	} {
		terr := f.mustFail(t, "anon", name, a)
		if terr.Message != "Worktree is no longer active (worktreeId: wt-old)." {
			t.Errorf("%s: %s", name, terr.Message)
		}
	}
	if terr := f.mustFail(t, "anon", "link_worktree_pr", `{"worktreeId":"wt-base","prNumber":2}`); terr.Message != "Base worktrees cannot be linked to pull requests" {
		t.Errorf("base: %s", terr.Message)
	}
	for _, n := range []string{`0`, `-1`, `4294967296`, `"3"`, `1.5`} {
		if terr := f.mustFail(t, "anon", "link_worktree_pr", `{"worktreeId":"wt-1","prNumber":`+n+`}`); terr.Message != "missing or invalid 'prNumber'" {
			t.Errorf("prNumber %s: %s", n, terr.Message)
		}
	}
	if cmds := rec.commands(); len(cmds) != 0 {
		t.Fatalf("commands ran: %v", cmds)
	}
	if v := f.mustRun(t, "anon", "detect_open_pr", `{"worktreeId":"wt-base"}`); v != nil {
		t.Fatalf("base worktree has no PR: %v", v)
	}
}

// --- project tools ---

func TestProjectToolsBuildPayloads(t *testing.T) {
	f := newFixture(t)
	rec := fakeDispatch(t, map[string]func(map[string]any) (any, error){
		"add_project":                ok(map[string]any{"id": "p"}),
		"list_dependabot_alerts":     ok([]any{}),
		"list_repository_advisories": ok([]any{}),
		"remove_project":             ok(nil),
		"delete_worktree":            ok(nil),
		"rename_worktree":            ok(nil),
	})
	f.mustRun(t, "anon", "add_project", `{"path":"  /tmp/repo ","parent_id":" folder "}`)
	if got := rec.last("add_project"); !reflect.DeepEqual(got, map[string]any{"path": "/tmp/repo", "parentId": "folder"}) {
		t.Errorf("add_project payload %v", got)
	}
	if terr := f.mustFail(t, "anon", "add_project", `{"path":"  "}`); terr.Code != codeInvalidParams || terr.Message != "'path' must be a non-empty string" {
		t.Errorf("blank path: %+v", terr)
	}
	f.mustRun(t, "anon", "list_security_issues", `{"projectId":"proj-1","state":"all"}`)
	if got := rec.last("list_dependabot_alerts"); got["state"] != "open,dismissed,fixed,auto_dismissed" || got["projectPath"] != f.project {
		t.Errorf("dependabot payload %v", got)
	}
	f.mustRun(t, "anon", "list_security_advisories", `{"projectId":"proj-1"}`)
	if got := rec.last("list_repository_advisories"); got["state"] != nil {
		t.Errorf("advisories default to all (null): %v", got)
	}
	if v := f.mustRun(t, "anon", "remove_project", `{"projectId":"proj-1"}`); !reflect.DeepEqual(v, map[string]any{"projectId": "proj-1", "removed": true}) {
		t.Errorf("remove_project %v", v)
	}
	for _, action := range []string{"delete"} {
		v := f.mustRun(t, "anon", "delete_worktree", `{"worktreeId":"worktree-1"}`)
		if !reflect.DeepEqual(v, map[string]any{"worktreeId": "worktree-1", "action": action, "started": true}) {
			t.Errorf("deletion result %v", v)
		}
	}
	if terr := f.mustFail(t, "anon", "rename_worktree", `{"worktreeId":"wt-1","newName":" "}`); terr.Message != "missing or non-string 'new_name'" {
		t.Errorf("rename fallback error: %s", terr.Message)
	}
}

func TestProjectContext(t *testing.T) {
	f := newFixture(t)
	v := f.mustRun(t, "anon", "get_project_context", `{"projectId":"proj-1"}`)
	if path(v, "name") != "acme" || path(v, "customSystemPromptPresent") != false ||
		path(v, "counts", "worktrees") != json.Number("4") || path(v, "counts", "activeWorktrees") != json.Number("3") {
		t.Fatalf("context %v", v)
	}
	if terr := f.mustFail(t, "anon", "get_project_context", `{"projectId":"x"}`); terr.Message != "Unknown projectId: x" {
		t.Fatal(terr.Message)
	}
}

func TestCreateWorktreeInputValidation(t *testing.T) {
	f := newFixture(t)
	rec := fakeDispatch(t, nil)
	cases := map[string]string{
		`{"projectId":"proj-1","issueNumber":1,"prNumber":2}`:                                       "Pass either issueNumber or prNumber, not both",
		`{"projectId":"proj-1","issueNumber":1,"linearIssueIdentifier":"PLA-1"}`:                    "Pass a GitHub issueNumber/prNumber or a linearIssueIdentifier, not both",
		`{"projectId":"proj-1","ghsaId":"GHSA-1","linear_issue_identifier":"PLA-1"}`:                "Pass a GitHub issueNumber/prNumber, linearIssueIdentifier, or ghsaId, not both",
		`{"projectId":"proj-1","action":"start_autoinvestigating"}`:                                 "action=start_autoinvestigating requires issueNumber, prNumber, linearIssueIdentifier, or ghsaId",
		`{"projectId":"proj-1","planeWorkItemIdentifier":"P-1","prNumber":3}`:                       "Pass planeWorkItemIdentifier alone, not with issueNumber, prNumber, linearIssueIdentifier, or ghsaId",
		`{"projectId":"proj-1","planeWorkItemIdentifier":"P-1","action":"start_autoinvestigating"}`: "action=start_autoinvestigating requires issueNumber, prNumber, linearIssueIdentifier, or ghsaId",
		`{"projectId":"proj-1","action":"open"}`:                                                    "Unsupported create_worktree action: open",
	}
	for a, want := range cases {
		if terr := f.mustFail(t, "anon", "create_worktree", a); terr.Code != codeInvalidParams || terr.Message != want {
			t.Errorf("%s: %s", a, terr.Message)
		}
	}
	if len(rec.commands()) != 0 {
		t.Fatalf("validation must run before any command: %v", rec.commands())
	}
	// Plane input can not mix context with start_autoinvestigating.
	if err := validatePlaneCreateWorktreeInput(true, false, true); err == nil || !strings.Contains(err.Error(), "not supported for Plane") {
		t.Errorf("plane autoinvestigate: %v", err)
	}
	if validatePlaneCreateWorktreeInput(true, false, false) != nil || validatePlaneCreateWorktreeInput(false, true, true) != nil {
		t.Error("plane alone or absent is valid")
	}
	for _, c := range [][5]bool{{false, false, true, false, true}, {false, false, false, true, true}, {true, false, false, false, false}, {false, true, false, false, true}} {
		if err := validateCreateWorktreeInputs(c[0], c[1], c[2], c[3], c[4]); err != nil {
			t.Errorf("%v: %v", c, err)
		}
	}
}

func TestParseLinearIssueNumber(t *testing.T) {
	for in, want := range map[string]int64{"PLA-215": 215, " ENG-7 ": 7, "abc-def-42": 42, "42": 42} {
		if got, ok := parseLinearIssueNumber(in); !ok || got != want {
			t.Errorf("%q -> %d %v", in, got, ok)
		}
	}
	for _, in := range []string{"PLA-", "PLA-abc", "PLA-0", "", "PLA-99999999999999999999"} {
		if _, ok := parseLinearIssueNumber(in); ok {
			t.Errorf("%q must be rejected", in)
		}
	}
}

func TestCreateWorktreeFromIssueAttachesContextAndResolvesNameConflicts(t *testing.T) {
	f := newFixture(t)
	rec := fakeDispatch(t, map[string]func(map[string]any) (any, error){
		"get_github_issue": ok(map[string]any{"number": 42, "title": "Fix login", "body": nil, "comments": []any{}}),
		"create_worktree":  ok(map[string]any{"id": "wt-new"}),
	})
	v := f.mustRun(t, "anon", "create_worktree", `{"projectId":"proj-1","issueNumber":42}`)
	if path(v, "id") != "wt-new" {
		t.Fatalf("result %v", v)
	}
	payload := rec.last("create_worktree")
	if payload["autoOpenInJean"] != false || payload["customName"] != nil {
		t.Errorf("payload %v", payload)
	}
	if got := payload["issueContext"]; !reflect.DeepEqual(got, map[string]any{"number": json.Number("42"), "title": "Fix login", "body": nil, "comments": []any{}}) {
		t.Errorf("issueContext %v", got)
	}
	// "feature" is an existing worktree name: it gets a random suffix.
	f.mustRun(t, "anon", "create_worktree", `{"projectId":"proj-1","customName":"feature"}`)
	name, _ := rec.last("create_worktree")["customName"].(string)
	if !strings.HasPrefix(name, "feature-") || len(name) != len("feature-")+4 {
		t.Errorf("conflicting name resolved to %q", name)
	}
}

func TestCreateWorktreeRejectsLinearIssueOfAnotherTeam(t *testing.T) {
	f := newFixture(t)
	rec := fakeDispatch(t, map[string]func(map[string]any) (any, error){
		"get_linear_issue_by_number": ok(map[string]any{"id": "x", "identifier": "PLA-215"}),
	})
	terr := f.mustFail(t, "anon", "create_worktree", `{"projectId":"proj-1","linearIssueIdentifier":"ABC-215"}`)
	if terr.Message != "Linear issue ABC-215 not found (resolved to PLA-215)" {
		t.Fatal(terr.Message)
	}
	if got := rec.last("get_linear_issue_by_number"); got["issueNumber"] != json.Number("215") {
		t.Fatalf("lookup %v", got)
	}
}

// --- labels ---

func TestWorktreeLabels(t *testing.T) {
	labels := []projects.LabelData{{Name: "Needs Review", Color: "#111111"}}
	got := addOrUpdateLabel(labels, projects.LabelData{Name: "needs review", Color: "#222222"})
	if len(got) != 1 || got[0].Name != "Needs Review" || got[0].Color != "#222222" {
		t.Errorf("upsert %v", got)
	}
	if got := removeLabelByName([]projects.LabelData{{Name: "Bug", Color: "#fff"}, {Name: "x", Color: "#000"}}, "BUG"); len(got) != 1 || got[0].Name != "x" {
		t.Errorf("remove %v", got)
	}
	set, err := parseLabelsArg(parseArgs(json.RawMessage(`{"labels":[{"name":" Bug ","color":"#fff","pinned":true},{"name":"bug","color":"#000"}]}`)))
	if err != nil || len(set) != 1 || set[0] != (projects.LabelData{Name: "Bug", Color: "#fff", Pinned: true}) {
		t.Errorf("set %v %v", set, err)
	}
	if _, err := parseLabelArg(args{"label": map[string]any{"name": "  "}}); err == nil || err.Error() != "label.name must be a non-empty string" {
		t.Errorf("empty name: %v", err)
	}
	for _, color := range []string{"red", "#12", "#gggggg", "eab308"} {
		if _, err := parseLabelArg(args{"label": map[string]any{"name": "x", "color": color}}); err == nil || err.Error() != "label.color must be a hex color like #eab308" {
			t.Errorf("color %q: %v", color, err)
		}
	}
	l, err := parseLabelArg(args{"label": map[string]any{"name": "x"}})
	if err != nil || l.Color != defaultLabelColor {
		t.Errorf("default color %v %v", l, err)
	}
	if _, err := parseLabelsArg(args{"labels": []any{map[string]any{"name": "x"}}}); err == nil || err.Error() != "missing labels[0].color" {
		t.Errorf("missing color: %v", err)
	}
}

// --- investigations ---

func TestInvestigationPrompts(t *testing.T) {
	prefs := preferences.Default()
	advisory := BuildInvestigationPrompt(prefs, map[string]any{"advisory_ghsa_id": "GHSA-abcd-efgh-ijkl"}, InvestigationAdvisory)
	if !strings.Contains(advisory, "GHSA-abcd-efgh-ijkl") || strings.Contains(advisory, "{advisoryRefs}") {
		t.Errorf("advisory prompt: %.200s", advisory)
	}
	issue := BuildInvestigationPrompt(prefs, map[string]any{"issueNumber": json.Number("12")}, InvestigationIssue)
	if !strings.Contains(issue, "GitHub issue (#12)") {
		t.Errorf("issue prompt: %.200s", issue)
	}
	pr := BuildInvestigationPrompt(prefs, map[string]any{}, InvestigationPR)
	if !strings.Contains(pr, "the loaded PR") {
		t.Errorf("pr prompt: %.200s", pr)
	}
	linear := BuildInvestigationPrompt(prefs, map[string]any{"linear_issue_identifier": "PLA-9"}, InvestigationLinear)
	if !strings.Contains(linear, "PLA-9") || strings.Contains(linear, "{linearContext}") {
		t.Errorf("linear prompt: %.300s", linear)
	}
	custom := "Look at {issueWord} {issueRefs}"
	prefs.MagicPrompts.InvestigateIssue = &custom
	if got := BuildInvestigationPrompt(prefs, map[string]any{"issue_number": json.Number("3")}, InvestigationIssue); got != "Look at issue #3" {
		t.Errorf("custom prompt: %q", got)
	}
}

func TestYoloInvestigationDirective(t *testing.T) {
	prompt := "Investigate it.\n\n1. Do not implement anything.\n- Only propose a plan.\n\n\nIf you are in YOLO mode, fix it.\nThanks"
	got := ApplyYoloInvestigationFixDirective(prompt, "yolo")
	if strings.Contains(got, "Do not implement") || strings.Contains(got, "Only propose") || strings.Contains(got, "YOLO mode") {
		t.Errorf("anti-fix lines kept: %q", got)
	}
	if !strings.HasPrefix(got, "Investigate it.\n\nThanks\n\n<yolo_investigation_fix>") || !strings.HasSuffix(got, "</yolo_investigation_fix>\n") {
		t.Errorf("directive: %q", got)
	}
	if again := ApplyYoloInvestigationFixDirective(got, "yolo"); again != got {
		t.Error("the directive must be idempotent")
	}
	if ApplyYoloInvestigationFixDirective(prompt, "plan") != prompt {
		t.Error("non-yolo prompts are unchanged")
	}
}

func TestForcedNewInvestigationDoesNotReuseTheActiveSession(t *testing.T) {
	sessions := model.DefaultWorktreeSessions()
	sessions.Sessions[0].ID = "existing-session"
	active := "existing-session"
	sessions.ActiveSessionID = &active
	if got := selectReusableInvestigationSession(sessions, true); got != "" {
		t.Fatalf("got %q", got)
	}
	if got := selectReusableInvestigationSession(sessions, false); got != "existing-session" {
		t.Fatalf("got %q", got)
	}
}

func seedSessionIndex(t *testing.T, f *fixture, worktreeID string, sessions ...model.Session) {
	t.Helper()
	err := store.WithSessionsMut(f.rt, worktreeID, func(ws *model.WorktreeSessions) error {
		ws.Sessions = sessions
		ws.ActiveSessionID = &sessions[0].ID
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestBackgroundInvestigationIsQueuedWithSendSettings(t *testing.T) {
	f := newFixture(t)
	s := model.NewSession("Session 1", 0, model.BackendClaude)
	s.ID = "sess-inv"
	seedSessionIndex(t, f, "wt-1", s)
	rec := fakeDispatch(t, map[string]func(map[string]any) (any, error){
		"get_github_issue":     ok(map[string]any{"number": 7, "title": "Crash"}),
		"create_worktree":      ok(map[string]any{"id": "wt-1"}),
		"get_worktree":         ok(map[string]any{"id": "wt-1", "path": mustWorktreePath(t, f, "wt-1"), "issue_number": 7}),
		"set_session_model":    ok(nil),
		"set_session_backend":  ok(nil),
		"set_session_provider": ok(nil),
		"enqueue_message":      ok(nil),
	})
	v := f.mustRun(t, "caller-session", "create_worktree", `{"projectId":"proj-1","issueNumber":7,"action":"start_autoinvestigating"}`)
	if path(v, "status") != "investigation_started" || path(v, "sessionId") != "sess-inv" || path(v, "worktree", "id") != "wt-1" {
		t.Fatalf("result %v", v)
	}
	queued, _ := rec.last("enqueue_message")["message"].(map[string]any)
	if !strings.Contains(queued["message"].(string), "(#7)") || queued["thinkingLevel"] != "think" || queued["allowAllTools"] != true ||
		queued["backend"] != path(v, "backend") || queued["model"] != path(v, "model") {
		t.Errorf("queued message %v", queued)
	}
	for _, key := range []string{"pendingImages", "pendingFiles", "pendingSkills", "pendingTextFiles"} {
		if !reflect.DeepEqual(queued[key], []any{}) {
			t.Errorf("%s = %v", key, queued[key])
		}
	}
	sessions, _ := store.LoadSessions(f.rt, "wt-1")
	if mode := sessions.FindSession("sess-inv").SelectedExecutionMode; mode == nil || (*mode != "plan" && *mode != "yolo") {
		t.Errorf("execution mode not persisted: %v", mode)
	}
}

func mustWorktreePath(t *testing.T, f *fixture, id string) string {
	t.Helper()
	p, err := resolveWorktreePath(f.rt, id)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// --- sessions ---

func TestEmptySessionSelection(t *testing.T) {
	zero := uint32(0)
	one := uint32(1)
	terminal := "terminal"
	mk := func(id string, count *uint32) model.Session {
		s := model.NewSession(id, 0, model.BackendClaude)
		s.ID = id
		s.MessageCount = count
		return s
	}
	sessions := model.WorktreeSessions{Sessions: []model.Session{mk("first", &zero), mk("active", &zero)}}
	active := "active"
	sessions.ActiveSessionID = &active
	all := func(*model.Session) bool { return true }
	if got := selectReusableEmptySession(sessions, all); got == nil || got.ID != "active" {
		t.Fatalf("prefers the active session: %v", got)
	}
	used := mk("used", &one)
	term := mk("term", &zero)
	term.PrimarySurface = &terminal
	unknown := mk("unknown", nil)
	queued := mk("queued", &zero)
	queued.QueuedMessages = []model.Value{model.Value(`{}`)}
	archived := mk("archived", &zero)
	at := uint64(1)
	archived.ArchivedAt = &at
	rejected := model.WorktreeSessions{Sessions: []model.Session{used, term, unknown, queued, archived, mk("busy", &zero)}}
	if got := selectReusableEmptySession(rejected, func(s *model.Session) bool { return s.ID != "busy" }); got != nil {
		t.Fatalf("no session qualifies, got %s", got.ID)
	}
	if !metadataHasNoRuns(nil, nil) || metadataHasNoRuns(nil, errors.New("x")) {
		t.Fatal("missing metadata counts as empty; a read error does not")
	}
	if metadataHasNoRuns(&model.SessionMetadata{Runs: []model.RunEntry{{}}}, nil) {
		t.Fatal("a session with runs is not empty")
	}
}

func TestSendChatMessageChecksTheSessionBeforeSending(t *testing.T) {
	f := newFixture(t)
	deleted := uint64(5)
	f.addSession(t, "sess-deleted", "wt-1", func(m *model.SessionMetadata) { m.ArchivedAt = &deleted })
	f.addSession(t, "sess-ok", "wt-1", nil)
	sent := make(chan map[string]any, 1)
	fakeDispatch(t, map[string]func(map[string]any) (any, error){
		"send_chat_message": func(a map[string]any) (any, error) { sent <- a; return nil, nil },
	})
	if terr := f.mustFail(t, "anon", "send_chat_message", `{"sessionId":"sess-deleted","message":"hi"}`); terr.Message != "Session was deleted and cannot run (sessionId: sess-deleted)." {
		t.Errorf("deleted: %s", terr.Message)
	}
	for a, want := range map[string]string{
		`{"sessionId":"sess-ok","message":"hi","executionMode":"turbo"}`: "Invalid executionMode: turbo. Supported values: plan, build, yolo, supervised, auto",
		`{"sessionId":"sess-ok","message":"hi","backend":"openai"}`:      "backend must be one of claude, codex, cursor, opencode, pi, commandcode, grok, kimi, antigravity, muse (got 'openai')",
		`{"sessionId":"sess-ok","message":"hi","effortLevel":"huge"}`:    "Invalid effortLevel: huge. Supported values: off, adaptive, minimal, low, medium, high, xhigh, max, persistent, ultracode",
	} {
		if terr := f.mustFail(t, "anon", "send_chat_message", a); terr.Message != want {
			t.Errorf("%s: %s", a, terr.Message)
		}
	}
	v := f.mustRun(t, "anon", "send_chat_message", `{"sessionId":"sess-ok","message":"hi","model":"opus","thinkingLevel":"adaptive"}`)
	if path(v, "status") != "started" || path(v, "worktreeName") != "feature" || path(v, "sessionName") != "Session sess-ok" {
		t.Errorf("result %v", v)
	}
	select {
	case a := <-sent:
		if a["message"] != "hi" || a["model"] != "opus" || a["thinkingLevel"] != "adaptive" || a["worktreeId"] != "wt-1" ||
			a["defaultMcpConfig"] != true || a["mcpConfig"] != nil {
			t.Errorf("send payload %v", a)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("send_chat_message was not dispatched")
	}
}

func TestSendChatMessageArmsDelegationForChatCallers(t *testing.T) {
	f := newFixture(t)
	f.addSession(t, "lead", "wt-1", nil)
	f.addSession(t, "child", "wt-2", nil)
	f.addSession(t, "deep", "wt-2", func(m *model.SessionMetadata) {
		m.DelegatedBy = &model.SessionDelegation{OriginSessionID: "x", OriginWorktreeID: "wt-1", Hop: 3, Armed: true}
	})
	rec := fakeDispatch(t, map[string]func(map[string]any) (any, error){"send_chat_message": ok(nil)})
	defer rec.waitFor(t, "send_chat_message", 2)
	f.mustRun(t, "lead", "send_chat_message", `{"sessionId":"child","message":"do it"}`)
	m, _ := store.LoadMetadata(f.rt, "child")
	if m.DelegatedBy == nil || m.DelegatedBy.OriginSessionID != "lead" || !m.DelegatedBy.Armed || m.DelegatedBy.Hop != 1 {
		t.Fatalf("delegation link %+v", m.DelegatedBy)
	}
	// Another session can not take over an armed target.
	if terr := f.mustFail(t, "deep", "send_chat_message", `{"sessionId":"child","message":"x"}`); !strings.Contains(terr.Message, "Delegation depth limit reached") {
		t.Errorf("fourth hop: %s", terr.Message)
	}
	f.addSession(t, "other-lead", "wt-1", nil)
	if terr := f.mustFail(t, "other-lead", "send_chat_message", `{"sessionId":"child","message":"x"}`); terr.Message != "Session child is already working for another session; wait for its result or use a different session." {
		t.Errorf("armed target: %s", terr.Message)
	}
	// A manual client is no chat session: nothing is armed.
	f.mustRun(t, "manual-dev", "send_chat_message", `{"sessionId":"lead","message":"x"}`)
	if m, _ := store.LoadMetadata(f.rt, "lead"); m.DelegatedBy != nil {
		t.Fatalf("manual caller armed a link: %+v", m.DelegatedBy)
	}
}

func TestSessionCapabilitiesKeepBackendPermissionLimits(t *testing.T) {
	f := newFixture(t)
	for b, modes := range map[string][]string{
		"Claude":   executionModes,
		"opencode": {"plan", "build", "yolo", "supervised"},
		"pi":       {"plan", "build", "yolo"},
		"muse":     {"plan", "build", "yolo"},
	} {
		v := f.mustRun(t, "anon", "get_session_capabilities", `{"backend":"`+b+`"}`)
		if got := strs(path(v, "executionModes")); !reflect.DeepEqual(got, modes) {
			t.Errorf("%s modes %v", b, got)
		}
	}
	v := f.mustRun(t, "anon", "get_session_capabilities", `{"backend":"codex"}`)
	if path(v, "fastMode") != true || path(v, "fastModelConvention") != "append -fast to a supported model id" {
		t.Errorf("codex %v", v)
	}
	v = f.mustRun(t, "anon", "get_session_capabilities", `{"backend":"grok"}`)
	if path(v, "fastMode") != false || path(v, "fastModelConvention") != nil {
		t.Errorf("grok %v", v)
	}
}

func TestSessionSettingsValidation(t *testing.T) {
	f := newFixture(t)
	f.addSession(t, "s1", "wt-1", nil)
	rec := fakeDispatch(t, map[string]func(map[string]any) (any, error){
		"set_session_model": ok(nil), "set_session_backend": ok(nil), "set_session_thinking_level": ok(nil),
	})
	if terr := f.mustFail(t, "anon", "set_session_settings", `{"sessionId":"s1"}`); terr.Message != "At least one session setting is required" {
		t.Errorf("empty: %s", terr.Message)
	}
	if terr := f.mustFail(t, "anon", "set_session_settings", `{"sessionId":"s1","model":"grok/grok-4","fastMode":true}`); terr.Message != "Fast mode is not supported for model grok/grok-4" {
		t.Errorf("fast: %s", terr.Message)
	}
	v := f.mustRun(t, "anon", "set_session_settings", `{"sessionId":"s1","model":"claude-opus-4-8","fastMode":true,"thinkingLevel":"think"}`)
	if path(v, "model") != "claude-opus-4-8-fast" || path(v, "backend") != "claude" {
		t.Errorf("result %v", v)
	}
	if got := rec.last("set_session_thinking_level"); got["thinkingLevel"] != "think" || got["worktreeId"] != "wt-1" {
		t.Errorf("thinking %v", got)
	}
	v = f.mustRun(t, "anon", "set_session_model", `{"sessionId":"s1","model":"cursor/auto"}`)
	if path(v, "backend") != "cursor" || rec.last("set_session_backend")["backend"] != "cursor" {
		t.Errorf("set_session_model infers the backend: %v", v)
	}
}

func TestBackendNames(t *testing.T) {
	for m, want := range map[string]string{
		"claude-sonnet-4-6[1m]": "claude", "gpt-5.6-sol": "codex", "grok/grok-4.5": "grok", "cursor/auto": "cursor",
		"opencode/gpt-5.2": "opencode", "pi/sonnet": "pi", "kimi/k2": "kimi", "antigravity/auto": "antigravity",
		"muse/default": "muse", "commandcode/default": "commandcode",
	} {
		if got := inferBackendFromModel(m); got != want {
			t.Errorf("%s -> %s", m, got)
		}
	}
	for in, want := range map[string]string{"Claude": "claude", "GROK": "grok", "Antigravity": "antigravity"} {
		if got, err := normalizeBackendName(in); err != nil || got != want {
			t.Errorf("%s -> %s %v", in, got, err)
		}
	}
	if _, err := normalizeBackendName("openai"); err == nil {
		t.Error("openai is not a backend")
	}
}

func TestReopenSessionRestoresClosedSession(t *testing.T) {
	f := newFixture(t)
	f.addSession(t, "closed", "wt-1", nil)
	f.addSession(t, "old", "wt-old", nil)
	rec := fakeDispatch(t, map[string]func(map[string]any) (any, error){
		"restore_session": ok(nil),
	})
	if terr := f.mustFail(t, "anon", "reopen_session", `{"sessionId":"old"}`); terr.Message != "Worktree is no longer active (worktreeId: wt-old)." {
		t.Fatalf("archived worktree: %s", terr.Message)
	}
	v := f.mustRun(t, "anon", "reopen_session", `{"sessionId":"closed"}`)
	if !reflect.DeepEqual(v, map[string]any{"sessionId": "closed", "action": "reopen", "ok": true}) {
		t.Fatalf("got %v", v)
	}
	got := rec.last("restore_session")
	if got["sessionId"] != "closed" || got["worktreeId"] != "wt-1" || !strings.HasSuffix(got["worktreePath"].(string), "/wt-1") {
		t.Fatalf("restore payload %v", got)
	}
}

func TestMoveSessionGuards(t *testing.T) {
	f := newFixture(t)
	f.addSession(t, "s1", "wt-1", nil)
	f.addSession(t, "s-queued", "wt-1", func(m *model.SessionMetadata) { m.QueuedMessages = []model.Value{model.Value(`{}`)} })
	for a, want := range map[string]string{
		`{"sessionId":"s1","targetWorktreeId":"wt-1"}`:       "Session already belongs to the target worktree",
		`{"sessionId":"s1","targetWorktreeId":"wt-old"}`:     "Worktree is no longer active (worktreeId: wt-old).",
		`{"sessionId":"s1","targetWorktreeId":"nope"}`:       "Unknown worktreeId: nope",
		`{"sessionId":"s-queued","targetWorktreeId":"wt-2"}`: "Cannot move a session while it has queued messages",
	} {
		if terr := f.mustFail(t, "anon", "move_session", a); terr.Message != want {
			t.Errorf("%s: %s", a, terr.Message)
		}
	}
	if !sessionMoveDeferred(true) || sessionMoveDeferred(false) {
		t.Error("a running session move is deferred")
	}
}

func TestUsageSnapshotsReportErrorsPerBackend(t *testing.T) {
	f := newFixture(t)
	fakeDispatch(t, map[string]func(map[string]any) (any, error){"get_claude_usage": ok(map[string]any{"pct": 10})})
	v := f.mustRun(t, "anon", "get_usage", `{"backend":" ALL "}`)
	if path(v, "claude", "pct") != json.Number("10") || path(v, "codex") != nil || path(v, "errors", "codex") != "Unknown command: get_codex_usage" {
		t.Errorf("usage %v", v)
	}
	if terr := f.mustFail(t, "anon", "get_usage", `{"backend":"cursor"}`); terr.Message != "backend must be one of claude, codex, grok, opencode, all (got 'cursor')" {
		t.Error(terr.Message)
	}
}

func TestSubagentLimitToolsReadAndSavePerBackend(t *testing.T) {
	f := newFixture(t)
	v := f.mustRun(t, "anon", "get_subagent_limits", `{}`)
	if path(v, "codex") != json.Number("3") || path(v, "claude") != nil || path(v, "copilot") != nil {
		t.Fatalf("defaults %v", v)
	}
	f.mustRun(t, "anon", "set_subagent_limit", `{"backend":"codex","maxSubagents":128}`)
	f.mustRun(t, "anon", "set_subagent_limit", `{"backend":" Claude ","maxSubagents":40}`)
	v = f.mustRun(t, "anon", "set_subagent_limit", `{"backend":"copilot","maxSubagents":256}`)
	if path(v, "codex") != json.Number("128") || path(v, "claude") != json.Number("40") || path(v, "copilot") != json.Number("256") {
		t.Fatalf("set %v", v)
	}
	v = f.mustRun(t, "anon", "set_subagent_limit", `{"backend":"claude","maxSubagents":null}`)
	if path(v, "claude") != nil {
		t.Fatalf("reset %v", v)
	}
	if prefs, err := preferences.Load(f.rt); err != nil || prefs.CodexMaxAgentThreads != 128 || prefs.ClaudeMaxConcurrentSubagents != nil || *prefs.CopilotMaxConcurrentSubagents != 256 {
		t.Fatalf("saved %+v, %v", prefs, err)
	}
	for args, want := range map[string]string{
		`{"backend":"codex","maxSubagents":null}`:  "maxSubagents for codex cannot be null",
		`{"backend":"codex"}`:                      "maxSubagents for codex must be a whole number from 1 to 4294967295",
		`{"backend":"claude","maxSubagents":0}`:    "maxSubagents for claude must be a whole number from 1 to 4294967295",
		`{"backend":"claude","maxSubagents":2.5}`:  "maxSubagents for claude must be a whole number from 1 to 4294967295",
		`{"backend":"copilot","maxSubagents":257}`: "maxSubagents for copilot must be a whole number from 1 to 256",
		`{"backend":"opencode","maxSubagents":4}`:  "backend must be one of claude, codex, copilot (got 'opencode')",
	} {
		if terr := f.mustFail(t, "anon", "set_subagent_limit", args); terr.Message != want {
			t.Errorf("%s: %s", args, terr.Message)
		}
	}
}

func TestCancelIdleSessionReportsNotCancelled(t *testing.T) {
	f := newFixture(t)
	f.addSession(t, "idle", "wt-1", nil)
	fakeDispatch(t, map[string]func(map[string]any) (any, error){"cancel_chat_message": ok(false)})
	v := f.mustRun(t, "anon", "cancel_session_run", `{"sessionId":"idle"}`)
	if !reflect.DeepEqual(v, map[string]any{"sessionId": "idle", "worktreeId": "wt-1", "cancelled": false}) {
		t.Fatalf("got %v", v)
	}
}

func TestClaudePermissionPromptNeedsALiveRun(t *testing.T) {
	f := newFixture(t)
	build := "build"
	f.addSession(t, "running", "wt-1", func(m *model.SessionMetadata) {
		m.Runs = []model.RunEntry{{RunID: "r1", Status: model.RunRunning, ExecutionMode: &build}}
	})
	f.addSession(t, "done", "wt-1", func(m *model.SessionMetadata) {
		m.Runs = []model.RunEntry{{RunID: "r1", Status: model.RunCompleted, ExecutionMode: &build}}
	})
	a := `{"tool_name":"WebFetch","input":{"url":"u"}}`
	if v := f.mustRun(t, "running", ClaudePermissionPromptTool, a); path(v, "behavior") != "allow" || path(v, "updatedInput", "url") != "u" {
		t.Errorf("live run: %v", v)
	}
	for _, source := range []string{"done", "anon", "nope"} {
		if v := f.mustRun(t, source, ClaudePermissionPromptTool, a); path(v, "behavior") != "deny" {
			t.Errorf("%s: %v", source, v)
		}
	}
	if v := f.mustRun(t, "running", ClaudePermissionPromptTool, `{"tool_name":"ExitPlanMode"}`); path(v, "behavior") != "deny" {
		t.Errorf("blocking tool: %v", v)
	}
}

// --- ship loop, run environments, context, secrets ---

func TestWorktreeDiffIsBounded(t *testing.T) {
	f := newFixture(t)
	rec := fakeDispatch(t, map[string]func(map[string]any) (any, error){"get_worktree_diff": ok(""), "get_worktree_changes": ok(nil)})
	for in, want := range map[string]string{``: "60000", `,"maxBytes":0`: "1", `,"maxBytes":99999999`: "200000", `,"maxBytes":1234`: "1234"} {
		f.mustRun(t, "anon", "get_worktree_diff", `{"worktreeId":"wt-1"`+in+`}`)
		if got := rec.last("get_worktree_diff"); got["maxBytes"] != json.Number(want) || got["diffType"] != "uncommitted" || got["path"] != nil {
			t.Errorf("%s -> %v", in, got)
		}
	}
	f.mustRun(t, "anon", "get_worktree_changes", `{"worktreeId":"wt-1","maxFiles":100000}`)
	if got := rec.last("get_worktree_changes"); got["maxFiles"] != json.Number("500") {
		t.Errorf("maxFiles %v", got)
	}
}

func TestRequestCodeRabbitReviewKeepsThePRLinkValid(t *testing.T) {
	f := newFixture(t)
	linked := uint32(7)
	data, err := projects.LoadProjectsData(f.rt)
	if err != nil {
		t.Fatal(err)
	}
	data.FindWorktree("wt-2").PRNumber = &linked
	if err := projects.SaveProjectsData(f.rt, data); err != nil {
		t.Fatal(err)
	}
	rec := fakeDispatch(t, map[string]func(map[string]any) (any, error){"trigger_coderabbit_pr_review": ok(nil)})
	for _, tc := range []struct {
		args, prNumber string
		worktreeID     any // nil: the command must not link the PR
	}{
		{`{"worktreeId":"wt-1","prNumber":12}`, "12", "wt-1"},
		{`{"worktreeId":"wt-2"}`, "7", "wt-2"},
		{`{"worktreeId":"wt-2","prNumber":7}`, "7", "wt-2"},
		{`{"worktreeId":"wt-2","prNumber":8}`, "8", nil},
		{`{"worktreeId":"wt-base","prNumber":9}`, "9", nil},
	} {
		f.mustRun(t, "anon", "request_coderabbit_review", tc.args)
		got := rec.last("trigger_coderabbit_pr_review")
		if got["prNumber"] != json.Number(tc.prNumber) || got["worktreeId"] != tc.worktreeID || got["worktreePath"] == nil {
			t.Errorf("%s -> %v", tc.args, got)
		}
	}
	ran := len(rec.commands())
	for _, a := range []string{`{"worktreeId":"wt-1"}`, `{"worktreeId":"wt-base"}`, `{"worktreeId":"wt-2","prNumber":0}`} {
		if terr := f.mustFail(t, "anon", "request_coderabbit_review", a); terr.Code != codeInvalidParams {
			t.Errorf("%s: %+v", a, terr)
		}
	}
	if len(rec.commands()) != ran {
		t.Errorf("commands ran for invalid calls: %v", rec.commands())
	}
}

func TestCreatePullRequestSavesThePR(t *testing.T) {
	f := newFixture(t)
	rec := fakeDispatch(t, map[string]func(map[string]any) (any, error){
		"create_pr_with_ai_content": ok(map[string]any{"pr_number": 12, "pr_url": "https://x/pull/12"}),
		"save_worktree_pr":          ok(nil),
		"create_commit_with_ai":     ok(nil),
	})
	f.mustRun(t, "anon", "create_pull_request", `{"worktreeId":"wt-1","custom_prompt":" p ","reasoningEffort":"high"}`)
	if got := rec.last("create_pr_with_ai_content"); got["customPrompt"] != "p" || got["reasoningEffort"] != "high" || got["sessionId"] != nil {
		t.Errorf("payload %v", got)
	}
	if got := rec.last("save_worktree_pr"); got["prNumber"] != json.Number("12") || got["prUrl"] != "https://x/pull/12" || got["worktreeId"] != "wt-1" {
		t.Errorf("save %v", got)
	}
	f.mustRun(t, "anon", "create_commit", `{"worktreeId":"wt-1","push":true,"pr_number":4,"specificFiles":["a",1,"b"]}`)
	if got := rec.last("create_commit_with_ai"); got["push"] != true || got["prNumber"] != json.Number("4") || !reflect.DeepEqual(got["specificFiles"], []any{"a", "b"}) {
		t.Errorf("commit %v", got)
	}
}

func TestStartRunEnvironmentRunsOnlyConfiguredCommands(t *testing.T) {
	f := newFixture(t)
	var envs []any
	rec := fakeDispatch(t, map[string]func(map[string]any) (any, error){
		"get_run_environments": func(map[string]any) (any, error) { return map[string]any{"environments": envs}, nil },
		"get_run_scripts":      ok([]any{"bun dev", "bun test"}),
		"start_terminal": func(a map[string]any) (any, error) {
			envs = append(envs, map[string]any{"terminalId": a["terminalId"], "command": a["command"], "running": true})
			return nil, nil
		},
	})
	if terr := f.mustFail(t, "anon", "start_run_environment", `{"worktreeId":"wt-1","command":"rm -rf /"}`); terr.Code != codeInvalidParams || terr.Message != "Run command is not configured in jean.json: rm -rf /" {
		t.Fatalf("unconfigured: %+v", terr)
	}
	if rec.last("start_terminal") != nil {
		t.Fatal("an unconfigured command must not start")
	}
	var events []string
	f.rt.Subscribe(func(e string, p json.RawMessage) { events = append(events, e) })
	v := f.mustRun(t, "anon", "start_run_environment", `{"worktreeId":"wt-1"}`)
	if path(v, "started") != true || path(v, "environment", "command") != "bun dev" {
		t.Fatalf("start %v", v)
	}
	if got := rec.last("start_terminal"); !strings.HasPrefix(got["terminalId"].(string), "run-") || got["cols"] != json.Number("80") {
		t.Errorf("terminal %v", got)
	}
	if !reflect.DeepEqual(events, []string{"run-environment:started"}) {
		t.Errorf("events %v", events)
	}
	v = f.mustRun(t, "anon", "start_run_environment", `{"worktreeId":"wt-1","command":"bun dev"}`)
	if path(v, "reused") != true {
		t.Fatalf("a running environment is reused: %v", v)
	}
}

func TestCurrentContext(t *testing.T) {
	f := newFixture(t)
	f.addSession(t, "s1", "wt-1", nil)
	v := f.mustRun(t, "s1", "get_current_context", `{}`)
	if path(v, "projectId") != "proj-1" || path(v, "projectName") != "acme" || path(v, "worktreeId") != "wt-1" {
		t.Fatalf("context %v", v)
	}
	terr := f.mustFail(t, "manual-dev", "get_current_context", `{}`)
	for _, part := range []string{"manual-dev", "Jean-spawned chat sessions", "list_projects -> list_worktrees", "get_session_status(sessionId)"} {
		if !strings.Contains(terr.Message, part) {
			t.Errorf("message misses %q: %s", part, terr.Message)
		}
	}
}

func TestSecretToolsAreScopedToTheCallingSession(t *testing.T) {
	f := newFixture(t)
	f.addSession(t, "s-acme", "wt-1", nil)
	f.addSession(t, "s-acme-2", "wt-2", nil)
	f.addSession(t, "s-zeta", "wt-p2", nil)
	if _, err := secrets.SaveSecretRequest(f.rt, "s-acme", "tool-1", "API_KEY", "hunter2", secrets.RetentionDay); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"get_secret", "list_secrets", "request_secret"} {
		if terr := f.mustFail(t, "anon", name, `{"label":"API_KEY","reason":"r"}`); terr.Message != name+" works only in a Jean chat session." {
			t.Errorf("%s anon: %s", name, terr.Message)
		}
	}
	v := f.mustRun(t, "s-acme-2", "get_secret", `{"label":"API_KEY"}`)
	if path(v, "retention") != "day" || !strings.HasPrefix(path(v, "path").(string), f.rt.DataDir) {
		t.Errorf("same project: %v", v)
	}
	if strings.Contains(mustJSON(v), "hunter2") {
		t.Fatal("get_secret must never return the value")
	}
	if terr := f.mustFail(t, "s-zeta", "get_secret", `{"label":"API_KEY"}`); terr.Code != codeInvalidParams {
		t.Errorf("other project must not see the secret: %+v", terr)
	}
	if v := f.mustRun(t, "s-zeta", "list_secrets", `{}`); path(v, "count") != json.Number("0") {
		t.Errorf("other project lists: %v", v)
	}
	v = f.mustRun(t, "s-acme", "list_secrets", `{}`)
	if path(v, "count") != json.Number("1") || strings.Contains(mustJSON(v), "hunter2") || strings.Contains(mustJSON(v), "path") {
		t.Errorf("list %v", v)
	}
	if terr := f.mustFail(t, "s-acme", "request_secret", `{"label":"`+strings.Repeat("é", 81)+`","reason":"r"}`); terr.Message != "label must be at most 80 characters" {
		t.Errorf("label limit: %s", terr.Message)
	}
	if v := f.mustRun(t, "s-acme", "request_secret", `{"label":"`+strings.Repeat("é", 80)+`","reason":"r"}`); path(v, "status") != "shown" {
		t.Errorf("request %v", v)
	}
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestDepthAndRateLimitsGuardMutatingTools(t *testing.T) {
	f := newFixture(t)
	fakeDispatch(t, map[string]func(map[string]any) (any, error){"get_worktree": ok(map[string]any{"id": "wt-1"})})
	call := func(name, a string, depth uint32) *toolError {
		_, terr := callTool(t.Context(), f.rt, name, json.RawMessage(a), "sess-x", depth)
		return terr
	}
	if terr := call("delete_session", `{"sessionId":"s"}`, 4); terr == nil || terr.Message != "Jean MCP recursion depth 4 exceeds limit 3" {
		t.Fatalf("depth: %v", terr)
	}
	if terr := call("get_worktree", `{"worktreeId":"wt-1"}`, 9); terr != nil {
		t.Fatalf("read-only tools have no depth limit: %v", terr)
	}
	for i := 0; i < 20; i++ {
		call("cancel_session_run", `{"sessionId":"nope"}`, 0)
	}
	if terr := call("cancel_session_run", `{"sessionId":"nope"}`, 0); terr == nil || terr.Message != "Jean MCP rate limit exceeded (20 calls/min for source sess-x, tool cancel_session_run)" {
		t.Fatalf("rate: %v", terr)
	}
}

func TestSessionHistoryLeavesOutToolDataByDefault(t *testing.T) {
	f := newFixture(t)
	f.addSession(t, "sess-1", "wt-1", nil)
	session := map[string]any{
		"id": "sess-1", "loaded_run_start_index": 3, "total_runs": 5, "pinned_tables": []any{"big"},
		"messages": []any{
			map[string]any{"id": "u", "role": "user", "content": "Fix it", "tool_calls": []any{}, "cancelled": false},
			map[string]any{"id": "a", "role": "assistant", "content": "Done", "content_blocks": []any{"big"}, "tool_calls": []any{
				map[string]any{"name": "Bash", "input": "secret-in", "output": "secret-out"},
				map[string]any{"name": "Bash", "input": "x"},
				map[string]any{"name": "Read", "input": "x", "parent_tool_use_id": "agent"},
				map[string]any{"name": "AskUserQuestion", "input": map[string]any{"q": "Which?"}, "output": "x"},
			}},
		},
	}
	rec := fakeDispatch(t, map[string]func(map[string]any) (any, error){"get_session": ok(session)})
	got := f.mustRun(t, "anon", "read_session_messages", `{"sessionId":"sess-1"}`)
	want := map[string]any{
		"id": "sess-1", "loaded_run_start_index": json.Number("3"), "total_runs": json.Number("5"),
		"messages": []any{
			map[string]any{"id": "u", "role": "user", "content": "Fix it"},
			map[string]any{"id": "a", "role": "assistant", "content": "Done",
				"tool_counts":         map[string]any{"Bash": json.Number("2"), "AskUserQuestion": json.Number("1")},
				"plans_and_questions": []any{map[string]any{"name": "AskUserQuestion", "input": map[string]any{"q": "Which?"}}}},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("compact = %v", got)
	}
	if limit := rec.last("get_session")["limit"]; limit != json.Number("10") {
		t.Errorf("compact limit = %v", limit)
	}
	full := f.mustRun(t, "anon", "read_session_messages", `{"sessionId":"sess-1","detail":"full"}`)
	if path(full, "pinned_tables") == nil || rec.last("get_session")["limit"] != json.Number("50") {
		t.Errorf("full = %v", full)
	}
	f.mustFail(t, "anon", "read_session_messages", `{"sessionId":"sess-1","detail":"all"}`)
}

func TestSessionHistoryPagesAndSearch(t *testing.T) {
	f := newFixture(t)
	f.addSession(t, "sess-1", "wt-1", nil)
	fakeDispatch(t, map[string]func(map[string]any) (any, error){
		"get_session":                 ok(map[string]any{"loaded_run_start_index": 3}),
		"load_older_session_messages": func(a map[string]any) (any, error) { return a, nil },
		"search_session_messages":     func(a map[string]any) (any, error) { return a, nil },
	})
	first := f.mustRun(t, "anon", "read_session_messages", `{"sessionId":"sess-1"}`).(map[string]any)
	before := first["loaded_run_start_index"].(json.Number).String()
	page := f.mustRun(t, "anon", "read_session_messages", `{"sessionId":"sess-1","detail":"full","beforeRunIndex":`+before+`,"limit":500}`).(map[string]any)
	if page["beforeRunIndex"] != json.Number("3") || page["limit"] != json.Number("200") {
		t.Fatal(page)
	}
	f.mustFail(t, "anon", "read_session_messages", `{"sessionId":"sess-1","beforeRunIndex":-1}`)
	f.mustFail(t, "anon", "read_session_messages", `{"sessionId":"missing","beforeRunIndex":3}`)
	f.mustFail(t, "anon", "search_session_messages", `{"query":"ab"}`)
	hit := f.mustRun(t, "anon", "search_session_messages", `{"query":"regression","limit":200}`).(map[string]any)
	if hit["limit"] != json.Number("100") || hit["query"] != "regression" {
		t.Fatal(hit)
	}
}
