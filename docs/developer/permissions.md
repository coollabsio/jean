# Workflow and permission policies

Plan mode is a first-class, opt-in workflow on the same execution-mode control as permissions. It is not the default and it is not hidden as a legacy or Beta setting.

New sessions start in the saved permission policy. The default is Supervised (`supervised`) for Claude, Codex, OpenCode, Grok and Kimi. Other backends use the existing supported policy fallback. A saved Full access choice stays in effect. Chrome integration is off by default. A saved default of Plan is rewritten to Build on preferences load, so new sessions are never created in Plan. Enter Plan only by choosing it in the composer mode menu, with Shift+Tab while the composer is focused, or with `/plan`. `/plan` with no extra text starts a planning turn; `/plan <task>` plans that task. `/build` with no extra text leaves Plan and restores the permission that was active before planning (Build when none was remembered) without sending a turn. `/build <task>` leaves Plan and implements that task. Approving a plan still switches to the retained permission, or to Full access when the user picks that approval. Rejecting or refining a plan stays in Plan. Switching the mode menu to a permission also leaves Plan.

The composer shows a Plan banner and the mode trigger reads "Plan" while that session is in Plan mode. Missing execution mode on a backend launch implements as Build. Cursor Build runs with `--sandbox enabled` and no `--force`; on native Windows without WSL there is no Cursor sandbox, so Cursor Build fails with an explicit error and new Cursor sessions default to Full access. Explicit Plan still uses each backend's native plan mechanism. Unsupported restricted policies still do not escalate to Full access when switching backends; that fallback remains Plan.

## Wire compatibility

Keep `selected_execution_mode` and each run's `execution_mode` compatible with previous history:

| Wire value   | Workflow | Permission policy                                                                     |
| ------------ | -------- | ------------------------------------------------------------------------------------- |
| `plan`       | Plan     | Backend planning/read-only policy                                                     |
| `supervised` | Build    | User approval for actions that need approval                                          |
| `build`      | Build    | Auto-accept edits on Claude, Codex, OpenCode, Grok, and Kimi; legacy policy elsewhere |
| `auto`       | Build    | Backend-native automatic approval review                                              |
| `yolo`       | Build    | Full access                                                                           |

`selected_permission_mode` stores the Build permission choice while planning. It is session metadata, not global UI state. The existing session-state command persists it and broadcasts `permissionMode` changes after saving. Both the native shell and Web Access use the core dispatch handler.

Old session JSON without `selected_execution_mode` loads as Plan. Session creation captures the current default explicitly. This prevents the new default from escalating old sessions.

Shift+Tab toggles Plan and the retained permission while the composer is focused. It does not cycle permissions and it does not fire from the rest of the window. Plan approval uses the retained permission choice. The explicit Full access approval remains a Full access override.

## Capabilities

| Backend                             | Permission choices                                                 |
| ----------------------------------- | ------------------------------------------------------------------ |
| Claude                              | Supervised, Auto-accept edits, Auto, Full access                   |
| Codex                               | Supervised, Auto-accept edits, Auto, Full access                   |
| OpenCode                            | Supervised, Auto-accept edits, Full access                         |
| Grok, Kimi                          | Supervised, Auto-accept edits, Auto, Full access                   |
| Cursor                              | Build (sandboxed, `--sandbox enabled`), Full access                |
| PI, Command Code, Antigravity, Muse | Full access; retain existing Legacy Build sessions where supported |

Unsupported restricted policies must not become Full access. Backend selection falls back to Plan, and direct IPC/MCP sends reject unsupported policies.

Claude Supervised uses native `default` permissions and Jean's existing permission-denial/approval/re-send flow, not a live Agent SDK callback. Native Auto requires CLI/model/account support. Claude's provider policies, deny rules, and tools that require user input still apply.

