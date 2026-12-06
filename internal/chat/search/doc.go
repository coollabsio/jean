// Package search ports jean-core/src/chat/search.rs (search_session_messages)
// and usage_summary.rs (get_usage_summary).
//
// Session metadata never carries message content: the text lives in per-run
// JSONL logs. The search is two-phase. Each session first goes through a
// cheap gate: the user prompts stored in metadata (no extra I/O) and a raw
// substring scan of the run logs (no JSON parsing). Only a session that clears
// the gate is parsed through store.LoadSessionMessages, which reuses the
// per-backend history parsers.
//
// Wave 3b: internal/chat/backend/doc.go lists its owner and scope.
package search
