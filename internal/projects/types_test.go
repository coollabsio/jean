package projects

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/core"
)

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	out, err := marshalJSON(v, "")
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func decode[T any](t *testing.T, raw string) T {
	t.Helper()
	var v T
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
	return v
}

// The fixture is written the way serde_json::to_string_pretty writes
// projects.json. Go must write it back byte for byte, so files stay identical
// whichever app saved them last.
func TestProjectsFileRoundTripsByteForByte(t *testing.T) {
	orig, err := os.ReadFile("testdata/projects.json")
	if err != nil {
		t.Fatal(err)
	}
	data, err := parseProjectsBytes(orig)
	if err != nil {
		t.Fatal(err)
	}
	out, err := marshalJSON(data, "  ")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(orig, out) {
		a, b := strings.Split(string(orig), "\n"), strings.Split(string(out), "\n")
		for i := range min(len(a), len(b)) {
			if a[i] != b[i] {
				t.Fatalf("line %d differs:\nwant %q\ngot  %q", i+1, a[i], b[i])
			}
		}
		t.Fatalf("got %d lines, want %d", len(b), len(a))
	}
}

func TestEmptyListsAreWrittenAsArraysNotNull(t *testing.T) {
	got := mustJSON(t, &ProjectsData{})
	if got != `{"projects":[],"worktrees":[]}` {
		t.Fatalf("got %s", got)
	}
	settings := mustJSON(t, ProjectAutoFixSettings{PlanningBackend: "claude", YoloBackend: "codex"})
	if !strings.Contains(settings, `"included_labels":[],"excluded_labels":[]`) {
		t.Fatalf("got %s", settings)
	}
}

func TestEnabledMCPServersKeepsEmptyListApartFromUnset(t *testing.T) {
	unset := decode[Project](t, `{"id":"p","name":"p","path":"","default_branch":"main","added_at":1}`)
	none := decode[Project](t, `{"id":"p","name":"p","path":"","default_branch":"main","added_at":1,"enabled_mcp_servers":[]}`)
	if strings.Contains(mustJSON(t, unset), "enabled_mcp_servers") {
		t.Error("unset enabled_mcp_servers must be omitted (inherit global)")
	}
	if !strings.Contains(mustJSON(t, none), `"enabled_mcp_servers":[]`) {
		t.Error("empty enabled_mcp_servers must be written (no servers enabled)")
	}
}

