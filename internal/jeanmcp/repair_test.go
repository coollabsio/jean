package jeanmcp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/agentbrowser"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/preferences"
)

func TestRepairMissing(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("APPDATA", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	rt, err := core.NewRuntime(filepath.Join(home, "data"), "")
	if err != nil {
		t.Fatal(err)
	}
	SetSocketStatus(func(context.Context, *core.Runtime) SocketStatus {
		return SocketStatus{Running: true, SocketPath: core.Ptr("socket")}
	})
	t.Cleanup(func() { SetSocketStatus(nil) })
	claude := filepath.Join(home, ".claude.json")
	codex := filepath.Join(home, ".codex", "config.toml")
	grok := filepath.Join(home, ".grok", "config.toml")
	writeFile(t, claude, `{"mcpServers":{"agent-browser":{"command":"custom"}}}`)
	writeFile(t, codex, "# keep\n[mcp_servers.other]\ncommand = 'custom'\nenv = { JEAN_MCP_TOKEN = \"legacy-secret\" }\n")
	writeFile(t, grok, "[invalid")
	bin := filepath.Join(rt.DataDir, agentbrowser.CLIDirName, "node_modules", ".bin", "agent-browser")
	writeFile(t, bin, "#!/bin/sh\necho 'agent-browser 0.41.0'\n")
	writeFile(t, bin+".cmd", "@echo agent-browser 0.41.0\r\n")
	if err := os.Chmod(bin, 0755); err != nil {
		t.Fatal(err)
	}
	prefs := preferences.Default()
	prefs.DisabledBackends = []string{"opencode", "devin", "muse", "antigravity", "kimi", "cursor"}
	prefs.JeanMCPEnabled = true
	prefs.AgentBrowserEnabled = false
	invalidations := 0
	rt.Subscribe(func(event string, _ json.RawMessage) {
		if event == "cache:invalidate" {
			invalidations++
		}
	})
	RepairMissing(t.Context(), rt, prefs)
	if _, _, ok := CodexSessionConfigOverride("session"); !ok {
		t.Fatal("missing Jean in Codex")
	}
	if _, _, ok := agentbrowser.CodexSessionConfigOverride("session"); ok {
		t.Fatal("added disabled browser")
	}
	backups, _ := filepath.Glob(platform.BackupGlob(codex))
	if len(backups) != 1 || strings.Contains(readFile(t, backups[0]), "legacy-secret") {
		t.Fatalf("Codex backup keeps the legacy token: %v", backups)
	}
	before := readFile(t, claude)
	if !strings.Contains(before, "custom") || !strings.Contains(before, CurrentMode().ServerName()) {
		t.Fatal("Claude registration lost")
	}
	prefs.AgentBrowserEnabled = true
	RepairMissing(t.Context(), rt, prefs)
	if _, _, ok := agentbrowser.CodexSessionConfigOverride("session"); !ok {
		t.Fatal("missing Agent Browser in Codex")
	}
	if _, _, ok := CodexSessionConfigOverride("session"); !ok {
		t.Fatal("lost Jean in Codex")
	}
	if readFile(t, claude) != before || readFile(t, grok) != "[invalid" || !strings.Contains(readFile(t, codex), "# keep") {
		t.Fatal("unrelated config changed")
	}
	if _, err := os.Stat(filepath.Join(home, ".cursor", "mcp.json")); !os.IsNotExist(err) {
		t.Fatal("disabled backend written")
	}
	RepairMissing(t.Context(), rt, prefs)
	if invalidations != 2 {
		t.Fatalf("got %d invalidations, want two repairs and a no-op", invalidations)
	}
}

func TestRepairConfig(t *testing.T) {
	rt := &core.Runtime{DataDir: t.TempDir()}
	jean := testEntry(ModeProd)
	for _, tc := range []struct {
		backend, input, key string
		v2                  bool
	}{
		{"opencode", "{ // keep\n \"mcp\": {},}", "mcp.servers", true},
		{"opencode", "{}", "mcp", false},
		{"muse", "", "mcp_servers", false},
		{"cursor", "{}", "mcpServers", false},
		{"codex", "mcp_servers = { other = {command='custom'} }", "mcp_servers", false},
		{"grok", "disabled_mcp_servers = ['agent-browser']", "mcp_servers", false},
	} {
		t.Run(tc.backend, func(t *testing.T) {
			got, err := repairConfig(rt, tc.input, tc.backend, tc.v2, jean, func() string { return "browser" })
			if err != nil {
				t.Fatal(err)
			}
			var doc map[string]any
			if tc.backend == "codex" || tc.backend == "grok" {
				doc, err = parseTOML(got)
				if err != nil {
					t.Fatal(err)
				}
				if tc.backend == "codex" && !strings.Contains(got, "custom") {
					t.Fatal("lost inline server")
				}
				if tc.backend == "grok" && doc["disabled_mcp_servers"] == nil {
					t.Fatal("lost disabled list")
				}
			} else {
				doc = mustParseJSONC(t, got)
				if tc.backend == "muse" && doc["schema_version"] == nil {
					t.Fatal("missing Muse schema")
				}
				if tc.v2 && !strings.Contains(got, "// keep") {
					t.Fatal("lost comment")
				}
			}
			for _, key := range strings.Split(tc.key, ".") {
				doc = doc[key].(map[string]any)
			}
			for _, name := range []string{"jean", "agent-browser"} {
				if doc[name].(map[string]any)["command"] == nil {
					t.Fatalf("missing %s command", name)
				}
			}
			again, err := repairConfig(rt, got, tc.backend, tc.v2, jean, func() string { t.Fatal("unexpected browser probe"); return "" })
			if err != nil || again != got {
				t.Fatal("healthy config changed")
			}
		})
	}
}

func TestRepairKeepsConcurrentCLIEdit(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	path := filepath.Join(home, ".codex", "config.toml")
	const edit = "model = 'custom'\n"
	changed, err := repairBackend(t.Context(), &core.Runtime{DataDir: home}, "codex", testEntry(ModeProd), func() string {
		writeFile(t, path, edit)
		return "browser"
	})
	if err != nil || changed || readFile(t, path) != edit {
		t.Fatalf("concurrent edit lost, changed=%v err=%v", changed, err)
	}
}
