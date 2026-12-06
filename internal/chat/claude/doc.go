// Package claude is the Claude CLI chat backend: chat turns as detached
// `claude --print` runs (or through the steerable Claude host), tailed from
// the run log; Claude one-shots for every magic prompt; live permission
// prompts for Supervised runs; and the --jean-claude-host helper process.
// It ports jean-core/src/chat/claude.rs, claude_host.rs,
// claude_permissions.rs and the Claude parts of chat/commands.rs. See
// internal/chat/backend/doc.go for its scope.
package claude
