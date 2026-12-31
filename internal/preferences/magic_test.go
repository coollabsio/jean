package preferences

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/coollabsio/jean/internal/core"
)

func prefsWith(edit func(*AppPreferences)) *AppPreferences {
	p := Default()
	edit(&p)
	return &p
}

func TestMergeMagicPromptPrecedence(t *testing.T) {
	global := prefsWith(func(p *AppPreferences) { p.MagicPrompts.PRContent = core.Ptr("global") })
	jean := &JeanMagic{Prompts: map[string]string{"pr_content": "jean"}}
	project := &MagicOverrides{Prompts: map[string]string{"pr_content": "project"}}

	for _, tc := range []struct {
		name       string
		prefs      *AppPreferences
		jean       *JeanMagic
		project    *MagicOverrides
		want       *string
		wantSource string
	}{
		{"default", nil, nil, nil, nil, ""},
		{"global", global, nil, nil, core.Ptr("global"), ""},
		{"jean over global", global, jean, nil, core.Ptr("jean"), MagicSourceJeanJSON},
		{"project over jean", global, jean, project, core.Ptr("project"), MagicSourceProject},
		{"empty project value inherits", global, jean, &MagicOverrides{Prompts: map[string]string{"pr_content": "  "}}, core.Ptr("jean"), MagicSourceJeanJSON},
		{"empty jean value inherits", global, &JeanMagic{Prompts: map[string]string{"pr_content": ""}}, nil, core.Ptr("global"), ""},
		{"unknown key ignored", global, &JeanMagic{Prompts: map[string]string{"nope": "x"}}, nil, core.Ptr("global"), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := MergeMagic(tc.prefs, tc.jean, tc.project)
			if !reflect.DeepEqual(e.MagicPrompts.PRContent, tc.want) {
				t.Fatalf("pr_content = %v, want %v", deref(e.MagicPrompts.PRContent), deref(tc.want))
			}
			if got := e.Sources[MagicGroupPrompts]["pr_content"]; got != tc.wantSource {
				t.Fatalf("source = %q, want %q", got, tc.wantSource)
			}
			if _, ok := e.Sources[MagicGroupPrompts]["nope"]; ok {
				t.Fatal("unknown key got a source")
			}
		})
	}
}

func deref(s *string) string {
	if s == nil {
		return "<nil>"
	}
	return *s
}

func TestMergeMagicDoesNotChangeGlobalPrefs(t *testing.T) {
	global := prefsWith(func(p *AppPreferences) { p.MagicPrompts.PRContent = core.Ptr("global") })
	MergeMagic(global, nil, &MagicOverrides{Prompts: map[string]string{"pr_content": "project"}, Models: map[string]string{"pr_content_model": "opus"}})
	if *global.MagicPrompts.PRContent != "global" || global.MagicPromptModels.PRContentModel != "sonnet" {
		t.Fatal("MergeMagic changed its input")
	}
}

