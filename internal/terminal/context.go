package terminal

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/coollabsio/jean/internal/core"
)

func init() {
	core.CommandRequired("prepare_backend_terminal_context", []string{"session_id", "worktree_id", "backend"}, prepareBackendTerminalContext)
}

type prepareContextArgs struct {
	SessionID  string `json:"sessionId"`
	WorktreeID string `json:"worktreeId"`
	Backend    string `json:"backend"`
}

type preparedBackendTerminalContext struct {
	CommandArgs []string `json:"commandArgs"`
}

// terminalContextBackends are the backends a CLI terminal session can take
// Jean context for (context_instructions.rs TerminalContextBackend).
var terminalContextBackends = map[string]bool{
	"claude": true, "codex": true, "opencode": true, "cursor": true, "pi": true, "commandcode": true,
}

// prepareBackendTerminalContext passes Jean's instructions and loaded
// context to a CLI started in a terminal, through the backend's native
// mechanism. It sets no chat execution controls (model, effort, mode,
// sandbox). Claude reads a file; Codex takes developer_instructions; the
// other backends get nothing.
func prepareBackendTerminalContext(_ context.Context, rt *core.Runtime, a prepareContextArgs) (preparedBackendTerminalContext, error) {
	if !terminalContextBackends[a.Backend] {
		return preparedBackendTerminalContext{}, fmt.Errorf("Unsupported backend terminal context: %s", a.Backend)
	}
	build := buildTerminalContext
	if build == nil {
		return preparedBackendTerminalContext{}, errors.New("Backend terminal context is not available yet")
	}
	content := build(rt, a.SessionID, a.WorktreeID, true)

	dir := filepath.Join(rt.DataDir, "combined-contexts")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return preparedBackendTerminalContext{}, fmt.Errorf("Failed to create combined context directory: %v", err)
	}
	path := filepath.Join(dir, a.SessionID+"-terminal-context.md")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return preparedBackendTerminalContext{}, fmt.Errorf("Failed to write terminal context file: %v", err)
	}

	switch a.Backend {
	case "claude":
		return preparedBackendTerminalContext{CommandArgs: []string{"--append-system-prompt-file", path}}, nil
	case "codex":
		return preparedBackendTerminalContext{CommandArgs: codexTerminalContextArgs(content)}, nil
	}
	return preparedBackendTerminalContext{CommandArgs: []string{}}, nil
}

// codexTerminalContextArgs adds Jean's context without replacing Codex's
// core instructions. A JSON string is a valid TOML basic string.
func codexTerminalContextArgs(content string) []string {
	return []string{"--config", "developer_instructions=" + marshalCompact(content)}
}
