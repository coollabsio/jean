# Jean Headless Server

Jean can run as a server that you use from a browser. The server needs no
WebView, no GTK, and no display server. The `cmd/jean-server` binary runs it.
`jean --headless` runs the same server from the desktop binary. The HTTP and
WebSocket server is in `internal/server`. `internal/app/cliargs.go` parses the
command-line flags.

## Agent browser (AI + manual login)

jean-server has no embedded WebView. For an AI-controlled browser where you log
in manually once and agents reuse cookies, Jean uses **vercel-labs/agent-browser**
with one isolated browser per Jean session. Logins are shared through the
agent-browser restore key `jean` (`AGENT_BROWSER_RESTORE`).

- Settings → **MCP Servers** → **Agent Browser** → **Install agent-browser** (this also installs MCP into supported installed backends)
- Host prerequisite: `npm` on PATH (Jean downloads agent-browser + Chromium into app data)
- Manual fallback: `npm install -g agent-browser && agent-browser install`
- Design: `docs/developer/server-agent-browser.md`

## Browser preview hostname

Dev-server previews follow the Jean server you are attached to. Settings →
General → **Default preview hostname** is stored with that server's preferences.

New browser tabs and Open port buttons build `http://<host>:<port>` in this
order:

1. `ports[].host` in the project's `jean.json`, when that port sets one
2. Otherwise the server's default preview hostname
3. Otherwise `localhost`

A desktop window, a Web Access browser, and any other client attached to that
jean-server all use the same value. Leave the setting blank to keep
`localhost`. A hostname that is not loopback (`localhost`, `127.0.0.1`, `::1`)
is opened as written. Loopback names stay loopback so a remote preview can
still be forwarded to the machine where the dev server is running.

This setting does not change Jean MCP. Jean MCP stays enabled.

## Host prerequisites

Jean checks shared host prerequisites instead of treating them as a Grok-only
concern. Git is required for project and worktree operations. Node.js and npm
are required by Jean-managed npm tools such as Grok, PI, Command Code, Kimi
Code, and agent-browser.

On a new server, use the setup prompt to install missing prerequisites
automatically or follow the linked manual instructions. Jean intentionally does
not recommend Debian/Ubuntu's `nodejs` package because it can lag supported
Node.js releases. Install a current LTS using the official Node.js installation
page instead: https://nodejs.org/en/download.

Automatic installation always requires explicit confirmation. On supported
Linux hosts it installs Git with the detected system package manager and
Node.js LTS with the installer recommended by the official Node.js download
flow, then verifies `git`, `node`, and `npm` versions.

## Start locally

The server serves the browser UI embedded in its binary. `go build` embeds
the `dist/` directory of the checkout, so build the frontend first. Without
it, the server answers 404 for the UI. Then start the server from the
repository root:

```bash
bun install
bun run build
go run ./cmd/jean-server --host 127.0.0.1 --port 3456
curl http://127.0.0.1:3456/healthz
```

`bun run go:server` runs the same `go run` command.

To build a binary, run:

```bash
bun run build
go build -o jean-server ./cmd/jean-server
./jean-server --host 0.0.0.0 --port 3456 --token "$JEAN_TOKEN"
```

The binary needs no files next to it. Build it again after you run
`bun run build`, or set `JEAN_DIST_DIR` to a built `dist/` directory to serve
it from disk instead (for frontend development). A `JEAN_DIST_DIR` without
`index.html` is ignored.

Self-update (the title-bar update control) works only on release builds.
A local build refuses to replace itself with a release binary. Rebuild it
from source to update it.

## Install on a server (release binary + systemd)

Use the production installer to download the latest `jean-server` release,
install the binary, write an env file, and register a systemd service.

**Interactive (recommended on a real terminal):** without `-y` / `--host` /
`--port`, the installer asks which interface to bind to (localhost, all
interfaces, primary LAN IP, Tailscale if detected, or a custom address) and
which port to use:

```bash
curl -fsSL https://raw.githubusercontent.com/coollabsio/jean/main/scripts/install-jean-server.sh | sudo bash
```

**Non-interactive:** pass `-y` and optionally predefine bind settings via flags
or env (`JEAN_HOST`, `JEAN_PORT`):

```bash
curl -fsSL https://raw.githubusercontent.com/coollabsio/jean/main/scripts/install-jean-server.sh | sudo bash -s -- -y
```

Or from a clone of this repo:

```bash
sudo ./scripts/install-jean-server.sh --host 127.0.0.1 --port 3456 -y
```

Common options:

