# SSH tunnel remote transport

Desktop-only way to reach a jean-server that listens on `127.0.0.1` of a
remote Linux host. The Jean port is not published on the network. Web Access
and mobile keep using direct URLs.

This is the SSH half of issue #591. ntfy, webhooks, and other server-owned
notification providers are intentionally not included.

## Profile

`RemoteConnection.transport` is omitted or `"direct"` for an existing Web
Access URL. `"ssh"` stores `sshTunnel` (user, host, pinned host-key
fingerprint, ports, optional identity file) and persists
`url: "http://127.0.0.1"` with an empty token. That placeholder is not a fetch
target. The live URL is `http://127.0.0.1:<local-port>` from tunnel status.

Direct-URL tokens stay in `localStorage`. SSH tokens use the OS credential
store through MyGo (Keychain on macOS, Secret Service on Linux, Credential
Manager on Windows): service `coollabs.jean`, account
`ssh-tunnel-<profile id>`. When the OS store is not available, Jean writes a
`0600` `ssh-tunnel/secrets.json` file. Reads check the OS store first, then the
file, because older Linux builds kept tokens in the file only
(`internal/desktop/sshtunnel/secrets.go`). The renderer hydrates tokens into
memory and never writes them back.

## Process

`Supervisor` (`internal/desktop/sshtunnel/supervisor.go`) spawns `ssh -N`
through `platform.SilentCommand` so Windows does not flash a console. Host keys are
pinned in `{app data}/ssh-tunnel/known_hosts` after the user confirms the
SHA256 fingerprint from `ssh-keyscan`. The tunnel uses `StrictHostKeyChecking=yes`
and does not accept new keys on its own.

Retryable drops reconnect at 1s, 2s, 4s, 8s, 16s, then 30s. Host-key mismatch,
authentication failure, a missing `ssh` binary, and HTTP 401/403 stop until
the profile changes or the user retries. When the app quits
(`mygo.App.OnQuit`), `shutdown()` stops every tunnel. A prevented close
(nonsurvivable sessions) leaves the tunnels up. Removing a profile stops `ssh` and deletes
the secret.

Commands are desktop-only (`core.CommandLocal`; `LOCAL_SHELL` / `DESKTOP_ONLY`
in `src/lib/transport.ts`). Over the WebSocket they answer `Unknown command`.
`cmd/jean-server` does not link the package, and MCP stays enabled.

## Embedded browser preview

The embedded browser is a desktop webview. A `localhost` URL in that webview
is this computer, including while the UI is attached to a remote jean-server.

When the active profile's SSH tunnel is ready, opening a loopback URL
(`localhost`, `127.0.0.1`, `::1`, or `0.0.0.0`) starts another `ssh -N -L`
forward to the remote host's `127.0.0.1:<port>`, bound on that same port.
The webview then loads `http://127.0.0.1:<port>`. If the local port is already
taken, or the forward fails, the pane shows that error and does not open this
computer's server. Preview forwards stop when that profile tunnel stops, when
the desktop switches to another host, or when Jean exits.

A direct Web Access profile rewrites loopback URLs to the remote connection's
hostname. A loopback Web Access URL is left unchanged, because that server is
already this computer. Non-loopback `jean.json` hosts are used as written.
With the local connection selected, preview URLs are unchanged.

## Add remote

`AddRemote.tsx` has one address field. `parseRemoteAddress`
(`src/lib/remote-address.ts`) decides the kind: `user@host` is SSH,
`http(s)://` or a pairing link is a direct URL. `useSshConnect`
(`src/components/remote/use-ssh-connect.ts`) runs the SSH steps for add and
edit: read the host key, trust, connect. A new connection without an access
token installs or reuses jean-server. With a token it only opens the tunnel.

## Install over SSH

The native install path passes `viaTunnel: true`. The remote installer binds
`127.0.0.1`. The script is sent on stdin so the new token is not a local
`ssh` argument. The desktop command stores the token, waits until the tunnel
is healthy, then clears the token from the command result. An existing install
that fails the tunnel health check is reinstalled once, unless the failure is
host key or authentication.
