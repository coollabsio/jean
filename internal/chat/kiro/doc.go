// Package kiro is the Kiro chat backend: it drives `kiro-cli acp
// --agent-engine=v3` (Agent Client Protocol v1), answers its permission
// requests through the shared ACP approval bridge (internal/chat/acp), and
// rebuilds Kiro run history.
// Ownership and scope: internal/chat/backend/doc.go.
package kiro
