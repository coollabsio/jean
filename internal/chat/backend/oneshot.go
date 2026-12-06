package backend

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
)

// OneShotRequest is one prompt with no chat session. "" means Rust's None.
type OneShotRequest struct {
	Prompt string
	Model  string
	// JSONSchema asks for structured output. Backends with a native schema
	// option use it (Claude --json-schema, Codex --output-schema, Grok and
	// Antigravity --json-schema, OpenCode 1.x format); the others add it to
	// the prompt or ignore it. Callers decode the reply with
	// ExtractJSONObject, never with a bare json.Unmarshal.
	JSONSchema string
	WorkingDir string
	// Effort is the caller's reasoning effort string ("low", "medium",
	// "high", ...). Backends without an effort option ignore it.
	Effort string
	// CustomProfileName is the Claude CLI profile
	// (claude::apply_custom_profile_settings / apply_custom_profile_env).
	CustomProfileName string
	// ExecutionMode is passed to backends that need one; Command Code
	// naming uses "plan".
	ExecutionMode string
	Claude        ClaudeOneShotOptions
}

// ClaudeOneShotOptions are the Claude CLI flags that differ between one-shot
// callers (naming, context summary, PR/commit/review/release notes,
// checkpoint restore).
type ClaudeOneShotOptions struct {
	// Tools is --tools: nil omits the flag, "" disables every tool.
	Tools *string
	// AllowedTools are --allowedTools values (naming with attachments: Read).
	AllowedTools []string
	// AddDirs are --add-dir values (naming with attachments).
	AddDirs []string
	// MaxTurns is --max-turns; 0 uses the Claude backend's default.
	MaxTurns int
	// PermissionMode is --permission-mode ("plan" for summaries); "" omits it.
	PermissionMode string
}

// RunOneShot runs req on backend b, or on Claude when b has no one-shot
// support. Rust has the same fallthrough: every magic-prompt dispatcher
// ends in a Claude CLI spawn, and resolve_magic_prompt_backend maps Devin
// to Claude.
func RunOneShot(ctx context.Context, rt *core.Runtime, b model.Backend, req OneShotRequest) (string, error) {
	shot, err := Capability[OneShotter](b)
	var unsupported *UnsupportedError
	if errors.As(err, &unsupported) && b != model.BackendClaude {
		shot, err = Capability[OneShotter](model.BackendClaude)
	}
	if err != nil {
		return "", err
	}
	return shot.OneShot(ctx, rt, req)
}

// ResolveMagicPromptBackend picks the backend of a magic-prompt one-shot:
// the per-operation backend from preferences (magicBackend, "" for none),
// else the project default, else the global default, else Claude. Devin
// resolves to Claude: it has no one-shot path. Rust:
// resolve_magic_prompt_backend.
func ResolveMagicPromptBackend(rt *core.Runtime, magicBackend string, worktreeID *string) model.Backend {
	switch magicBackend {
	case "opencode":
		return model.BackendOpencode
	case "cursor":
		return model.BackendCursor
	case "pi":
		return model.BackendPi
	case "commandcode":
		return model.BackendCommandcode
	case "grok":
		return model.BackendGrok
	case "kimi":
		return model.BackendKimi
	case "devin", "claude":
		return model.BackendClaude
	case "antigravity":
		return model.BackendAntigravity
	case "muse":
		return model.BackendMuse
	case "codex":
		return model.BackendCodex
	}
	if b := store.ResolveDefaultBackend(rt, worktreeID); b != model.BackendDevin {
		return b
	}
	return model.BackendClaude
}

// ExtractJSONObject returns the JSON reply in text: the whole trimmed text
// when it parses, else the span from the first '{' to the last '}' when
// that parses. label names the backend in the error ("Muse", "Kimi").
// Rust: muse::extract_json_object (also used by OpenCode 2.x) and the
// identical kimi::extract_json_object.
func ExtractJSONObject(text, label string) (string, error) {
	trimmed := strings.TrimSpace(text)
	if json.Valid([]byte(trimmed)) {
		return trimmed, nil
	}
	start := strings.IndexByte(trimmed, '{')
	end := strings.LastIndexByte(trimmed, '}')
	if start < 0 || end < 0 {
		return "", fmt.Errorf("No JSON object found in %s response", label)
	}
	if end < start {
		// Rust slices trimmed[start..=end] here and panics; report it as
		// no object instead.
		return "", fmt.Errorf("No JSON object found in %s response", label)
	}
	candidate := trimmed[start : end+1]
	var v any
	if err := json.Unmarshal([]byte(candidate), &v); err != nil {
		return "", fmt.Errorf("Invalid JSON object in %s response: %v", label, err)
	}
	return candidate, nil
}
