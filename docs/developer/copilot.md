# GitHub Copilot CLI integration

Copilot is a **beta** backend (`isBetaBackend` in `src/components/ui/backend-label.tsx`):
the UI shows "Copilot (Beta)" because its ACP server is in public preview.

Jean runs the GitHub Copilot CLI through its ACP server (public preview):
`copilot --acp --stdio` in the worktree (`internal/chat/copilot/copilot.go`).
One process serves one turn and stops when the turn ends or Jean exits. The
ACP client (JSON helpers, line reader, prompt and MCP building, the
`session/update` parser) is shared with Devin and Kiro in
`internal/chat/acpwire`. Checked against copilot **1.0.124**.

References:
[ACP server](https://docs.github.com/en/copilot/reference/copilot-cli-reference/acp-server),
[command reference](https://docs.github.com/en/copilot/reference/copilot-cli-reference/cli-command-reference),
[authentication](https://docs.github.com/en/copilot/how-tos/copilot-cli/set-up-copilot-cli/authenticate-copilot-cli).

## Turn

`initialize` → `session/new` (or `session/load` with `copilot_session_id`
when the agent advertises `loadSession`) → `session/set_config_option` for
each selector → `session/prompt`. `session/load` replays the old
conversation as `session/update` notifications before it answers;
`acpwire.Conn.Call` drops them (they are already in Jean's history). Jean
saves the session id before it prompts, so a cancelled turn keeps context.

Selectors (all best effort: an unadvertised selector or value is skipped):

| Jean  | `mode`                  | `allow_all` | Permission answer                     |
| ----- | ----------------------- | ----------- | ------------------------------------- |
| plan  | `…/session-modes#plan`  | `off`       | reject (Jean's plan approval follows) |
| build | `…/session-modes#agent` | `off`       | read/search/edit allowed, others ask  |
| yolo  | `…/session-modes#agent` | `on`        | allow                                 |

Yolo does not use `#autopilot`: it is experimental and changes how a turn
continues. Every turn sets every selector again, because a loaded session
keeps Copilot's saved values.

- **Model**: the `model` selector. Jean stores `copilot/<id>`; default
  `copilot/auto`. `list_copilot_models` has no CLI command to call, so it
  starts `copilot --acp`, sends `session/new` (no model request, no premium
  usage) and reads the `model` selector. The result is cached for 10 minutes.
- **Effort**: the `reasoning_effort` selector (`low`…`max`). Jean's `minimal`
  maps to `low`, `ultracode` to `max`; `off`/`adaptive` send none.

## Auth

Copilot has no auth-status command, so Jean does not check auth: an
installed CLI counts as ready. Jean never calls ACP `authenticate` (its only
method opens `copilot login` in a terminal). Turn errors that read like auth
failures get "run `copilot login`" appended, which `isCLIAuthError` turns
into the login prompt. Settings > Copilot has a Login button that runs
`copilot login` in a terminal. The CLI also uses `COPILOT_GITHUB_TOKEN`,
`GH_TOKEN`, `GITHUB_TOKEN`, or the `gh` login.

## Install

`internal/cli/copilot/install.go` downloads the release archive of
`github/copilot-cli` (`copilot-<os>-<arch>.tar.gz`, `copilot-win32-<arch>.zip`),
checks its SHA-256 against the release's `SHA256SUMS.txt`, and extracts the
single binary to `<app data>/copilot-cli/`. The archive streams to disk (the
binary is ~250 MB). `copilot_cli_source` picks the managed binary (`jean`,
default) or a PATH install (`path`); either falls back to the other.

## MCP

Jean MCP and enabled servers go in `session/new` `mcpServers`. Settings lists
the CLI's own servers from `copilot mcp list --json` (user, workspace,
plugin, built-in).

## Known limitations

- No mid-turn steering and no recovery after Jean restarts (attached process).
- Magic prompts (commit, PR, review, naming) fall back to Claude.
- ACP slash commands, autopilot and BYOK providers are not exposed.
