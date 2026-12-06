// Package preferences is the Go port of the Rust preferences and UI state
// commands (jean-core/src/lib.rs, jean-core/src/ui_client_state.rs). See
// docs/go-rewrite/PLAN.md.
//
// The structs, their serde defaults, and the default magic prompts are
// generated from the Rust source. Regenerate after a Rust change:
//
//	go generate ./internal/preferences/
package preferences

//go:generate go run ./gen
