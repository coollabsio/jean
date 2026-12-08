package terminal

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/pelletier/go-toml/v2"

	"github.com/coollabsio/jean/internal/core"
)

func TestPrepareBackendTerminalContext(t *testing.T) {
	rt, _ := newRuntime(t)
	args := func(backend string) map[string]any {
		return map[string]any{"sessionId": "s1", "worktreeId": "w1", "backend": backend}
	}
	if _, err := dispatch(t, rt, "prepare_backend_terminal_context", args("claude")); err == nil {
		t.Fatal("without the chat context builder the command must fail")
	}

	content := "# Jean context\n\"quoted\" \\ path\n日本語 <b>&"
	SetTerminalContextBuilder(func(_ *core.Runtime, sessionID, worktreeID string, includeRecap bool) string {
		if sessionID != "s1" || worktreeID != "w1" || !includeRecap {
			t.Errorf("builder got %s %s %v", sessionID, worktreeID, includeRecap)
		}
		return content
	})
	t.Cleanup(func() { SetTerminalContextBuilder(nil) })

	file := filepath.Join(rt.DataDir, "combined-contexts", "s1-terminal-context.md")
	got := mustDispatch(t, rt, "prepare_backend_terminal_context", args("claude"))
	want, _ := json.Marshal(map[string][]string{"commandArgs": {"--append-system-prompt-file", file}})
	if got != string(want) {
		t.Fatalf("claude: %s", got)
	}
	if written, _ := os.ReadFile(file); string(written) != content {
		t.Fatalf("context file holds %q", written)
	}

	var codex preparedBackendTerminalContext
	if err := json.Unmarshal([]byte(mustDispatch(t, rt, "prepare_backend_terminal_context", args("codex"))), &codex); err != nil {
		t.Fatal(err)
	}
	var config map[string]any
	if len(codex.CommandArgs) != 2 || codex.CommandArgs[0] != "--config" {
		t.Fatalf("codex: %q", codex.CommandArgs)
	}
	if err := toml.Unmarshal([]byte(codex.CommandArgs[1]), &config); err != nil || config["developer_instructions"] != content {
		t.Fatalf("codex config %q: %v", codex.CommandArgs[1], err)
	}

	if got := mustDispatch(t, rt, "prepare_backend_terminal_context", args("opencode")); got != `{"commandArgs":[]}` {
		t.Fatalf("opencode: %s", got)
	}
	if _, err := dispatch(t, rt, "prepare_backend_terminal_context", args("gemini")); err == nil || err.Error() != "Unsupported backend terminal context: gemini" {
		t.Fatalf("unsupported backend: %v", err)
	}
}
