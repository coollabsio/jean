package projects

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/core"
)

func skWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func skSymlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
}

func skCollect(root string) map[string]ClaudeSkill {
	m := map[string]ClaudeSkill{}
	skCollectSkills(root, m)
	return m
}

func skDesc(s ClaudeSkill) string {
	if s.Description == nil {
		return "<nil>"
	}
	return *s.Description
}

// skTempHome points HOME (and XDG_CONFIG_HOME) at a fresh temp dir.
func skTempHome(t *testing.T) string {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	os.Unsetenv("XDG_CONFIG_HOME")
	return home
}

func TestSkillDiscoveryFindsFlatAndNestedSkills(t *testing.T) {
	root := filepath.Join(t.TempDir(), "skills")
	skWrite(t, filepath.Join(root, "flat", "SKILL.md"), "# Flat skill\n")
	nested := filepath.Join(root, "engineering", "testing", "tdd")
	skWrite(t, filepath.Join(nested, "SKILL.md"), "# Test-driven development\n")
	skWrite(t, filepath.Join(root, "README.md"), "not a skill\n")
	if err := os.MkdirAll(filepath.Join(root, "empty-category"), 0o755); err != nil {
		t.Fatal(err)
	}

	skills := skCollect(root)
	if len(skills) != 2 || skDesc(skills["flat"]) != "Flat skill" || skills["tdd"].Path != filepath.Join(nested, "SKILL.md") {
		t.Fatalf("skills = %+v", skills)
	}
	if len(skCollect(filepath.Join(root, "missing"))) != 0 {
		t.Fatal("missing dir should yield no skills")
	}
}

func TestSkillDiscoveryIncludesUserInvocableSkills(t *testing.T) {
	root := filepath.Join(t.TempDir(), "skills")
	skWrite(t, filepath.Join(root, "engineering", "to-spec", "SKILL.md"),
		"---\nname: to-spec\ndescription: Create a specification\ndisable-model-invocation: true\n---\n")
	s, ok := skCollect(root)["to-spec"]
	if !ok || s.Description != nil {
		t.Fatalf("to-spec = %+v, %v", s, ok)
	}
}

func TestSkillDiscoveryStopsAtSkillRoot(t *testing.T) {
	root := filepath.Join(t.TempDir(), "skills")
	skWrite(t, filepath.Join(root, "parent-skill", "SKILL.md"), "# Parent\n")
	skWrite(t, filepath.Join(root, "parent-skill", "nested", "child-skill", "SKILL.md"), "# Child\n")
	skills := skCollect(root)
	if _, ok := skills["parent-skill"]; len(skills) != 1 || !ok {
		t.Fatalf("skills = %+v", skills)
	}
}

func TestSkillDiscoveryRespectsDepthLimit(t *testing.T) {
	root := filepath.Join(t.TempDir(), "skills")
	atLimit, beyond := root, root
	for i := 1; i < skMaxSkillDirectoryDepth; i++ {
		atLimit = filepath.Join(atLimit, "category-"+string(rune('0'+i)))
	}
	for i := 1; i <= skMaxSkillDirectoryDepth; i++ {
		beyond = filepath.Join(beyond, "deep-category-"+string(rune('0'+i)))
	}
	skWrite(t, filepath.Join(atLimit, "at-limit", "SKILL.md"), "# At limit\n")
	skWrite(t, filepath.Join(beyond, "beyond-limit", "SKILL.md"), "# Beyond limit\n")
	skills := skCollect(root)
	if _, ok := skills["at-limit"]; !ok {
		t.Fatal("at-limit missing")
	}
	if _, ok := skills["beyond-limit"]; ok {
		t.Fatal("beyond-limit found")
	}
}

func TestSkillDiscoveryDuplicateLeafNamesLastWins(t *testing.T) {
	root := filepath.Join(t.TempDir(), "skills")
	skWrite(t, filepath.Join(root, "a-category", "shared", "SKILL.md"), "# First\n")
	skWrite(t, filepath.Join(root, "z-category", "shared", "SKILL.md"), "# Last\n")
	if got := skDesc(skCollect(root)["shared"]); got != "Last" {
		t.Fatalf("shared = %q", got)
	}
}

