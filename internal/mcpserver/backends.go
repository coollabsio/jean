package mcpserver

import (
	"strings"

	"github.com/coollabsio/jean/internal/chat/store"
)

// executionModes are every Jean permission mode. Rust: EXECUTION_MODES.
var executionModes = []string{"plan", "build", "yolo", "supervised", "auto"}

// supportedExecutionModes matches the chat policy validator, including
// legacy Plan/Build session support. Rust: supported_execution_modes.
func supportedExecutionModes(backend string) []string {
	switch backend {
	case "claude", "codex", "grok", "kimi":
		return executionModes
	case "opencode":
		return []string{"plan", "build", "yolo", "supervised"}
	case "cursor":
		if !store.CursorBuildAvailable() {
			return []string{"plan", "yolo"}
		}
	}
	return []string{"plan", "build", "yolo"}
}

// inferBackendFromModel: Rust infer_backend_from_model.
func inferBackendFromModel(m string) string {
	switch {
	case store.IsCursorModel(m):
		return "cursor"
	case store.IsPiModel(m):
		return "pi"
	case store.IsOpencodeModel(m):
		return "opencode"
	case strings.HasPrefix(m, "commandcode/"):
		return "commandcode"
	case store.IsGrokModel(m):
		return "grok"
	case store.IsKimiModel(m):
		return "kimi"
	case store.IsAntigravityModel(m):
		return "antigravity"
	case store.IsMuseModel(m):
		return "muse"
	case store.IsCodexModel(m):
		return "codex"
	}
	return "claude"
}

// normalizeBackendName lowercases and checks a backend an MCP client names.
// Rust: normalize_backend_name.
func normalizeBackendName(backend string) (string, error) {
	n := strings.ToLower(strings.TrimSpace(backend))
	switch n {
	case "claude", "codex", "cursor", "opencode", "pi", "commandcode", "grok", "kimi", "antigravity", "muse":
		return n, nil
	}
	return "", invalidParams("backend must be one of claude, codex, cursor, opencode, pi, commandcode, grok, kimi, antigravity, muse (got '%s')", n)
}
