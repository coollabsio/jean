// Package naming names sessions and worktree branches from a session's
// first message, and saves context summaries of sessions. Both run as
// magic-prompt one-shots through backend.RunOneShot. It installs the
// backend.SetNamer seam and terminal.SetSessionNamer, and registers
// regenerate_session_name and generate_context_from_session.
package naming
