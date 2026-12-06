// Package terminal runs PTY terminals and handles their
// events, run and package scripts, listening ports, run environments, and the
// lifecycle signals of backend CLIs running in a terminal.
//
// Events: terminal:started {terminal_id, cols, rows},
// terminal:output {terminal_id, data}, terminal:stopped {terminal_id,
// exit_code, signal}, and terminal:working / terminal:attention /
// terminal:idle {sessionId}.
//
// Session naming and terminal context reach this package through hooks
// (hooks.go) that the chat orchestrator installs.
package terminal
