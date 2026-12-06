// Package secrets ports jean-core/src/chat/secrets.rs: secrets the user enters
// on a request_secret card (Jean MCP).
//
// The value never enters chat history, run logs, events, or model context. It
// goes to an owner-only file under <app_data>/secrets/; the agent gets only
// the path and reads it inside a shell command. No encryption: the agent's
// shell must read the plain value anyway.
//
// The file name is a UUIDv5 of the session and tool call ids, so the card
// finds its file again without an index, and no client-supplied id ever
// reaches a path. A <stem>.json file beside each value holds its label and
// ids (never the value) for the list_secrets card. Secrets are scoped to the
// project of the session's worktree. That scope is not a security wall: every
// agent runs as the same OS user and can read the folder.
//
// Wave 3b: internal/chat/backend/doc.go lists its owner and scope.
package secrets
