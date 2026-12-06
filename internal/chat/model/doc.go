// Package model holds the chat data model shared by chat storage, the run
// log, every chat backend, and the chat orchestrator. It is the Go port of
// jean-core/src/chat/types.rs (plus AcpPermissionRequest). See
// docs/go-rewrite/PLAN.md.
//
// Every type encodes and decodes like serde does in the Rust app, so session
// files written by either app load in the other. Use MarshalPretty (files) and
// MarshalCompact (events, command results) for byte-identical output; plain
// json.Marshal escapes <, >, & and U+2028, which serde_json does not.
//
// types_gen.go is generated from the Rust source by ./gen. The goldens in
// testdata come from the Rust code itself: see testdata/rustdump/regen.sh.
package model

//go:generate go run ./gen