func TestMergeMagicSettingsComeFromProjectOnly(t *testing.T) {
	// jean.json is untrusted: a `models` / `modes` block and command
	// backend/mode fields are dropped when it is decoded.
	var jean JeanMagic
	if err := json.Unmarshal([]byte(`{
		"prompts": {"session_naming": "name it"},
		"models": {"pr_content_model": "evil"},
		"backends": {"pr_content_backend": "codex"},
		"modes": {"investigate_issue_mode": "yolo"},
		"commands": [{"id": "c", "name": "C", "prompt": "p", "target": "new_session", "mode": "yolo", "backend": "codex", "model": "m"}]
	}`), &jean); err != nil {
		t.Fatal(err)
	}
	e := MergeMagic(nil, &jean, nil)
	def := Default()
	if e.MagicPromptModels != def.MagicPromptModels || e.MagicPromptModes != def.MagicPromptModes ||
		!reflect.DeepEqual(e.MagicPromptBackends, def.MagicPromptBackends) {
		t.Fatal("jean.json changed a non-prompt setting")
	}
	if deref(e.MagicPrompts.SessionNaming) != "name it" {
		t.Fatal("jean.json prompt not applied")
	}
	cmd := e.CustomMagicCommands[0]
	if deref(cmd.Mode) != "plan" || cmd.Backend != nil || cmd.Model != nil || cmd.ReasoningEffort != nil || cmd.Source != MagicSourceJeanJSON {
		t.Fatalf("jean command not forced to plan with defaults: %+v", cmd)
	}

	project := &MagicOverrides{
		Models:    map[string]string{"pr_content_model": "opus"},
		Backends:  map[string]string{"pr_content_backend": "codex"},
		Providers: map[string]string{"pr_content_provider": "work"},
		Efforts:   map[string]string{"pr_content_effort": "high"},
		Modes:     map[string]string{"investigate_issue_mode": "build"},
		Options:   map[string]string{"investigate_issue_open_pr": "on"},
	}
	e = MergeMagic(nil, nil, project)
	if e.MagicPromptModels.PRContentModel != "opus" || deref(e.MagicPromptBackends.PRContentBackend) != "codex" ||
		deref(e.MagicPromptProviders.PRContentProvider) != "work" || deref(e.MagicPromptEfforts.PRContentEffort) != "high" ||
		e.MagicPromptModes.InvestigateIssueMode != "build" || e.MagicPromptOptions.InvestigateIssueOpenPR != "on" {
		t.Fatalf("project settings not applied: %+v", e)
	}
	want := map[string]map[string]string{
		MagicGroupModels:    {"pr_content_model": MagicSourceProject},
		MagicGroupBackends:  {"pr_content_backend": MagicSourceProject},
		MagicGroupProviders: {"pr_content_provider": MagicSourceProject},
		MagicGroupEfforts:   {"pr_content_effort": MagicSourceProject},
		MagicGroupModes:     {"investigate_issue_mode": MagicSourceProject},
		MagicGroupOptions:   {"investigate_issue_open_pr": MagicSourceProject},
	}
	if !reflect.DeepEqual(e.Sources, want) {
		t.Fatalf("sources %v", e.Sources)
	}
}

func TestMergeMagicReviewConfigs(t *testing.T) {
	global := prefsWith(func(p *AppPreferences) {
		p.MagicCodeReviewConfigs = []MagicCodeReviewConfig{{Backend: "claude", Model: "opus", FixMode: "plan"}}
	})
	if e := MergeMagic(global, nil, &MagicOverrides{}); len(e.MagicCodeReviewConfigs) != 1 || e.Sources[MagicGroupReviewConfigs] != nil {
		t.Fatal("absent project runners must inherit the global ones")
	}
	e := MergeMagic(global, nil, &MagicOverrides{ReviewConfigs: []MagicCodeReviewConfig{}})
	if e.MagicCodeReviewConfigs == nil || len(e.MagicCodeReviewConfigs) != 0 || e.Sources[MagicGroupReviewConfigs]["*"] != MagicSourceProject {
		t.Fatal("an empty project runner list must override the global one")
	}
}

func TestMergeMagicCommands(t *testing.T) {
	cmd := func(id, name string) MagicCommand {
		return MagicCommand{ID: id, Name: name, Prompt: "p", Target: MagicTargetNewSession}
	}
	global := prefsWith(func(p *AppPreferences) {
		p.CustomMagicCommands = []MagicCommand{cmd("g", "global g"), cmd("shared", "global shared")}
	})
	jean := &JeanMagic{Commands: []JeanMagicCommand{
		{ID: "j", Name: "jean j", Prompt: "p", Target: MagicTargetCurrentSession},
		{ID: "shared", Name: "jean shared", Prompt: "p", Target: MagicTargetNewSession},
		{ID: "local", Name: "jean local", Prompt: "p", Target: MagicTargetNewSession},
		{ID: "bad", Name: "bad", Prompt: "p", Target: "elsewhere"},
	}}
	yolo := "yolo"
	local := cmd("local", "project local")
	local.Mode = &yolo
	project := &MagicOverrides{Commands: []MagicCommand{local}}

	e := MergeMagic(global, jean, project)
	var got []string
	for _, c := range e.CustomMagicCommands {
		got = append(got, c.ID+"="+c.Name+"@"+c.Source)
	}
	want := []string{"local=project local@project", "j=jean j@jean_json", "shared=jean shared@jean_json", "g=global g@global"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v\nwant %v", got, want)
	}
	if deref(e.CustomMagicCommands[0].Mode) != "yolo" {
		t.Fatal("a project copy of a jean command keeps its own mode")
	}
	if e := MergeMagic(nil, nil, nil); e.CustomMagicCommands == nil || e.Sources == nil || e.MagicCodeReviewConfigs == nil {
		t.Fatal("empty lists and maps must encode as [] and {}, not null")
	}
}