```bash
# Bind on all interfaces with an explicit token
sudo ./scripts/install-jean-server.sh \
  --host 0.0.0.0 \
  --port 3456 \
  --name "Dev Server" \
  --token "$(openssl rand -base64 32)" \
  -y

# Bind only on the machine's Tailscale IP (auto-detected)
sudo ./scripts/install-jean-server.sh --host tailscale --port 3456 -y

# Bind only on the primary LAN IPv4
sudo ./scripts/install-jean-server.sh --host lan -y

# Install as the current user (user systemd unit under ~/.config/systemd/user)
./scripts/install-jean-server.sh --user-install --host 127.0.0.1 -y

# Pin a release
sudo ./scripts/install-jean-server.sh --version v0.1.66 -y

# Binary only (no service)
sudo ./scripts/install-jean-server.sh --no-service -y
```

`--host` accepts a concrete address or presets: `localhost` / `127.0.0.1`,
`all` / `public` / `0.0.0.0`, `lan` / `primary`, `tailscale` / `ts`, or any IP
or hostname.

Defaults:

| Item        | System install                 | `--user-install`                        |
| ----------- | ------------------------------ | --------------------------------------- |
| Binary      | `/usr/local/bin/jean-server`   | `~/.local/bin/jean-server`              |
| Env file    | `/etc/jean-server.env`         | `~/.config/jean-server/jean-server.env` |
| Service     | `jean-server.service` (system) | `jean-server.service` (user)            |
| Host / port | `127.0.0.1:3456` (or prompted) | same                                    |
| Token       | auto-generated (printed once)  | same                                    |

Re-running the installer reuses an existing `JEAN_TOKEN` from the env file unless
you pass `--token`. Data under `JEAN_DATA_DIR` / the default app-data directory is
left intact. Uninstall:

```bash
sudo ./scripts/install-jean-server.sh --uninstall -y
```

If systemd is not available, the script still installs the binary + env file and
prints an OpenRC example unit.

The generated system and user units use `KillMode=process` to preserve child
agent processes across restarts. After `systemctl stop`, those processes can
remain running independently of the stopped service, potentially orphaned.

## Codex on Linux (bubblewrap sandbox)

Codex's Linux sandbox needs [bubblewrap](https://github.com/containers/bubblewrap)
(`bwrap`) either:

1. **System package** (recommended on servers):

   ```bash
   sudo apt install bubblewrap   # Debian/Ubuntu
   # sudo dnf install bubblewrap  # Fedora/RHEL
   ```

2. **Bundled helper** next to the Codex binary at `codex-resources/bwrap`
   (Jean-managed installs download this automatically when available).

Without either, sandboxed shell / `apply_patch` tools fail. Jean surfaces a
warning in **Settings → Codex** when bubblewrap is missing.

**Auth on headless/servers:** Jean's Codex login uses `codex login --device-auth`
(device code + URL). Browser callback login does not work without a local display.

## Install the local development build

On a Linux host, run:

```bash
bun run install:local:server
```

The command builds the frontend and the server, replaces
`/usr/local/bin/jean-server`, and restarts the `jean-server.service` systemd
unit. The unit must exist: create it first with `install-jean-server.sh`.
`bun run install:local:dev` does the same for a second server,
`/usr/local/bin/jean-server-dev` and `jean-dev.service`, which keeps the MCP
server name `jean-dev`. The browser connection disconnects for a short time while the service
restarts.

## Options and environment

| CLI                       | Environment                    | Default                                |
| ------------------------- | ------------------------------ | -------------------------------------- |
| `--headless`              | `JEAN_HEADLESS=1`              | off                                    |
| `--host <addr>`           | `JEAN_HOST`                    | saved preference, normally `127.0.0.1` |
| `--port <port>`           | `JEAN_PORT`                    | `3456`                                 |
| n/a                       | `JEAN_SERVER_NAME`             | Web Access host                        |
| `--token <token>`         | `JEAN_TOKEN`                   | saved/generated token                  |
| `--no-token`              | `JEAN_NO_TOKEN=1`              | off                                    |
| `--allow-unsafe-no-token` | `JEAN_ALLOW_UNSAFE_NO_TOKEN=1` | off                                    |
| `--allow-native-open`     | `JEAN_ALLOW_NATIVE_OPEN=1`     | off (auto-on under WSL)                |
| n/a                       | `JEAN_ALLOWED_ORIGINS`         | same-origin only                       |
| n/a                       | `JEAN_DATA_DIR`                | `<user data dir>/com.jean.desktop`     |

When you start a second Jean with its own `JEAN_DATA_DIR` while the Jean of the default data directory runs under the same `HOME`, the second one does not change the `jean` and `agent-browser` entries in the CLI configs. The sessions of the second Jean then use the entries of the first. To point the entries to the second Jean, use the install buttons in Settings → **MCP Servers**.

