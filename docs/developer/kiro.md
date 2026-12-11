# Kiro integration

Kiro is a **beta** backend (`isBetaBackend` in `src/components/ui/backend-label.tsx`):
the UI shows "Kiro (Beta)" until the open risks in "Known limitations" are
checked with a logged-in account.

Jean runs the Kiro CLI through its ACP server: `kiro-cli acp --agent-engine=v3
--auth-method=cli` in the worktree (`internal/chat/kiro/kiro.go`). The process is
attached to the turn. The user's extra CLI arguments (Settings > Backends) follow
Jean's args, filtered by `proc.ExtraArgsFor`: Jean drops `--agent-engine`,
`--auth-method` (`--authMethod`), and the tool-trust flags `-a`,
`--trust-all-tools`, and `--trust-tools`, which would bypass Jean's permission
prompts, including clusters such as `-av`. It also drops `--agent`, `--model`,
and `--effort`: Jean sets these over ACP, and `--login`, which logs in and
exits instead of serving ACP. `--workspace-trust` (kiro-cli 3.9.0+) passes
through. See
[CLI extra arguments](./cli-extra-args.md).

The recorded test fixture (`internal/chat/kiro/testdata/kiro-acp-turn.jsonl`)
was captured from kiro-cli **2.33.0**. The CLI commands and the ACP
`initialize` handshake were also checked against kiro-cli **3.9.0** while
logged out (see "Known limitations"). Kiro shares its ACP client with the
[Devin backend](./devin.md): `internal/chat/acpwire` holds the JSON helpers, the
stdout reader, the connection and prompt loop, the `session/update` parser, and
the prompt and MCP helpers. Each backend passes its own label, so errors name
Kiro or Devin. Kiro follows the
[ACP V3 migration notes](https://kiro.dev/docs/cli/v3/acp-migration/).

## Sessions and configuration

Jean sends `initialize` with empty `clientCapabilities`. If the server advertises
`authMethods`, Jean calls `authenticate` with the first method and
`_meta.headless: true`. A failure asks the user to run `kiro-cli login`.

A new chat uses `session/new`. A follow-up uses `session/load` with the saved
`kiro_session_id`, and only when the server advertises `loadSession`. Otherwise
the turn fails with "Kiro ACP cannot load the saved session. Start a new chat
session." ACP V3 does not persist `cwd`, `mcpServers`, or `additionalDirectories`,
so Jean sends them on every `session/new` and `session/load`.
`additionalDirectories` is always empty.

The session request carries `_meta.kiro.modeId`. After the session starts, Jean
applies mode, model, and effort with `session/set_config_option` (V3 has no
`session/set_model`):

- **Mode**: the `mode` selector. Plan maps to `plan`, YOLO to `autonomous`, and
  Build or any other value to `vibe` (`permissionMode`).
- **Agent**: Kiro has no separate agent selector. V3 folds `/agent` into the
  `mode` selector and rejects the `--agent` launch flag. Settings > Kiro lists
  agents from `kiro-cli agent list` (text output, no JSON) and stores the choice
  in `selected_kiro_agent`. A selected agent replaces the execution-mode value
  (`resolvedMode`). Empty or `default` means no override. `_meta.kiro.modeId`
  uses the same value, so the two mode signals stay in sync.
- **Model**: the `model` selector. The toolbar stores Kiro models as `kiro/<id>`
  so ids such as `auto` do not collide with OpenCode ids. `kiroModel` strips the
  prefix and drops `default` and empty values. The model list comes from
  `kiro-cli chat --list-models --format json` (bare ids; the frontend adds the
  prefix). The default is `kiro/auto`.
- **Effort**: the `effortLevel` selector. `off` and `adaptive` are not sent.

These controls are best effort. A selector that is not advertised is skipped. A
value that the selector does not offer is logged and skipped, so Kiro keeps its
own default instead of failing the turn. This differs from Devin, which rejects
unknown values. After configuration, Jean records the advertised current model
on the run as `kiro/<model>`.

## Permissions

Kiro uses the shared ACP approval bridge (`internal/chat/acp`, the same as Grok
and Kimi). `session/request_permission` goes to `acp.Decide` with an
`acp.AttachedScope`:

- YOLO allows once (or always, if that is the only allow option).
- Build (or no mode) allows `read`, `search`, and `edit` tool kinds without
  asking. Other kinds show the ACP approval card ("Kiro needs permission").
- Plan rejects once.
- Cancelling the turn, or no answer within 10 minutes, cancels the request.

Kiro has no detached host, so the request waits inside Jean on every OS.
`acp.Respond` sends the choice straight to the waiting request when the backend
has no registered host sender. A permission request for another ACP session gets
a cancelled outcome. Other reverse requests (filesystem, terminal) get a
`-32601` "Client method not supported" error, because Jean advertises no client
capabilities.

## Stream events and history

`acpwire.ParseStreamItem` maps `session/update` notifications:

| ACP `sessionUpdate`                     | Jean                                                    |
| --------------------------------------- | ------------------------------------------------------- |
| `agent_message_chunk`                   | `chat:chunk`, appended to the text block                |
| `agent_thought_chunk`                   | `chat:thinking`, thinking block                         |
| `tool_call`                             | `chat:tool_use`, plus `chat:tool_block` for a new tool  |
| `tool_call_update` / `tool_call_result` | `chat:tool_use`, plus `chat:tool_result` when completed |

Tool output prefers `content[]` text and falls back to `rawOutput` or `output`.
Kiro 2.33.0 sends both on `tool_call_update`, so the content text wins. A `failed`
status marks the tool as an error. A non-terminal update without output, title,
or input is ignored. Unknown `sessionUpdate` values are ignored.

The turn ends with the `session/prompt` response and its `stopReason`, not with a
`TurnEnd` update. Usage is read from `result._meta.usage` or `result.usage`.
Kiro 2.33.0 sent neither usage nor `agent_thought_chunk` in the recorded turn;
the fixture adds both by hand to cover the parser.

Each `session/update` line is written to the run log before it is emitted. The
run log also has a Jean `init` line and a final `result` line (cancelled flag and
usage). History uses the same parser. A run log without `session/update` lines
falls back to the generic parser. `runUsesKiroHistoryParser`
(`internal/chat/store/messages.go`) selects the Kiro parser in this order: the
run's `backend`, then a `kiro/` model prefix, then the session's backend. A bare
`auto` model is not treated as Kiro.

In Plan mode, a completed turn with text and no plan tool gets a synthetic
`ExitPlanMode` tool call with `source: "kiro"`, so the plan approval UI appears.

## Cancellation

`session/cancel` is an ACP notification. Jean sends it once, waits up to five
seconds for the `session/prompt` response, then kills the process tree. A turn
counts as cancelled when Jean requested it or when Kiro reports
`stopReason: "cancelled"`. Each ACP request waits up to 60 seconds for a reply.
The prompt turn has no time limit: it ends with the prompt response, a cancel,
or when Kiro closes its output (the process stopped). Kiro
owns its cancel flag and saves its session id before prompting, as Devin does.

## Context and MCP

Jean builds the system prompt (language preference, global and project prompts,
linked projects) plus the session's loaded context (`internal/chat/prompts.go`)
and sends it inline, wrapped in `<system_instructions>` before the user message.
Images need the `image` prompt capability (20 MiB combined limit). Text files
become embedded resources when `embeddedContext` is advertised, otherwise inline
text (2 MiB combined limit).

The orchestrator merges Jean MCP into the turn's MCP config
(`turnMCPConfig` in `internal/chat/send.go`). Kiro adds agent-browser and sends
the servers as ACP entries. Disabled entries are skipped. `stdio` servers pass
command, args, and env. `http` and `sse` servers need the matching
`mcpCapabilities` flag. Settings discovers Kiro's own servers with
`kiro-cli mcp list` (`internal/cli/kiro/mcp.go`).

## CLI installation and auth

`internal/cli/kiro` resolves the Jean-managed binary or the PATH binary
(`kiro_cli_source`); each falls back to the other. Install and update run the
official installer (`curl -fsSL https://cli.kiro.dev/install | bash`, a constant
command) and emit `kiro-cli:install-progress`. The version picker shows the
current release, and install does not use a requested version. Install, update,
and uninstall are refused while sessions are running. Uninstall removes only
Jean's own copy. The auth check runs `kiro-cli whoami --format json`. Login runs
`kiro-cli login` in the CLI login terminal.

## Known limitations

- **Magic prompts fall back to Claude.** Kiro has no one-shot JSON extraction
  path. A magic prompt set to Kiro, or a Kiro default backend, resolves to Claude
  in `ResolveMagicPromptBackend` (`internal/chat/backend/oneshot.go`).
- **Runs do not survive a Jean restart.** The Kiro ACP process is attached to
  Jean; there is no detached host. `runCanResumeProcess` returns false for Kiro
  runs. The saved Kiro session can be loaded for a later turn.
- **Resume is unverified on kiro-cli 3.9.0.** Logged out, 3.9.0 advertises
  `loadSession: false` (and no image or embedded-context support) in
  `initialize`. If a logged-in server also says `false`, every follow-up turn
  fails with "Kiro ACP cannot load the saved session". Check this with a
  logged-in account.
- **No mid-turn steering.** Kiro does not implement `backend.Steerer`. Queued
  messages wait for the turn.

## Verification

```sh
go test ./internal/chat/kiro/... ./internal/chat/acpwire/... ./internal/cli/kiro/... ./internal/chat/acp/...
bun run test:run src/components/chat/toolbar src/lib/model-utils.test.ts src/types/preferences.test.ts src/components/preferences/panes/KiroPane.test.tsx
```

Tests live in:

- `internal/chat/kiro/`: mode, agent, and model mapping, session requests,
  best-effort config, fixture replay, and end-to-end turns against a fake
  `kiro-cli` (permissions in YOLO and Plan, resume, cancel).
- `internal/chat/acp/acp_test.go`: in-process replies for a backend without a
  host.
- `internal/chat/store/runlog_test.go`: history routing, restart behavior,
  session id recovery, and the Plan mode synthetic `ExitPlanMode`.
- `internal/chat/proc/extra_args_test.go`: reserved flags and `-a` clusters.
- `internal/cli/kiro/kiro_test.go`: auth, model, agent, and MCP list parsing,
  source preference, and the running-sessions refusal.

Manual checks:

1. In Build mode, request a shell command. Approve and deny on the ACP card, and
   cancel a turn with a pending card. Confirm that the card closes.
2. Select an agent in Settings > Kiro and confirm that the next turn uses it.
3. Cancel after partial output, reload, and confirm that history is preserved.
4. Complete a Plan turn and check the plan approval state before and after reload.

## Sources

- [Kiro CLI ACP V3 migration](https://kiro.dev/docs/cli/v3/acp-migration/)
- [ACP session setup](https://agentclientprotocol.com/protocol/v1/session-setup)
- [ACP session configuration](https://agentclientprotocol.com/protocol/v1/session-config-options)
