package projects

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/preferences"
)

const magicInvalidated = `cache:invalidate {"keys":["projects","magic"]}`

func TestProjectMagicJSONRoundTrip(t *testing.T) {
	plain := `{"id":"a","name":"A","path":"/a","default_branch":"main","added_at":0,"order":0,"is_folder":false}`
	var p Project
	if err := json.Unmarshal([]byte(plain), &p); err != nil {
		t.Fatal(err)
	}
	if out, _ := json.Marshal(p); strings.Contains(string(out), `"magic"`) {
		t.Fatalf("a project without overrides must not write magic: %s", out)
	}

	withMagic := `{"id":"a","magic":{"prompts":{"pr_content":"x"},"review_configs":[],"commands":[{"id":"c","name":"C","prompt":"p","target":"new_session","mode":"build"}]}}`
	if err := json.Unmarshal([]byte(withMagic), &p); err != nil {
		t.Fatal(err)
	}
	out, _ := json.Marshal(p)
	var back Project
	if err := json.Unmarshal(out, &back); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(back.Magic, p.Magic) || back.Magic.ReviewConfigs == nil {
		t.Fatalf("magic did not round-trip: %s", out)
	}
}

func TestSaveJeanConfigKeepsMagic(t *testing.T) {
	h := newHarness(t)
	dir := t.TempDir()
	config := `{"scripts":{"setup":null,"teardown":null,"run":null},"magic":{"prompts":{"pr_content":"x"},"commands":[{"id":"c","name":"C","prompt":"p","target":"current_session"}]}}`
	h.mustCall("save_jean_config", `{"projectPath":`+jsonQuote(dir)+`,"config":`+config+`}`)
	got := ReadJeanConfig(dir)
	want := &preferences.JeanMagic{
		Prompts:  map[string]string{"pr_content": "x"},
		Commands: []preferences.JeanMagicCommand{{ID: "c", Name: "C", Prompt: "p", Target: "current_session"}},
	}
	if got == nil || !reflect.DeepEqual(got.Magic, want) {
		t.Fatalf("got %+v", got)
	}
}

func jsonQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func TestProjectMagicCommands(t *testing.T) {
	h := newHarness(t)
	seedSettings(h)

	h.mustCall("set_project_magic_value", `{"projectId":"a","group":"prompts","key":"pr_content","value":"mine"}`)
	h.mustCall("set_project_magic_value", `{"project_id":"a","group":"models","key":"pr_content_model","value":"opus"}`)
	if ev := h.takeEvents(); !reflect.DeepEqual(ev, []string{magicInvalidated, magicInvalidated}) {
		t.Fatalf("events %v", ev)
	}
	m := h.load().FindProject("a").Magic
	if m.Prompts["pr_content"] != "mine" || m.Models["pr_content_model"] != "opus" {
		t.Fatalf("got %+v", m)
	}

	if _, err := h.call("set_project_magic_value", `{"projectId":"a","group":"prompts","key":"pr_content_model","value":"x"}`); err == nil ||
		err.Error() != "Unknown magic setting: prompts.pr_content_model" {
		t.Fatalf("err %v", err)
	}
	if _, err := h.call("set_project_magic_value", `{"projectId":"a","group":"prompts","value":"x"}`); err == nil || err.Error() != "Missing field: key" {
		t.Fatalf("err %v", err)
	}

	h.mustCall("upsert_project_magic_command", `{"projectId":"a","command":{"id":"c","name":"C","prompt":"p","target":"new_session"}}`)
	h.mustCall("upsert_project_magic_command", `{"projectId":"a","command":{"id":"c","name":"C2","prompt":"p","target":"current_session","mode":"yolo"}}`)
	if cmds := h.load().FindProject("a").Magic.Commands; len(cmds) != 1 || cmds[0].Name != "C2" {
		t.Fatalf("upsert must replace by id: %+v", cmds)
	}
	if _, err := h.call("upsert_project_magic_command", `{"projectId":"a","command":{"id":"d","name":"D","prompt":"p","target":"tab"}}`); err == nil ||
		err.Error() != `Invalid magic command target: "tab"` {
		t.Fatalf("err %v", err)
	}

	six := `[` + strings.Repeat(`{"backend":"claude","model":"opus"},`, 5) + `{"backend":"claude","model":"opus"}]`
	if _, err := h.call("set_project_magic_review_configs", `{"projectId":"a","configs":`+six+`}`); err == nil {
		t.Fatal("more than 5 review runners must fail")
	}
	h.mustCall("set_project_magic_review_configs", `{"projectId":"a","configs":[]}`)
	if rc := h.load().FindProject("a").Magic.ReviewConfigs; rc == nil || len(rc) != 0 {
		t.Fatal("an empty runner list must be stored as an override")
	}

	// Removing every override drops the magic block.
	h.mustCall("set_project_magic_review_configs", `{"projectId":"a","configs":null}`)
	h.mustCall("delete_project_magic_command", `{"projectId":"a","commandId":"c"}`)
	h.mustCall("set_project_magic_value", `{"projectId":"a","group":"prompts","key":"pr_content","value":null}`)
	out := h.mustCall("set_project_magic_value", `{"projectId":"a","group":"models","key":"pr_content_model","value":""}`)
	if strings.Contains(out, `"magic"`) || h.load().FindProject("a").Magic != nil {
		t.Fatalf("empty overrides must remove magic: %s", out)
	}

	if _, err := h.call("set_project_magic_value", `{"projectId":"zz","group":"prompts","key":"pr_content","value":"x"}`); err == nil || err.Error() != "Project not found: zz" {
		t.Fatalf("err %v", err)
	}
}

