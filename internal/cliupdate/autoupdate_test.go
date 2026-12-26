package cliupdate

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/preferences"
	"github.com/coollabsio/jean/internal/updatenotice"
)

func TestLatestStableUpdate(t *testing.T) {
	releases := []release{{"2.1.0-beta", true}, {"2.0.0", false}, {"1.10.0", false}, {"1.9.0", false}}
	for _, tc := range []struct {
		installed string
		sameMajor bool
		want      string
	}{
		{"1.9.0", false, "2.0.0"},
		{"1.9.0", true, "1.10.0"},
		{"1.10.0", true, ""},
		{"2.0", false, ""},
		{"3.0.0", false, ""},
	} {
		if got := latestStableUpdate(releases, tc.installed, tc.sameMajor); got != tc.want {
			t.Errorf("latestStableUpdate(%q, %v) = %q, want %q", tc.installed, tc.sameMajor, got, tc.want)
		}
	}
}

// fakeTools registers the commands of every tool. This package does not link
// the real ones. All tools are Jean-managed at 1.0.0 with 1.1.0 available.
type fakeTools struct {
	onPath     map[string]bool
	installErr map[string]error
	installed  []string
}

func (f *fakeTools) register() {
	reply := func(name string, fn func() (any, error)) {
		core.Register(name, func(context.Context, *core.Runtime, json.RawMessage) (any, error) { return fn() })
	}
	for _, cli := range managedCLIs {
		path := "/bin/" + cli.id
		reply(cli.status, func() (any, error) {
			return map[string]any{"installed": true, "version": "1.0.0", "path": path}, nil
		})
		reply(cli.detect, func() (any, error) {
			return map[string]any{"found": f.onPath[cli.id], "path": path}, nil
		})
		reply(cli.versions, func() (any, error) { return []release{{"1.1.0", false}}, nil })
		reply(cli.install, func() (any, error) {
			f.installed = append(f.installed, cli.id)
			return nil, f.installErr[cli.id]
		})
	}
	reply("check_agent_browser_update", func() (any, error) {
		return map[string]any{"managedInstall": true, "updateAvailable": true, "latestVersion": "0.9.0"}, nil
	})
	reply("install_agent_browser", func() (any, error) {
		f.installed = append(f.installed, "agent-browser")
		return nil, nil
	})
	reply("install_agent_browser_mcp", func() (any, error) { return nil, nil })
}

func TestAutoUpdateTools(t *testing.T) {
	rt, err := core.NewRuntime(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	tools := &fakeTools{
		onPath:     map[string]bool{"codex": true},
		installErr: map[string]error{"pi": errors.New("no network")},
	}
	tools.register()
	save := func(auto bool) {
		t.Helper()
		if _, err := core.Dispatch(t.Context(), rt, "patch_preferences", mustJSON(t, map[string]any{"patch": map[string]any{
			"auto_update_ai_backends": auto, "agent_browser_enabled": true,
			"gh_cli_source": "path", "pi_cli_source": "jean", "coderabbit_cli_source": "jean", "disabled_backends": []string{"grok"},
		}})); err != nil {
			t.Fatal(err)
		}
	}
	failed := map[string]string{}

	save(false)
	autoUpdateTools(t.Context(), rt, failed)
	if len(tools.installed) != 0 {
		t.Fatalf("updated with auto-update off: %v", tools.installed)
	}

	save(true)
	prefs, err := preferences.Read(rt)
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	for _, cli := range managedCLIs {
		if cli.source(&prefs) == "jean" && cli.id != "codex" && cli.id != "grok" {
			want = append(want, cli.id)
		}
	}
	want = append(want, "agent-browser")
	autoUpdateTools(t.Context(), rt, failed)
	if !slices.Equal(tools.installed, want) || slices.Contains(want, "gh") || !slices.Contains(want, "pi") {
		t.Fatalf("installed %v, want %v", tools.installed, want)
	}

	var zero int64
	for _, n := range updatenotice.Since(rt, &zero).Notices {
		if n.Failed != (n.PluginID == "pi") {
			t.Errorf("notice %+v", n)
		}
	}

	// The user can still start the updates that Jean does not run.
	updates, err := ListCLIUpdates(t.Context(), rt)
	if err != nil {
		t.Fatal(err)
	}
	sources := map[string]string{}
	for _, u := range updates {
		sources[u.Type] = u.CLISource
	}
	if sources["codex"] != "path" || sources["gh"] != "path" || sources["pi"] != "jean" || sources["grok"] != "" {
		t.Errorf("listed %v", sources)
	}

	tools.installed = nil
	autoUpdateTools(t.Context(), rt, failed)
	if slices.Contains(tools.installed, "pi") {
		t.Fatal("tried a failed release again")
	}
}

func mustJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
