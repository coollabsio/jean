# Wave 3b brief (read this before your own scope)

Jean (Rust `jean-core/` + Tauri) is being rewritten in Go on MyGo in this worktree
(`/root/jean/jean/wild-wolf`, branch `wild-wolf`). Rust is the read-only reference: never edit
`jean-core/`, `src-tauri/`, `src-server/`. 423 of 537 commands are ported. Wave 3b ports the
chat stack and the commands that depend on it, with about 20 workers in parallel.

## Read first

1. `internal/chat/backend/doc.go`: the contract and the ownership table. Your package, Rust
   files, commands, the interfaces you implement, and the hooks you install are listed there.
   Port exactly your commands: every missing command has exactly one owner.
2. `docs/go-rewrite/PLAN.md`: Package rules (no import cycles, lifecycle hooks
   `core.OnStart`/`core.OnStop`, helper processes `core.RegisterHostMode`, events).
3. The packages you build on (all compiled and tested). Read their exported API before you write
   a helper; do not duplicate:
   - `internal/chat/backend`: `Backend` and capabilities, registry, `TurnRequest`/`TurnResult`,
     seams (`QueueService`, `Send`, `SpawnNaming`), `Events` emitter and payload types, host
     socket helpers, `ExtractJSONObject`, `RunOneShot`, `ResolveMagicPromptBackend`.
   - `internal/chat/model`: every `types.rs` type with serde-exact JSON. Use `model.MarshalPretty`
     for files and `model.MarshalCompact` where bytes must match Rust.
   - `internal/chat/store`: session files, metadata, run logs (`RunLogWriter`, `StartRun`),
     recovery, `RegisterBackendLog`, `ExtractImagePaths`, `ResolveDefaultBackend`,
     `DefaultExecutionPolicy`, `EmitSessionsCacheInvalidation`.
   - `internal/chat/proc`: chunk coalescer, detached spawn, NDJSON tailer, extra CLI args, MCP
     depth env.
   - `internal/chat/registry` (process/cancel registry and hooks), `internal/chat/mcp`,
     `internal/cli/*` (`ResolveBinary` and friends), `internal/agentbrowser`, `internal/jeanmcp`,
     `internal/opencodeserver`, `internal/terminal`, `internal/background`, `internal/projects`,
     `internal/integrations/*`, `internal/preferences`, `internal/platform`, `internal/core`.
4. AGENTS.md sections for your area (PI CLI JSON format, OpenCode 1.x/2.x, Claude CLI mid-turn
   steering, Claude CLI JSON schema pattern, Adding a New AI Backend).

## Rules

- **Edit only your own packages** (listed in your brief). Do not edit `internal/chat/backend`,
  `internal/modules`, go.mod/go.sum, other packages, `src/`, or Rust. The package directories and
  their blank imports in `internal/modules/modules.go` already exist.
- **Contract gaps.** If the `backend` contract lacks something you need, do not change it and do
  not import another backend or slice. Work around it inside your package if that is clean.
  Otherwise put a line `CONTRACT-GAP: <what> <why>` in your report and stub the call site with a
  clear error. If a lower package lacks an export, report `NEEDS-EXPORT: <pkg> <what>`.
- **Same behavior as Rust**: command names, argument names (`Missing field: <snake_name>` errors —
  see the `command` helper pattern in `internal/projects/commands.go`), JSON results, files on
  disk, CLI arguments and environment, events and their payloads, cache invalidations, error
  strings. Where Go cannot match byte for byte, say so under Deviations.
- **Security.** Commands come from WebSocket clients. Validate ids and paths as Rust does; report
  any gap you find in Rust with a severity, and fix gaps your port would add.
- **No `go get`.** A missing module goes in the report as `NEEDS-DEP: <module>`.
- **Verify only your packages** (`go vet` and `go test -race` on them, plus
  `CGO_ENABLED=0 GOOS=windows go build` and `GOOS=darwin` on them). Other workers are mid-edit, so
  `go build ./...` and `bun run go:status` may fail for reasons that are not yours.
- **Tests.** Port the Rust tests that test behavior. Drive backends with fake CLI scripts (see how
  `internal/cli/*` and `internal/opencodeserver` tests use fake binaries) and temp data dirs. No
  network, never the real data dir (`~/.local/share/com.jean.desktop` is read-only for you).
  Break the code on purpose once to prove a test fails, then restore it.
- **Large scope.** You may split your work across subagents (`pstack:poteto-agent`, model opus)
  that each own separate files in your package, as earlier workers did. You stay responsible for
  integration and the report.
- **Do not commit.**

## Report

Commands ported; commands skipped (why); interfaces implemented and hooks installed; exported
API; `CONTRACT-GAP`/`NEEDS-EXPORT`/`NEEDS-DEP` lines; deviations; security findings; test summary
lines.