By default a token is required (using `--token`, `JEAN_TOKEN`, or an auto-generated one); pass `--no-token` to disable it. `--token` and `--no-token` are mutually exclusive. Jean rejects `--no-token` with `--host 0.0.0.0` or `--host ::` unless `--allow-unsafe-no-token` is also set.

The server writes logs to stderr. Under systemd, read the logs with `journalctl --user -u <unit>` (or `journalctl -u <unit>` for a system unit). Under Docker, use `docker logs`.

### Native open actions (editor / file manager / terminal)

HTTP/WebSocket clients can trigger **Open in editor**, **Open worktrees folder**, and related actions only when native open is allowed:

- **Auto-enabled under WSL** — headless Jean inside WSL routes folders through `explorer.exe` and editors through the Linux CLI binaries on PATH (same as #490 / #522).
- **Opt-in elsewhere** — pass `--allow-native-open` or set `JEAN_ALLOW_NATIVE_OPEN=1` for a local headless server that should open host apps.
- **Desktop Web Access** — automatically allowed when the desktop app hosts the HTTP server.
- **Remote/VPS headless** — left off by default so a browser client cannot spawn GUI tools on the server.

## Health checks

- `GET /healthz` - process is alive.
- `GET /readyz` - HTTP server is initialized and WebSocket broadcaster state is ready.

Authenticated endpoints accept either the existing `?token=...` query parameter or an HTTP bearer token:

```bash
curl -H "Authorization: Bearer $JEAN_TOKEN" http://127.0.0.1:3456/api/auth
curl "http://127.0.0.1:3456/api/init?token=$JEAN_TOKEN"
```

The browser UI still uses `/api/init`, `/api/auth`, and `/ws` from the same origin, so reverse proxies do not need to rewrite paths.

## systemd example

```ini
[Unit]
Description=Jean headless server
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=jean
Environment=JEAN_HOST=127.0.0.1
Environment=JEAN_PORT=3456
Environment=JEAN_TOKEN=change-me-long-random-token
ExecStart=/usr/local/bin/jean-server
Restart=on-failure
RestartSec=5

[Install]
WantedBy=multi-user.target
```

Jean loads the service user's interactive login-shell `PATH` at startup, so
browser terminals can find tools installed by shell setup scripts (for example
`~/.bun/bin/bun`) even though systemd itself provides a minimal environment.

## Docker notes

The [Server Release workflow](../.github/workflows/server-release.yml) publishes
`ghcr.io/coollabsio/jean-server` for Linux amd64 and arm64. Docker selects the
architecture for your host. Use `latest` or replace it with an exact
[release tag](https://github.com/coollabsio/jean/releases), including the leading `v`.

Set `JEAN_TOKEN` to a long, random access token in your shell. Then run:

```bash
export JEAN_TOKEN="${JEAN_TOKEN:?Set JEAN_TOKEN first}" &&
docker run --rm --name jean-server \
  -e JEAN_TOKEN \
  -p 127.0.0.1:3456:3456 \
  -v jean-home:/home/jean \
  ghcr.io/coollabsio/jean-server:latest
```

Open [Jean](http://127.0.0.1:3456) on the Docker host and enter the same token.

- The image runs `jean-server` as the `jean` user without GTK, WebKit, or Xvfb.
  It includes CA certificates, curl, Git, OpenSSH client, and the GitHub CLI
  (`gh`). On first start, Jean copies `gh` to a location it can update.
- Jean listens on `0.0.0.0:3456` inside the container. The example publishes
  the port only on the host's loopback interface. Keep token authentication
  enabled. For private HTTPS access, run `tailscale serve --bg 3456` on the host.
- Keep the entire `/home/jean` volume. It stores app data, repositories,
  worktrees, Git and SSH configuration, CLI credentials, and agent settings.
- To update, finish active sessions and stop the container with
  `docker stop jean-server`. Run `docker pull ghcr.io/coollabsio/jean-server:latest`
  and repeat the run command with the same volume and token. If you pin a
  version, use the new release tag in both commands.

### Migrate an existing Docker volume

Older Jean images and examples mounted `jean-data` directly at
`/home/jean/.local/share/com.jean.desktop`. Do not mount that volume at
`/home/jean`: its files have the wrong relative path for a home volume.

Before you replace the old container, create a new home volume and copy the old
app data into its expected directory:

```bash
docker volume create jean-home
docker run --rm \
  -v jean-data:/from:ro \
  -v jean-home:/home/jean \
  alpine sh -c 'mkdir -p /home/jean/.local/share/com.jean.desktop && cp -a /from/. /home/jean/.local/share/com.jean.desktop/ && chown -R 1000:1000 /home/jean'
```

Then use `-v jean-home:/home/jean` when you create the new Jean container.
The Jean user in the image has UID and GID `1000`; the final `chown` makes the
new home volume writable by that user.
Data that exists only in the old container writable layer is not in
`jean-data`. Copy repositories, credentials, or configuration from the old
container into `jean-home` before you remove that container.

## Reverse proxy

### Caddy

```caddyfile
jean.example.com {
  encode zstd gzip
  reverse_proxy 127.0.0.1:3456
}
```

### Nginx

```nginx
server {
  listen 443 ssl http2;
  server_name jean.example.com;

  location / {
    proxy_pass http://127.0.0.1:3456;
    proxy_http_version 1.1;
    proxy_set_header Upgrade $http_upgrade;
    proxy_set_header Connection "upgrade";
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_set_header X-Forwarded-Proto $scheme;
  }
}
```

## Tailscale binding

Bind directly to the Tailscale IP and keep token auth enabled:

```bash
jean --headless --host 100.x.y.z --port 3456 --token "$JEAN_TOKEN"
```

## Server updates (bare-metal Linux)

`jean-server` can install a newer binary when you choose to from Web Access.
Nothing is installed in the background - apply only runs after you click
**Update & restart**.

| Piece           | Behavior                                                                                                         |
| --------------- | ---------------------------------------------------------------------------------------------------------------- |
| Manifest        | `server-latest.json` on the latest GitHub release                                                                |
| Check           | Web Access, and the desktop and phone apps for each remote, call `check_server_update` and show a toast if newer |
| Apply           | User clicks **Update & restart** → `apply_server_update`                                                         |
| Verify          | SHA-256 from the release manifest                                                                                |
| Restart         | `systemctl restart jean-server.service` when that unit is loaded (or `JEAN_SERVER_SERVICE`), otherwise re-exec   |
| Containers      | Not supported - update the Docker/GHCR image instead                                                             |
| Active sessions | Apply is refused while chat sessions are running                                                                 |

## Security recommendations

- Prefer `127.0.0.1` behind Caddy/Nginx, SSH tunnel, or Tailscale.
- Keep token auth enabled for every non-localhost bind.
- Use a long random token, for example `openssl rand -base64 32`.
- Set `JEAN_ALLOWED_ORIGINS=https://jean.example.com` only when you need additional cross-origin browser access; native Jean client origins are allowed by default.

## Connect from the native Jean app

In the desktop app, open the server menu at the top of the project sidebar →
**Connections**, then click **Add remote**. Type an address in the one field:

1. **`user@host`** (native app only): connects over SSH. Jean also lists the
   hosts of your `~/.ssh/config`: select one and press Enter. Jean shows the
   server host key and waits for you to trust it. It then connects with key or
   agent auth (`BatchMode`, no password prompt). If the machine has no
   jean-server, Jean runs the official `install-jean-server.sh` installer bound
   to `127.0.0.1`. If it has one, Jean uses it. The desktop then opens a
   Jean-managed `ssh -N` local forward and talks to
   `http://127.0.0.1:<local-port>`. The access token is stored in the OS
   credential store, not in the connection profile.
   Name, ports, and identity file are under **Advanced**. Set the **Access
   token** there when Jean cannot find it, for example for a server in Docker.
   Then Jean only opens the tunnel and installs nothing.
2. **`https://…`**: connects to a Jean server that already runs. Paste the full
   Web Access URL (including `?token=...`), or enter the token separately.
   Direct URL profiles keep their tokens in local storage.

Projects from the remote show in the sidebar next to your local projects,
grouped by server. Commands and events for a remote project travel over
HTTP/WebSocket to the server that owns it. See
[Web Access and remote servers](web-access.md#local-and-remote-servers-in-the-desktop-app).

**SSH install requirements:**

- OpenSSH client (`ssh` and `ssh-keyscan`) on the machine running Jean
- Key or agent auth to `user@host` (password auth is not supported)
- Remote host is Linux (amd64/arm64) with `curl` and `tar`
- SSH port reachable from this client. The installer binds `127.0.0.1`, so
  the Jean port does not need to be reachable on the network
- Passwordless sudo for a system install, or a working user systemd session for
  `--user-install`

The tunnel reconnects with a bounded backoff, stops when the profile is
removed or Jean exits, and comes back on the next launch. A host-key or
authentication failure stops until you review it. Web Access and mobile keep
using direct URLs; they do not open SSH tunnels.

This transport does not add ntfy, webhooks, or any other server-owned
notification provider.

Native Jean client origins are allowed automatically. HTTP and HTTPS server
URLs are both supported; keep token authentication enabled on remote servers.

The connection picker shows each remote's `appVersion` (from `/api/auth`) next
to Local's client version. When the versions differ, Jean shows a warning toast
and highlights the mismatch in the picker, but still allows the connection so
you are not locked out. Prefer matching versions for the best experience.
