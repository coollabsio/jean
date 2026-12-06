// Package proc holds the process and stream helpers every chat backend
// shares. It ports jean-core/src/chat/coalesce.rs (ChunkCoalescer,
// FlushBeforeRead), detached.rs (detached spawns, host executable), tail.rs
// (NdjsonTailer, poll intervals), extra_args.rs (user CLI flags per backend)
// and jean_mcp::child_depth_env.
package proc
