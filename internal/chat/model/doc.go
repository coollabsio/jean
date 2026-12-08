// Package model holds the chat data model shared by chat storage, the run
// log, every chat backend, and the chat orchestrator. See
// docs/developer/architecture-guide.md (Go Backend).
//
// Every type encodes and decodes the same JSON as earlier Jean versions, so
// session files they wrote still load and they can read files written now.
// Use MarshalPretty (files) and MarshalCompact (events, command results) for
// byte-identical output; plain json.Marshal escapes <, >, & and U+2028,
// which that format does not.
//
// The goldens in testdata record that format.
package model
