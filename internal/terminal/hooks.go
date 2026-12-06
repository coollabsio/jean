package terminal

import "github.com/coollabsio/jean/internal/core"

// Hooks into chat code, which sits above this package. Chat packages install
// them from init(). Until a hook is installed, the feature behaves as in Rust
// when the data it needs is missing.

var (
	nameSession          func(rt *core.Runtime, sessionID, prompt string)
	buildTerminalContext func(rt *core.Runtime, sessionID, worktreeID string, includeRecap bool) string
)

// SetSessionNamer installs chat::trigger_terminal_session_naming. It is
// called once per instrumented terminal, in its own goroutine, with the first
// prompt the CLI reported. Not installed: sessions are not named.
func SetSessionNamer(fn func(rt *core.Runtime, sessionID, prompt string)) {
	nameSession = fn
}

// SetTerminalContextBuilder installs
// chat::context_instructions::build_combined_terminal_context_content: the
// Markdown with Jean's instructions and loaded context for a session.
// Not installed: prepare_backend_terminal_context returns an error, and the
// frontend starts the CLI without Jean context.
func SetTerminalContextBuilder(fn func(rt *core.Runtime, sessionID, worktreeID string, includeRecap bool) string) {
	buildTerminalContext = fn
}