Codex Supervised uses `untrusted` plus read-only sandboxing. Auto-accept edits keeps Jean's existing granular approvals and workspace-write sandbox. Sandboxed commands can run without approval. Auto uses `on-request` with `approvalsReviewer: auto_review`. Set and reset the reviewer on thread start, resume, and every turn so automatic review cannot leak into Supervised or Full access.

OpenCode installs explicit session permission rules before every turn, including resumed sessions. Failure to apply or confirm the rules in the returned session stops the turn. Supervised asks for edits and commands; Auto-accept edits allows edits but asks for commands. Plan resets permissive rules and denies edits and commands. Environment-file and external-directory access retain separate approval rules. On OpenCode 2.x, Jean sends the same rules as `{action, resource, effect}` when it creates the session and `PATCH`es them on resumed sessions.

### Grok and Kimi ACP approvals

Grok and Kimi use a shared ACP approval bridge. Supervised forwards native permission requests to Jean. Auto-accept edits approves only ACP `read`, `search`, and `edit` kinds, once; commands, network actions, missing kinds, and unknown actions still require approval. Do not classify commands as edits from their titles. Auto uses each backend's native reviewer and forwards any remaining requests to the user.

Grok explicitly sets `--permission-mode default` for Supervised/Auto-accept edits, `auto` for Auto, and `bypassPermissions` for Full access. Restricted runs use `--no-leader` and omit `--always-approve` so a shared unrestricted leader or a saved Full access default cannot bypass Jean's requested policy. Native Auto depends on Grok's feature availability.

Kimi uses native ACP mode `default` for Supervised/Auto-accept edits, `auto` for Auto, and `yolo` for Full access. The old Build-to-native-Auto mapping is no longer used: native Auto reviews safe operations, not only edits.

The detached host writes `jean_acp_permission_request` and `jean_acp_permission_resolved` markers into the run log. The log tail persists pending requests with their run ID and broadcasts `chat:acp_permissions_changed`. Approval replies go through the existing host socket and a host-local channel. The attached fallback uses the same decision code and an in-process channel. Replies must match a current running/resumable run and a native offered option. Jean offers Allow once and Reject, not broad remembered grants. Cancellation, missing approval context, missing options, and the ten-minute response timeout fail closed.

Pending requests live in session metadata, not persisted global UI state. Waiting state is derived from requests belonging to active runs, so cancelled/completed runs cannot retain an old approval card. The frontend card fetches pending requests on mount and refreshes from events; the same component works on desktop and mobile. `get_acp_permission_requests` and `respond_acp_permission` use the shared native/Web Access dispatcher.

### Other backend audit

| Backend      | Native capability                                                                                    | Why no new menu choices yet                                                                                                                                                                                         |
| ------------ | ---------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Cursor       | Per-tool Shell/Read/Write/MCP allow/deny rules, sandbox, forced approval flags                       | Jean uses a streaming CLI without a live approval callback. A sandbox does not mean edit-only approval; adding choices requires scoped runtime rules and a supported response path.                                 |
| PI           | Tool filtering, OS/container isolation, extension hooks                                              | PI explicitly does not provide built-in per-tool approval. Project trust is not tool approval. A Jean extension/approval integration is required before advertising these policies.                                 |
| Command Code | Interactive standard, accept-edits, and bypass policies                                              | Published 1.74.1 print mode blocks write/shell tools unless permissions are bypassed. Its accept-edits CLI flag alone cannot provide interactive approvals in Jean's print transport.                               |
| Antigravity  | Allow/deny/ask rules and terminal sandbox                                                            | Its documented asks target the editor/TUI; Jean's streaming CLI currently reports denied tools, not a live reply interface. Existing sandbox plus skip-permissions behavior is not edit-only approval.              |
| Muse         | Permission profiles `:read-only`, `:ask-me`, `:auto-review`, `:unrestricted`; MSP `approval/request` | The detached MSP host answers approval requests itself (approve in Build and Yolo, deny in Plan). Forwarding them to Jean's approval card needs a bridge like the ACP one before Supervised or Auto can be offered. |

