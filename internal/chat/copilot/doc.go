// Package copilot is the GitHub Copilot CLI chat backend: it drives
// `copilot --acp --stdio` (Agent Client Protocol v1), answers its permission
// requests through the shared ACP approval bridge (internal/chat/acp), and
// rebuilds Copilot run history.
// Ownership and scope: internal/chat/backend/doc.go.
package copilot
