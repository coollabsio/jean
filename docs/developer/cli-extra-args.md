# Extra CLI arguments per backend

Users can give extra flags to each backend CLI in **Settings > Backends > <backend> > Extra CLI arguments** (issue #335). Example: `--pure` for OpenCode 1.x, to start without external plugins.

## Storage

- `AppPreferences.cli_extra_args`: a map from the backend id (`claude`, `codex`, `opencode`, `cursor`, `pi`, `commandcode`, `grok`, `kimi`, `devin`, `antigravity`, `muse`, `kiro`, `copilot`) to one string. Go: `CLIExtraArgs map[string]string` with json tag `cli_extra_args` in `internal/preferences/types_gen.go`. A missing key decodes to an empty map.
- TypeScript: `cli_extra_args: Partial<Record<CliBackend, string>>` in `src/types/preferences.ts`.
- UI: `src/components/preferences/panes/CliExtraArgsSection.tsx`, shown on every CLI backend tab by `BackendsPane.tsx`. It saves through `patch_preferences`, so it needs no new command.

## Rules (`internal/chat/proc/extra_args.go`)

1. **Split**: shell-words rules (`internal/chat/proc/shellwords.go`). Quotes work. A bad quote is an error.
2. **Validate**: every token must be a flag (starts with `-`), or the value directly after a flag. `--` is not allowed. The characters `& | ^ < > %`, CR, LF and NUL are not allowed: on Windows, npm `.cmd` shims run through `cmd.exe /C` (`platform.CLICommand`), where these are operators.
3. **Jean wins**: a user flag is dropped (with its value) when:
   - it is in the backend's reserved list (`reservedFlags`), or
   - Jean already passes the same flag on this spawn, unless the flag is repeatable (`repeatableFlags`, for example Codex and Muse `-c`, Claude `--add-dir`).
     For Kiro, whose short flags take no value, a single-dash cluster (`-av`) is also dropped when it contains a reserved short flag (`-a`). Other backends are not scanned, because their short flags can carry an attached value (Codex `-ckey=value`).
     A dropped flag is logged as a warning.
4. **No shell**: the result is passed as separate argv items. Detached spawns (`proc.SpawnDetachedProcess`, `proc.SpawnDetachedClaude`) pass argv directly. The WSL path, which runs through `sh`, escapes each item with `platform.ShellEscape`.
5. **Errors**: an invalid value fails the run with `Invalid extra CLI arguments for <backend> (Settings > Backends): ...`. Jean does not silently run without the flags.

## Flags that conflict with Jean

These are reserved and always dropped, because Jean parses the output, controls the execution mode, or owns the session or transport:

| Backend      | Reserved flags                                                                                                                                                                                                                                                                                                          |
| ------------ | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Claude       | `-p/--print`, `--output-format`, `--input-format`, `--json-schema`, `--replay-user-messages`, `--include-partial-messages`, `-r/--resume`, `-c/--continue`, `--session-id`, `--fork-session`, `--permission-mode`, `--dangerously-skip-permissions`, `--allow-dangerously-skip-permissions`, `--permission-prompt-tool` |
| Codex        | `--json`, `--experimental-json`, `--output-schema`, `-o/--output-last-message`, `-s/--sandbox`, `-a/--ask-for-approval`, `--full-auto`, `--dangerously-bypass-approvals-and-sandbox`, `--yolo`, `--listen`, `--print-startup-config`, `--startup-sign-out`                                                              |
| OpenCode     | `--hostname`, `--port`, `--stdio`, `--service`, `--cors`                                                                                                                                                                                                                                                                |
| Cursor       | `-p/--print`, `--output-format`, `--stream-partial-output`, `--resume`, `-f/--force`, `--yolo`, `--mode`, `--sandbox`, `--trust`, `--workspace`                                                                                                                                                                         |
| PI           | `--mode`, `-p/--print`, `--session`, `--no-session`, `-c/--continue`                                                                                                                                                                                                                                                    |
| Command Code | `-p/--print`, `--output-format`, `--resume`, `--continue`, `--yolo`, `--auto-accept`, `--dangerously-skip-permissions`, `--permission-mode`                                                                                                                                                                             |
| Grok         | `-p/--print`, `--output-format`, `--resume`, `--yolo`, `--permission-mode`, `--sandbox`, `--always-approve`, `--cwd`, `--prompt-file`, `--no-plan`, `--leader`, `--no-leader`                                                                                                                                           |
| Kimi         | `--print`, `--output-format`, `--input-format`, `--yolo`, `-y/--yes`, `--session`, `--continue`                                                                                                                                                                                                                         |
| Devin        | `-p/--print`, `--output-format`, `--permission-mode`, `--dangerously-skip-permissions`, `--resume`, `--continue`, `--cloud`                                                                                                                                                                                             |
| Antigravity  | `-p/--print/--prompt`, `--input-format`, `--output-format`, `--mode`, `--sandbox`, `--dangerously-skip-permissions`, `-r/--resume/--conversation`, `--json-schema`                                                                                                                                                                        |
| Muse         | `--json`, `--permission-profile`, `--output-schema`, `--trust-workspace`, `--disable-request-user-input`, `--disable-sandbox`, `--yolo`                                                                                                                                                                                 |
| Copilot      | `--acp`, `--stdio`, `--port`, `-p/--prompt`, `--output-format`, `--resume`, `--continue`, `--mode`, `--plan`, `--autopilot`, `--allow-all`, `--allow-all-tools`, `--allow-all-paths`, `--allow-all-urls`, `--yolo`, `--model`, `--effort`, `--reasoning-effort`                                                         |
| Kiro         | `acp`, `--agent-engine`, `--auth-method`, `--authMethod`, `-a`, `--trust-all-tools`, `--trust-tools`, `--agent`, `--model`, `--effort`, `--login`                                                                                                                                                                       |

Flags Jean sets on a spawn, such as `--model`, `--effort`, `--tools` or `--max-turns`, are also dropped on that spawn. Use Jean's model and effort pickers for those.

The filter matches exact flag names only. A short alias that is not in the list, or a combined short flag (`-abc`), is not detected. The OpenCode agent (from the execution mode) is set through the HTTP API, not argv, so a user flag cannot change it.

## Where the args are added

Add the args at every new spawn site of a backend CLI, after Jean's flags and before any trailing positional (prompt, `-`, `stdio`). The helpers are in `internal/chat/proc/extra_args.go`: use `proc.ApplyExtraArgs` for an `*exec.Cmd`, `proc.ExtraArgsFor` for a `[]string`, and `proc.InsertExtraArgs` to insert after a subcommand.

| Backend      | Chat                                                                                      | One-shot (magic prompts)                                                                                                  |
| ------------ | ----------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------- |
| Claude       | `internal/chat/claude/backend.go`                                                         | `internal/chat/claude/oneshot.go` (all Claude one-shots: PR, commit, review, release notes, summary, naming, checkpoints) |
| Codex        | `internal/chat/codex/server/server.go` (`codex app-server`)                               | `internal/chat/codex/oneshot.go` and `internal/projects/aiops/codexreview.go`, after `exec`                               |
| OpenCode     | `internal/opencodeserver/manager.go` (`opencode serve`)                                   | Same server (one-shots use the HTTP API)                                                                                  |
| Cursor       | `internal/chat/cursor/cursor.go`                                                          | `internal/chat/cursor/cursor.go`                                                                                          |
| PI           | `internal/chat/pi/pi.go` (RPC host argv, Windows fallback)                                | `internal/chat/pi/pi.go`                                                                                                  |
| Command Code | `internal/chat/commandcode/commandcode.go`                                                | `internal/chat/commandcode/commandcode.go`                                                                                |
| Grok         | `internal/chat/grok/backend.go` (`grok agent`, before `stdio`)                            | `internal/chat/grok/oneshot.go`                                                                                           |
| Kimi         | `internal/chat/kimi/host.go` (host argv), `internal/chat/kimi/backend.go` (attached path) | `internal/chat/kimi/backend.go`                                                                                           |
| Devin        | `internal/chat/devin/devin.go` (`devin acp`)                                              | none (Devin has no one-shot path)                                                                                         |
| Antigravity  | `internal/chat/antigravity/antigravity.go`                                                | `internal/chat/antigravity/antigravity.go`                                                                                |
| Muse         | `internal/chat/muse/turn.go` (`muse serve`)                                               | `internal/chat/muse/oneshot.go` (`muse exec`)                                                                             |
| Copilot      | `internal/chat/copilot/copilot.go` (`copilot --acp --stdio`)                              | none (magic prompts fall back to Claude)                                                                                  |
| Kiro         | `internal/chat/kiro/kiro.go` (`kiro-cli acp`)                                             | none (magic prompts fall back to Claude)                                                                                  |

Shared servers (OpenCode server, Codex app-server) read the value when they start. A change applies after the server restarts.

Not covered: install, update, version, auth/login, MCP health and MCP login commands, plugin installs (`internal/opinionated`), and the Muse model catalog probe. These are not agent runs, and a user flag could break them.