func TestMagicKeyValid(t *testing.T) {
	for _, tc := range []struct {
		group, key string
		want       bool
	}{
		{"prompts", "pr_content", true},
		{"prompts", "pr_content_model", false},
		{"models", "pr_content_model", true},
		{"backends", "session_naming_backend", true},
		{"providers", "review_comments_provider", true},
		{"efforts", "commit_message_effort", true},
		{"modes", "final_review_mode", true},
		{"modes", "", false},
		{"review_configs", "*", false},
		{"nope", "pr_content", false},
	} {
		if got := MagicKeyValid(tc.group, tc.key); got != tc.want {
			t.Errorf("MagicKeyValid(%q, %q) = %t", tc.group, tc.key, got)
		}
	}
}

func TestValidateMagicCommand(t *testing.T) {
	valid := MagicCommand{ID: "a", Name: "A", Prompt: "p", Target: MagicTargetCurrentSession, Mode: core.Ptr("build")}
	if err := ValidateMagicCommand(valid); err != nil {
		t.Fatal(err)
	}
	for name, edit := range map[string]func(*MagicCommand){
		"Magic command id is required":        func(c *MagicCommand) { c.ID = " " },
		"Magic command name is required":      func(c *MagicCommand) { c.Name = "" },
		"Magic command prompt is required":    func(c *MagicCommand) { c.Prompt = "\n" },
		`Invalid magic command target: ""`:    func(c *MagicCommand) { c.Target = "" },
		`Invalid magic command mode: "turbo"`: func(c *MagicCommand) { c.Mode = core.Ptr("turbo") },
	} {
		c := valid
		edit(&c)
		if err := ValidateMagicCommand(c); err == nil || err.Error() != name {
			t.Errorf("got %v, want %q", err, name)
		}
	}
}

func TestReadDropsInvalidCustomMagicCommands(t *testing.T) {
	rt := newRuntime(t)
	if err := os.MkdirAll(rt.DataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"custom_magic_commands":[{"id":"ok","name":"Ok","prompt":"p","target":"new_session"},{"id":"bad","name":"Bad","prompt":"p","target":"x"}]}`
	if err := os.WriteFile(filepath.Join(rt.DataDir, "preferences.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	p, err := Read(rt)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.CustomMagicCommands) != 1 || p.CustomMagicCommands[0].ID != "ok" {
		t.Fatalf("got %+v", p.CustomMagicCommands)
	}
}

func TestInvestigateIssueTemplate(t *testing.T) {
	custom := "Look at {issueRefs}"
	for _, tc := range []struct{ openPR, coderabbit, want string }{
		{"off", "off", custom},
		{"off", "on", custom}, // no pull request to review
		{"on", "off", custom + "\n\n" + DefaultInvestigateIssueOpenPRPrompt},
		{"on", "on", custom + "\n\n" + DefaultInvestigateIssueOpenPRPrompt + "\n\n" + DefaultInvestigateIssueCoderabbitPrompt},
	} {
		p := Default()
		p.MagicPrompts.InvestigateIssue = &custom
		p.MagicPromptOptions = MagicPromptOptions{InvestigateIssueOpenPR: tc.openPR, InvestigateIssueCoderabbitReview: tc.coderabbit}
		if got := p.InvestigateIssueTemplate(); got != tc.want {
			t.Errorf("open_pr=%s coderabbit=%s: got %q", tc.openPR, tc.coderabbit, got)
		}
	}
	p := Default()
	if got := p.InvestigateIssueTemplate(); got != DefaultInvestigateIssuePrompt {
		t.Errorf("options are not off by default: %q", got)
	}
}
