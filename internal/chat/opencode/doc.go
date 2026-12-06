// Package opencode is the OpenCode chat backend: turns, one-shots, steering,
// resume, permission replies and question answers on the shared
// `opencode serve` server (internal/opencodeserver). Every entry point
// branches on the server's API generation: v1_*.go port the 1.x HTTP+SSE
// API (Rust chat/opencode.rs), v2_*.go the 2.x /api inbox and event stream
// (Rust chat/opencode_v2/). The two never call each other; common.go holds
// what both use.
package opencode