func TestSkillDiscoverySymlinks(t *testing.T) {
	tmp := t.TempDir()
	root := filepath.Join(tmp, "skills")
	outside := filepath.Join(tmp, "outside-skill")
	skWrite(t, filepath.Join(outside, "SKILL.md"), "# Outside\n")
	if err := os.MkdirAll(filepath.Join(root, "linked-file-skill"), 0o755); err != nil {
		t.Fatal(err)
	}
	skSymlink(t, outside, filepath.Join(root, "linked-directory"))
	skSymlink(t, filepath.Join(outside, "SKILL.md"), filepath.Join(root, "linked-file-skill", "SKILL.md"))
	// A category symlink and a cycle are not followed.
	skWrite(t, filepath.Join(tmp, "outside-category", "nested-skill", "SKILL.md"), "# Nested\n")
	skSymlink(t, filepath.Join(tmp, "outside-category"), filepath.Join(root, "linked-category"))
	if err := os.MkdirAll(filepath.Join(root, "category"), 0o755); err != nil {
		t.Fatal(err)
	}
	skSymlink(t, root, filepath.Join(root, "category", "cycle"))

	skills := skCollect(root)
	s := skills["linked-directory"]
	if len(skills) != 1 || skDesc(s) != "Outside" || s.Path != filepath.Join(root, "linked-directory", "SKILL.md") {
		t.Fatalf("skills = %+v", skills)
	}
}

func TestParseCodexSkillsListKeepsEnabledFirstPerName(t *testing.T) {
	resp := json.RawMessage(`{"data":[
		{"cwd":"/repo","skills":[
			{"name":"pages:write-page","path":"/p/write-page/SKILL.md","description":"Write a page","enabled":true},
			{"name":"imagegen","path":"/s/imagegen/SKILL.md","description":"","enabled":true},
			{"name":"off","path":"/s/off/SKILL.md","description":"Disabled","enabled":false}],"errors":[]},
		{"cwd":"/other","skills":[{"name":"imagegen","path":"/dup/SKILL.md","description":"dup","enabled":true}]}]}`)
	got, _ := json.Marshal(skParseCodexSkillsList(resp))
	want := `[{"name":"imagegen","path":"/s/imagegen/SKILL.md","description":null},` +
		`{"name":"pages:write-page","path":"/p/write-page/SKILL.md","description":"Write a page"}]`
	if string(got) != want {
		t.Fatalf("got %s", got)
	}
}

func TestListCodexSkillsScansDirsAndPrefersAppServer(t *testing.T) {
	home := skTempHome(t)
	wt := t.TempDir()
	skWrite(t, filepath.Join(home, ".agents", "skills", "user-skill", "SKILL.md"), "# User skill\n")
	skWrite(t, filepath.Join(wt, ".agents", "skills", "project-skill", "SKILL.md"), "# Project skill\n")
	skWrite(t, filepath.Join(wt, ".codex", "skills", "legacy-project-skill", "SKILL.md"), "# Legacy\n")
	skWrite(t, filepath.Join(home, ".jean", "skills", "codex", "mirror", "SKILL.md"), "# Mirror\n")
	h := newHarness(t)
	args := argsJSON(t, map[string]string{"worktreePath": wt})

	prev := CodexSkillsList
	t.Cleanup(func() { CodexSkillsList = prev })
	CodexSkillsList = func(*core.Runtime, string) (json.RawMessage, error) { return nil, errors.New("down") }
	var skills []ClaudeSkill
	_ = json.Unmarshal([]byte(h.mustCall("list_codex_skills", args)), &skills)
	var names []string
	for _, s := range skills {
		names = append(names, s.Name)
	}
	if want := []string{"legacy-project-skill", "mirror", "project-skill", "user-skill"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("names = %v", names)
	}

	var gotCwd string
	CodexSkillsList = func(_ *core.Runtime, cwd string) (json.RawMessage, error) {
		gotCwd = cwd
		return json.RawMessage(`{"data":[{"skills":[{"name":"x","path":"/x/SKILL.md"}]}]}`), nil
	}
	if out := h.mustCall("list_codex_skills", args); out != `[{"name":"x","path":"/x/SKILL.md","description":null}]` || gotCwd != wt {
		t.Fatalf("out = %s, cwd = %q", out, gotCwd)
	}
	h.mustCall("list_codex_skills", `{}`)
	if gotCwd != home {
		t.Fatalf("cwd without worktree = %q, want home", gotCwd)
	}
}