func TestProjectListItemFlattensProject(t *testing.T) {
	item := ProjectListItem{Project: Project{ID: "p", Name: "n", DefaultBranch: "main"}, WorktreeCount: 2, HasBaseSession: true}
	want := `{"id":"p","name":"n","path":"","default_branch":"main","added_at":0,"order":0,"is_folder":false,"worktree_count":2,"has_base_session":true}`
	if got := mustJSON(t, item); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

func TestWorktreeSentryIssueShortIDRoundTripsAndDefaults(t *testing.T) {
	saved := `{"id":"wt-1","project_id":"project-1","name":"jean-42-crash","path":"/tmp/jean/jean-42-crash","branch":"jean-42-crash","created_at":1,"order":0`
	old := decode[Worktree](t, saved+`}`)
	if old.SentryIssueShortID != nil || old.PlaneWorkItemIdentifier != nil {
		t.Fatal("old worktree should have no sentry/plane ids")
	}
	if old.SessionType != SessionWorktree || !strings.Contains(mustJSON(t, old), `"session_type":"worktree"`) {
		t.Fatal("missing session_type must default to worktree and be written")
	}
	w := decode[Worktree](t, saved+`,"sentry_issue_short_id":"JEAN-42"}`)
	if !strings.Contains(mustJSON(t, w), `"sentry_issue_short_id":"JEAN-42"`) {
		t.Fatal("sentry_issue_short_id lost")
	}
}

const legacyWorktree = `{"id":"wt","project_id":"p","name":"n","path":"/tmp","branch":"b","created_at":1,"setup_output":null,"setup_script":null,"order":0`

func TestLegacyLabelDeserializesAndNormalizesToLabels(t *testing.T) {
	w := decode[Worktree](t, legacyWorktree+`,"label":{"name":"Needs testing","color":"#eab308"}}`)
	if len(w.Labels) != 0 {
		t.Fatal("labels should start empty")
	}
	w.NormalizeLabels()
	if len(w.Labels) != 1 || w.Labels[0].Name != "Needs testing" || w.Label != nil {
		t.Fatalf("got %+v / %+v", w.Labels, w.Label)
	}
	if strings.Contains(mustJSON(t, w), `"label"`) {
		t.Fatal("legacy label must never be written")
	}
}

func TestLabelsWinOverLegacyLabel(t *testing.T) {
	w := decode[Worktree](t, legacyWorktree+`,"labels":[{"name":"Keep","color":"#22c55e"}],"label":{"name":"Legacy","color":"#eab308"}}`)
	w.NormalizeLabels()
	if len(w.Labels) != 1 || w.Labels[0].Name != "Keep" || w.Label != nil {
		t.Fatalf("got %+v / %+v", w.Labels, w.Label)
	}
}

func TestLabelPinnedDefaultsFalseAndSerializesWhenTrue(t *testing.T) {
	w := decode[Worktree](t, legacyWorktree+`,"labels":[{"name":"Default","color":"#eab308"},{"name":"Pinned","color":"#22c55e","pinned":true}]}`)
	if w.Labels[0].Pinned || !w.Labels[1].Pinned {
		t.Fatalf("got %+v", w.Labels)
	}
	if !strings.Contains(mustJSON(t, w), `"labels":[{"name":"Default","color":"#eab308"},{"name":"Pinned","color":"#22c55e","pinned":true}]`) {
		t.Fatal(mustJSON(t, w))
	}
}

func TestDedupeLabelsByNameIgnoresCaseAndKeepsFirst(t *testing.T) {
	got := DedupeLabelsByName([]LabelData{{Name: "Bug", Color: "1"}, {Name: "bug", Color: "2"}, {Name: "UI", Color: "3"}})
	if len(got) != 2 || got[0].Color != "1" || got[1].Name != "UI" {
		t.Fatalf("got %+v", got)
	}
}

func TestProjectAutoFixSettingsRoundTrip(t *testing.T) {
	s := ProjectAutoFixSettings{
		Enabled: true, IntervalMinutes: 15, IssueLimit: 3, MaxParallelWorktrees: 2,
		IncludedLabels: []string{"bug"}, ExcludedLabels: []string{"wontfix"},
		PlanningBackend: "claude", PlanningModel: core.Ptr("opus"), PlanningProvider: core.Ptr("OpenRouter"),
		AutoYoloEnabled: true, YoloBackend: "codex", YoloModel: core.Ptr("gpt-5.3-codex"),
		ActiveHoursEnabled: true, ActiveHoursStart: 20, ActiveHoursEnd: 8,
	}
	raw := mustJSON(t, s)
	if !strings.Contains(raw, `"interval_minutes":15`) || !strings.Contains(raw, `"planning_provider":"OpenRouter"`) || strings.Contains(raw, "yolo_provider") {
		t.Fatal(raw)
	}
	if got := decode[ProjectAutoFixSettings](t, raw); !reflect.DeepEqual(got, s) {
		t.Fatalf("got %+v", got)
	}
}

func TestProjectAutoFixSettingsDefaultToPlanOnly(t *testing.T) {
	s := decode[ProjectAutoFixSettings](t, `{"enabled":true,"interval_minutes":15,"issue_limit":3,"max_parallel_worktrees":2,"planning_backend":"claude","yolo_backend":"codex"}`)
	if s.AutoYoloEnabled || len(s.IncludedLabels) != 0 || len(s.ExcludedLabels) != 0 {
		t.Fatalf("got %+v", s)
	}
}

func TestConflictEventsSerializeAutoFixOrigin(t *testing.T) {
	origin := OriginAutoFix
	path := mustJSON(t, WorktreePathExistsEvent{ID: "pending", ProjectID: "project", Path: "/tmp/existing", SuggestedName: "issue-1-abcd", Origin: &origin})
	want := `{"id":"pending","project_id":"project","path":"/tmp/existing","suggested_name":"issue-1-abcd","issue_context":null,"pr_context":null,"security_context":null,"advisory_context":null,"origin":"auto_fix"}`
	if path != want {
		t.Fatalf("got  %s\nwant %s", path, want)
	}
	branch := mustJSON(t, WorktreeBranchExistsEvent{Origin: &origin})
	if !strings.HasSuffix(branch, `"origin":"auto_fix"}`) {
		t.Fatal(branch)
	}
}

func TestCreatingEventUsesCamelCaseAndWritesNulls(t *testing.T) {
	got := mustJSON(t, WorktreeCreatingEvent{ID: "w", ProjectID: "p", Name: "n", Path: "/x", Branch: "b", PRNumber: core.Ptr(uint64(9))})
	want := `{"id":"w","projectId":"p","name":"n","path":"/x","branch":"b","prNumber":9,"issueNumber":null,"securityAlertNumber":null,"advisoryGhsaId":null,"origin":null,"autoOpenInJean":false}`
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

func TestSessionTypeRejectsUnknownVariant(t *testing.T) {
	var w Worktree
	if err := json.Unmarshal([]byte(`{"session_type":"remote"}`), &w); err == nil {
		t.Fatal("want error for unknown session_type")
	}
}

func TestJeanConfigKeepsRunScriptForm(t *testing.T) {
	for _, raw := range []string{
		`{"scripts":{"setup":"bun i","teardown":null,"run":"bun dev"}}`,
		`{"scripts":{"setup":null,"teardown":null,"run":["bun dev","bun api"]},"ports":[{"port":3000,"label":"web"}],"provider":{"git":"gitlab","host":"git.example.com"}}`,
	} {
		cfg := decode[JeanConfig](t, raw)
		if got := mustJSON(t, cfg); got != raw {
			t.Errorf("got  %s\nwant %s", got, raw)
		}
	}
	empty := decode[JeanConfig](t, `{}`)
	if got := mustJSON(t, empty); got != `{"scripts":{"setup":null,"teardown":null,"run":null}}` {
		t.Errorf("got %s", got)
	}
	multi := decode[JeanConfig](t, `{"scripts":{"run":["a","b"]}}`)
	if s := multi.Scripts.Run.Scripts(); len(s) != 2 || s[1] != "b" {
		t.Errorf("got %v", s)
	}
}

func TestGitProviderFallsBackToGitHub(t *testing.T) {
	for raw, want := range map[string]GitProvider{`"GitLab"`: ProviderGitLab, `"bitbucket"`: ProviderGitHub, `""`: ProviderGitHub} {
		if got := decode[GitProvider](t, raw); got != want {
			t.Errorf("%s: got %s", raw, got)
		}
	}
}

func TestProjectServerSSHCommand(t *testing.T) {
	s := ProjectServer{Host: "h", User: core.Ptr(" root "), Port: core.Ptr(uint16(2222)), IdentityFile: core.Ptr("/k"), ForwardAgent: true}
	if got := s.SSHCommand(); got != "ssh -o BatchMode=yes -A -o IdentitiesOnly=yes -i '/k' -p 2222 root@h" {
		t.Fatal(got)
	}
	if got := (ProjectServer{Host: "h", User: core.Ptr(" "), Port: core.Ptr(uint16(22))}).SSHCommand(); got != "ssh -o BatchMode=yes h" {
		t.Fatal(got)
	}
}

func TestSentryLinksPreferStoredListAndMirrorFirst(t *testing.T) {
	p := Project{SentryOrganizationSlug: core.Ptr("legacy"), SentryProjectSlug: core.Ptr("one")}
	if got := p.EffectiveSentryLinks(); len(got) != 1 || got[0].OrganizationSlug != "legacy" {
		t.Fatalf("got %+v", got)
	}
	p.SentryBaseURL = core.Ptr("https://de.sentry.io")
	p.SetSentryProjectLinks([]SentryProjectLink{{" acme ", "api"}, {"acme", "api"}, {"", "x"}, {"acme", "web"}})
	if len(p.SentryProjects) != 2 || *p.SentryOrganizationSlug != "acme" || *p.SentryProjectSlug != "api" || p.SentryBaseURL != nil {
		t.Fatalf("got %+v", p)
	}
	p.SetSentryProjectLinks(nil)
	if p.SentryOrganizationSlug != nil || p.SentryProjectSlug != nil {
		t.Fatal("clearing links must clear the legacy pair")
	}
}

func TestEnsureBaseSessionsAddsMissingAndUnarchives(t *testing.T) {
	archived := uint64(10)
	data := ProjectsData{
		Projects:  []Project{{ID: "a", Path: "/a", DefaultBranch: "main"}, {ID: "b", Path: "/b"}, {ID: "gone", Path: "/gone"}, {ID: "f", IsFolder: true}},
		Worktrees: []Worktree{{ID: "old", ProjectID: "b", SessionType: SessionBase, ArchivedAt: &archived}},
	}
	n := 0
	added := data.EnsureBaseSessions(func(p string) bool { return p != "/gone" }, func() string { n++; return "new" }, 7)
	if len(added) != 1 || added[0] != (AddedBase{"a", "new"}) {
		t.Fatalf("added %+v", added)
	}
	base := data.FindBaseSession("a")
	if base == nil || base.Name != "main" || base.Path != "/a" || base.CreatedAt != 7 {
		t.Fatalf("base %+v", base)
	}
	if data.FindWorktree("old").ArchivedAt != nil {
		t.Fatal("archived base must be unarchived")
	}
}

func TestFolderDepthRules(t *testing.T) {
	data := ProjectsData{Projects: []Project{
		{ID: "f1", IsFolder: true, Name: "Work", Order: 0},
		{ID: "f2", IsFolder: true, ParentID: core.Ptr("f1"), Order: 4},
		{ID: "f3", IsFolder: true, ParentID: core.Ptr("f2")},
		{ID: "p", ParentID: core.Ptr("f3")},
		{ID: "root", Order: 2},
	}}
	if data.NestingLevel("p") != 3 || data.MaxSubtreeDepth("f1") != 3 {
		t.Fatal("depth")
	}
	if !data.IsDescendantOf("p", "f1") || data.IsDescendantOf("f1", "p") {
		t.Fatal("descendant")
	}
	if data.WouldExceedMaxDepth("root", "f3") || !data.WouldExceedMaxDepth("f2", "f3") {
		t.Fatal("max depth")
	}
	if data.NextOrder("") != 3 || data.NextOrder("f1") != 5 || data.NextOrder("p") != 0 {
		t.Fatal("next order")
	}
	if !data.FolderNameExists("WORK", "", "") || data.FolderNameExists("work", "", "f1") || data.FolderIsEmpty("f1") || !data.FolderIsEmpty("p") {
		t.Fatal("folder names")
	}
}