Do not expose policies for these transports until Jean can enforce the real approval contract. Preserve existing user configurations; do not rewrite global allowlists to simulate a per-session policy.

## Current references

- https://code.claude.com/docs/en/permission-modes
- https://developers.openai.com/codex/app-server
- https://opencode.ai/docs/permissions/
- https://github.com/anomalyco/opencode/blob/dev/packages/opencode/src/server/routes/instance/httpapi/groups/session.ts

For Codex API changes, generate the installed app-server schema and check the exact request fields. Do not infer API support from UI labels.

- https://docs.x.ai/build/features/permissions
- https://agentclientprotocol.com/protocol/tool-calls
- https://github.com/MoonshotAI/kimi-code/tree/main/apps/kimi-code
- https://cursor.com/docs/cli/reference/permissions
- https://raw.githubusercontent.com/earendil-works/pi/main/packages/coding-agent/docs/security.md
- https://registry.npmjs.org/command-code/latest (audited published version 1.74.1)
- https://antigravity.google/docs/permissions/

## Auto-approve during a turn

`registry.SetYoloAutoApprove` holds, per session, whether Jean answers the prompts of the running turn itself: Codex, OpenCode, Claude Supervised (`claude_permission_prompt`), and `start_run_environment` on every backend. The run keeps its own mode, so a gate that reads only the mode of the run asks again after Full access. `runTurn` sets it from the mode of the turn at start, and Codex and OpenCode also at resume. A mode change by the user (`update_session_state`), Approve (Full access) (`promoteToYolo` on the answer), and acceptForSession change it during the turn (#328). The saved mode does not count: a lead session can run a yolo session in a lower mode. `update_session_state` ignores a mode that equals the saved one, because clients re-send it with other UI state.

A client that switches a session to Full access also answers the cards that wait (`setExecutionMode` in `src/store/chat-store.ts`). Do not only remove a live card: the run waits for its answer. As a fallback, a waiting Claude or Run environment request approves itself within 2 seconds after the turn gets Full access.

## Who calls Jean MCP

The limits above need to know the calling session. `internal/mcpauth` makes all tokens from a random key in `<data>/jean-mcp.key`. The web access token is not one of them: never write it into a CLI config.

| Token                              | Where                                                                           | Proves                                                        |
| ---------------------------------- | ------------------------------------------------------------------------------- | ------------------------------------------------------------- |
| Client token (`ClientToken`)       | The global CLI configs, the config snippets                                     | A client outside Jean (`anon`, `manual-*`), which has no mode |
| Session token (`SessionToken(id)`) | `JEAN_SESSION_PROOF`, the per-session MCP entry, the Codex thread configuration | That session                                                  |

- Start every process of a session with `mcpauth.SessionEnv(sessionID)`. Do not set `JEAN_SESSION_ID` alone.
- `authenticate` (`internal/mcpserver/permissions.go`) accepts a session only with its own token. A session id with the client token is the caller `unverified`: plan mode, no current context, no secrets.
- An OpenCode server names its session on each call. Jean accepts this only from the server that Jean started.
- This stops an agent that names another session. It is not a sandbox: all processes run as the same OS user, so an agent with an unrestricted shell can read the client token or the key.

## Run environments

A Run command executes files that the session can edit, and the session can edit `jean.json`. So `start_run_environment` asks the user in each mode below yolo (`internal/mcpserver/runapproval.go`), unless the user gave the running turn Full access. It uses the live permission card on every backend. One call waits 45 seconds, below the 60-second tool limit of Codex. After that the card stays, and the next call waits for the same answer. One approval allows one start. A session without a live run cannot show the card, so the user must use the Run button.

## One-shots

Magic one-shots (`backend.OneShotRequest`: review, commit message, PR content, release notes, naming, summaries) only read and answer with text, and an MCP caller can supply the prompt. Run them read-only with the CLI's own switch. `runMagicJSON` sets `ExecutionMode: "plan"`. Kimi has no switch: `kimi -p` runs every tool and rejects `--plan`.