func TestListClaudeSkillsProjectOverridesGlobal(t *testing.T) {
	home := skTempHome(t)
	wt := t.TempDir()
	skWrite(t, filepath.Join(home, ".claude", "skills", "shared", "SKILL.md"), "# Global\n")
	skWrite(t, filepath.Join(home, ".claude", "skills", "only-global", "SKILL.md"), "no heading\n")
	skWrite(t, filepath.Join(wt, ".claude", "skills", "shared", "SKILL.md"), "# Project\r\nbody\n")
	h := newHarness(t)

	want := `[{"name":"only-global","path":"` + filepath.Join(home, ".claude", "skills", "only-global", "SKILL.md") + `","description":null},` +
		`{"name":"shared","path":"` + filepath.Join(wt, ".claude", "skills", "shared", "SKILL.md") + `","description":"Project"}]`
	if out := h.mustCall("list_claude_skills", argsJSON(t, map[string]string{"worktree_path": wt, "worktreePath": wt})); out != want {
		t.Fatalf("got %s\nwant %s", out, want)
	}
	if out := h.mustCall("list_claude_skills", `{"worktreePath":null}`); !strings.Contains(out, `"Global"`) {
		t.Fatalf("global only: %s", out)
	}
}

func TestListBackendSkillDirs(t *testing.T) {
	home := skTempHome(t)
	skWrite(t, filepath.Join(home, ".config", "opencode", "skills", "oc", "SKILL.md"), "# oc\n")
	skWrite(t, filepath.Join(home, ".jean", "skills", "opencode", "oc-mirror", "SKILL.md"), "# m\n")
	skWrite(t, filepath.Join(home, ".cursor", "skills-cursor", "cur", "SKILL.md"), "# c\n")
	skWrite(t, filepath.Join(home, ".jean", "skills", "pi", "pi-skill", "SKILL.md"), "# p\n")
	skWrite(t, filepath.Join(home, ".jean", "skills", "commandcode", "cc", "SKILL.md"), "# cc\n")
	skWrite(t, filepath.Join(home, ".jean", "skills", "grok", "shared", "SKILL.md"), "# jean\n")
	skWrite(t, filepath.Join(home, ".grok", "skills", "shared", "SKILL.md"), "# native\n")
	h := newHarness(t)

	names := func(cmd string) string {
		var skills []ClaudeSkill
		_ = json.Unmarshal([]byte(h.mustCall(cmd, `{}`)), &skills)
		var out []string
		for _, s := range skills {
			out = append(out, s.Name+"="+skDesc(s))
		}
		return strings.Join(out, ",")
	}
	cases := map[string]string{
		"list_opencode_skills":    "oc=oc,oc-mirror=m",
		"list_cursor_skills":      "cur=c",
		"list_pi_skills":          "pi-skill=p",
		"list_commandcode_skills": "cc=cc",
		"list_grok_skills":        "shared=native",
	}
	for cmd, want := range cases {
		if got := names(cmd); got != want {
			t.Errorf("%s = %q, want %q", cmd, got, want)
		}
	}

	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	skWrite(t, filepath.Join(xdg, "opencode", "skills", "xdg-skill", "SKILL.md"), "# x\n")
	if got := names("list_opencode_skills"); got != "oc-mirror=m,xdg-skill=x" {
		t.Errorf("opencode with XDG = %q", got)
	}
	os.RemoveAll(filepath.Join(home, ".jean"))
	if out := h.mustCall("list_pi_skills", `{}`); out != `[]` {
		t.Errorf("empty = %s", out)
	}
}

