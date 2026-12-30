# Push Notifications (Jean server side)

Every Jean instance (desktop app, `jean --headless`, `jean-server`) can send iOS push notifications to paired phones. The code is in `internal/push`.

The App Store build accepts only pushes signed with the coollabs APNs key. Jean servers are self-hosted, so they never hold that key or the APNs token. A hosted relay holds both:

```
phone ──(1) APNs token──▶ relay /push/v1/devices ──▶ sealed "device" blob
phone ──(2) blob──▶ each paired Jean server (register_push_device)
server ──(3) event + blob──▶ relay /push/v1/push ──▶ APNs ──▶ phone
```

- The relay itself: [push-relay.md](push-relay.md)
- The phone side (token, registration, presence heartbeat): [mobile-app.md](mobile-app.md)
- Desktop banners for the same events: [notifications.md](notifications.md)

## Relay

The default relay is `https://api.jean.build`. Set `JEAN_PUSH_RELAY_URL` to use another one (for example `http://localhost:8080` for a local `jean-push-relay` while you develop). The server calls `POST <relay>/push/v1/push` with:

```json
{
  "device": "<sealed blob>",
  "title": "<session name>",
  "body": "Finished · <project> / <worktree>",
  "session_id": "…",
  "worktree_id": "…",
  "server_ref": "…"
}
```

`pushText` in `internal/push/service.go` makes the text. The title is the session name (`Session <first 8 chars of id>` when it has none). The body is the status, then `·` and the project and worktree names from `projects.json`. A worktree name equal to the project name is left out. When the phone hides session names, the title is the status and there is no body.

The timeout is 10 s. A `410` means the device is gone: the server deletes it and saves the file. The server logs other failures at most once per device per minute. Logs never contain the device blob, the title, or the body.

Per device:

- `server_ref` is the phone's id for this server (`serverRef`). The server sends it to the relay, and the phone uses it to open the session on the right server when the user taps the push. Phones gave all servers the same `installationId`, so the server cannot use that.
  A push can outlive its session. If the session is archived, a tap shows a toast with Restore. If the session or worktree is deleted, a tap shows a toast. It never opens another session of the worktree (`openFromPush` in `src/lib/push-open.ts`).
- When `hide_content` is true, the title is the status and the body is empty: the relay and Apple see no session, project or worktree name.
- `muted_kinds` lists the notification kinds the phone turned off: `finished`, `plan_ready`, `failed`, `needs_input` (`kinds` in `internal/push/service.go`). The server sends that device nothing of those kinds. It drops unknown kinds, so a newer phone does not break an older server's file. The names are stored: do not rename them.
- Older phones send neither: the push has no `server_ref` (a tap only opens the app), and the push shows the session name.

## Desktop activity

Desktop and web clients call `report_desktop_activity` on every connected machine when the user types, clicks, moves the pointer or scrolls in a focused Jean window: at most once a minute (`src/lib/desktop-activity.ts`, started by `usePushRegistration` outside the phone app). Phone-sized browsers do not report. The machine keeps the last report time in memory.

A device with `away_minutes` > 0 gets no push while the last report is newer than that many minutes: the user is at a computer and sees the desktop notification. The push is not sent later. The phone sends `awayMinutes` from Settings › Notifications › Send pushes (`push_away_minutes`: 0 = always, 1 (default), 5 or 15). Older phones send none, so they always get pushes. A restart forgets the activity, so pushes go out.

## Commands

All four are registered with `core.CommandRequired`, so they work over the MyGo bridge and the WebSocket.

| Command                   | Arguments                                                                                                                                                                                                                      | Effect                                                                                                                                                            |
| ------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ | ----------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `register_push_device`    | `installationId` (1–128 chars), `device` (1–2048 chars), `label` (optional, ≤ 100 chars), `serverRef` (optional, ≤ 128 chars), `hideContent` (optional), `mutedKinds` (optional list of kinds), `awayMinutes` (optional, 0–60) | Upsert by `installationId`. Writes the file only when a value changed.                                                                                            |
| `unregister_push_device`  | `installationId`                                                                                                                                                                                                               | Deletes the device.                                                                                                                                               |
| `set_push_presence`       | `installationId`, `active`                                                                                                                                                                                                     | `active: true` means the app is in the foreground on this server. It expires 75 s after the last `active: true`. `active: false` ends it at once. In memory only. |
| `report_desktop_activity` | none                                                                                                                                                                                                                           | A desktop or web client had input. Holds back pushes to devices with `away_minutes`. In memory only.                                                              |

```typescript
await invoke<void>('register_push_device', {
  installationId,
  device,
  label,
  serverRef,
  hideContent,
  mutedKinds,
  awayMinutes,
})
await invoke<void>('report_desktop_activity', {})
await invoke<void>('unregister_push_device', { installationId })
await invoke<void>('set_push_presence', { installationId, active: true })
```

## Storage

`<DataDir>/push-devices.json`, mode 0600, written with `platform.WriteFileAtomically`:

```json
{
  "devices": [
    {
      "installation_id": "…",
      "device": "…",
      "label": "iPhone",
      "server_ref": "…",
      "hide_content": true,
      "muted_kinds": ["failed", "finished"],
      "away_minutes": 5,
      "updated_at": 1700000000000
    }
  ]
}
```

The keys are snake_case and stable. A missing or invalid file starts an empty list.

## Events

`core.OnStart` subscribes a sink with `rt.Subscribe` and starts one sender goroutine. The sink runs inside `Emit`, so it only maps, dedupes, and queues (64 entries; a full queue drops the notification). The sender reads the session name with `store.LoadMetadata` (fallback `Session <first 8 chars of id>`) and posts to every device whose presence is not active.

| Event                                                                                                                                                                                                                       | Status                  |
| --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ----------------------- |
| `chat:done`                                                                                                                                                                                                                 | `Finished`              |
| `chat:done` with `waiting_for_plan: true`                                                                                                                                                                                   | `Plan ready for review` |
| `chat:error`                                                                                                                                                                                                                | `Failed`                |
| `chat:codex_permission_request`, `chat:codex_command_approval_request` (Codex and Devin), `chat:codex_user_input_request`, `chat:codex_dynamic_tool_call_request`, `chat:opencode_permission_request`, `terminal:attention` | `Needs your input`      |

- The session id is `session_id`, or `sessionId` for `terminal:*` events. Events without one are ignored.
- The server waits one second before it sends `Finished`. It waits again if a send still holds the session claim. A new `chat:sending` cancels the pending push and resets the finish dedupe window for that session. The sender also skips `Finished` if prompts remain queued, unless the queue is waiting for user input, and for a sub-session (`delegated_by`), because its lead gets the result, unless it waits for user input. Other statuses go out immediately.
- Dedupe: the same session and status within 5 s are sent once. A turn can emit `chat:done` more than once (backend and `send_chat_message`), so this matters.
- `chat:cancelled` marks the session's `Finished` as already sent, so a stopped turn's later `chat:done` sends nothing.
- A Claude turn that ends on a question tool arrives as a plain `chat:done` and is sent as `Finished`. The desktop shows `Needs your input` for it because it inspects the tool calls.

When you add an event that the frontend answers with "Needs your input", add it to `needsInputEvents` in `internal/push/service.go`.
