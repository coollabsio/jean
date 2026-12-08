# Server architecture

Jean's browser/headless backend and the desktop app share one Go core. Only the
entry points differ:

```text
internal/core    -> runtime (paths, events), command registry, argument decoding
internal/server  -> HTTP server, WebSocket protocol, auth, static files
internal/app     -> startup shared by both binaries (module loading, CLI args, headless run)
cmd/jean-server  -> headless binary (web access server only)
cmd/jean         -> desktop binary (MyGo window); `jean --headless` runs the server
```

`core.Runtime` supplies application paths and the event stream without
depending on a window. `rt.Emit` sends each event to the desktop page and to
every WebSocket client. The server keeps replay buffers for clients that
reconnect (`internal/server/replay.go`). The command registry
(`core.Dispatch`) is the protocol compatibility boundary for browser
commands. See [architecture-guide.md](./architecture-guide.md).

When browser Web Access returns from the background, it keeps the current view
mounted but blocks input until a short WebSocket command gets a reply. A socket
can still report `OPEN` after mobile sleep even when it cannot send commands.
If the check fails, the client closes the socket and uses the normal full-page
reload to restore server state.

Native window, embedded browser, clipboard, picker, notification, and menu
operations stay desktop-only (`core.CommandLocal`, in `internal/desktop/...`,
which only `cmd/jean` imports). Finder/editor/terminal open commands are gated
(`platform.EnsureNativeOpenAllowed` in `internal/platform/platform.go`):

- allowed automatically under WSL (Windows host tools via `explorer.exe` / CLI)
- allowed with `--allow-native-open` / `JEAN_ALLOW_NATIVE_OPEN=1`
- allowed when the desktop app hosts Web Access
- otherwise return an explicit "desktop app" error over HTTP

## Native multi-server client boundary

The native desktop client can keep independent connections to several Jean
servers. Each connection owns its WebSocket request map, listeners, replay
state, retry state, and health state. The selected legacy remote reuses its
existing transport so Jean does not create a duplicate socket.

Multi-server behavior is native-only. Browser Web Access continues to use one
HTTP/WebSocket backend at the origin that served the page. It must not start
the native connection manager, read cross-server resources, or show
multi-server aggregation controls.

Client-wide resource identity uses `(serverId, resourceId)`. The reserved
local server ID is `local`; server persistence does not add this field to
projects, worktrees, or sessions. Local resource ids stay raw. Remote ids use
`serverId:resourceId`. Command routing collects those ids before it looks at
`projectPath`, `worktreePath`, or `repoPath`, so a shared absolute path cannot
depend on argument order. On ordinary `invoke`, a raw id combined with one of
those paths means `local`. A raw id with no path stays unscoped. A call that
already targets one server (`invokeForServer`) keeps that server when its ids
have been stripped. A path alone still routes when exactly one server owns it,
and fails when several do. Every direct `invoke` that sends a repository path therefore
also sends the id of the resource that owns it (`worktreeId` or `projectId`),
and path-keyed queries include that id in their key.
`server-command-routing.callers.test.ts` fails on a path-only `invoke`. When a
server is removed or disabled, its path registrations are forgotten. Server capability responses publish API protocol
range `1..=1` and versioned named capabilities. Missing protocol fields are
read as the legacy protocol version 1.

Server paths never initialize a graphical toolkit; they only spawn existing host
tools when the gate above permits it.

## Settings ownership

The native Settings dialog has its own server target. This target does not
change the application transport or the dashboard scope. `usePreferences()`
and `usePatchPreferences()` read it from `SettingsTargetProvider` and route
server-owned preference fields through `get_server_preferences` and
`update_server_preferences`. Remote writes include the current preference
revision so concurrent changes fail instead of being overwritten.

Client-only fields are still split by `src/lib/client-preferences.ts` and stay
in this client's local storage. Browser Web Access does not show the target
selector and continues to use only its serving server.

## Required server gates

```bash
go list -deps ./cmd/jean-server | grep -i mygo   # must print nothing
env -u DISPLAY -u WAYLAND_DISPLAY go run ./cmd/jean-server --host 127.0.0.1 --port 3456
curl http://127.0.0.1:3456/readyz
ldd jean-server
```

The dependency list must not contain MyGo, and the dynamic-library list must
not contain WebKitGTK, GTK, or AppIndicator.