func TestListPluginSkills(t *testing.T) {
	home := skTempHome(t)
	plugins := t.TempDir()
	old, cur, other := filepath.Join(plugins, "old"), filepath.Join(plugins, "cur"), filepath.Join(plugins, "other")
	skWrite(t, filepath.Join(old, "skills", "stale", "SKILL.md"), "# stale\n")
	skWrite(t, filepath.Join(cur, "skills", "bro", "SKILL.md"), "# Bro\n")
	skWrite(t, filepath.Join(cur, "skills", "arena", "SKILL.md"), "# Arena\n")
	skWrite(t, filepath.Join(other, "skills", "x", "SKILL.md"), "# X\n")
	installed := argsJSON(t, map[string]any{"version": 2, "plugins": map[string]any{
		"frontend-design@market": []map[string]string{{"installPath": old}, {"installPath": cur}},
		"other@market":           []map[string]string{{"installPath": other}},
		"empty@market":           []map[string]string{},
	}})
	skWrite(t, filepath.Join(home, ".claude", "plugins", "installed_plugins.json"), installed)
	h := newHarness(t)

	want := `[{"pluginName":"Frontend Design","skills":[` +
		`{"name":"frontend-design:arena","path":"` + filepath.Join(cur, "skills", "arena", "SKILL.md") + `","description":"Arena"},` +
		`{"name":"frontend-design:bro","path":"` + filepath.Join(cur, "skills", "bro", "SKILL.md") + `","description":"Bro"}]},` +
		`{"pluginName":"Other","skills":[{"name":"other:x","path":"` + filepath.Join(other, "skills", "x", "SKILL.md") + `","description":"X"}]}]`
	if out := h.mustCall("list_plugin_skills", `{}`); out != want {
		t.Fatalf("got %s\nwant %s", out, want)
	}

	skWrite(t, filepath.Join(home, ".claude", "settings.json"), `{"enabledPlugins":{"other@market":true,"frontend-design@market":false}}`)
	if out := h.mustCall("list_plugin_skills", `{}`); !strings.HasPrefix(out, `[{"pluginName":"Other"`) || strings.Contains(out, "Frontend") {
		t.Fatalf("enabled filter: %s", out)
	}

	skWrite(t, filepath.Join(home, ".claude", "plugins", "installed_plugins.json"), `{"plugins":{"a":[{}]}}`)
	if out := h.mustCall("list_plugin_skills", `{}`); out != `[]` {
		t.Fatalf("invalid installed_plugins: %s", out)
	}
	os.Remove(filepath.Join(home, ".claude", "plugins", "installed_plugins.json"))
	if out := h.mustCall("list_plugin_skills", `{}`); out != `[]` {
		t.Fatalf("missing installed_plugins: %s", out)
	}
}

func TestListClaudeCommands(t *testing.T) {
	home := skTempHome(t)
	wt := t.TempDir()
	global := filepath.Join(home, ".claude", "commands")
	skWrite(t, filepath.Join(global, "deploy.md"), "---\ndescription: Ship it\n---\n# Heading\n")
	skWrite(t, filepath.Join(global, "shared.md"), "# Global shared\n")
	skWrite(t, filepath.Join(global, "plain.md"), "no heading\n")
	skWrite(t, filepath.Join(global, "notes.txt"), "# ignored\n")
	skWrite(t, filepath.Join(global, ".md"), "# ignored\n")
	skWrite(t, filepath.Join(wt, ".claude", "commands", "shared.md"), "---\nallowed-tools: Read\n---\n\n# Project shared\n")
	h := newHarness(t)

	want := `[{"name":"deploy","path":"` + filepath.Join(global, "deploy.md") + `","description":"Ship it"},` +
		`{"name":"plain","path":"` + filepath.Join(global, "plain.md") + `","description":null},` +
		`{"name":"shared","path":"` + filepath.Join(wt, ".claude", "commands", "shared.md") + `","description":"Project shared"}]`
	if out := h.mustCall("list_claude_commands", argsJSON(t, map[string]string{"worktreePath": wt})); out != want {
		t.Fatalf("got %s\nwant %s", out, want)
	}
}
