# Architecture Guide

High-level architecture and mental models for Jean. Jean is a desktop app with a Go core and a React frontend. The desktop shell uses [MyGo](https://mygo.run) (`github.com/egoist/mygo`). The same Go core also runs as a headless server for web access.

## Philosophy

1. **Clarity over Cleverness** - Predictable patterns over magic
2. **AI-Friendly Architecture** - Clear patterns that AI agents can follow
3. **Performance by Design** - Patterns that prevent common performance pitfalls
4. **Security First** - Built-in security patterns for file system operations
5. **Extensible Foundation** - Easy to add new features without refactoring

## Go Backend

### Architecture

```
React (src/)  ── src/lib/transport.ts ──┬── MyGo bridge: call("Jean.Invoke", cmd, args), on("jean:event")   (desktop)
                                        └── WebSocket /ws  {type:"invoke"|"response"|"error"|"event"}      (web access)
                                                      │
                                             core.Dispatch(ctx, rt, cmd, args)
                                                      │
                                   internal/<module> handlers, registered in init()
```

- One command registry serves both transports. `cmd/jean/main.go` binds one MyGo service, `Jean.Invoke`, that calls `core.Dispatch`. The WebSocket server (`internal/server/ws.go`) calls the same function.
- One event stream. `rt.Emit(event, payload)` sends each event to the MyGo window (`jean:event` with `{event, payload}`) and to every WebSocket client (`{type:"event", event, payload}`).
- The frontend calls `invoke` and `listen` from `@/lib/transport`. The desktop bridge is `src/lib/native-bridge.ts`.
- The data directory is `com.jean.desktop` under the user data directory (`core.RuntimeFromEnvironment`). `JEAN_DATA_DIR` overrides it.

### Package layout

| Path                                       | Contents                                                                                                                                                                                         |
| ------------------------------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `go.mod`                                   | Module `github.com/coollabsio/jean`                                                                                                                                                              |
| `mygo.json`                                | MyGo app config: identifier, dev server, frontend build command                                                                                                                                  |
| `webdist.go`                               | Package `jean`: embeds the built frontend (`dist/`) for the window and Web Access. The server serves `JEAN_DIST_DIR` instead when set                                                            |
| `cmd/jean/`                                | Desktop app (MyGo window). `jean --headless` runs the web access server only                                                                                                                     |
| `cmd/jean-server/`                         | Headless server binary, with no webview dependency                                                                                                                                               |
| `internal/app/`                            | Startup: CLI args (`ParseCLIArgs`), `RunHeadless`                                                                                                                                                |
| `internal/core/`                           | Runtime (data paths, events), command registry, lifecycle hooks, helper-process modes                                                                                                            |
| `internal/server/`                         | HTTP server, WebSocket protocol, auth, file routes, event replay                                                                                                                                 |
| `internal/modules/`                        | Blank imports of every module package, so their `init()` functions run                                                                                                                           |
| `internal/platform/`                       | OS helpers: processes, CLI detection, WSL, atomic writes                                                                                                                                         |
| `internal/preferences/`                    | App preferences and UI state                                                                                                                                                                     |
| `internal/projects/`                       | Projects, worktrees, git. `aiops/` (PR, commit, review with AI) and `chatops/` (worktree lifecycle that needs chat)                                                                              |
| `internal/chat/`                           | Chat orchestrator (send, cancel, resume, prompts). Subpackages: `model`, `store`, `registry`, `proc`, `queue`, `sessions`, `naming`, `files`, `mcp`, `backend`, and one package per chat backend |
| `internal/cli/<name>/`                     | CLI install, status, auth, and binary resolution per backend (`claude`, `codex`, `gh`, ...)                                                                                                      |
| `internal/integrations/`                   | GitHub, GitLab, Gitea (also Forgejo and Codeberg), Linear, Plane, Sentry                                                                                                                         |
| `internal/terminal/`                       | PTY terminals                                                                                                                                                                                    |
| `internal/background/`                     | Git and PR polling, focus state                                                                                                                                                                  |
| `internal/autofix/`                        | Mr. Robot                                                                                                                                                                                        |
| `internal/mcpserver/`, `internal/jeanmcp/` | Jean MCP server, and MCP config install for the CLIs                                                                                                                                             |
| `internal/desktop/`                        | Desktop-only commands: dialogs, opener, clipboard, updater, window, embedded browser, SSH tunnels                                                                                                |

`internal/chat/backend/doc.go` lists each chat backend package, the interfaces it implements, and the hooks it installs.

### Commands

- Register a command once, in an `init()` of its package, with `core.Command` (typed args), `core.CommandRequired` (typed args plus required argument names), or `core.Register` (raw JSON). There is no second registration for web access.
- Add a blank import of a new package to `internal/modules/modules.go`. `cmd/jean` imports the desktop packages itself.
- `core.Dispatch` changes top-level argument keys to camelCase before it decodes them. Declare camelCase `json` tags on argument structs. `CommandRequired` takes the required names in snake_case and returns `Missing field: <name>` when one is absent.
- Persisted structs (`AppPreferences`, `UIState`) keep snake_case `json` tags.
- An unknown command returns `Unknown command: <name>`. The frontend checks for this text to detect older servers.
- Mutations that other clients must see call `rt.EmitCacheInvalidation(keys...)`. This emits `cache:invalidate`.

### Package rules

- **No import cycles.** Lower packages never import higher ones. Order, low to high: `core`, `platform` → `preferences`, `chat/registry`, `chat/mcp`, `chat/model` → `projects`, `cli/*` → `integrations/*` → chat storage and backends → `chat` (orchestrator), `terminal`, `mcpserver`, `server` extras.
- **Up-calls use hooks.** When a low package must call up, it exposes a hook (`SetXxx(func...)` or an exported `var Xxx func(...)`). The higher package installs it in `init()`. Examples: `preferences.RegisterCLISourceDetector`, `preferences.OnBeforeSave` / `OnAfterSave`, `github.SetForge`, `projects.SetBaseSessionRestorer`, `terminal.SetSessionNamer`, `background.SetWakeupFirer`.
- **Backend parsers register up.** `store.RegisterBackendLog(backend, store.BackendLog{...})` installs a backend's run-log parser. Each backend calls it from `init()`. Use the same pattern for any other "call every backend" switch.
- **CLI packages** (`internal/cli/<name>`) export `ResolveBinary(rt *core.Runtime) string`. Chat backends call it to find the binary.
- **Desktop-only commands** (dialogs, clipboard, file reads, window control, opener) use `core.CommandLocal` or `core.RegisterLocal`. They live under `internal/desktop/...`, which only `cmd/jean` imports. Over WebSocket they return `Unknown command`.
- **Module versions** are pinned in `go.mod`. Do not add a dependency without a reason.
- **Lifecycle.** Use `core.OnStart(fn)` for pollers, startup scans, and recovery. Use `core.OnStop(fn)` for exit cleanup. Both binaries run them (`RunStartHooks`, `RunStopHooks`). Do not start goroutines from `init()`.
- **Helper processes.** A module that relaunches Jean as a helper registers `core.RegisterHostMode(flag, fn)`. Flags: `--jean-pi-rpc-host`, `--jean-claude-host`, `--jean-grok-acp-host`, `--jean-kimi-acp-host`, `--jean-muse-msp-host`, `--jean-mcp-stdio`. Both binaries call `core.RunHostMode` first. Use `proc.HostExecutable` to find the current executable.
- **Background processes** use `platform.SilentCommand` (no console window on Windows). Open URLs with `platform.OpenURLInBrowser`.

### Implementation notes

- **Shared helpers live low.** Use `core.NewUUID`, `core.Ptr`, `core.NowSecs`, `core.OptionalString`, `platform.Exists`, `platform.IsFile`, `platform.Lossy`, `store.AppendSyntheticReply`, and `projects.SanitizeFolderName`. Do not copy them into a package.
- **Encoding.** `Dispatch` results and `rt.Emit` payloads do not escape `<`, `>`, and `&`.
- **Headless args.** `app.ParseCLIArgs` reads the environment first, then the flags. It ignores unknown flags. The headless server reuses the saved `http_server_token` and saves a generated one. It does not save a `--token` value.
- **Killed children.** After a kill, Go `Wait` waits for output pipes that a grandchild can hold open. Use `platform.KillAndReap` or set `cmd.WaitDelay`.
- **Jean MCP build mode.** `jeanmcp.BuildMode` is `dev` unless the release build sets `prod` (`bun run mygo:build` does). A dev server started with the real `HOME` writes the real CLI MCP configs.
- **Linux file drop.** WebKitGTK gives no `Files` for file-manager drags, so MyGo's drop events do not fire. `internal/desktop/window/file_drop_linux.go` takes GTK `text/uri-list` drops and emits `linux-file-drop` in CSS pixels.

### Desktop command contract

All are `core.CommandLocal` in `internal/desktop/contract.go`. Argument keys are camelCase.

| Command                     | Args                                                                          | Result                                                  | Purpose                                  |
| --------------------------- | ----------------------------------------------------------------------------- | ------------------------------------------------------- | ---------------------------------------- |
| `dialog_open`               | `title?, directory?, multiple?, defaultPath?, filters?: [{name, extensions}]` | `string \| null`, or `string[] \| null` when `multiple` | Open-file or folder dialog               |
| `dialog_save`               | `title?, defaultPath?, filters?`                                              | `string \| null`                                        | Save dialog                              |
| `dialog_ask`                | `title?, message, kind?: info\|warning\|error, okLabel?, cancelLabel?`        | `boolean`                                               | Confirm dialog                           |
| `dialog_message`            | `title?, message, kind?`                                                      | `null`                                                  | Message dialog                           |
| `opener_open_url`           | `url`                                                                         | `null`                                                  | Open an `http`, `https`, or `mailto` URL |
| `opener_open_path`          | `path`                                                                        | `null`                                                  | Open a file with its default app         |
| `opener_reveal_path`        | `path`                                                                        | `null`                                                  | Show a file in the file manager          |
| `clipboard_write_image`     | `pngBase64`                                                                   | `null`                                                  | Copy an image                            |
| `fs_read_file_base64`       | `path`                                                                        | `string`                                                | Read a dropped file                      |
| `app_get_version`           | —                                                                             | `string`                                                | App version                              |
| `app_relaunch` / `app_exit` | — / `code?`                                                                   | `null`                                                  | Restart or quit                          |
| `path_home_dir`             | —                                                                             | `string`                                                | Home directory                           |
| `updater_check`             | —                                                                             | `{version, notes, date} \| null`                        | Check for an update                      |
| `updater_install`           | —                                                                             | `null`; emits `updater:progress` `{downloaded, total}`  | Download and install the update          |

Window control in the page uses MyGo's runtime (`globalThis.mygo.window`, enabled by `mygo.BindWindowControls()`), not commands. See `src/lib/native-window.ts`.

The main window loads its page at `tauri://localhost/` (`http://tauri.localhost/` on Windows), not at MyGo's `mygo://localhost/` (`internal/desktop/window/origin.go`). The page keeps remote hosts, themes and other client settings in localStorage, which belongs to the origin. Jean 1.0 (Tauri) used this origin, so the settings of an updated install stay. Do not change the scheme: that empties the users' localStorage. Under `mygo dev` the window loads the Vite dev server.

Local file images load from `asset://localhost/<path>` (`internal/desktop/window/asset.go`; `convertFileSrc` in `src/lib/transport.ts`).

The page scheme handler sends a Content Security Policy (`pageCSP` in `origin.go`): Jean 1.0's policy without Tauri's `ipc:` sources. MyGo's bridge is not subject to it. A new kind of request from the page (an iframe, a font or a worker from another origin) needs a matching source in `pageCSP`.

Desktop lifecycle (`cmd/jean/main.go`):

- Web Access starts at launch when `http_server_auto_start` is on (`desktop.AutoStartWebAccess`). The headless server starts its own server and does not call it.
- `window.GuardQuit` stops a quit and hides the main window while `registry.HasNonsurvivableRunningSessions` is true, as Jean 1.0 did. Jean does not quit later on its own: a Dock click shows the window, and the user quits again after those sessions end. A quit that the OS forces (logout) is not stopped.
- `window.MigrateWindowState` copies the main window size and position from the Tauri `.window-state.json` into MyGo's state one time, when MyGo has none.

### Known gaps in the desktop shell

- `containNativeUnlisten` in `src/lib/transport.ts` is probably dead code. The MyGo bridge's unlisten cannot throw.

### Risks

- MyGo is pre-1.0 (v0.11.1). API changes are likely. Local docs: `$(go env GOMODCACHE)/github.com/egoist/mygo@v0.11.1/docs/`.
- On Linux, the desktop app needs WebKitGTK 4.1. The headless server needs nothing.
- The data directory is the same one that older Jean installs use. Do not run two Jean versions on it at the same time. A build can set another folder with `-ldflags "-X github.com/coollabsio/jean/internal/core.DataDirName=..."`.

### Session references and attachments

Reference Session attaches a session ID to the current session on the same server. Jean MCP exposes `search_session_messages` for non-archived history. Use `read_session_messages` to read recent runs: by default it returns the messages, plans and questions with a count per tool, and `detail: "full"` adds tool inputs and outputs (`internal/mcpserver/history.go`). Pass the returned `loaded_run_start_index` as `beforeRunIndex` for the preceding page. Stop at zero. Existing saved summaries remain available.

General attachments use `internal/chat/files.Upload`. Web and remote clients stream the raw HTTP body. The native bridge sends files larger than 1 MiB in sequential 1 MiB chunks. The receiver limits uploads to 1 GiB and checks for 256 MiB of free space beyond the file size. It checks again every 4 MiB and publishes the file only after the transfer completes. Text and image attachments keep their separate processing limits.

Audio and video use project file URLs. Images and external media can use `open_media_preview` to get an opaque ID for a single file on the owning server. The desktop asset handler and authenticated project file route support range requests for these IDs.

## Mental Models

### GitHub issue and PR context scope

`load_issue_context` and `load_pr_context` attach references to a session through the Reference Session dialog or the chat `#` picker. The chat `@` picker adds files, not issues or PRs. A worktree can also have issue or PR references from its creation. For each type independently, explicit session references replace worktree references in the loaded-context lists and AI prompts. If a session has no references of that type, the worktree references are the fallback. Older sessions can contain copied worktree references; when they also contain a distinct session reference, only the distinct reference is effective. Do not copy worktree references into new sessions or merge the two scopes in a new prompt path. The shared context files remain reference-counted.

In the chat `#` picker, the plus action attaches an issue or PR to the active session and removes the typed `#` query from the chat draft. The sparkle action replaces that query with the configured investigation magic prompt and sends it right away: `ChatInput` calls `onSubmit` with a `beforeSend` callback that loads the context, and `handleSubmit` awaits it before it sends. The send is bound to the session that was active at submit time, so the user can switch sessions or worktrees while the context loads. If the load fails, the draft is restored and nothing is sent. On native desktop, Enter selects the row and Shift+Enter starts the investigation; mobile and Web Access show the tap actions without keyboard hints.

The picker shows issues and PRs in separate batches of eight. Each group has its own Load more button while more results are available. A new search or picker open resets both groups to eight results. The existing GitHub search finds results beyond the loaded list.

The picker header has a Refresh button beside Include closed/merged. It invalidates only the active project's issue, PR, security, advisory, and Linear context queries, so the visible menu fetches fresh results without refreshing unrelated projects.

**Investigate in the Current Worktree** creates a new session. Pass the selected issue context to `start_background_investigation`; the backend must save its session reference before it queues the prompt. This keeps the issue available to later commands in that session, including Comment & Close Issue.

### Git hosting providers (forges)

A project's git provider is GitHub, GitLab, or Gitea. Gitea also covers Forgejo and Codeberg, which serve the same API. `projects.ResolveGitProvider` (`internal/projects/provider.go`) picks the provider in this order:

1. `provider.git` in `jean.json` (`"github"`, `"gitlab"`, or `"gitea"`), with an optional `provider.host`.
2. The origin host, when its name contains `github`, `gitlab`, `gitea`, `forgejo`, or `codeberg`.
3. A tea login whose URL host or SSH host is the origin host. Jean reads tea's `config.yml` from tea's XDG config directory (`$XDG_CONFIG_HOME/tea`, else `~/.config/tea` on Linux, `~/Library/Application Support/tea` on macOS, `%LOCALAPPDATA%\tea` on Windows), or the legacy `~/.tea/tea.yml`.
4. A host that glab is configured for (`GITLAB_HOST`, `GL_HOST`, glab's `config.yml`).
5. GitHub.

`GitProvider` carries the per-provider facts: `DefaultHost`, `DisplayName`, `PRNoun` ("merge request" on GitLab), and `PRHeadRef` (`merge-requests/N/head` on GitLab, `pull/N/head` elsewhere). `projects.ForgeWebBaseURL` and `projects.BranchWebURL` build web URLs for every provider. Branch pages are `/tree/` on GitHub, `/-/tree/` on GitLab, and `/src/branch/` on Gitea.

The issue and PR commands keep their `github` names for every provider. `internal/integrations/github` serves GitHub with `gh`. For other providers it calls the `github.Forge` registered for the provider, which `github.ForgeFor(projectPath)` returns (nil for GitHub). Forge packages cannot be imported by `github`, because they import it for the shared types. Each one registers in `init()`:

- `internal/integrations/gitlab` runs `glab api` with `GITLAB_HOST` set to the provider host.
- `internal/integrations/gitea` runs `tea api -i` with `--login <name>` for the tea login that serves the host. When no login matches, it omits `--login` and tea matches the git remote itself. API paths are `/repos/<owner>/<repo>/...`, from the last two path segments of the origin remote, so sub-path installs work.

A `Forge` serves reads (issues, PRs, labels, review comments, diff), PR status for polling (`ForgePRStatus`), and the write path that `chatops` and `aiops` use: find the open PR for a branch, look up a PR and its head (`GetPRHead`, for pushes to a fork PR), create, merge, comment on an issue or PR, and open the new-PR page. A forge maps its own vocabulary (pipeline states, merge statuses, review states) onto the `github` types, so no caller branches on the provider. Features that only GitHub has (Dependabot alerts, security advisories, Actions runs, discussions) return empty lists or an error that names the provider.

Every force push to a PR branch (fork, same repository, and `rebase_worktree`) gets its lease from `projects.ForcePushLease` (`internal/projects/forcepush.go`). It stops the push when the remote branch has commits that this worktree never had. Background fetches move the remote-tracking refs, so a plain `--force-with-lease` does not protect those commits. Jean compares the newest remote commit with `HEAD` and its reflog, so a push after a rebase or amend still works. In the UI, `pullAndPushToastOptions` (`src/services/git-status.ts`) reads the remote and branch from the error and adds a "Pull & push" button. Use it for each new place that pushes.

Notes on `tea api`:

- tea exits 0 for every HTTP status. Jean always passes `-i`, which writes the status line and headers to stderr, and reads the status and `X-Total-Count` from there.
- Request bodies go as JSON on stdin (`-d @-`), so long PR descriptions never reach the command line. `--data` needs tea 0.13.0. tea 0.12.0 has `tea api` without it, and splits `--field` values at commas, so `tea.MinVersion` is 0.13.0.
- List calls ask for 100 items. Gitea caps a page at `[api] MAX_RESPONSE_ITEMS` (50 by default).
- Gitea has no merged-PR filter and no text search on `/pulls`. Jean lists closed PRs and keeps the merged ones, and searches PRs through `/issues?type=pulls&q=`. Search results have no branch names.
- Merge uses the repository's default merge style when it is allowed, else the first allowed style, and passes the head SHA it checked.

`internal/cli/tea` installs tea into `<app data>/tea-cli/`. Releases are plain executables at `https://dl.gitea.com/tea/<version>/tea-<version>-<os>-<arch>[.exe]`, checked against `checksums.txt` in the same directory. `tea_cli_source` chooses the Jean-managed binary or tea on `PATH`. `check_tea_cli_auth` runs `tea login list --output json`, picks the login for the host, and, on tea 0.16+, runs `tea login status` to check its token. Users log in with `tea login add` in a terminal.

### The "Onion" State Architecture

State management follows a clear three-layer hierarchy:

```
┌─────────────────────────────────────┐
│           useState                  │  ← Component UI State
│  ┌─────────────────────────────────┐│
│  │          Zustand                ││  ← Global UI State
│  │  ┌─────────────────────────────┐││
│  │  │      TanStack Query         │││  ← Persistent Data
│  │  └─────────────────────────────┘││
│  └─────────────────────────────────┘│
└─────────────────────────────────────┘
```

**Decision Tree:**

```
Is this data needed across multiple components?
├─ No → useState
└─ Yes → Does this data persist between app sessions?
    ├─ No → Zustand
    └─ Yes → TanStack Query
```

See [state-management.md](./state-management.md) for detailed patterns.

### Event-Driven Bridge Architecture

The Go backend is the only consumer of persisted queued chat prompts. It
starts the next prompt after a run ends and resumes a queued session when that
session is opened after a restart. Frontend clients display `queue:updated` and
`chat:sending` events but must not dequeue or send queued prompts themselves.

Go and React communicate through three patterns:

```
1. User Actions:
   Menu Click / Keyboard Shortcut / Command Palette → Command Execution → State Update

2. Frontend → Backend:
   React → invoke("command_name", args) → core.Dispatch → Go handler → Response

3. Backend → Frontend:
   Go background task → rt.Emit("event-name", payload) → React listen() handler → State Update
   (Used by git status polling, PR status updates, worktree events)
```

The `chat:backend_retry` event is emitted before each provider backoff wait
(rate limit, overload) so a long backoff does not look like a hung run.
OpenCode is the only emitter: it retries internally and reports each wait as
an SSE `session.status` event with `status.type == "retry"`; the shared SSE
listener in `internal/chat/opencode/v1_sse.go` maps it to `chat:backend_retry`
(child/subagent retries fan in to the parent run). The frontend shows a
replaceable toast (one id per session) with the retry number, wait duration,
and reason; the toast is dismissed when the run ends (`chat:done`,
`chat:error`, or `chat:cancelled`). The event is replayable in the HTTP
server (`internal/server/replay.go`), so web access clients also receive it
after a reconnect.

**User turn outcome.** The backend owns a typed prompt from the moment
`store.StartRun` records it. `chat:cancelled` and `chat:error` are stop
signals: they end the live turn in the UI but never decide what happens to the
prompt. `send_chat_message` emits one `chat:user-turn` event at every exit after
`StartRun`, after the run log and session state are final, with
`user_turn: "persisted" | "withdrawn"` derived from
`RunEntry.UserTurnOutcome()` (the same rule history rendering uses) and
`restore_draft` (true for `withdrawn`). A rejected `send_chat_message` invoke
means `not_accepted`: the prompt was never recorded. The frontend
(`useStreamingEvents` `chat:user-turn` handler, `useSendMessage.onError`)
restores the composer and drops the optimistic user message only on
`not_accepted` or `withdrawn`; on `persisted` it leaves the composer alone and
refetches. Internally `sendInner` (`internal/chat/send.go`) returns
`*backend.SendError{Message, UserTurn}`, so the backend queue drain requeues
exactly the prompts the composer would restore.

**Chat-to-chat delegation (Jean MCP).** A chat session that calls the Jean MCP
`send_chat_message` tool gets the end of that run back as a message queued
into its own session (`internal/chat/queue/delegation.go`). The MCP send arms a
`delegated_by` link on the child (`SessionDelegation`: origin ids, `hop`,
`armed`) before dispatching. `hop` is the caller's own hop plus one while the
caller's link is armed (it is working for someone); a caller whose link was
reported or never armed is a root and the child gets hop 1. A chain deeper
than `MaxHops` (3) is rejected, so at most three armed links stack at once.
Ping-pong across turns (A sends to B, B's update makes A send again) is not
bounded by the hop count; each round needs the model to call the tool again,
nothing re-sends on its own. A target whose link is armed for a different
origin refuses the send with a tool error; the same origin may re-arm it.
`ReportRunEnd` runs from the `send_chat_message` wrapper after every exit,
from the queue drain after each run it starts, from each resume tail, and once
at startup for runs that ended while Jean was closed
(`ReportArmedLinksOnStartup`). Each path reports before the session's next
queued prompt starts, so the report sees the run as finished. It disarms under
the metadata lock first and records a `DelegationOutcome` (status, error plus
last reply of up to 16,000 chars, `ended_at`, `reported_at`) on the link, so a repeat
call records nothing. A longer reply keeps only the text after the last tool
call (`reportText`), so progress notes can not push out the answer, and a note
names `read_session_messages` for the rest. `waiting_plan` and `question` outcomes keep the link
armed so the run after the user's answer reports too. A child that ends its
turn while its own children work, or while their update is in its queue, stays
armed without an outcome (`expectsUpdate`): the run that reads their results
reports. Runs the user types into
the child, and runs started by the update message itself, are not armed and
never report. If the child was busy and the MCP message was rejected or
steered, the link stays armed and the run already going reports when it ends.
Manual MCP clients (`manual-dev`, `manual-prod`) never arm a link.

`delegate_task` (`internal/mcpserver/tools_delegate.go`) starts up to 10 new
children, one per target (backend, model, effort). A child gets the shared
`task`, then the `task` of its own target; one of the two is required. It
creates every child, saves its model and mode on the session, and arms every
link before the first child runs, so all children start together and the lead
gets one update. Separate `create_session` and `send_chat_message` calls start
children one by one, because the lead writes each prompt first. A failed call
removes what it created. `isolation: "worktree"` gives each child a worktree
from the local tip of the lead's branch, without uncommitted changes. Two or
more children in the shared worktree can edit only when each target lists its
own `files`: relative to the worktree, or absolute for files outside it, for
example in another repository. Lists that overlap are refused
(`checkSeparateFiles`); children with their own worktree share only the outside
files, so only those are compared. The list gives no extra access: the
permission mode and sandbox of the backend still apply. The list is
an instruction to the child: Jean does not block other edits, and does not
compare it with children of earlier calls. A target without `files` runs in
Plan mode there. The link has `read_only`: a plan-mode answer is then the result and does not wait
for approval (`send.go`, and `Events.Done` for backends with their own
`chat:done`). A follow-up of the same lead keeps the flag while the child stays
in Plan mode. A target can be `<backend>:<model id>`. `list_models` gives agents the model ids; its Claude
and Codex lists are copies of `src/types/preferences.ts`, kept equal by a test.

A chat session can not use Jean MCP to run work above its own permission mode
(`internal/mcpserver/permissions.go`; order: plan, supervised, build, auto,
yolo). The mode of the current run counts, also a run that is resumable after a
restart. A caller that is no known session counts as plan; only clients that
Jean did not start (`anon`, `manual-*`) have no limit. One OpenCode server runs
many sessions, so its environment holds the label `opencode-server`, and
OpenCode 2.x names its session in `_meta["ai.opencode/sessionID"]` of each MCP
call (`registry.SessionOfOpenCodeTurn`). Calls from an OpenCode subagent or from
1.x keep the label. In plan mode the OpenCode rules deny every MCP tool. An explicit higher mode is an error
in `delegate_task`, `send_chat_message` and `set_session_settings`; an
inherited one steps down to the highest mode the backend supports.

`cancel_chat_message` on a lead also stops its working children, and theirs
(`queue.CancelChildren`), and settles their links as reported, so no update
wakes the stopped lead. A stopped child has `stopped` on its link: a delegated
send or a queue drain that comes late does not start it, and its queue waits for
"send now" or a new message from the user. Tools that create children compare
`queue.StopCount` before and after `Arm`, so a stop during the creation is not
lost. It does not when the lead has queued prompts, because
"send now" cancels a run only to start the next prompt.

Outcomes reach the lead in batches (`flushLead`, serialized by one mutex):
after a child records its outcome, the lead gets one queued message carrying
every child outcome with no `reported_at` yet, but only when no sibling is
still working (armed and not waiting for the user) or when this child needs
the user. Outcomes are marked reported before the push, so a crash in between
drops that update instead of resending it on every restart; the startup sweep
also flushes leads whose children hold unreported outcomes. A different lead
arming a child first flushes the previous lead's pending outcome. The update
turn has the same recap rules as a normal turn, so its questions and next steps
show as buttons. The text is one block per child
(`[Jean session update]`, `session`, `worktree`, `name` and `status` header
lines, `---`, then the error and last reply) joined by blank lines, then a
footer telling the model to give the results in its recap. The frontend
(`src/components/chat/session-update.ts`) parses every block; the chat shows
the update as one muted line (a click expands each reply), and the lead's sub-sessions live in `SubSessionPanel.tsx`: a
strip above the composer, unfolded by default on desktop and folded on mobile.
Sub-sessions have no tab in the session
tab row (`topLevelTabs` in `session-lifecycle.ts`): the lead's tab stays active
while one is open. Only a sub-session whose lead is not in the same worktree
list keeps its own tab. The mobile session switcher uses the same list.

The sidebar Inbox lists leads (`groupInboxRows` in `RecentWorktreesList.tsx`).
A sub-session has a row only while it works, indented under its lead. One that
waits for the user or failed moves its lead to "Needs you" instead and puts a
dot on the lead's row (orange: waiting, red: failed) unless the lead has its own
mark. A pinned sub-session, or one whose lead is not in the list, keeps its own
row. While an open sub-session has no row, its lead's row is highlighted.

The strip folds finished sub-sessions (outcome `done`, not busy)
into one "Finished (N)" row. "Close finished" closes them (`close_session`, so
they can be restored for 30 days) together with their own finished
sub-sessions. It keeps those in another worktree, with queued messages, or with
unfinished sub-sessions. A failed, crashed, or cancelled sub-session stays
visible and has its own close button, also when it is in another worktree. The
button is disabled while the sub-session has queued messages or unfinished
sub-sessions. When a lead sends `send_chat_message` to its own closed
sub-session, Jean reopens it (`restore_session` with `keepActive`); other callers
get an error.

"Commit and close session" also closes the idle sub-sessions of the same
worktree, before the session itself. The background commit does it in
`closeSessionWithUndo` (`src/lib/close-session-toast-action.ts`; Undo restores
them too). An action that runs in the session tells the agent to do it through
Jean MCP (`src/lib/close-session-prompt.ts`).

An open sub-session shows its parent session in the same strip, above
its own sub-sessions if it has any. A closed parent is not shown.

The strip reads both from session lists, with live store status. A parent in
another worktree is read from the list of `origin_worktree_id`. For
children in other worktrees, `list_sub_session_worktrees` returns the open
worktrees that hold them and `useRemoteSubSessions` reads those lists. That
command scans all session metadata, so its query is refetched only on the
`sub-sessions` cache key, which `Arm`, a session move and a worktree rename emit.

**Mode limit.** An MCP caller cannot start a run above its own mode, but a
session's saved mode can be higher than such a limited run. Turns that Jean
starts to continue the run (a child's result, a wakeup) therefore use
`continuationMode`: the lower of the last run's mode and the saved mode. The
wakeup event always carries the mode, because a client knows it only for
sessions it opened.

**`@model` mentions.** Two or more characters after `@` in the composer also
match models (`model-mention.ts`), and a selected model becomes plain text
such as `@claude-opus-5-6`, or `@opencode:anthropic/claude-sonnet-4-6` when the
id does not name its backend. Nothing parses it: the MCP server `instructions`
and the `delegate_task` description tell the lead to use that id as a target.
The models are hidden when the Jean MCP server is off. Only backends that
`normalizeBackendName` accepts are listed.

**Next steps in the recap.** The recap instruction asks the model to end
with a fenced `parallel` block of 1 to 10 tasks, one per line, when an item is
open or the message recommends work (`parallelPlanInstruction` in
`internal/chat/prompt_text.go`). Everything that the model recommends must be
selectable: as a task in the block, or as an option of a question.
Only turns that carry the parallel execution prompt get it, so delegated
children and result updates do not. A line is
`[x] (this session) <title>: <what to do>. Files: <files>`:

- `[ ]` instead of `[x]`: the task starts cleared, because the user must decide
  (risky, slow, optional). A line without a check box is selected.
- `(this session)`, optional: the task cannot run at the same time as the
  others, so the main session does it. The parallel tasks do not wait for it, so
  a task that needs its result is also `(this session)`.

Each piece of work is in one place only: tasks are in the block, and questions
are only for decisions. The chat removes the block from the text of the last
message and shows `ParallelPlanCard`, which also shows the numbered questions of
that message (`QuestionRows`). Without a `parallel` block,
`InlineQuestionOptions` shows them. Earlier messages have no
panel: their questions are normal text and the tasks are a "Next steps" list
(`nextStepsAsText`). In the compact view, the text of an earlier reply with tools
stays visible when the next prompt did not use its questions or tasks
(`nextStepsUsed`). The card groups the tasks by where
they run ("In this session", "In parallel"). Both use `PickPanel`, which has its
own surface, so that the options do not look like chat text. A
highlighted row is a picked one;
no option of a question is picked for the user, also not a "(Recommended)" one.
The user picks the tasks and how they run:
in parallel, or with "Run in this session" (menu of the start button) one by one
in the main session.

_Direct start._ `directStart` (`parallel-plan-utils.ts`) makes the arguments of
the `start_parallel_tasks` command (`internal/mcpserver/parallel_start.go`).
Jean then starts the sub-sessions at once, with the code of `delegate_task` and
the mode of the composer. The main session does not run, except for picked
"this session" tasks: after the start, the card sends it one message with only
these tasks (`ownTasksMessage`), which also names the running parts. Each child gets its
task, its files, the last message of the main session, and a hint to read more
with `read_session_messages`. A task with "Files: none" runs in plan mode. The
history gets a completed run without a reply (`store.RecordUserAction`), shown as
one text with their names (`ParallelStartLine`). The review steps and the cleared tasks are the `note`
of each link. `flushLead` adds the note once, below the footer of the update with
the last result.

_Start by the main session._ The card sends one normal user message
(`planMessage`), and the model calls `delegate_task`, when it must think first:
the same click answers a question, a part has no
readable list of files, two parts use the same file (the command returns
`started: 0`), or the server does not know the command. The message also names
the cleared tasks and says when the questions have no answer, so that the
session does not start that work. A model can still repeat a task in a question:
the message then says to do each item only once.
The model, backend and effort come from the "Parallel Execution" magic prompt
(`parallel_execution_model`, `_backend`, `_effort`); a change in the card is for
that start only. A part can have its own model in the card; "Default" follows
the model in the "…" menu next to the buttons. The review choice there says who checks the results
(`parallel_review_mode`): nobody (`off`), the lead (`parent`, the default), or
one read-only (`plan`) sub-session per part (`sub_sessions`), on
`parallel_review_model` or else the model of the session. With `sub_sessions`
the message asks the lead to start the reviewers after all results arrive, and
to send confirmed problems back to the sub-session that made the change, one
time. The lead does this: Jean itself does not start or enforce the reviews.
The `parallel_review_*` preferences are global, not per project.

**Sidebar Inbox refresh.** `useRecentWorktrees` (`src/services/recent-worktrees.ts`)
has one query per server, so a slow or failing server does not hold back or
remove other rows. To refresh the list, call `refreshRecentWorktrees`
(`src/lib/recent-worktree-cache.ts`), not `invalidateQueries`: it lets a load in
flight finish and then loads once more. Show a known change at once with
`patchRecentSession`. The backend must send `cache:invalidate` after the final
run status is on disk, also for failed and cancelled turns.

**Changing one session.** Use `store.WithSessionMut`, `store.LoadSession`, or
`store.AddSession` (`internal/chat/store/sessions.go`). `WithSessionsMut` and
`LoadSessions` parse the metadata of every session in the worktree, and
`WithSessionsMut` holds the index lock meanwhile. In a worktree with 143
sessions, that made the start of five sub-sessions take more than 10 seconds.
Use them only when you need all sessions.

**Versioned run state.** The backend is the single source of run state. Each
`SessionMetadata` carries `status_version` (`uint64`), bumped in one place:
`saveMetadataLocked` (`internal/chat/store/storage.go`) compares the on-disk
copy's `RunStateStamp()` (per-run status, cancel and assistant flags, waiting
flags) with the copy being written and advances the version through
`NextStatusVersion` when they differ, never below either side. Every
transition path (`StartRun`, complete, cancel, crash, orphan repair,
`RecoverIncompleteRunsFor`, resume, waiting-flag updates, session sync)
persists through that path, so none can forget to bump it, and a stale
in-memory copy cannot lower it. `SessionMetadata.RunState()` builds the
`RunState` snapshot (`status: running | resumable | cancelled | error | idle`,
`statusVersion`, `runId`, `startedAt`, `executionMode`, `waitingForInput`);
`get_session_status` and `get_run_states(sessionIds?)` share it. With no ids,
`get_run_states` repairs orphaned runs (`RecoverIncompleteRunsFor`,
idempotent) and returns only live sessions, so a client treats every other
session it owns as idle; `/api/init` ships the same list as `runStates` and
`bootstrap_project` as `runStates`. `chat:done` (central emit),
`chat:cancelled`, and `chat:user-turn` carry `status_version` where the
emitter can read it. Frontend: `chat-store` keeps `runStateVersions`;
`acceptRunStateVersion` drops versioned events older than what was applied,
`applyRunStateSnapshot` reconciles sending, streaming, executing-mode, and
waiting indicators from a snapshot (a local send that started after the
snapshot was requested is left to its own events). `services/run-states.ts`
`refreshRunStates` runs on socket connect and reconnect, remote reconnect
(that server only), `ws:resync`, window focus and visibility (throttled), and
session open (that one id). Native desktop asks the local core and every
online remote and scopes ids per server; Web Access asks its origin only.

Three rules keep snapshots honest. `waitingForInput` in `RunState()` uses
`SessionMetadata.HasPendingApproval()` (Codex command, permission,
user-input, MCP elicitation and dynamic tool requests, OpenCode and ACP
approvals, permission denials), the same predicate the session payload uses,
and every count is part of `RunStateStamp()`, so a mid-turn approval badge
survives a snapshot. Only `running` is live on the client; `resumable` means
nobody is tailing the run yet, so its partial reply stays in the transcript.
Each server resumes its own resumable runs at startup (the startup pass calls
`resumeRecoveredRuns`, which calls `resume_session`), so a headless server
with no client, or one reached only from a remote native desktop, picks up a
surviving detached host; `resume_session` holds a per-session resume guard
(`acquireResumeGuard` in `internal/chat/resume.go`), and a client's
`check_resumable_sessions` call no-ops once the tail is registered. A snapshot
that ends a run while streamed output is still on screen (its `chat:done` was
missed) returns that session from `applyRunStateSnapshot`, and
`refreshRunStates` refetches it so the persisted reply replaces the stream. A
send this client started (`addSendingSession` sets `localSendIds`) is not
ended by a snapshot until the backend acknowledges it with streamed output or
a versioned event, or ten seconds pass; the open-session refresh otherwise
lands between `addSendingSession` and the send invoke. Orphan repair
(`RecoverIncompleteRunsFor`) reads, judges and writes each session under its
metadata lock with the registry re-checked inside it, and resume tails
finalize the run before they unregister, so a snapshot in that gap never
marks a finished run crashed.

**Run-state index and the startup pass.** `get_run_states` does not read
session files. `internal/chat/store/runstate.go` keeps one `PersistedRunState`
per session in memory (per `core.Runtime`, `store.RunStateIndexFor`). The
store updates it in the two places every metadata change passes through:
`saveMetadataFile` records the written copy and `DeleteSessionData` forgets
the session, both under the session's metadata lock. Never write or delete a
session's `metadata.json` outside those two functions, or the index goes
stale. `RunState` is built by `PersistedRunState.Resolve(activelyManaged)`;
`SessionMetadata.RunState()` calls the same function. Orphan repair,
`check_resumable_sessions`, `store.HasIncompleteOpencodeTurns` and the Codex
server's incomplete-run check read only the sessions the index marks
unfinished.

The index is filled by one scan at startup. The chat package registers a
`core.OnStart` hook (`startStartupScan` in `internal/chat/hooks.go`). It
claims the index (`ClaimLoad`) and runs the pass in a goroutine:
`store.ScanAllMetadata` parses each `metadata.json` once and feeds the index,
`queue.RestoreWakeups`, run recovery and resume, and the delegation sweep. The
index reports "loading" until the whole pass ends, so `get_run_states`,
`check_resumable_sessions`, `/api/init` and the orphaned server cleanups wait
for the result. `app.RunHeadless` runs the start hooks before it binds the
port, so the claim exists before any client connects. A runtime with no
startup pass (tests) scans on first read. A new consumer of all session
metadata at startup belongs in the visit callback of `runStartupScan`, not in
another directory scan.

### Backend-Owned Long-Running Jobs

Long-running operations that must survive web/mobile WebSocket disconnects
should be owned by the Go backend, not by a pending frontend `invoke()`
response. The frontend should start the job and receive an immediate job id;
the backend should run the process, persist the final state, and emit
best-effort progress events. After a reconnect or a page reload, the frontend
recovers from persisted session/project data or job query commands instead of
relying on the original WebSocket response.

Current example: review magic uses `start_review_job`
(`internal/projects/aiops/reviewjobs.go`), which creates a Code Review session
with a running indicator and starts the AI/CodeRabbit review in a background
goroutine. AI review supports up to five distinct backend/model pairs per
worktree; each pair has its own model-compatible reasoning level. A batch of
AI reviews shares one Code Review session, and `review_results` stores the
backend/model results together so the review panel can switch between them;
entries are created with a running status so the dropdown can show loading
state before each result arrives. Duplicate pairs are rejected while running.
Job progress emits `review-job:updated`.

### MCP sign-in

MCP rows in global and project settings offer **Sign in** for Claude and Codex
servers that need authentication. `prepare_mcp_login`
(`internal/chat/mcp/auth.go`) resolves the configured backend binary,
validates the server name, and checks `mcp login --help` for `--no-browser`
support. The command is in the shared registry, so it works in the native app
and in Web Access.

Reuse `CliLoginModal` and `StandaloneTerminalSurface`; do not implement a second
OAuth credential store. The backend CLI owns credentials, state/PKCE validation,
and token exchange. The user opens the authorization link and pastes the full
callback URL into the terminal (or the Web Access/mobile paste field). This
works even when the browser is on another device and cannot reach the callback
page. Old CLI versions receive an update message rather than an unusable flow.
Other backends retain their backend-specific terminal instructions.

The modal's optional `McpLoginContext` records the server name, working directory,
and owning Jean server. Remote terminal IDs are scoped to that owner. MCP query
keys include the owner so equal directory paths on different servers cannot
share health or configuration results. Global settings use the selected Settings
server; project settings use the project's owner. Closing the login window
explicitly fetches that owner's manual health queries after cancelling any
pre-login checks. Invalidation alone does not run disabled health queries.

OAuth URLs and callback output from MCP login must not enter debug logs.
`codex mcp list --json` reports `auth_status`, not a live connection check:
`not_logged_in` needs sign-in, while `o_auth`/`bearer_token` are **signed in**, not
**connected**. Keep this distinction in the UI.

References: [Codex MCP](https://developers.openai.com/codex/mcp), installed
Claude/Codex `mcp login --help` (`--no-browser` and manual callback input).

### MCP servers outside config files

Config-file discovery misses servers the CLI resolves itself: claude.ai
connectors and plugins (`claude mcp list`), Codex plugins and ChatGPT apps
(`codex_apps`, app-server `mcpServerStatus/list`), Grok plugins and gateways
(`grok mcp doctor --json`), and servers from other Cursor/OpenCode sources
(`mcp list`). `internal/chat/mcp/external.go` caches them per backend and
worktree. Each backend installs its list command with `mcp.RegisterRefresher`,
and `mcp.Append` adds the cached entries to the server list of
`get_mcp_servers`. `get_mcp_servers` refreshes the cache in the background (at
most every 5 minutes), and health checks refresh it at once. A change emits
`cache:invalidate` with `mcp-servers`.

External entries have `config: { "jeanExternal": true, "target": ... }`. Never
pass them as a server definition. Claude drops `--strict-mcp-config` when one
is enabled and uses `deniedMcpServers` for known servers that are off. Grok
disables them through `disabled_mcp_servers`, and Cursor through
`mcp enable|disable`. Other backends load them automatically.

### Settings surfaces

App preferences (`PreferencesDialog`) open through the shared modal `Dialog`.
The surface is a true modal: backdrop, focus trap, and dismiss via Escape, the
close button, or a backdrop click. Size it near the viewport — `96vw` by
`94dvh` — so it fills most of the window with a modest inset. Open child
selects and popovers consume Escape before the dialog closes; settings search
can also consume it to clear the query. Do not copy native titlebar insets or
Linux window controls onto this modal; those belong to the app title bar.

Project settings still use `src/components/preferences/SettingsPage.tsx`. That
full-window surface uses a non-modal Radix root and content portal, without an
overlay or focus trap. Radix still manages initial focus, focus restoration, and
Escape. Native window controls and macOS traffic-light spacing stay on that
shell because it covers the title bar. On mobile, both settings surfaces fill
the screen. Their header stays below the top safe area, and the pane selector
in the header is the page title.

Keep navigation in the left sidebar, Back at its bottom, and pane content in a
centered, scrollable `max-w-4xl` column. Below the `md` breakpoint, use the pane
selector and mobile search instead. Use the shared `SettingsSection` for subtle
background cards in both app and project panes, with section headings above the
cards. Preserve existing settings target
ownership and persistence; the chrome changes presentation only.

Reference: [Radix Dialog](https://www.radix-ui.com/primitives/docs/components/dialog).

CLI source selectors use `BackendCliSourceSelect`: one compact dropdown for
Jean-managed and system PATH binaries, with unavailable PATH choices disabled.
Keep the detected version and path tooltip, and place optional uninstall actions
below the selector. Cursor stays PATH-only because it has no managed binary.

### Client and Server Preference Ownership

Preferences use a strict ownership boundary. Display, input, notification, and
native-application choices are client-local and persist in the versioned
`jean-client-preferences-v1` browser storage record. Workflow and operational
configuration—including favorites, AI defaults, Magic Prompts, Git behavior,
providers, MCP, CLI sources, integrations, and Web Access—is instance-wide on
the selected Jean service.

`usePreferences()` temporarily overlays client values onto the legacy server
response so existing consumers remain compatible. `usePatchPreferences()`
partitions updates: client keys never cross the backend transport, while server
keys continue to use backend persistence. New code can use
`useClientPreferences()` directly.

`browser_default_host` is one of those server settings (Settings → General →
Browser). New browser tabs and port open buttons use a jean.json `ports[].host`
when that port sets one, then this hostname, then `localhost`. A client viewing
a worktree on a remote Jean server reads that server's value. Loopback names
stay loopback so remote preview forwarding can still apply; any other hostname
is used as written. Jean MCP stays mandatory and is not part of this setting.

Project and worktree display state uses the same ownership rule through the
versioned `jean-client-view-state-v1` browser storage record. This includes
canvas sorting and active filters, tree expansion, dashboard favorites, sidebar
layout, and browser/terminal layout. Pinned recent sessions and pinned canvas
label filters are shared through server UI state instead. Resource-keyed values
must use scoped server resource IDs. `useClientViewStatePersistence()` migrates the legacy
server UI-state values on first load and then makes the client record
authoritative.

Navigation state is also per client, but it lives on the server so a desktop
window, a browser profile, and a remote Jean client each restore their own
place. The snapshot is `ui-clients/<client-id>.json` and holds the active
project, worktree, and chat, input drafts, open terminal and browser tabs, and
the last location. The desktop installation claims the legacy `ui-state.json`
navigation once at startup; other clients start empty and do not inherit it.
Projects, worktrees, chat sessions and messages, agent processes, server
preferences, and providers stay shared. Live terminal processes stay in the
server registry. `ui-state.json` keeps only the shared pins and pinned canvas
labels.

Each server owns the pins of its own recent sessions. Pins change only through
`set_recent_session_pinned` (one ID per call). A full `save_ui_state` writes
that client's navigation file and does not replace the shared pins. Native Jean
reads each remote server's pins with
`get_pinned_recent_session_ids` and merges them with its local pins
(`src/services/recent-session-pins.ts`). An "Unknown command" answer marks an
older server; native Jean then keeps that server's pins in its local UI state
and moves them to the server after the server is updated.

Servers expose `get_server_preferences`, `update_server_preferences`, and
`get_server_capabilities` (`internal/preferences/commands.go`). Server
preference responses omit client fields and redact secrets to configured
flags. Updates use an opaque revision string to detect concurrent edits.
Capabilities provide the server-owned Magic Prompt catalog/defaults; the React
UI retains bundled fallbacks for older servers.

### Claude and Codex logins

Claude and Codex sessions use the CLI's own config home (`~/.claude` and
`~/.codex`). Jean does not store named subscription logins, does not switch
`CLAUDE_CONFIG_DIR` or `CODEX_HOME`, and does not auto-switch accounts.
Jean does not pool accounts or route subscription OAuth through a
third-party proxy, because that risks account bans.

Settings → Providers still holds API routing profiles: custom Claude CLI
profiles (`custom_cli_profiles`), custom Codex model providers
(`custom_codex_providers`), and PI providers. Those are not subscription
account vaults. Jean MCP stays enabled on every preference load and save.
Obsolete `provider_accounts` and `default_provider_accounts` fields in old
preference files are ignored.

### Command-Centric Design

All user actions flow through a centralized command system:

- **Commands** are pure objects with `execute()` functions
- **Context** provides all state and actions commands need
- **Registration** merges commands from different domains at runtime

This decouples UI triggers from implementations and enables consistent behavior.

## System Architecture

### Core Systems

Each major system has focused documentation:

- **[Devin Integration](./devin.md)** - Local/cloud ACP sessions, permissions, and MCP
- **[Kiro Integration](./kiro.md)** - ACP V3 sessions, agent and mode selection, permissions, and limitations
- **[Copilot Integration](./copilot.md)** - GitHub Copilot CLI over ACP, managed install, modes, and limitations
- **[Command System](./command-system.md)** - Unified action dispatch
- **[Keyboard Shortcuts](./keyboard-shortcuts.md)** - Native event handling
- **[Native Menus](./menus.md)** - Cross-platform menu integration
- **[Data Persistence](./data-persistence.md)** - Disk storage patterns
- **[State Management](./state-management.md)** - Zustand + TanStack Query patterns
- **[Notifications](./notifications.md)** - Toast and native notifications
- **[Logging](./logging.md)** - Go and TypeScript logging
- **[Performance](./performance-patterns.md)** - Render optimization patterns
- **[Testing](./testing.md)** - Quality gates and test patterns
- **[Releases](./releases.md)** - Automated release process
- **[Auto-Updates](./auto-updates.md)** - Update system integration
- **[Bundle Optimization](./bundle-optimization.md)** - Build size optimization

Additional systems (no dedicated docs yet):

- **Jean-managed CLI terminal access** - When a backend uses a Jean-managed
  CLI and no independent executable is available on `PATH`, Jean exposes the
  managed binary to normal terminals (`platform.EnsureManagedCLILink`). Unix
  and WSL use stable links in `~/.local/bin`; Windows uses a launcher in the
  per-user `WindowsApps` directory, which is on the standard user `PATH`. Jean
  repairs these launchers on startup and after managed installs or upgrades. A
  real system `PATH` installation always takes precedence.

- **Agent integrations** - Jean MCP is a mandatory runtime service. Startup
  always enables the Jean MCP socket and repairs the supported CLI config
  entries (`internal/jeanmcp`). Legacy `jean_mcp_enabled: false` values are
  migrated to `true`. The automatic writes (startup and the 5-minute repair)
  leave the entries alone when the Jean of the default data directory runs and
  this Jean uses another one, or when the data directory is in the temp folder
  and `HOME` is not (`foreignConfigReason` in
  `internal/mcpserver/configowner.go`). The Install buttons in Settings always
  write. These global entries carry only a
  `manual-dev`/`manual-prod` session label. Native CLI sessions (terminal
  sessions with a `session_id`) get the real session: the PTY sets
  `JEAN_SESSION_ID`, and the stdio helper uses it in place of a manual label
  (`callingSession` in `internal/mcpserver/stdio.go`). Codex does not pass the
  parent env to MCP servers, so a native Codex terminal also gets
  `-c mcp_servers.<name>.env_vars=[…]` (`start_terminal`). Then
  `get_current_context` and `create_worktree` work as in chat sessions (#981).
  Agent Browser (`internal/agentbrowser`) is on by default through
  `agent_browser_enabled` (default `true`; a saved `false` stays off), Settings
  → MCP Servers → Agent Browser. When it is on, startup installs Agent Browser
  plus Chrome for Testing when they are missing and repairs its MCP entries.
  When it is off, startup removes the Jean-written `agent-browser` MCP entries
  from the CLI configs. Jean identifies its own entries by
  `AGENT_BROWSER_RESTORE = "jean"` and keeps user-added entries. When it is
  off, the chat prompt assembly (`internal/chat/prompts.go`) also removes every
  global system prompt line that mentions Agent Browser before Jean sends it
  to any backend.
  These repairs run in the background so the UI and HTTP server do not wait
  for a first-run browser download.
  Agent Browser installation follows the official `npm install agent-browser`
  and `agent-browser install` flow:
  https://github.com/vercel-labs/agent-browser#installation
  Jean uses `agent-browser@latest` for its managed npm prefix. Do not remove
  the explicit tag: npm otherwise keeps the existing caret range, and a range
  such as `^0.37.1` does not accept `0.38.1` for a pre-1.0 package.
  When Agent Browser is on and startup settles, the client checks the npm
  registry for the latest Agent Browser version. When a newer version exists, Jean shows a persistent
  notification with **Update** and **Later** actions. Jean does not update the
  browser until the user selects **Update**.

- **Terminal** - Built-in PTY terminal emulator (`internal/terminal/`).
  On Unix, terminals launched with a command run it through the user's
  interactive login shell so package scripts and native CLI sessions inherit
  the same PATH as a normally opened terminal. Structured command arguments
  are shell-escaped before launch; Windows continues to invoke binaries or
  `.cmd`/`.bat` shims directly to avoid PowerShell argument rewriting.
  Sessions can use chat or terminal as their primary surface via
  `useUIStore.sessionPrimarySurface`. Full-screen terminal sessions own exactly
  one terminal instance via `sessionTerminalIds` and must render through
  `SingleTerminalView`/`terminal-instances.ts` so the selected experimental
  terminal renderer is respected; terminal tab bars remain only for side/drawer
  terminals. Full-screen pure CLI sessions persist their intent on `Session`
  (`primary_surface`, `terminal_command`, `terminal_label`) and lazily recreate
  a PTY only when the user reopens that session, so hidden historical CLI
  sessions do not start background processes. Native Claude terminal sessions
  receive a generated `--session-id` when created. Codex and OpenCode terminal
  sessions snapshot their backend history before launch and bind the single new
  native session/thread ID back to Jean metadata; ambiguous concurrent matches
  are never guessed. Cold restoration uses `claude --resume <id>`,
  `codex resume <id>`, or `opencode --session <id>` while preserving global
  permission/yolo flags. Legacy native terminal sessions without either a typed
  ID or persisted resume arguments show the native-history picker instead of
  silently launching an unrelated conversation. The native CLI picker
  (`internal/chat/nativehistory`) also merges backend-owned history from local
  stores where stable (`~/.codex/sessions/**` and
  `~/.claude/projects/<escaped-cwd>/**`) and imports a chosen history row as a
  Jean terminal session running the backend's native resume command. Resumable
  Jean chat sessions can likewise be duplicated into a separate native-client
  terminal session from the session-tab context menu; the original chat session
  remains unchanged. When an OpenCode chat run fails with a thread error or panic, the
  live session id is persisted to metadata before the registry entry that holds
  it is cleaned up, so the next send resumes the context the server may still be
  processing instead of starting a fresh conversation.

  Native PI terminal sessions receive a generated `--session-id` when created,
  persist that ID as `pi_session_id`, and reconnect with `pi --session <id>`.
  The native history picker reads PI JSONL sessions from
  `~/.pi/agent/sessions/**`, matching them by working directory. In web chat,
  `pi_agent_owns_policy` makes Jean a transparent PI client: Jean retains RPC
  transport, persistence, streaming, and attachments while omitting its
  `--tools` allowlist and appended system prompt so PI keeps ownership of its
  tools, extensions, and project instructions.

  **Terminal attention.** Full-screen Codex and Claude terminals report their
  turn lifecycle into a terminal-scoped signal file
  (`<app_data>/terminal-notifications/{terminal}.jsonl`, one NDJSON line per
  event — keyed by terminal, not session, because the tailer that deletes
  the file lives and dies with its terminal; `internal/terminal/attention.go`).
  Codex gets a `notify` override for the official `agent-turn-complete`
  event; Claude gets `UserPromptSubmit` / `Stop` / `StopFailure` / `Notification`
  (`permission_prompt|worker_permission_prompt` — plain-word matchers are exact,
  not regex) / `SessionEnd` hooks injected as inline `--settings`
  JSON, so the user's own `~/.claude/settings.json` is never touched. Jean tails
  the file, persists the Codex thread id and terminal activity timestamp, flips
  the session between working, waiting, and idle, invalidates session caches,
  and emits `terminal:working` / `terminal:attention` / `terminal:idle`.
  Attention also plays the configured waiting sound and fires an OS banner,
  matching `chat:done`; `terminal:idle` (the CLI is gone) silently clears both
  flags. The tailer emits one final `terminal:idle` when its terminal
  disappears, whatever ended the CLI — Codex has no session-end event to report
  with, and submitting `/exit` itself counts as terminal input, so without it a
  quit Codex session stays pinned to "in progress". In Codex terminals, Enter
  clears the waiting state and marks the session working (Codex has no
  prompt-submit event). Claude terminals ignore Enter, because Enter also
  confirms dialogs, menus, and local slash commands that start no turn; there a
  lone Esc or Ctrl-C settles the session to idle, because `Stop` does not fire
  on an interrupt. The backing Jean `sessionId` must therefore be carried through
  terminal creation, native-session reconnect, frontend terminal persistence,
  `start_terminal`, and both native/WebSocket transports. Terminals opened in an
  _external_ OS terminal cannot be instrumented and stay idle. Only the CLI
  Jean itself launches is instrumented; one the user starts _by hand_ in that
  terminal carries no hook and does not report.

  **Native remote UI.** When the desktop app selects a remote Jean, it keeps
  running its bundled React UI and routes shared backend commands and events to
  that server over authenticated HTTP/WebSocket transport. Local shell
  operations such as clipboard access, external URL opening, native menus, and
  notifications continue to use the local desktop commands
  (`core.CommandLocal`). When the preferred editor is Zed, "Open in Editor"
  also stays local: Jean rewrites the remote filesystem path to
  `ssh://[user@]host[:port]/path` and launches the local `zed` CLI (SSH fields
  live on the remote connection profile).

  **Native multi-server scope.** The desktop client can create independent
  background transports for enabled remote profiles. Each transport is
  isolated by server ID. Browser Web Access does not use this manager and
  continues to access only its serving Jean instance. New global client state
  must use a composite `(serverId, resourceId)` identity; raw server resource
  IDs are not globally unique.

  **SSH tunnel profiles.** A remote profile is either a direct Web Access URL
  or a desktop-managed `ssh -N` local forward to a loopback-only jean-server.
  The supervisor lives in `internal/desktop/sshtunnel/`. Its commands are
  desktop-only (`core.CommandLocal`), so neither WebSocket clients nor MCP can
  call them. See `docs/developer/ssh-tunnel.md`. Notifications such as ntfy are
  not part of this transport.

  **Web-mode persistence.** In web access (Go HTTP server + WebSocket),
  panel/side/drawer and modal terminals survive a full browser refresh. Three
  pieces cooperate:
  1. **Backend PTY registry** (`registry` in `internal/terminal/terminal.go`)
     keeps the real PTY process (`github.com/creack/pty` on Unix) alive, keyed
     by `terminal_id`. The frontend is a viewer; refresh never kills the PTY.

  2. **Event replay buffer** (`internal/server/replay.go`,
     `terminalBufferMaxEvents = 12000` events/terminal and
     `terminalBufferMaxBytes = 3MB` per terminal) holds the most
     recent `terminal:output` and `terminal:started` envelopes with monotonic
     sequence numbers. After a full-page refresh (`requestTerminalReplay`)
     or a reconnect, the frontend asks for events after a given `last_seq` and
     the backend streams the buffered slice.

  3. **UI state hydration** (`src/hooks/useUIStatePersistence.ts`,
     `restoreTerminalRuntimeState`) is web-only. On load it reads
     `terminal_instances` / `terminal_active_ids` / `terminal_panel_open` /
     `terminal_visible` from `ui_state.json`, then asks the backend for
     `get_active_terminals`. Only persisted terminals whose IDs are still live
     survive the filter; dead-PTY entries are cleared along with their
     `sessionTerminalIds` mappings.

  The frontend module-level Map in `src/lib/terminal-instances.ts` is the
  xterm.js cache; it survives React mount/unmount but not page refresh. After a
  refresh, `attachToContainer` checks `has_active_terminal` and, if true, calls
  `requestTerminalReplay(terminalId, 0)` so the buffered output is painted back
  into a fresh xterm.

  **Ordering pitfall.** `TerminalView`'s auto-create-default-shell effect is
  gated by `useUIStore.uiStateInitialized`. That flag flips to `true` only
  after `useUIStatePersistence` finishes its async hydrate — otherwise the
  effect would race `restoreTerminalRuntimeState`, spawn a phantom shell that
  gets overwritten when restore completes, and leave an orphan PTY in the
  backend registry. Don't remove the `uiStateInitialized` guard without
  re-checking the race.

  **Web Access reconnect.** When an established WebSocket drops, the page
  stays and `WsTransport` (`src/lib/transport.ts`) opens a new socket: backoff
  from 250ms to 5s, and at once on `online`, `visibilitychange`, `pageshow`
  or a network type change. The "Reconnecting to Jean..." overlay covers the
  view until the page has caught up. `onWsRecovery` in `App.tsx` drives this:
  - Commands pending at the drop reject with `WebSocket disconnected`. Unsent
    commands are dropped with them. A command sent during the gap is queued
    and runs on the new socket, unless its caller timed out first.
  - On open, the transport asks for the missed output of every terminal it
    tracks (`terminal_replay` with the last seen `seq`) and holds all events
    until the app resync settles (10s cap). Held events are dispatched in
    `seq` order, because live output can overtake a replay.
  - `resyncAfterReconnect` (`src/services/reconnect-resync.ts`) invalidates
    every query except `ui-state`, runs `refreshRunStates`, and replaces each
    running turn with a fresh `get_session` snapshot through
    `hydrateRunningSnapshot` (`dedupeReplayedOutput`). The held events then
    pass the replay filter, so text that is already in the snapshot is not
    shown twice.
  - Backends with a synthetic reply (`needsSyntheticReply`: OpenCode, Cursor,
    Command Code, ...) write their reply to the run log only when the turn
    ends. While the turn runs, `backend.Events` records the streamed reply in
    memory (`internal/chat/store/livereply.go`), and the running message of
    `get_session` carries it. A send or an OpenCode resume starts the record
    with `store.BeginLiveReply` and ends it with `store.EndLiveReply`.
  - The page reloads only when the server changed: `/api/auth` reports another
    `webBuildId`, or the heartbeat carries another `boot_id` (a restarted
    server has new sequence numbers and no terminals). Before that reload, the
    current canvas session modal and active session are copied to short-lived
    `sessionStorage` so the same session header is restored.

  **Dead-socket detection.** The server sends an app-level heartbeat when a
  socket opens and every 5s after that (`pingInterval` in
  `internal/server/ws.go`). The client checks every second and closes a socket
  with no inbound frame for two intervals, about 10-11s. Until the first
  heartbeat the limit is 25s, for servers that send no heartbeat on connect; a
  heartbeat without `interval_ms` keeps 50s.

- **Background Tasks** - Git/PR polling with focus-aware intervals (`internal/background/`); Auto Fix (Mr. Robot) issue polling/planning/yolo handoff and scheduler active-hours window in local time with midnight-crossing support (`internal/autofix/`). Scans list only issue numbers + labels; worktrees are never auto-deleted; closed/ineligible ones stop using capacity, get their queued or running plan-mode investigation stopped, and never go to yolo; failed starts/yolo runs give up after 3 attempts; GitHub rate limits defer the project 15 min. Runtime status (last scan, errors, failed issues) is in memory and exposed via `get_auto_fix_status` / `clear_auto_fix_failures`. See [Mr. Robot workspace](./mr-robot.md) for the canvas controls, preview, activity, and view separation.
- **HTTP Server** - Go HTTP server + WebSocket (`internal/server/`). `cmd/jean-server` and `jean --headless` run it. See [server-architecture.md](./server-architecture.md).
- **MCP** - Model Context Protocol server integration with per-project overrides (`src/services/mcp.ts`). First-party **Jean MCP** (`internal/mcpserver/`, tool list in `tools.json`) exposes project/worktree/session tools, usage + session model controls (`get_usage`, `set_session_model`), per-backend subagent limits (`get_subagent_limits`, `set_subagent_limit`: the `codex_max_agent_threads`, `claude_max_concurrent_subagents` and `copilot_max_concurrent_subagents` preferences through `patch_preferences`; Jean sends them as `agents.max_threads`, `CLAUDE_CODE_MAX_CONCURRENT_SUBAGENTS` and `COPILOT_SUBAGENT_MAX_CONCURRENT`), Run-command / panel-command dev environments (`get_run_environments`: running state, worktree/base session, startup command, ports, URL), plus the ship loop: `create_commit`, `push_worktree`, `detect_open_pr`, `link_worktree_pr`, `unlink_worktree_pr`, `create_pull_request`, `merge_pull_request`, `run_review`, `request_coderabbit_review` (thin wrappers over existing project commands). MCP `create_session` reuses an empty, idle chat session in the worktree before it creates another session; terminal, queued, running, closed, or previously used sessions are never reused. `reopen_session` restores a closed session and makes it the active session of its worktree. PR tools resolve repository paths from Jean's worktree ID; creation and linking persist the PR number and URL on the worktree. `link_session_issue` loads a GitHub issue as a context of the given session (repository resolved from the session's worktree) and emits `contexts` cache invalidation so the chat shows it. The default global prompt ("Jean Links") tells agents to call these link tools after they open a PR or issue themselves. `request_secret` asks the user for a secret in a chat card (`SecretRequestCard.tsx`) without blocking: the tool returns at once, the card sends the value to `save_secret_request`, which writes it to an owner-only file under `<app_data>/secrets/` (`internal/chat/secrets/`, no encryption), and the chat gets only the file path as the next user message. The file name comes from the session and tool call ids, so the card can show (`secret_request_status`) and delete (`forget_secret_request`) it. The user picks the retention on the card: until forgotten (default, for periodic tasks) or 24 hours (`-24h` suffix, removed by the hourly sweep). A `<stem>.json` file beside each value holds its label and ids. `list_secrets` shows every saved secret in a chat card (`SecretListCard.tsx`) with Delete buttons (`delete_secret`); the agent gets labels only, never values or paths. Secrets are scoped to the project of the session's worktree (`ownerId` = `project:<id>` in the info file). `list_secrets` shows only that owner (the card can switch to all), and `get_secret(label)` returns the path of a saved secret of the same owner, so new sessions and scheduled tasks can reuse it. Scope is not a security wall: all agents run as the same OS user.
- **Model Catalog** - CDN-driven model lists and reasoning capabilities with bundled offline fallback ([model-catalog.md](./model-catalog.md))
- **CLI Management** - Claude CLI, Codex CLI, Cursor CLI, OpenCode, PI, Command Code, Grok, Kimi Code, Antigravity, Muse, Kiro, GitHub Copilot, and gh CLI installation/versioning (one package per CLI under `internal/cli/`)

Cursor-specific notes:

- Cursor auth/status checks must use short timeouts; `cursor-agent status/about` can hang indefinitely
- Cursor chat integration should use `cursor-agent --print --output-format stream-json` and parse structured NDJSON, not terminal text scraping
- Native Windows does not provide Cursor's OS sandbox, so Jean uses Cursor's `--sandbox disabled` allowlist mode there; enable WSL and use the Linux CLI when OS-level sandboxing is required
- Cursor only supports `--mode plan` and `--mode ask`; build/yolo omit `--mode` (full agent). Build uses `--sandbox enabled` (no `--force`, errors if the sandbox is unavailable); yolo uses `--yolo --sandbox disabled --force`
- Cursor `plan` runs synthesize an `EnterPlanMode` timeline item from Jean so the native plan banner/instructions survive streaming + JSONL reload
- Cursor history repair should prefer complete message snapshots / repeated-prefix cleanup; avoid destructive suffix trimming during reload

Grok-specific notes (`internal/chat/grok/`):

- Grok chat uses ACP over stdio (`grok --no-auto-update --no-plan --permission-mode <policy> agent ... stdio`) instead of `grok -p`, because headless `-p` streaming JSON does not expose reliable tool-call events. Plan and yolo sessions pass `--leader`, which attaches the client to Grok's shared leader (`~/.grok/leader.sock`); Grok starts it if needed, and MCP and the agent backend are shared across those Jean sessions. Build, supervised, and auto sessions pass `--no-leader` and get their own agent, so the shared leader cannot carry an always-approve setting into them. Each session still has its own stdio client and ACP session.
- On Unix, one detached Grok ACP host (`--jean-grok-acp-host`) stays alive per Jean session and accepts follow-up prompts on a stable socket. `keep_ai_servers_warm` gates it: on, the host idle-stops after 10 minutes; off, it exits when the turn finishes. A model, effort, execution-mode, working-directory, or MCP change replaces that session's host and reloads via persisted `grok_session_id`. Cancelling a turn sends ACP `session/cancel` and leaves the host up when that prompt finishes.
- ACP `session/update` chunks are mapped to Jean's common chat stream events (`chat:chunk`, `chat:tool_use`, `chat:tool_result`, `chat:done`), and ACP session ids are persisted as `grok_session_id` for later `session/load`.
- Jean implements the minimal ACP client surface Grok needs for headless tool execution: `session/request_permission` and `terminal/*`. Jean does not advertise file-system capabilities, because Grok would then send binary image reads through the text-only `fs/read_text_file`. Plan mode auto-approves research tools (`read`/`search`/`think`/`fetch`/`execute`, including `run_terminal_command` / `terminal/*`) so investigations can use `gh`/`git`/`rg`/etc., and denies mutating file tools (`edit`/`delete`/`move`/`write`); build/yolo auto-approve via ACP/CLI flags. Synthetic ExitPlanMode is only injected for plan-like content (not short research preambles).
- **All modes** launch Grok ACP with `--no-plan`. Grok's native `exit_plan_mode` requires the TUI approval surface ACP cannot show; leaving native plan enabled caused Jean plan-mode turns to hang after research. Jean plan mode is enforced with a plan-mode system instruction, mutation-blocking tool permissions, and synthetic ExitPlanMode. Yolo also passes `--always-approve`.
- Image attachments go to Grok inline: `buildACPPrompt` sends the text block first, then each attached image as a base64 ACP `image` block.
- **MCP:** Jean discovers Grok-visible servers from `~/.grok/config.toml` / project `.grok/config.toml`, plus Claude/Cursor/`.mcp.json` compat sources (same merge set as grok-build). Health uses `grok mcp doctor --json`. On each turn Jean (1) temporarily syncs `disabled_mcp_servers` so only session-enabled servers auto-load, (2) passes enabled configs as ACP `mcpServers` on `session/new`/`session/load`, then (3) restores the previous disabled list when the turn ends. Unix detached hosts receive MCP via `--mcp-servers-file`.

Kimi Code-specific notes (`internal/chat/kimi/`):

- Jean manages the official `@moonshot-ai/kimi-code` npm package or uses a `kimi` binary from `PATH`.
- Interactive chat uses the official `kimi acp` stdio protocol. Jean maps ACP text, thinking, tool, image, session-resume, cancellation, and permission-mode behavior into the shared chat event model.
- Jean maps execution modes to Kimi's native modes: `plan` → `plan`, `build` → `auto`, and `yolo` → `yolo`. Final plan text is exposed through Jean's standard plan-approval tool shape.
- Kimi session IDs are persisted as `kimi_session_id`; each follow-up starts a fresh ACP process and uses `session/resume` for conversation continuity. On Unix, interactive turns run through a detached Jean ACP host (`--jean-kimi-acp-host`) that owns Kimi's stdio, appends ACP updates to the run JSONL, accepts cancellation over a short local socket, and can be reattached through `resume_session` after Jean restarts. Windows retains the attached, non-survivable fallback.
- Configured models are discovered with `kimi provider list --json`. Magic-prompt operations use `kimi -p` with strict JSON instructions and validation because Kimi Code does not expose a native JSON Schema output flag.
- MCP entries are discovered from `~/.kimi-code/mcp.json` and project-local `.kimi-code/mcp.json`; Kimi Code loads those servers when the ACP session starts.

### Component Hierarchy

```
MainWindow (Top-level orchestrator)
├── DevModeBanner (dev-only overlay)
├── TitleBar (Window controls + toolbar, Settings gear on desktop)
├── LeftSideBar (Collapsible, pixel-resizable)
│   └── ProjectsSidebar: SidebarHeader, Inbox (Pinned / Needs you / Recent / Working),
│       Projects (ServersList + ProjectTree), Snoozed shelf, SidebarFooter
├── MainWindowContent (Primary content area)
│   ├── ChatWindow (when worktree selected — always shows chat view)
│   │   ├── Chat view (CompactMessageList + ChatInput + ChatToolbar)
│   │   ├── Full-screen terminal surface (optional primary worktree surface)
│   │   ├── TerminalPanel (integrated PTY terminal)
│   │   └── ReviewResultsPanel (AI code review findings)
│   ├── ProjectCanvasView (when project selected, no active worktree)
│   └── Welcome screen (when nothing selected)
└── Global Overlays
    ├── CommandPalette
    ├── PreferencesDialog
    ├── ProjectSettingsDialog
    ├── CommitModal
    ├── OnboardingDialog / FeatureTourDialog / JeanConfigWizard
    ├── CliUpdateModal / UpdateAvailableModal / CliLoginModal
    ├── OpenInModal
    ├── WorkflowRunsModal
    ├── MagicModal / ReleaseNotesDialog / UpdatePrDialog
    ├── NewWorktreeModal / BranchConflictDialog
    ├── AddProjectDialog / GitInitModal
    ├── CloseWorktreeDialog / QuitConfirmationDialog
    └── Toaster (Notifications)
```

### Canvas View

**ProjectCanvasView** (`src/components/dashboard/ProjectCanvasView.tsx`) shows sessions across all worktrees in a project, grouped by worktree with section headers. Sessions are opened via `SessionChatModal` overlay.

Shared infrastructure in `src/components/chat/`:

- `session-card-utils.tsx` - `computeSessionCardData()` and `SessionCardData` type
- `hooks/useCanvasKeyboardNav.ts` - Arrow key navigation with visual-position neighbor finding
- `hooks/useCanvasShortcutEvents.ts` - Event handlers for plan/recap/approve shortcuts
- `hooks/useCanvasStoreState.ts` - Store state subscriptions for card data

### Issues & PRs view (all projects)

`src/components/github-view/` is a full-screen dialog with the issues, PRs, discussions, security items, and tracker items (Linear, Sentry, Plane, Orbit) of several projects. The code and the saved keys still use its first name, "GitHub view". Open it from the title bar, the sidebar footer (also on mobile), the command palette (`open-github-view`), or `Cmd/Ctrl+Shift+G` (`open_github_view`). `ui-store.githubViewOpen` controls it.

- **Projects**: the view starts empty. The user adds projects in `ProjectsPicker`. The selection is shared by all clients (desktop, phone, web access): each server saves `github_view_added_at` on its own project record (`set_project_github_view`), and `list_projects` returns it. See `github-view-projects.ts`. Projects of every git provider can be added. Copies of one repository on several Jean servers are one entry (`groupProjectCopies`), and adding it marks every online copy, because a phone may not see the copy on the desktop. Each device shows the copy on the server last chosen in "Run on", else the copy used last. `projects-store.githubViewProjectIds` (client view state) keeps only repositories whose servers are too old to save the selection; the list of older versions moves to the servers when the view opens.
- **Data**: `useGitHubViewData` runs one query per project and item type. It uses the same `*QueryOptions` builders as the New Session window, so both share the cache. The active tab loads first; the other git host tabs load after it for their counts. A tracker loads only when its tab is open.
- **Availability**: the view shows only what a project can list. `useAvailableKinds` decides: git items need the provider's CLI on the server of the project, discussions and security items need GitHub, and a tracker needs its settings (`has*Access`). A list that is not available is `null`: the project has no group in that tab, and a tab without groups is hidden. A CLI that is signed out, or a tracker key that is refused, stays visible as a note with a button in its project group. Projects that share a tracker workspace list the same items; "Select all" checks each of them once (`uniqueEntries`).
- **Start**: `useStartGitHubItems` creates the worktree in the project of the row. An item that already has a worktree, in any online copy of the repository, is not started again: a match in another copy has its `projectId`, and its `serverName` when it is on another server.
- **Toasts**: while the bulk bar shows, the dialog has `data-github-view-bulk`, and `src/App.css` moves the toasts above the bar.
- **Click meaning**: rows are shared with the New Session window, where Cmd/Ctrl+click starts in the background. `BackgroundByDefaultContext` inverts this: in this view a click starts in the background and Cmd/Ctrl+click opens the session. A new shared row must use `useIsBackgroundClick`, not read the modifier keys itself.

### Magic prompts in new sessions

A magic prompt or investigation that opens a NEW session follows the `default_new_session_kind` preference (the CMD+T default). Call `openMagicPromptInTerminal()` from `src/lib/magic-prompt-session.ts` before you create the chat session:

- It returns `null` when the prompt stays in Jean Chat: the preference is `chat`, the execution mode has no native CLI equivalent (plan mode on a CLI other than Claude), or the CLI is not installed. Then continue with the chat path.
- Otherwise it creates a native CLI terminal session, starts the PTY, and types the prompt into the CLI when the CLI turns on bracketed paste. The caller opens the returned session the same way it opens a chat session.
- A plain `terminal` preference runs the magic prompt's own backend. A CLI backend preference runs that CLI.
- The prompt is never a command-line argument, so it is not shell-parsed and is not saved in the resume arguments.

Keep Jean Chat for runs that must work with no open client (backend-owned background investigations), and for flows that need Jean structured output or Jean plan approval.

### Magic prompt layers (global, jean.json, project)

Magic prompt settings have three layers. `preferences.MergeMagic` (`internal/preferences/magic.go`) merges them per key; an absent or empty value inherits the next layer:

| Setting                                                     | Precedence                                                                                      |
| ----------------------------------------------------------- | ----------------------------------------------------------------------------------------------- |
| Prompt text (`magic_prompts` keys)                          | project (`projects.json` `magic`) > `jean.json` `magic` > global preferences > built-in default |
| Models, backends, providers, efforts, modes, review runners | project > global > default                                                                      |
| Custom commands (`custom_magic_commands`)                   | merged by `id`: project > `jean.json` > global                                                  |

- `jean.json` comes from the repo, so Jean does not trust it. Its `magic` block (`preferences.JeanMagic`) holds prompt text and commands only. Its commands always run in `plan` mode with the default backend and model. A project command with the same `id` replaces it, so the user can pick another mode locally.
- `projects.ResolveEffectiveMagic(rt, worktreeID, projectID)` loads the three layers. It reads `jean.json` with `projects.ResolveJeanConfig`, the same worktree-or-project copy selection the run scripts use. It runs no git commands when no copy has a `magic` block.
- Go code that reads magic settings for a known worktree calls `projects.ApplyEffectiveMagic(rt, &prefs, worktreeID, projectID)` right after it loads preferences. If `projects.json` cannot be read, it falls back to the global settings. The project `custom_system_prompt` stays separate and is still added to the global system prompt.
- Commands: `get_effective_magic_settings`, `set_project_magic_value`, `set_project_magic_review_configs`, `upsert_project_magic_command`, `delete_project_magic_command`. Writes invalidate `projects` and `magic`.

### UI Primitives

Use these shared primitives instead of one-off styling:

- **Button sizes.** `size="icon-xs"` (24px) and `size="icon-sm"` (28px) for compact icon buttons. Do not override `size="icon"` with `h-6 w-6` or `h-7 w-7`. Variants are flat; `raised`/`raisedInset` are for a single primary call to action only.
- **Badge tones.** `Badge` variants `success`, `warning`, `info`, `danger`, and `subtle` replace hand-made `bg-x/10 text-x` pills.
- **Status colours.** Use only the tokens `success`, `warning`, `info`, `destructive`, and `muted-foreground`. Raw palette colours are for brand conventions only (Linear violet, GitHub merged purple, provider logos).
- **Small text.** `text-2xs` is the smallest step of the type scale. Do not use `text-[8px]` to `text-[11px]`.
- **Modifier hints.** `Kbd`/`KbdGroup` with `modHint` (or `data-mod-hint` on a raw `<kbd>`) hides a shortcut hint until the user holds ⌘/Ctrl/Alt. Single-key hints that work without a modifier stay visible and muted.
- **Empty states.** `Empty`, `EmptyHeader`, `EmptyMedia`, `EmptyTitle`, and `EmptyDescription` from `src/components/ui/empty.tsx`. Inside panels, use compact padding and no dashed border.
- **Help text.** `HelpTip` (`src/components/ui/help-tip.tsx`) shows help in a tooltip instead of a paragraph.
- **Relative time.** `formatRelative` (`src/lib/relative-time.ts`) formats unix seconds as "now", "5m ago", or "in 2h".

### File Organization

```
src/
├── components/
│   ├── chat/              # ChatWindow + 50 files, 12 extracted hooks in chat/hooks/
│   ├── command-palette/   # CommandPalette (cmdk-based)
│   ├── commit/            # CommitModal
│   ├── dashboard/         # ProjectCanvasView
│   ├── layout/            # MainWindow, MainWindowContent, sidebars, update modals
│   ├── magic/             # MagicModal, LoadContextModal, ReleaseNotesDialog, UpdatePrDialog
│   ├── onboarding/        # OnboardingDialog, FeatureTourDialog, JeanConfigWizard
│   ├── open-in/           # OpenInSubmenu, ScriptsSubmenu, OpenInModal
│   ├── preferences/       # PreferencesDialog, settings panes (BackendsPane groups CLI backends)
│   ├── projects/          # ProjectTree, WorktreeList, AddProjectDialog, ProjectSettingsDialog
│   ├── shared/            # GhAuthError, GlabAuthError, LinearAuthError, WorkflowRunsModal
│   ├── titlebar/          # TitleBar, platform-specific window controls
│   ├── ui/                # 45+ shadcn/ui primitives
│   └── worktree/          # NewWorktreeModal, BranchConflictDialog
├── hooks/                 # 20+ global hooks
│   ├── useUIStatePersistence.ts      # Persist UI state to disk
│   ├── useSessionStatePersistence.ts # Persist session state to disk
│   ├── useMainWindowEventListeners.ts # Global keyboard/event handlers
│   ├── usePrWorktreeSweep.ts         # Sync PR worktrees for polling
│   ├── useCliVersionCheck.ts         # CLI version monitoring
│   ├── useTerminal.ts                # PTY terminal lifecycle
│   └── ...                           # useGhLogin, etc.
├── lib/
│   ├── commands/          # Command system (registry + domain command files)
│   ├── transport.ts       # invoke/listen over the MyGo bridge or WebSocket
│   ├── native-bridge.ts   # MyGo bridge (Jean.Invoke, jean:event)
│   ├── query-client.ts    # TanStack Query client configuration
│   ├── logger.ts          # Frontend logging
│   ├── sounds.ts          # Audio feedback
│   └── ...                # utils, platform detection, theme, recovery
├── services/              # TanStack Query hooks + invoke wrappers
│   ├── chat.ts            # Session/message queries and mutations
│   ├── claude-cli.ts      # Claude CLI queries
│   ├── projects.ts        # Project/worktree queries
│   ├── github.ts          # GitHub issue/PR queries
│   ├── git-status.ts      # Git status polling + events
│   ├── mcp.ts             # MCP server configuration
│   ├── preferences.ts     # App preferences queries
│   ├── ui-state.ts        # UI state persistence queries
│   └── ...                # files, gh-cli, pr-status, skills
├── store/                 # Zustand stores
│   ├── chat-store.ts      # Active sessions, streaming state, canvas tabs
│   ├── projects-store.ts  # Selected project/worktree, sidebar state
│   ├── terminal-store.ts  # Terminal instances and state
│   └── ui-store.ts        # Sidebar visibility, modal state, preferences cache
└── types/                 # Shared TypeScript types
    ├── chat.ts, preferences.ts, projects.ts, ui-state.ts
    ├── github.ts, gh-cli.ts, claude-cli.ts, pr-status.ts
    └── keybindings.ts, terminal.ts, commands.ts
```

### Session deletion and purge

Closing a session is a soft delete. The session leaves the UI at once, but its
data stays on disk for 30 days (`lcRetentionDays`, not configurable). There is
no restore UI. The persisted `archived_at` field on a session keeps its old
name and now means "deleted at". `cleanup_deleted_items` in
`internal/projects/chatops/cleanup.go` purges expired sessions. The backend
runs it at startup and every 24 hours (`lcStartPurgeLoop`). Worktrees archived
by an older Jean release are purged 30 days after their archive time. Closing a
worktree deletes the git worktree and its branch immediately.

## Performance Patterns

### The `getState()` Pattern (Critical)

**Problem**: Store subscriptions in callbacks cause render cascades.

**Solution**: Use `getState()` for callbacks that need current state:

```typescript
// ✅ Good: Stable callback, no cascades
const handleAction = useCallback(() => {
  const { currentData, updateData } = useStore.getState()
  updateData(currentData.modified)
}, []) // Empty deps - stable reference

// ❌ Bad: Re-creates on every state change
const { currentData, updateData } = useStore()
const handleAction = useCallback(() => {
  updateData(currentData.modified)
}, [currentData, updateData]) // Cascades on every change
```

See [performance-patterns.md](./performance-patterns.md) for complete patterns.

## Security Architecture

### Backend-First Security

File operations happen in Go, and Go validates the paths:

- `/api/files/` serves only files inside the app data directory. `/api/project-files/` serves only files inside known project roots. `internal/server/files.go` resolves symlinks before it checks containment (`resolveAppDataFilePath`, `pathWithin`).
- Desktop-only file commands (`fs_read_file_base64`, dialogs, opener) are `core.CommandLocal`. WebSocket clients cannot call them.
- `opener_open_url` opens only `http`, `https`, and `mailto` URLs.

### Input Sanitization

Use the shared sanitizers. Do not write a new one:

- `store.SanitizeFilename` keeps letters, digits, `-`, and `_`, and replaces every other character with `-`.
- `projects.SanitizeFolderName` and `projects.SanitizeDirectoryName` make worktree and project folder names.

## Integration Patterns

### Multi-Source Event Coordination

The same action can be triggered from multiple sources:

```typescript
// All trigger the same command
handleKeyboard('cmd+comma') → commandContext.openPreferences()
handleMenu('menu-preferences') → commandContext.openPreferences()
handleCommand('open-preferences') → commandContext.openPreferences()
```

### Atomic File Operations

All disk writes are atomic. Use `platform.WriteFileAtomically` (temp file, then rename). Use `platform.WriteFileAtomicallyWithBackup` when the old file must stay as a backup.

### Image Processing

Images pasted, dropped, or selected from the native file picker into chat are processed in Go before saving (`processImage` in `internal/chat/files/image.go`):

- **Resize**: Max 1568px on longest side (Claude's internal limit)
- **Compress**: Opaque PNGs → JPEG at 85% quality (typically 5-10x smaller)
- **Skip**: GIFs (may be animated), images < 50KB, already-compressed formats
- Token cost: `(width × height) / 750` tokens per image

### GitHub API quota for background calls

GitHub gives REST (`core`) and GraphQL (`graphql`) separate hourly quotas. Agents' own `gh pr create/view/checks` calls spend the GraphQL quota too. `internal/cli/gh/quota.go` keeps one in-memory quota book for each resource, shared by Jean's background `gh` calls:

- **Reserve**: background calls stop when less than 10% of a quota is left, until the reset. User actions are not gated.
- **Pause**: a "rate limit" error pauses that resource until the known reset. A secondary limit pauses it for 60 s. Otherwise the pause is 15 min.
- **REST polling**: `gh.BackgroundRESTGet` runs `gh api -i`, reads the `x-ratelimit-*` headers, and sends the cached ETag. A `304` costs no quota.
- **GraphQL subcommands** (`gh issue list`) do not show headers. Call `gh.Refresh` first, which reads `GET /rate_limit` (free).

Background git status (`internal/projects/gitstatus.go`) fetches each remote branch at most once per 25 s per repository (`gsFetchTTL`). The key is the git common dir, so one fetch serves all worktrees of a project. Failed fetches count too. Fetches run with `GIT_TERMINAL_PROMPT=0`, so they never wait for credentials. A fetch that runs longer than 30 s is stopped with its whole process tree (`platform.OutputWithTimeout`), so a stalled connection cannot block the poll loop. Untracked files larger than 1 MB count as one added line, so polls do not read them again and again.

PR status polling (`internal/integrations/github/prstatus.go`) uses REST. It does not use `gh pr view`. REST has no `reviewDecision`, so Jean takes the result from each reviewer's latest review. Mr. Robot scans use the GraphQL reserve and pause.

### Headless Mode

The Go HTTP server (`internal/server`) runs Jean without the native window. Start it with `jean --headless` or `cmd/jean-server`:

- Serves the bundled frontend
- WebSocket `/ws` carries commands and real-time events (the same registry and event stream as the desktop bridge)
- Bearer token or session-cookie authentication; configurable host and port; localhost-only by default

## Development Workflow

### Quality Gates

Before any changes are committed:

```bash
bun run check:all  # Frontend checks: types, lint, format, tests
bun run go:test    # go vet ./... && go test ./...
```

Run the app with `bun run mygo:dev` (desktop) or `bun run go:server` (headless). Build the desktop app with `bun run mygo:build`.

### Documentation-Driven Development

1. **Understand patterns** - Read relevant docs in `docs/developer/`
2. **Follow established patterns** - Don't invent new approaches
3. **Update docs** - Document new patterns as they emerge
4. **Test comprehensively** - Use the established testing patterns

## Extension Points

### Adding New Features

1. **Commands** - Add to appropriate command group file
2. **State** - Choose appropriate layer (useState/Zustand/TanStack Query)
3. **UI** - Follow component architecture guidelines
4. **Persistence** - Use established data persistence patterns
5. **Testing** - Add tests following established patterns
6. **Documentation** - Update relevant docs

### Adding New Systems

When adding entirely new systems:

1. **Create focused docs** - Add new file to `docs/developer/`
2. **Follow architectural patterns** - Use established bridge patterns
3. **Integrate with command system** - Make actions discoverable
4. **Add keyboard shortcuts** - Follow shortcut conventions
5. **Update this guide** - Add system to architecture overview

## Best Practices Summary

1. **Follow the onion** - Use the three-layer state architecture
2. **Commands everywhere** - Route all actions through the command system
3. **Performance first** - Use `getState()` pattern to avoid cascades
4. **Security by default** - Validate all inputs, especially file paths
5. **Event-driven bridges** - Keep Go and React loosely coupled
6. **Test everything** - Use quality gates to maintain code health
7. **Document patterns** - Keep docs current as patterns evolve

### Cross-platform CLI resolution and launch

When resolving external CLIs from PATH, use `platform.DetectCLIInPath` or
`platform.FindCLIInHostPath` instead of parsing `where`/`which` output manually.
On Windows, npm installs can return an extensionless Unix shim before the runnable `.cmd`/`.exe`
shim; the shared selector (`platform.SelectCLICandidate`) ranks `.exe`, `.cmd`, `.bat`,
extensionless, then `.ps1`.

When launching a resolved CLI path, use `platform.CLICommand` instead of
`platform.SilentCommand` directly. It keeps `CREATE_NO_WINDOW`, redirects an extensionless Windows shim to
its `.exe`/`.cmd`/`.bat` sibling, and routes commands through WSL when WSL mode is enabled. Pass the
working directory as the `cwd` argument so WSL launches receive `wsl.exe --cd ...` rather than a
host-only cwd. Use `platform.HostCLICommand` instead when the arguments are host paths that a Linux CLI
inside the WSL distro could not act on, such as `npm install --prefix <app data dir>`.

A `.cmd`/`.bat` shim cannot be launched by `CreateProcessW` directly, and the two ways to launch one
are not interchangeable. `CLICommand` wraps it in `cmd.exe /C`, which tolerates arguments
containing newlines — agent backends pass whole chat prompts and pretty-printed JSON schemas as
arguments, so they need this. `HostCLICommand` instead builds the `cmd.exe` line itself
(`makeBatCommandLine` in `internal/platform/batch.go`): it escapes each argument for batch parsing,
quotes the line so a spaced shim path such as `C:\Program Files\nodejs\npm.cmd` still parses, and
passes `/d` so AutoRun cannot run. It rejects CR/LF in batch arguments, so only use
`HostCLICommand` where arguments are simple values such as package names and paths. Pass every
argument to the constructor: arguments appended to `cmd.Args` later are ignored for a batch shim.
Do not hand-roll either wrap at a call site.

To launch a tool by bare name from PATH (`npm`, `npx`, `node`), use
`platform.PathToolCommand`. Windows `PATH` search only appends `.exe`, so spawning bare
`npm` cannot find the `npm.cmd` a stock Node.js install ships (issue #675). A test in
`internal/platform/process_test.go` fails if `npm`/`npx` are ever spawned by bare name again.

When opening a URL in the system browser, use `platform.OpenURLInBrowser`. On Windows it runs
`cmd /c start` through `platform.SilentCommand` so the intermediary console never flashes. Do not
build a raw `cmd /c start` command.

## Context compaction status

A backend that reports the start of a context compaction calls `events.Compacting(true)`, and `events.Compacting(false)` when it ends or fails (`chat:compacting`, `internal/chat/backend/events.go`). `StreamingStatusBar` shows "Compacting context…" next to the run timer; there is no toast. The end of a run also clears it. Sources: Claude `system/status` lines with `status: "compacting"`, Codex `contextCompaction` items, PI `compaction_start` / `compaction_end`, OpenCode 1.x `compaction` parts and `session.compacted`, OpenCode 2.x `session.compaction.*`. The other backends report no compaction that Jean reads.

## Claude CLI mid-turn steering

Without the host, Claude runs pipe the input file into a detached `claude --print --input-format stream-json ...` process that appends to `run.jsonl` (`proc.SpawnDetachedClaude`). stdin closes after the first message, so nothing can reach a running turn. When `claude_auto_steer_enabled` is on (the default), on Unix, and the resolved CLI lists `--replay-user-messages` in `--help` (`useHost` in `internal/chat/claude/args.go`), Jean starts a detached **Claude host** instead (`internal/chat/claude/host.go`, `hostproc_unix.go`, modeled on the PI RPC host).

- Jean launches itself with `--jean-claude-host` through `proc.SpawnDetachedProcess` (own session, `setsid`). The host owns the `claude` child, writes the initial prompt, keeps stdin open, and appends child stdout/stderr to the run JSONL. The run survives Jean quitting.
- Socket: `<app_data>/r/c<sid8><run8>.sock` (`hostSocketPath`). Request `{"type":"steer","message":...}`; reply `{"ok":true}` or `{"ok":false,"error":...}`. `steer_claude_turn` returns the error and the frontend falls back to the queue.
- Finish rule (pure `hostState`): on `result`, close stdin (CLI exits) unless a steer was written that the CLI has not echoed yet, or a `Monitor` still runs (`runningMonitors`). With stdin closed the CLI kills its Monitors 10 minutes after the `result`. When a Monitor ends or expires (30 minutes at most), the CLI starts one more turn, and its `result` closes stdin. A safety net closes stdin when the CLI stays idle for 30 s with no Monitor running (`idleGrace`).
- Monitor wait: while a complete reply waits only for Monitors, the tailer emits `chat:monitor_wait` with their descriptions ("" ends the wait) and `get_run_states` / `get_session_status` return `waitingForMonitor`. `StreamingStatusBar` shows it, and `CompactStreamingTicker` shows the newest reply in full below the activity row. A steer in this state starts a normal turn, and its answer goes to the chat, not to the Monitor event log. Queued prompts are steered in when the wait starts.
- Echo filter: with `--replay-user-messages` the CLI re-emits each consumed stdin message as `{"type":"user","isReplay":true,...}`. The host drops all of them. It writes `{"type":"steered_user_message","text":...}` itself when it accepts a steer, so a page reload or another web client sees the steer before the CLI consumes it. No parser sees a replayed user line, so the prompt never shows twice. `store.ParseRunToMessage` maps `steered_user_message` to a user-input content block.
- Markers: the host writes `{"type":"jean_claude_host_start"}` first and `{"type":"jean_claude_host_exit","code":N}` last (`store.ClaudeHostStartType`, `store.ClaudeHostExitType`). The tailer (`internal/chat/claude/tail.go`) sees the start marker and then ends only at the exit marker (or on cancel / dead process), not at the first `result`. Usage is summed over all `result` lines. `steer_claude_turn` emits `chat:steered` when the host accepts the steer, so the prompt shows at once. The tailer emits `chat:steered` on `steered_user_message` only for steers that this Jean process did not announce (for example after a restart; `markSteerAnnounced`, `takeAnnouncedSteer`). Live and history show the steer at the accept point. Runs from hosts started by older Jean builds still write it at the consumption point.
- Recovery and cancel are unchanged: `run.pid` is the host PID, `store.RecoverIncompleteRunsFor` uses liveness + `type:"result"`, and `platform.KillProcessTree` reaps the host process group (host + `claude` + MCP children).

Known limitations:

- A steer only lands at a tool boundary. A long tool call or a subagent Task call delays it. The UI shows it at once, but the model sees it only then.
- A steer during a no-tool answer becomes a second turn in the same process (like the queue, but without a new run).
- Model, execution mode, effort, and thinking cannot change for a steer. They apply from the next normal message.
- Mid-turn injection is observed CLI behavior (tested with Claude Code 2.1.285+), not a documented contract. This is why the setting is off by default.
- One extra host process per running Claude session. Windows/WSL, older CLIs, and runs started before the setting was enabled keep the plain pipeline; steering them fails and the prompt is queued.

## OpenCode 1.x and 2.x

OpenCode 2.x (from 2.2.0) replaced the 1.x HTTP API (issue #896). Jean
supports both in one package, `internal/chat/opencode/`. The 1.x code is in
the `v1_*.go` files; 2.x turns run in the `v2_*.go` files. Never add 2.x paths
to the 1.x files.

- **Detection**: `opencodeserver.Acquire` returns an `opencodeserver.Server`
  with the URL, the API version, and the password. A JSON answer on
  `/global/health` is 1.x. Otherwise `GET /api/info` with HTTP Basic auth
  (user `opencode`) must report a 2.x version. Branch on the server's API
  field; do not probe again.
- **Auth**: 2.x requires a password on every `/api` call. Jean starts a
  managed 2.x server with a random `OPENCODE_SERVER_PASSWORD`. For an
  unmanaged 2.x server, Jean reads `OPENCODE_SERVER_PASSWORD` from its own
  environment.
- **Responses**: success bodies are `{data: ...}`; errors are
  `{_tag, message}`. Bare GET paths return the web UI HTML with status 200,
  so never treat a 200 as proof of the API.
- **OpenCode Go usage**: `get_opencode_usage` (`internal/opencodeserver/usage.go`)
  reads `GET /api/experimental/usage/limits` from a 2.x server, which refreshes
  its own Console login. 1.x, and 2.x without a Console login, ask
  `https://opencode.ai/zen/go/v1/usage` with `OPENCODE_API_KEY` or the
  `opencode-go` key in `auth.json`. The result is `null` without a Go
  subscription, and the UI then shows nothing.
- **Turns**: `POST /api/session/{id}/prompt {text, files, delivery:"steer"}`
  returns an inbox id at once. The turn ends with
  `session.execution.succeeded|failed|interrupted` on the global
  `GET /api/event` stream, but only after every inbox id Jean sent was
  delivered (`session.inbox.delivered`). A steer delivered after the end
  starts a new execution. `v2_turn.go` holds this as a pure state machine
  (`v2TurnState`); keep it free of I/O so it stays unit-tested.
- **Background work**: the 2.x `subagent` tool, and `shell` with
  `background: true`, return at once (`metadata.status: "running"` on the
  result; the progress of a foreground call says "running" too, so only a
  result counts). The parent goes idle while the work runs. Each report is a
  `synthetic` inbox message (`metadata.source: "subagent"` or `"shell"`) that
  starts a new parent execution. The Jean turn stays open until every direct
  subagent and shell reported; the report is the output of the call, so the
  Subagents panel shows it as running until then.
  - Nested agents report to their direct parent only. The first report of an
    agent whose own work still runs has `metadata.state: "completed"`, but its
    text tag has `state="running"`: it is not final.
  - A dev server never reports. Once no session of the turn has been in
    `GET /api/session/active` for `v2BackgroundIdleLimit` (10 minutes), a
    successful turn ends. Its shells stay alive.
  - Interrupts do not cascade. A cancelled, failed or interrupted turn
    interrupts every descendant session, stops the pending shells (`DELETE
/api/shell/{id}?location[directory]=…`; without the location the server
    does nothing), and interrupts a parent again when a report wakes it.
  - After a reconnect or restart, launches and final reports come from the
    session history newer than the turn's prompt, and nested work from the
    histories of the subagent sessions.
- **Subagent tool calls**: they stream on `/api/event` with the child's
  `sessionID`. Jean shows them with `parent_tool_use_id`, without content
  blocks or child text, and reads them from the child histories when the turn
  ends. `store.AppendSyntheticReply` writes each on its own run-log line, as
  in a Claude log.
- **History repair** (`v2_repair.go`, `backend.HistoryRepairer`): older
  versions ended a turn at the first idle. Loading a session rebuilds, in the
  background, each finished 2.x run whose log has a `subagent` tool call. The
  run log is replaced only when every read succeeded, the prompt is in the
  history page, no session of the turn is active, every logged tool call is
  in the rebuild, and the run had no steer. One attempt per run per process,
  except while the turn is still active.
- **Steering** (`v2_steer.go`): a steer posts only while the turn is
  registered, and the turn unregisters only when no steer is pending, under
  one lock. A failed steer is sent as a normal message.
- **Permissions**: the same action names as 1.x (`read`, `edit`, `glob`,
  `grep`, `skill`, `question`, `todowrite`, `external_directory`; `shell` and
  `subagent` replace `bash` and `task`). Jean's rule sets are converted to
  `{action, resource, effect}`. A rejected permission interrupts the
  execution; Jean ends the turn normally then, as on 1.x.
- **Questions**: the `question` tool opens a form (`form.created`). Jean
  answers it through `/form/{id}/reply`; a `multiselect` field takes an
  array, other fields a string. Jean cancels other forms.
- **System prompt**: the experimental instructions entry `jean`; if that
  fails, Jean puts the system prompt in front of the prompt text.
- **Reasoning variants**: each model has its own variant set, and 2.x fails
  the turn on an unknown one. `v2SelectModel` reads `/api/model` and sends the
  nearest variant that the model has (stronger first), or none. The pickers
  get the same sets from `list_opencode_model_variants` through
  `useReasoningCatalog` (`src/services/opencode-variants.ts`).
- **Magic prompts and naming**: a temporary `plan` session, deleted after
  use. 2.x has no structured output, so Jean asks for strict JSON text.
- **MCP config**: 2.x reads `mcp.servers.<name>` with a `disabled` flag;
  1.x reads `mcp.<name>` with `enabled`. Jean writes the shape of the
  installed CLI (`opencode.IsV2` in `internal/cli/opencode`) and reads both.
- **Restarts** (Unix): a 1.x or 2.x turn survives Jean quitting or crashing
  (1.x since #1021).
  - The run stores `opencode_turn`: on 2.x when the prompt is queued
    (session id and prompt inbox id), on 1.x just before the message POST
    (session id, `api: "1"`, `started_at_ms`). The turn then no longer
    blocks quit (`registry.MarkCancelFlagSurvivable`).
  - The managed server (1.x and 2.x) writes to `opencode-server.log`, not to
    pipes, which would break when Jean exits. The PID file (mode 0600) holds
    the 2.x password. While unfinished turns exist
    (`store.HasIncompleteOpencodeTurns`), quit and startup cleanup keep the
    server, and the next start adopts it (`adopt` in
    `internal/opencodeserver/pidfile.go`). A 1.x server has no password, so
    it is adopted only when the Jean in its PID file no longer runs.
  - Recovery marks such runs `Resumable`. `resume_session` calls
    `resumeTurnV2` (`v2_run.go`): it shows pending permissions and question
    forms again, streams the rest of the turn, and rebuilds the whole reply
    from `GET /api/session/{id}/message` (at most 200 items, the 2.x page
    limit). If the server that ran the turn is gone (no running execution,
    nothing queued, no end in history), the turn ends as interrupted.
  - For a 1.x turn it calls `resumeTurnV1` (`v1_resume.go`). The turn is the
    assistant messages of `GET /session/{id}/message` created from
    `started_at_ms`. Jean shows them, follows SSE until the session is idle,
    and rebuilds the reply from the history. A turn whose last message did
    not complete (its server stopped) crashes with its partial reply, so the
    next prompt gets the interrupted-turn note. Permission requests asked
    while Jean was closed show again (`GET /permission`).
- **Versions**: `internal/cli/opencode` lists and installs 1.x and tested 2.x
  minors only (`maxTested2Minor` in `install.go`). Update checks never move an
  OpenCode install to another major version, because 1.x and 2.x configs
  differ. When a new 2.x minor comes out, compare its `/openapi.json` with the
  tested one, run a real 2.x turn and its interactions (permission, question,
  steer) against the new server, then raise the cap.

## Antigravity CLI backend

Jean integrates Google's native `agy` executable through its documented headless interface (`internal/chat/antigravity/`). Chat turns use `--output-format stream-json`. Structured one-shot operations use `--output-format json --json-schema`. Attached Windows turns and all one-shot operations send the prompt through stdin with `--input-format text` to avoid command-line length limits. Detached Unix turns use `-p`. Jean omits `--effort` for model IDs with an effort suffix and for Orchestrator models. Jean maps Plan to `--mode plan`, Build to `--mode accept-edits`, and Yolo to `--mode accept-edits --dangerously-skip-permissions`.

Antigravity conversation IDs are stored in `antigravity_session_id`. Follow-up turns resume with `--conversation`. Jean stores the NDJSON output in its run log, maps text, thinking, tool, result, and usage events to the common chat model, and cancels by stopping the registered process tree.

Tool steps use the documented nested `tool_info` object. Subagent steps use `subagent_info` and are normalized into Jean's agent activity model. Terminal result states are authoritative: error and waiting states fail the turn, while canceled and interrupted states are stored as cancellations. Jean can also discover the latest workspace conversation from `~/.gemini/antigravity-cli/cache/last_conversations.json`.

Antigravity MCP servers come from project `.agents/mcp_config.json` and user `~/.gemini/config/mcp_config.json`. Antigravity CLI owns authentication and secrets in the operating system keyring; Jean does not copy OAuth tokens.

Headless mode has no interactive approval surface. Plan is read-only and sandboxed. Build runs in Antigravity's native terminal sandbox and auto-approves tools so a default `request-review` policy does not soft-deny required commands. Yolo explicitly auto-approves without the sandbox. Jean queues follow-up messages because the headless interface does not expose in-turn steering.

Magic Prompts pass Jean's contract to Antigravity's native `--json-schema` option and read `structured_output` from the final JSON envelope.

Current official references:

- https://antigravity.google/docs/cli/install
- https://antigravity.google/docs/cli/headless
- https://antigravity.google/docs/cli/conversations
- https://antigravity.google/docs/cli/permissions
- https://antigravity.google/docs/cli/mcp
- https://antigravity.google/docs/cli/gcli-migration

## Muse Code backend

Jean runs Meta's Muse Code CLI (`muse`) through its MSP server, `muse serve`, which speaks JSON-RPC 2.0 with one JSON message per line on stdio (`internal/chat/muse/`). Each turn runs in a detached host process (`--jean-muse-msp-host`, modeled on the Kimi ACP host). The host starts `muse serve` in the worktree, sends `initialize`, starts or resumes the Muse session, sends `turn/start`, and reads notifications until `turn/completed`. Cancel sends `turn/cancel`.

The Muse session ID from `session/start` is stored in `muse_session_id`. Follow-up turns call `session/resume` with that ID. Jean maps `item/*` notifications to the common chat model: `agentMessage` items become text, `reasoning` items become thinking, and `toolCall` items become tool calls with their `visibleOutput` as the result. Usage comes from `session/tokenUsage` and `turn/completed`.

Execution modes map to Muse permission profiles:

| Jean mode | `permissionProfile` | Extra settings                 |
| --------- | ------------------- | ------------------------------ |
| Plan      | `:read-only`        | None                           |
| Build     | `:ask-me`           | `approvalMode: allowAll`       |
| Yolo      | `:unrestricted`     | `muse serve --disable-sandbox` |

The host answers MSP `approval/request` itself: it picks the approved choice in Build and Yolo and the denied choice in Plan. `muse serve` runs with `--disable-request-user-input`. Muse has no plan tool, so Plan mode treats the final agent message as the plan, the same way Kimi and Antigravity do. Jean passes its system prompt with `-c run.developer_prompt=...`. Do not use `run.system_prompt`, because it replaces Muse's own prompt. Reasoning effort passes through when it is one of `none`, `minimal`, `low`, `medium`, `high`, `xhigh`, `max`, or `ultra`.

Model values use the `muse/` prefix. `muse/default` omits the model so the server picks its default.

Magic Prompts run `muse exec --json --permission-profile :read-only` and read the final text from the `run.terminal.completed` record. Jean passes `--output-schema`, also wraps the prompt with strict JSON instructions, and extracts the JSON object tolerantly, because `--output-schema` only works with the Meta provider.

Muse MCP servers come from the `mcp_servers` object in `~/.config/muse/settings.json`. `muse serve` loads every enabled server itself, so Jean shows these servers as automatic and does not toggle them per session.

Muse authenticates with `META_API_KEY`, a stored API key, or a stored browser session in `~/.config/muse/auth.json`. The CLI has no auth status command, so Jean checks the environment variable and that file. Sign-in runs `muse login` in Jean's in-app login terminal (`CliLoginModal`), so it also works in Web Access.

Jean's own MCP server is added per session through `session/start` `config.mcpServers` with `mode: "optional"`. `muse serve` refuses that field unless `initialize` requests the `sessionMcp` capability.

To test without a Meta account, start Jean with `JEAN_MUSE_PROVIDER=echo`. The host then runs `muse serve --provider echo`, which replies `echo: <prompt>`. The echo provider never calls tools, so tool calls, approvals, and structured magic-prompt output need a real Meta account to verify.

## Run on (cross-server worktrees)

In the native app, the user can pick which Jean server (local or a connected remote) creates a new worktree. Web access does not show this: a web access client is scoped to one Jean instance, so all UI is gated with `isNativeApp()`.

- **Project identity across servers** is the normalized git origin URL (`host/owner/repo`), computed client-side by `normalizeRepoKey` in `src/lib/repo-key.ts`. Project ids differ per server, and paths differ per machine.
- **`get_project_origin_urls`** (no args, `internal/projects/originurls.go`) returns `{ rawProjectId: originUrl }` for each git project. Folders and SSH server projects (`Server != nil`) are skipped. Projects without `origin` are absent. Lookups run concurrently (4 at a time) and are cached in memory per path while `.git/config` keeps its mtime and size. The raw URL can contain credentials: the backend never logs it, and the client strips credentials (`stripUrlCredentials`) before it shows or clones a URL.
- **Capability gate:** `get_server_capabilities` publishes `cross_server_worktrees: 1`. The client offers a server as a clone target, or sends the draft composer's one-target `start_prompt_on_models`, only when the server has it.
- **Env file copy after a clone** (`internal/projects/envfiles.go`, capability `project_env_files: 1`): the clone dialog lists the env files of the first online copy (`list_project_env_files`) and shows an unchecked "Copy env files" box with a secrets warning. Only if the user checks it, the client reads the files from that copy (`read_project_env_files`) and writes them to the new project (`write_project_env_files`). All three take a `projectId`, never a path. Only allow-listed names in the project root (`.env`, `.env.local`, `.env.development[.local]`, `.env.production[.local]`) are accepted; symlinks and files over 1MB are refused. Writes use mode 0600 and never replace an existing file.
- **`start_prompt_on_models`** accepts 1 to 6 targets and an optional `baseBranch` (blank = project default). The "Prompt multiple models" UI keeps its own minimum of 2.

## Web access authentication

Browsers do not keep the web access token. Code: `internal/server/session.go` (session store) and `internal/server/server.go` (`authorize`, `requireAuth`, `handleAuth`, `handleLogout`).

- **Sign-in:** the browser calls `/api/auth?token=…` once, from a `?token=` link, the sign-in form, or a token that an older version saved in `localStorage`. If the request is same-origin, the server sets a cookie `jean_session_<port>` (`HttpOnly`, `SameSite=Lax`, `Path=/`, 30 days). The client then deletes the token from `localStorage` and from the URL.
- **No `Secure` flag:** web access also runs on plain `http://` (LAN, Tailscale), where browsers drop `Secure` cookies.
- **Port in the cookie name:** cookies ignore ports, so two Jean servers on one host would otherwise overwrite each other.
- **Storage:** `<app_data>/web-sessions.json` keeps only SHA-256 hashes of session IDs, so sessions survive restarts. Each session is bound to a hash of the token. Regenerating the token signs out every browser. Expiry slides: 30 days after last use.
- **Protected routes** go through `requireAuth`. It accepts the token (`?token=` or `Authorization: Bearer`) or the cookie. Remote connections from the desktop app and `JEAN_TOKEN` scripts keep using the token, because their requests are cross-site and cannot use a `SameSite` cookie.
- **Origin check:** a cookie is accepted only if `Origin` is missing or matches `Host`, `X-Forwarded-Host`, or `JEAN_ALLOWED_ORIGINS`. This blocks CSRF and cross-site WebSocket hijacking.
- **Rate limit:** 10 failed tokens per IP per minute, then HTTP 429.
- **Sign out:** `POST /api/logout` revokes the session and clears the cookie.

### Adding remote MCP endpoints

Settings → MCP Servers accepts an HTTP(S) endpoint and defaults to global
configuration for installed harnesses with MCP config support. Advanced settings
allow a custom name, HTTP headers, and harness selection. The
`add_remote_mcp_server` command (`internal/jeanmcp/config.go`) writes the
configs and returns a result per harness. Native and Web Access use the same
command registry; remote settings route the command to the selected server.

The installer (`internal/jeanmcp/remote.go`) reuses the config file locks, JSONC
source patcher, and atomic writes with backups. Duplicate names fail without
replacement. Authentication stays per harness through the existing MCP sign-in
flow. Adding a server does not modify running sessions; start a new session to
use it.

Endpoint setup also offers browser-free bearer-token and API-key authentication
under Advanced settings. Users supply credentials issued for that MCP server;
Jean does not obtain or refresh them. `buildMcpEndpointHeaders` validates the
header map and rejects authentication headers that conflict (case-insensitively)
with the selected method. The existing per-harness config writers persist the
headers. The result panel omits OAuth sign-in buttons for explicit credentials.
Credential inputs clear after all selected writes succeed; partial failures keep
them available for retry. OAuth-only servers still need browser authorization.
See the [MCP authorization specification](https://modelcontextprotocol.io/specification/2025-11-25/basic/authorization).
