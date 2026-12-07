# Kiro integration

Jean runs the Kiro CLI through its ACP server: `kiro-cli acp --agent-engine=v3
--auth-method=cli` in the worktree (`execute_kiro` in `jean-core/src/chat/kiro.rs`).
The user's extra CLI arguments (Settings > Backends) follow Jean's args, filtered
by `apply_extra_args`: Jean drops `--agent-engine`, `--auth-method`
(`--authMethod`), and the tool-trust flags `-a`, `--trust-all-tools`, and
`--trust-tools`, which would bypass Jean's permission prompts, including clusters
such as `-av`. It also drops `--agent`, `--model`, and `--effort`: Jean sets
these over ACP (`_meta.kiro.modeId` and `session/set_config_option`). See
[CLI extra arguments](./cli-extra-args.md).
The recorded test fixture was captured from kiro-cli **2.33.0**. The Kiro backend
is a close copy of the [Devin backend](./devin.md) and shares its ACP helpers.
Kiro follows the [ACP V3 migration notes](https://kiro.dev/docs/cli/v3/acp-migration/).

## Sessions and configuration

Jean sends `initialize` with empty `clientCapabilities`. If the server advertises
`authMethods`, Jean calls `authenticate` with the first method and
`_meta.headless: true`. A failure asks the user to run `kiro-cli login`.

A new chat uses `session/new`. A follow-up uses `session/load` with the saved
`kiro_session_id`, and only when the server advertises `loadSession`. Otherwise
the turn fails with "Kiro ACP cannot load the saved session. Start a new chat
session." ACP V3 does not persist `cwd`, `mcpServers`, or `additionalDirectories`,
so Jean sends them on every `session/new` and `session/load`
(`kiro_protocol::session_request`). `additionalDirectories` is always empty.

The session request carries `_meta.kiro.modeId`. After the session starts, Jean
applies mode, model, and effort with `session/set_config_option` (V3 has no
`session/set_model`), in `configure_session`:

- **Mode**: the `mode` selector. Plan maps to `plan`, YOLO to `autonomous`, and
  Build or any other value to `vibe` (`kiro_permission_mode`).
- **Agent**: Kiro has no separate agent selector. V3 folds `/agent` into the
  `mode` selector and rejects the `--agent` launch flag. Settings > Kiro lists
  agents from `kiro-cli agent list` (text output, no JSON) and stores the choice
  in `selected_kiro_agent`. A selected agent replaces the execution-mode value
  (`resolved_mode`). Empty or `default` means no override. `_meta.kiro.modeId`
  uses the same `resolved_mode` value, so the two mode signals stay in sync.
- **Model**: the `model` selector. The toolbar stores Kiro models as
  `kiro/<id>` so ids such as `auto` do not collide with OpenCode ids. `kiro_model`
  strips the prefix and drops `default` and empty values. The model list comes
  from `kiro-cli chat --list-models --format json`. The default is `kiro/auto`.
- **Effort**: the `effortLevel` selector. `off` and `adaptive` are not sent.

These controls are best effort. A selector that is not advertised is skipped. A
value that the selector does not offer is logged as a warning and skipped, so
Kiro keeps its own default instead of failing the turn. This differs from Devin,
which rejects unknown values. After configuration, Jean records the advertised
current model on the run as `kiro/<model>`.

## Permissions

Kiro permission requests (`session/request_permission`) use Devin's in-process
approval bridge, `devin_permissions::request_permission`:

- Plan answers `reject_once` without asking.
- YOLO answers `allow_once` without asking.
- Build (or no mode) shows the shared command-approval card, titled "Kiro requests
  permission". **Approve (yolo)** allows the rest of the current turn without
  asking again.
- Cancelling the turn answers pending requests with a cancelled outcome.

Kiro does not use the shared `acp_permissions` bridge (Grok, Kimi) for three
reasons:

1. `acp_permissions::decide` auto-allows read, search, and edit requests in
   Build. Kiro asks for all of them today, so moving would change behavior and
   needs a product decision.
2. On Unix, the `acp_permissions` reply path only forwards to Grok and Kimi
   detached-host sockets. Kiro has no host, so it would need a new in-process
   reply branch.
3. `AcpPermissionsRequest` has no equivalent of the approve-and-YOLO promotion.

Other reverse requests (filesystem, terminal) get a `-32601` "Client method not
supported" error, because Jean advertises no client capabilities.

## Stream events and history

`parse_kiro_stream_item` maps `session/update` notifications:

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
usage). History uses the same parser (`parse_kiro_run_to_message`). A run log
without `session/update` lines falls back to the generic parser.
`run_uses_kiro_history_parser` (`run_log.rs`) selects the Kiro parser in this
order: the run's `backend`, then a `kiro/` model prefix, then the session's
metadata backend. A bare `auto` model is not treated as Kiro.

