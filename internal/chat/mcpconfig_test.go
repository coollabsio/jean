package chat

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/mcp"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/preferences"
)

func TestEnabledMCPServersCascade(t *testing.T) {
	servers := []mcp.ServerInfo{
		{Name: "linear", Backend: "claude", Config: json.RawMessage(`{"type":"http"}`)},
		{Name: "fresh", Backend: "claude", Config: json.RawMessage(`{}`)},
		{Name: "off", Backend: "claude", Disabled: true},
	}
	known := []string{"claude:linear", "claude:off"}
	cases := []struct {
		name string
		in   mcpSelection
		want []string
	}{
		{"global, new server auto-enabled", mcpSelection{globalEnabled: []string{"claude:linear"}, globalKnown: known}, []string{"claude:linear", "claude:fresh"}},
		{"project beats global", mcpSelection{projectEnabled: []string{}, globalEnabled: []string{"claude:linear"}, projectKnown: known}, []string{"claude:fresh"}},
		{"project known list beats global", mcpSelection{globalEnabled: []string{}, projectKnown: []string{"claude:fresh"}, globalKnown: nil}, []string{"claude:linear"}},
		{"session override: no auto-enable", mcpSelection{sessionEnabled: []string{}, globalEnabled: []string{"claude:linear"}}, []string{}},
	}
	for _, c := range cases {
		if got := enabledMCPServers(servers, c.in); !slices.Equal(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestBuildMCPConfigKeepsOnlyTargetBackend(t *testing.T) {
	servers := []mcp.ServerInfo{
		{Name: "linear", Backend: "claude", Config: json.RawMessage(`{"type":"http","url":"u"}`)},
		{Name: "linear", Backend: "codex", Config: json.RawMessage(`{"command":"x"}`)},
		{Name: "legacy", Backend: "claude", Config: json.RawMessage(`{}`)},
	}
	got := buildMCPConfig(servers, []string{"claude:linear", "codex:linear", "legacy", "claude:missing"}, "claude")
	want := `{"mcpServers":{"legacy":{},"linear":{"type":"http","url":"u"}}}`
	if got == nil || *got != want {
		t.Fatalf("got %v, want %s", got, want)
	}
	if got := buildMCPConfig(servers, []string{"codex:linear"}, "claude"); got != nil {
		t.Fatalf("other backend only: got %s, want nil", *got)
	}
}

// Jean MCP sends (defaultMcpConfig) get the globally enabled servers, as a
// UI send would; a send without the flag keeps the given config (issue #1027).
func TestDefaultMCPConfigSendUsesEnabledServers(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // no ~/.claude.json servers
	h := newSendHarness(t)
	h.linkProject()
	mcpJSON := `{"mcpServers":{"linear":{"type":"http","url":"https://mcp.example"},"off":{"command":"x"}}}`
	if err := os.WriteFile(filepath.Join(h.wtPath, ".mcp.json"), []byte(mcpJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	prefs, err := preferences.Load(h.rt)
	if err != nil {
		t.Fatal(err)
	}
	prefs.DefaultEnabledMCPServers = []string{"claude:linear"}
	prefs.KnownMCPServers = []string{"claude:linear", "claude:off"}
	if err := preferences.Save(context.Background(), h.rt, prefs); err != nil {
		t.Fatal(err)
	}
	session := h.createSession("claude")
	var configs []string
	setFakeRun(t, model.BackendClaude, func(_ context.Context, _ *core.Runtime, req *backend.TurnRequest) (*backend.TurnResult, error) {
		configs = append(configs, req.MCPConfig)
		return &backend.TurnResult{Content: "ok"}, nil
	})

	if _, err := h.send(session.ID, "from MCP", map[string]any{"defaultMcpConfig": true}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.send(session.ID, "no config", nil); err != nil {
		t.Fatal(err)
	}
	if want := `{"mcpServers":{"linear":{"type":"http","url":"https://mcp.example"}}}`; configs[0] != want {
		t.Errorf("defaultMcpConfig send: got %q, want %q", configs[0], want)
	}
	if configs[1] != "" {
		t.Errorf("send without config or flag: got %q, want none", configs[1])
	}
}
