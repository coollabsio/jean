# Jean Go rewrite (MyGo)

Status: in progress. Branch: `wild-wolf`.

## Goal

Replace the Rust core (`jean-core/`) and the Tauri shell (`src-tauri/`, `src-server/`) with Go.
The desktop shell uses [MyGo](https://mygo.run) (`github.com/egoist/mygo`). The React
frontend (`src/`) stays.

The Rust code stays in the repository as the reference implementation until the Go
version reaches parity. Do not change Rust code in this branch.

## Definition of done

1. `bun run go:status` reports 0 missing commands.
2. `bun run go:parity` reports no diff for every read-only command on a copy of a real
   data directory.
3. The desktop app (`bun run mygo:build`) and the headless server (`jean --headless`)
   pass the manual smoke test in native desktop, web access, and mobile width.
4. `src-tauri/`, `src-server/`, and `jean-core/` are deleted.

## Architecture

```
React (src/)  ── transport.ts ──┬── MyGo bridge: call("Jean.Invoke", cmd, args), on("jean:event")   (desktop)
                                └── WebSocket /ws  {type:"invoke"|"response"|"error"|"event"}      (web access)
                                              │
                                     internal/core.Dispatch(ctx, rt, cmd, args)
                                              │
                         internal/<module> handlers, registered with core.Register / core.Command
```

- One command registry serves both transports. This mirrors `dispatch_command()` in
  `jean-core/src/http_server/dispatch.rs`.
- One event stream. `core.Runtime.Emit(event, payload)` fans out to the MyGo window
  (`jean:event` with `{event, payload}`) and to every WebSocket client
  (`{type:"event", event, payload}`). This mirrors `RuntimeContext::emit`.
- Command names, argument names, payload shapes, event names, and file formats on disk
  stay identical to the Rust version. The Go app reads the same data directory
  (`com.jean.desktop`), so users keep their projects, sessions, and preferences.
- Top-level argument keys are normalized to camelCase before decoding. Go handlers
  declare camelCase `json` tags only. Rust accepted both forms through `field()`.

### Layout

| Path | Contents |
|---|---|
| `go.mod` | Module `github.com/coollabsio/jean` |
| `cmd/jean/` | Binary. Desktop (MyGo) by default, `--headless` for the server |
| `internal/core/` | Runtime (paths, events), command registry, argument decoding |
| `internal/server/` | HTTP server, WebSocket protocol, auth, static files |
| `internal/<module>/` | One package per Rust module (`preferences`, `projects`, `chat`, ...) |
| `mygo.config.ts` | MyGo app config (frontend dist, dev server, identifier) |

### Rules for porting a module

1. Read the Rust module and its dispatch arms. Keep names, JSON shapes, error strings,
   and file formats.
2. Register each command in an `init()` of the module package with `core.Command`.
3. Port the Rust tests that test behavior. Add a parity case when the command is
   read-only.
4. Run `go test ./internal/<module>/...` and `node scripts/go-port-status.mjs`.
5. Use `exec.Command` with `internal/platform.SilentCommand` (no console window on
   Windows) for all background processes.

## Phases

| Phase | Scope | Status |
|---|---|---|
| 0 | Foundation: core runtime, registry, WS server, MyGo shell, port tracker, parity harness, frontend bridge | done |
| 1 | Persistence: preferences (12/15), UI state, projects/worktrees storage (23/57 Projects), platform helpers | partly done |
| 2 | Git and projects (`projects/`, 42k lines Rust) | todo |
| 3 | Chat core: sessions, run logs, Claude CLI backend (`chat/`, 79k lines Rust) | todo |
| 4 | Other backends: Codex, OpenCode 1.x/2.x, PI, Cursor, Grok, Devin, Kimi, Muse, others | todo |
| 5 | Terminal (PTY), background tasks, MCP, auto-fix, browser | todo |
| 6 | Desktop-only shell commands (dialogs, clipboard, notifications, updater, SSH tunnels) | todo |
| 7 | Delete Rust and Tauri | todo |

Phase 2 to 5 can run in parallel. Each module is its own unit.

## Tools

| Command | What it does |
|---|---|
| `bun run go:status` | Ported vs. missing commands per Rust dispatch group (`--missing` lists names) |
| `bun run go:parity` | Starts the Rust server (`src-server/target/release/jean-server`) and the Go server on two copies of the data dir, runs `scripts/go-parity-cases.json` on both, and diffs the JSON. `--dirs sessions` also copies those dirs. `--only cmd,cmd` runs a subset |
| `bun run go:test` | `go vet ./... && go test ./...` |
| `bun run go:server` | Headless Go server (`--host`, `--port`, `--token`, `--no-token`) |
| `bun run mygo:dev` / `mygo:build` | MyGo desktop app (needs a display; Linux needs WebKitGTK 4.1) |

The Go server logs `unported command: <name>` for each command the UI calls that Go does not have yet. Use it to pick the next commands to port.

## Startup commands not ported yet

The web UI boots against the Go server and lists projects. At boot it also calls these unported commands
(measured 2026-12-05): `check_*_cli_installed` and `detect_*_in_path` for every backend, `get_unread_session_count`,
`get_app_data_dir`, `set_app_focus_state`, `set_all_worktrees_for_polling`, `set_pr_worktrees_for_polling`,
`list_pending_wakeups`, `check_resumable_sessions`, `cleanup_old_recovery_files`, `check_server_update`.

## Known gaps in the desktop shell (phase 6)

- The frontend still imports Tauri APIs that do not exist in MyGo: `@tauri-apps/api/window`, `webview` (zoom),
  `plugin-dialog`, `plugin-updater`, `plugin-clipboard-manager`, `plugin-opener`, `plugin-fs`, `plugin-process`.
  Each needs a Go command (or a `mygo-runtime` call) and a frontend change.
- `convertFileSrc` (local images in the desktop window) needs a MyGo custom protocol handler in place of Tauri's asset protocol.
- `containNativeUnlisten` in `src/lib/transport.ts` is probably dead now (the bridge's unlisten cannot throw).

## Extension hooks left by ported modules

- `preferences.RegisterCLISourceDetector`: each CLI module registers its detector (switch CLI source to `path`, issue #387).
- `preferences.OnBeforeSave` / `OnAfterSave`: Sentry region cache, WSL config cache, Jean MCP socket resync.
- `projects.SetBaseSessionRestorer`: the chat module installs it to restore base sessions.

## Package rules (all workers)

- **No import cycles.** Rust modules call each other freely; Go packages cannot. Lower packages never
  import higher ones. Order, low to high: `core`, `platform` → `preferences`, `chat/registry`, `chat/mcp`,
  `chat/model` → `projects`, `cli/*` → `integrations/*` → chat storage and backends → `chat` (orchestrator),
  `terminal`, `mcpserver`, `server` extras. When a low package must call up (for example `projects`
  removing a project must stop its chat runs), it exposes a hook (`SetXxx(func...)` or an exported
  `var Xxx func(...)`) and the higher package installs it in `init()`. Existing hooks:
  `preferences.RegisterCLISourceDetector`, `preferences.OnBeforeSave/OnAfterSave`, `projects.SetBaseSessionRestorer`.
- **CLI packages** (`internal/cli/<name>`) each export `ResolveBinary(rt *core.Runtime) string` (Rust
  `resolve_<name>_binary`), plus `ResolveAvailableBinary` where Rust has it. Chat backends call these.
- **Desktop-only commands** (dialogs, clipboard, file reads, window control, opener) use
  `core.CommandLocal` / `core.RegisterLocal`. They live under `internal/desktop/...`, which only
  `cmd/jean` imports. Over WebSocket they answer `Unknown command`.
- **Shared module versions** are pinned in `go.mod` (pty, x/image, go-toml/v2, yaml.v3, coder/websocket,
  x/sys). Workers do not run `go get`. A missing module goes in the report as `NEEDS-DEP: <module>`.
- **Lifecycle**: `core.OnStart(fn)` for pollers, startup scans and recovery; `core.OnStop(fn)` for
  exit cleanup. Both binaries run them (`RunStartHooks` / `RunStopHooks`). Never start goroutines
  from `init()`.
- **Helper processes**: a module that relaunches Jean as a helper (`--jean-pi-rpc-host`,
  `--jean-claude-host`, `--jean-grok-acp-host`, `--jean-kimi-acp-host`, `--jean-muse-msp-host`,
  `--jean-mcp-stdio`) registers `core.RegisterHostMode(flag, fn)`. Both binaries call
  `core.RunHostMode` first. Use `proc` (chat-proc) to find the current executable.
- **Events**: `rt.Emit(name, payload)` with the Rust event name and payload shape.
  `rt.EmitCacheInvalidation(keys...)` for `emit_cache_invalidation`.

## Wave 2 ownership (one worker per row; edit only your paths)

| Worker | Go paths | Rust reference |
|---|---|---|
| chat-model | `internal/chat/model` | `chat/types.rs` (+ shared enums the CLI/chat code uses) |
| chat-leaf | `internal/chat/registry`, `internal/chat/mcp` | `chat/registry.rs`, `chat/mcp_external.rs`, `chat/mcp_auth.rs` |
| cli-claude | `internal/cli/claude` | `claude_cli/` |
| cli-codex | `internal/cli/codex` | `codex_cli/` |
| cli-opencode-cursor | `internal/cli/opencode`, `internal/cli/cursor` | `opencode_cli/`, `cursor_cli/` |
| cli-grok-kimi | `internal/cli/grok`, `internal/cli/kimi` | `grok_cli/`, `kimi_cli/` |
| cli-devin-commandcode | `internal/cli/devin`, `internal/cli/commandcode` | `devin_cli/`, `commandcode_cli/` |
| cli-gh-glab | `internal/cli/gh`, `internal/cli/glab` | `gh_cli/`, `glab_cli/` |
| cli-small | `internal/cli/pi`, `muse`, `antigravity`, `coderabbit` | `pi_cli/`, `muse_cli/`, `antigravity_cli/`, `coderabbit_cli/` |
| app-misc | `internal/appcmds`, `internal/cliupdate`, `internal/serverupdate` | `lib.rs` commands not in preferences, `cli_update/`, `server_update/`, `prerequisites.rs`, `qwencloud.rs`, `version.rs` |
| integrations-github | `internal/integrations/github` | `projects/github_issues.rs`, `github_discussions.rs`, `github_actions.rs`, `pr_status.rs` |
| integrations-trackers | `internal/integrations/{linear,plane,sentry,gitlab}` | `projects/linear_issues.rs`, `plane_issues.rs`, `sentry_issues.rs`, `gitlab_issues.rs` |
| projects-2 | `internal/projects` | rest of `projects/` that does not need chat: `git_status.rs`, `git_log.rs`, `checkpoints.rs`, `diff_viewed.rs`, `saved_contexts.rs`, `servers.rs`, `unmanaged_worktrees.rs`, `provider.rs`, `multi_model_prompt.rs`, `release_notes.rs`, more of `git.rs`/`commands.rs` |
| desktop-shell | `internal/desktop` + frontend dialog/opener/fs/clipboard/app/process/updater/path call sites | `src-tauri/src/desktop_commands.rs`, `platform/notifications.rs`, `remote_install.rs`, `http_server.rs` |
| desktop-window | `internal/desktop/window`, `cmd/jean/main.go` + frontend window/webview call sites | `src-tauri/src/traffic_lights.rs`, `platform/linux_webkit.rs`, `windows_webview.rs`, `tauri.conf.json` |
| desktop-ssh | `internal/desktop/sshtunnel` | `src-tauri/src/ssh_tunnel/` |
| desktop-browser | `internal/desktop/browser` + `src/components/browser/*` call sites | `src-tauri/src/browser/` |

Wave 2 result: 368/537 commands, parity 38/38 (34 with data). Reports: `docs/go-rewrite/decisions.tsv`.

## Wave 3a ownership (chat foundation + modules outside chat)

The chat backends all share `coalesce`, `detached`, `tail`, `extra_args`, `storage` and `run_log`, so
those are ported first. Backends and the orchestrator follow in wave 3b on a compiled base.

| Worker | Go paths | Rust reference |
|---|---|---|
| chat-proc | `internal/chat/proc` | `chat/coalesce.rs`, `detached.rs`, `tail.rs`, `extra_args.rs`, `jean_mcp::child_depth_env` |
| chat-store | `internal/chat/store` | `chat/storage.rs`, `run_state_index.rs`, `run_log.rs` (+ the `commands.rs` helpers they call) |
| chat-files | `internal/chat/files` | pasted image/text/file, `read_file_*`, `write_file_content`, `read_plan_file`, saved-context file commands in `chat/commands.rs` |
| terminal | `internal/terminal` | `terminal/` |
| agent-browser | `internal/agentbrowser` | `agent_browser/` |
| opinionated | `internal/opinionated` | `opinionated/` |
| opencode-server | `internal/opencodeserver` | `opencode_server/` |
| background | `internal/background` | `background_tasks/` |
| server-rest | `internal/server`, `internal/jeanmcp`, `internal/desktop/httpserver.go` | rest of `http_server/` (`/api/init`, files, commit jobs, status, bind hosts, token), `jean_mcp_config.rs` |

Rules added for wave 3:
- **Backend parsers register up.** `run_log.rs` calls every backend's `parse_*_run_to_message`. In Go,
  `store` exposes `RegisterBackendLog(backend, BackendLog{Parse, HasVisibleArtifacts})`; each backend
  installs it in `init()`. Same pattern for any other "call every backend" switch.
- **Chat calls from lower packages go through hooks** (`terminal` naming a session, `background`
  firing wakeups, `opencodeserver` reading incomplete turns): the lower package exposes `SetXxx`, the
  chat package installs it in wave 3b.

Wave 3b (after 3a): chat backends (claude+host+permissions, codex+codex_server, opencode+v2,
cursor, pi, grok, kimi+acp_permissions, muse, devin+protocol+permissions, antigravity+commandcode),
the orchestrator (`chat/commands.rs` split by group: sessions, messaging, queue/steer, naming/handoff/
delegation/wakeup, native history, secrets, search/usage), `jean_mcp_core/socket/stdio`, `auto_fix`,
projects commands that need chat (create/delete worktree, PR/commit/review with AI).

Wave 3 result: 537/537 commands ported; `go test ./...`, parity (53 cases) and vitest pass.
Integration pass after wave 3:
- **Shared helpers live low.** `core.NewUUID`, `core.Ptr`, `core.NowSecs`, `core.OptionalString`,
  `core.CommandRequired`, `platform.Exists/IsFile/Lossy`, `store.AppendSyntheticReply`,
  `projects.SanitizeFolderName`. Do not copy them into a package.
- **Encoding.** `Dispatch` results and `rt.Emit` payloads do not escape `<`, `>`, `&` (serde).
- **Headless args.** `app.ParseCLIArgs` ports Rust `parse_cli_args_from` (env first, unknown flags
  ignored). The saved `http_server_token` is reused and a generated one is saved; `--token` is not.
- **Killed children.** After a kill, Go `Wait` waits for output pipes that a grandchild can hold
  (Rust's `Child::wait` closes stdin first). Use `platform.KillAndReap` or set `cmd.WaitDelay`.
- **Jean MCP build mode.** `jeanmcp.BuildMode` is `dev` unless the release build sets `prod`
  (`bun run mygo:build`). The parity harness gives each server its own temp HOME: a server started
  with the real HOME rewrites the real CLI MCP configs.
- **Linux file drop.** WebKitGTK gives no `Files` for file-manager drags, so MyGo's drop events never
  fire. `internal/desktop/window/file_drop_linux.go` claims GTK `text/uri-list` drops and emits
  `linux-file-drop` in CSS pixels.

## Desktop command contract (desktop-shell implements, frontend uses)

All are `core.CommandLocal`. Argument keys camelCase. They replace Tauri plugin calls.

| Command | Args | Result | Replaces |
|---|---|---|---|
| `dialog_open` | `title?, directory?, multiple?, defaultPath?, filters?: [{name, extensions}]` | `string \| null`, or `string[] \| null` when `multiple` | `plugin-dialog` `open` |
| `dialog_save` | `title?, defaultPath?, filters?` | `string \| null` | `plugin-dialog` `save` |
| `dialog_ask` | `title?, message, kind?: info\|warning\|error, okLabel?, cancelLabel?` | `boolean` | `plugin-dialog` `ask`/`confirm` |
| `dialog_message` | `title?, message, kind?` | `null` | `plugin-dialog` `message` |
| `opener_open_url` | `url` | `null` | `plugin-opener` `openUrl` |
| `opener_open_path` | `path` | `null` | `plugin-opener` `openPath` |
| `opener_reveal_path` | `path` | `null` | `plugin-opener` `revealItemInDir` |
| `clipboard_write_image` | `pngBase64` | `null` | `plugin-clipboard-manager` `writeImage` |
| `fs_read_file_base64` | `path` | `string` | `plugin-fs` `readFile` (dropped files) |
| `app_get_version` | — | `string` | `api/app` `getVersion` |
| `app_relaunch` / `app_exit` | — / `code?` | `null` | `plugin-process` |
| `path_home_dir` | — | `string` | `api/path` `homeDir` |
| `updater_check` | — | `{version, notes, date} \| null` | `plugin-updater` `check` |
| `updater_install` | — | `null`; emits `updater:progress` `{downloaded, total}` | `downloadAndInstall` |

Window control in the page uses MyGo's runtime (`globalThis.mygo.window`, enabled by
`mygo.BindWindowControls()`), not commands.

## Risks

- MyGo is pre-1.0 (v0.11.1). API changes are likely.
- Linux needs WebKitGTK 4.1 for the desktop app. The headless server needs nothing.
- The Go app and the Rust app share one data directory. Do not run both at once.