In Plan mode, a completed turn with text and no plan tool gets a synthetic
`ExitPlanMode` tool call with `source: "kiro"`, so the plan approval UI appears.

## Cancellation

`session/cancel` is an ACP notification. Jean sends it once, waits up to five
seconds for the `session/prompt` response, then kills the process tree. A turn
counts as cancelled when Jean requested it or when Kiro reports
`stopReason: "cancelled"` (`prompt_was_cancelled`). Each ACP request waits up to
60 seconds for a reply. The prompt turn times out after 30 minutes without any
message from Kiro.

## Context and MCP

Jean builds the system prompt (language preference, global and project prompts,
linked projects) plus the session's loaded context, and sends it inline, wrapped
in `<system_instructions>` before the user message. Images and text files use Devin's shared helpers
(`devin_protocol::prompt_blocks_for`, `embed_text_files_for`): images need the
`image` prompt capability (20 MiB combined limit), and text files become embedded
resources when `embeddedContext` is advertised, otherwise inline text (2 MiB
combined limit). The Kiro wrappers in `kiro_protocol.rs` pass `"Kiro"`, so these
errors name Kiro.

MCP servers are translated by `devin_protocol::acp_mcp_servers_for`. Disabled entries
are skipped. `stdio` servers pass command, args, and env. `http` and `sse` servers
need the matching `mcpCapabilities` flag. Settings discovers Kiro servers with
`kiro-cli mcp list`.

## CLI installation and auth

Settings > Kiro chooses the Jean-managed binary or the PATH binary
(`kiro_cli_source`); each falls back to the other. Install and update run the
official installer (`curl -fsSL https://cli.kiro.dev/install | bash`). The
version picker shows the current release from the stable manifest, and install
does not use a requested version. Install, update, and uninstall are refused
while sessions are running. The auth check runs `kiro-cli whoami --format json`.
Login is `kiro-cli login`.

## Known limitations

- **Magic prompts fall back to Claude.** Kiro has no one-shot JSON extraction
  path. A magic prompt set to Kiro, or a Kiro default backend, resolves to Claude
  in `resolve_magic_prompt_backend` (`jean-core/src/chat/commands.rs`): the
  `"kiro" => return Backend::Claude` arm and the `Backend::Kiro => Backend::Claude`
  default mapping.
- **Runs do not survive a Jean restart.** The Kiro ACP process is attached to
  Jean; there is no detached host. `run_can_resume_process` returns false for Kiro
  runs, even if the CLI process is still alive. The saved Kiro session can be
  loaded for a later turn.
- **No mid-turn steering.** Kiro is not in the steerable backend list
  (`queued_message_supports_any_steering`). Queued messages wait for the turn.

## Verification

```sh
cargo test --manifest-path jean-core/Cargo.toml kiro --lib
bun run test:run src/components/chat/toolbar/useBackendModelSections.test.tsx src/components/chat/toolbar/toolbar-options.test.ts src/lib/model-utils.test.ts src/types/preferences.test.ts src/components/preferences/panes/KiroPane.test.tsx
```

Tests live in:

- `jean-core/src/chat/kiro_tests.rs`: stream parsing, tool lifecycle, cancellation,
  and history, driven by the recorded fixture `jean-core/src/chat/fixtures/kiro-acp-turn.jsonl`.
- `jean-core/src/chat/kiro.rs` (inline) and `kiro_protocol.rs`: mode, agent, and
  model mapping, session requests, and error strings.
- `jean-core/src/chat/run_log.rs`: history parser routing, restart behavior, and
  the Plan mode synthetic `ExitPlanMode`.
- Frontend: the `kiro/` model namespace and defaults in the test files above.

Manual checks:

1. In Build mode, request an action that needs permission. Exercise Approve,
   Decline, and Cancel, and confirm that the card closes.
2. Select an agent in Settings > Kiro and confirm that the next turn uses it.
3. Cancel after partial output, reload, and confirm that history is preserved.
4. Complete a Plan turn and check the plan approval state before and after reload.

## Sources

- [Kiro CLI ACP V3 migration](https://kiro.dev/docs/cli/v3/acp-migration/)
- [ACP session setup](https://agentclientprotocol.com/protocol/v1/session-setup)
- [ACP session configuration](https://agentclientprotocol.com/protocol/v1/session-config-options)
