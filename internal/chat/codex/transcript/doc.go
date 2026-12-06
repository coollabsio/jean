// Package transcript turns Codex app-server items into Jean tool calls and
// content blocks, collapses CodexPlan tools, and rebuilds assistant messages
// from Codex run logs. Rust: the item, plan and error helpers of
// chat/codex.rs, codex_run_log_has_visible_assistant_artifacts and
// parse_codex_run_to_message. The live turn loop (package codex) and the
// history parser share these helpers so both render a turn the same way.
package transcript
