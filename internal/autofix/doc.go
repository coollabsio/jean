// Package autofix is Mr. Robot: it scans the GitHub issues of projects with
// auto-fix settings, creates a worktree per selected issue, starts a planning
// investigation in it, and (optionally) approves the plan and runs it with
// Full access. Rust: jean-core/src/auto_fix/.
//
// Runtime state (scan timing, failures, activity, pending yolo starts) lives
// in memory only, as in Rust: a restart clears it.
//
// Calls into other wave 3b packages go through core.Dispatch by command name
// (create_worktree, start_background_investigation, set_session_*,
// mark_plan_approved, broadcast_session_setting, clear_message_queue,
// cancel_chat_message) and backend.Send, so this package imports no
// orchestrator slice.
package autofix
