// Package transcript turns Codex app-server items into Jean tool calls and
// content blocks, collapses CodexPlan tools, and rebuilds assistant messages
// from Codex run logs. The live turn loop (package codex) and the
// history parser share these helpers so both render a turn the same way.
package transcript
