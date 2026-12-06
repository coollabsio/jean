// Package devin is the Devin chat backend: it drives `devin acp` (Agent
// Client Protocol v1) for local and cloud sessions, answers its permission
// requests through the Codex command-approval UI, and rebuilds Devin run
// history. Rust: chat/devin.rs, devin_protocol.rs, devin_permissions.rs.
// Ownership and scope: internal/chat/backend/doc.go.
package devin
