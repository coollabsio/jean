// Package acpwire holds the shared ACP v1 client pieces used by the Devin,
// Kiro and Copilot backends: JSON helpers, the stdout line reader, session/update
// parsing and history, prompt and MCP request building, and the JSON-RPC
// connection that drives one turn.
// Ownership and scope: internal/chat/backend/doc.go.
package acpwire
