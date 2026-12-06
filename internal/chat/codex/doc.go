// Package codex is the Codex chat backend: turns through the shared
// `codex app-server` (subpackage server), crash recovery, approvals, goals,
// steering, and `codex exec` one-shots. Rust: chat/codex.rs, codex_server.rs,
// and the Codex parts of chat/commands.rs. See internal/chat/backend/doc.go
// for its place in the chat stack.
//
// Layout:
//   - backend.go: registration and the hooks this package installs.
//   - server/: the app-server process and JSON-RPC connection.
//   - transcript/: item normalization, plan tools, run-log parsing.
//   - internal/jv: serde_json::Value-style accessors for decoded JSON.
package codex