func TestGetEffectiveMagicSettings(t *testing.T) {
	h := newHarness(t)
	projectDir, worktreeDir := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(worktreeDir, "jean.json"),
		[]byte(`{"magic":{"prompts":{"pr_content":"jean","commit_message":"jean commit"},"commands":[{"id":"j","name":"J","prompt":"p","target":"new_session"}]}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	h.save(&ProjectsData{
		Projects: []Project{{ID: "p", Name: "P", Path: projectDir, DefaultBranch: "main",
			Magic: &preferences.MagicOverrides{Prompts: map[string]string{"pr_content": "project"}}}},
		Worktrees: []Worktree{{ID: "w", ProjectID: "p", Name: "w", Path: worktreeDir, Branch: "w"}},
	})

	var e preferences.EffectiveMagic
	if err := json.Unmarshal([]byte(h.mustCall("get_effective_magic_settings", `{"worktreeId":"w"}`)), &e); err != nil {
		t.Fatal(err)
	}
	if *e.MagicPrompts.PRContent != "project" || *e.MagicPrompts.CommitMessage != "jean commit" {
		t.Fatalf("prompts %+v", e.MagicPrompts)
	}
	wantSources := map[string]map[string]string{"prompts": {"pr_content": "project", "commit_message": "jean_json"}}
	if !reflect.DeepEqual(e.Sources, wantSources) {
		t.Fatalf("sources %v", e.Sources)
	}
	if len(e.CustomMagicCommands) != 1 || e.CustomMagicCommands[0].Source != "jean_json" || *e.CustomMagicCommands[0].Mode != "plan" {
		t.Fatalf("commands %+v", e.CustomMagicCommands)
	}

	// By project id the project's own checkout is read; it has no jean.json.
	if err := json.Unmarshal([]byte(h.mustCall("get_effective_magic_settings", `{"projectId":"p"}`)), &e); err != nil {
		t.Fatal(err)
	}
	if *e.MagicPrompts.PRContent != "project" || e.MagicPrompts.CommitMessage != nil {
		t.Fatalf("prompts %+v", e.MagicPrompts)
	}

	// No project: global settings only.
	out := h.mustCall("get_effective_magic_settings", `{}`)
	if !strings.Contains(out, `"sources":{}`) || !strings.Contains(out, `"custom_magic_commands":[]`) {
		t.Fatalf("got %s", out)
	}
}
