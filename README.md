<div align="center">

# Jean

_Pronounced like the French name, as in Jean-Claude: /ʒɑ̃/ ("zhahn")._

A dev environment for AI agents. Run Claude, Codex, Cursor, OpenCode, Pi, Command Code, Grok, Kimi Code, and more in parallel - each in its own git worktree - on your laptop or your own server.

Go · MyGo · React 19 · TypeScript · Tailwind CSS v4 · shadcn/ui v4 · Zustand v5 · TanStack Query · Pierre Diffs · xterm.js

</div>

## About the Project

Jean is an opinionated AI agent workspace: every task gets its own git worktree, agents run in parallel, and git, reviews, terminals, and integrations live in one workflow. It uses your own CLI installations and subscriptions, on machines you control.

For more information, see [jean.build](https://jean.build).

## Screenshots

<p align="center"><img src="screenshots/worktrees.webp" width="820" alt="Project view with the Inbox and Projects sidebar and grouped worktree rows with linked issues, PRs, diff stats and labels" /></p>

<table>
<tr>
<td><img src="screenshots/recent-sessions.webp" width="400" alt="Agent session with a recap, next to a second session tab" /><br /><sub><b>Parallel sessions with recaps</b></sub></td>
<td><img src="screenshots/terminal.webp" width="400" alt="Terminal panel next to an agent session" /><br /><sub><b>Built-in terminal</b></sub></td>
</tr>
<tr>
<td><img src="screenshots/diff-review.webp" width="400" alt="Split diff viewer with a file list" /><br /><sub><b>Diff review with line comments</b></sub></td>
<td><img src="screenshots/magic-commands.webp" width="400" alt="Magic command palette" /><br /><sub><b>Magic commands</b></sub></td>
</tr>
<tr>
<td><img src="screenshots/magic-prompts.webp" width="400" alt="Magic Prompts settings with backend, model, reasoning and mode" /><br /><sub><b>Magic prompts</b></sub></td>
<td><img src="screenshots/issues.webp" width="400" alt="New session dialog with open GitHub issues" /><br /><sub><b>Start from an issue, PR, Linear or Sentry</b></sub></td>
</tr>
<tr>
<td><img src="screenshots/new-worktree.webp" width="400" alt="New session dialog with Base Session and New Worktree actions" /><br /><sub><b>New worktree or base session</b></sub></td>
<td><img src="screenshots/github-panel.webp" width="400" alt="GitHub issue with description and comments in a side panel" /><br /><sub><b>Issues and PRs in a side panel</b></sub></td>
</tr>
</table>

## Features

- Run many AI agents in parallel, each in its own git worktree
- Claude, Codex, Cursor, OpenCode, Pi, Command Code, Grok, Kimi Code, plus Antigravity, Muse, Devin, Kiro, and Copilot (beta)
- Plan, Build, and Yolo modes with plan approval
- Magic commands: code review, commit messages, PRs, conflict resolution, issue investigation
- GitHub, Linear, Sentry, and CodeRabbit integrations
- Terminal, diff viewer with line comments, file browser, built-in browser
- Desktop app, headless Linux server, and Web Access from any browser or phone

See [What is Jean](https://jean.build/docs/about/what-is-jean).

## Get Started

### Desktop app (macOS, Windows, Linux)

Tested on macOS, Windows, and Linux.

1. Download the latest version from [GitHub Releases](https://github.com/coollabsio/jean/releases), or on macOS run:

   ```bash
   brew tap coollabsio/jean
   brew install --cask jean
   ```

2. Install and log in to at least one agent CLI (Claude, Codex, Cursor, ...). Onboarding shows what is missing.
3. Add a project (a git repository) and start a session.

Linux needs WebKitGTK 4.1, Windows 10 needs the WebView2 Runtime. See [Install and Setup](https://jean.build/docs/getting-started/installation).

To open the desktop app from a browser or phone, go to **Settings → Web Access** and enable the HTTP server.

### Server (Linux)

Run Jean headless on a Linux server (amd64 or arm64) and use it from a browser, a phone, or the desktop app:

```bash
curl -fsSL https://raw.githubusercontent.com/coollabsio/jean/main/scripts/install-jean-server.sh | sudo bash
```

The installer registers a systemd service and prints an access token. To connect the desktop app, open the server menu at the top of the project sidebar → **Connections** → **Add remote**. It can also install the server over SSH for you. See [Web Access and Headless](https://jean.build/docs/manage/web-access-and-headless).

### Docker

The `ghcr.io/coollabsio/jean-server` image supports Linux amd64 and arm64. Use `latest` or pin a [release tag](https://github.com/coollabsio/jean/releases).

Set `JEAN_TOKEN` to a long, random access token in your shell. Then run:

```bash
export JEAN_TOKEN="${JEAN_TOKEN:?Set JEAN_TOKEN first}" &&
docker run --rm --name jean-server \
  -e JEAN_TOKEN \
  -p 127.0.0.1:3456:3456 \
  -v jean-home:/home/jean \
  ghcr.io/coollabsio/jean-server:latest
```

Open [Jean](http://127.0.0.1:3456) on the Docker host and enter the same token. The `jean-home` volume keeps your projects, settings, and CLI credentials when you remove the container. See the [Docker guide](docs/headless-server.md#docker-notes) for updates and volume migration.

### Remote access: use Tailscale

Do not expose Jean to the public internet. We recommend [Tailscale](https://tailscale.com/): bind Jean to `127.0.0.1` and run `tailscale serve --bg 3456`. You get HTTPS on your private network, and keep token authentication on. See [Tailscale](https://jean.build/docs/manage/web-access-and-headless#tailscale).

### iOS app

Jean for iPhone and iPad shows projects, sessions, and the Inbox from all your machines. A phone cannot run agents, so it connects to a `jean-server` or to a desktop app with Web Access on. Join the beta on [TestFlight](https://testflight.apple.com/join/7jj7Jh9r).

To pair your phone, open **Settings → Web Access → Pair a phone** on the computer and click **Show QR code**. In the iOS app, tap **Scan QR code** and point the camera at the code. See [iOS app](https://jean.build/docs/getting-started/installation#ios-app).

## Documentation

The full user guide is at **[jean.build/docs](https://jean.build/docs)** (source: [coollabsio/jean-docs](https://github.com/coollabsio/jean-docs)).

- [Install and Setup](https://jean.build/docs/getting-started/installation)
- [Start your first session](https://jean.build/docs/getting-started/start-your-first-session)
- [Web Access and Headless](https://jean.build/docs/manage/web-access-and-headless)
- [Magic Prompts](https://jean.build/docs/manage/magic-prompts)
- [Troubleshooting](https://jean.build/docs/manage/troubleshooting)

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md) for development setup and guidelines.

## Core Maintainer

|                                                                                                                                                                            Andras Bacsai                                                                                                                                                                             |
| :------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------: |
|                                                                                                                                         <img src="https://github.com/andrasbacsai.png" width="200px" alt="Andras Bacsai" />                                                                                                                                          |
| <a href="https://github.com/andrasbacsai"><img src="https://api.iconify.design/devicon:github.svg" width="25px"></a> <a href="https://x.com/heyandras"><img src="https://api.iconify.design/devicon:twitter.svg" width="25px"></a> <a href="https://bsky.app/profile/heyandras.dev"><img src="https://api.iconify.design/simple-icons:bluesky.svg" width="25px"></a> |

## Philosophy

Learn more about our approach: [Philosophy](https://coollabs.io/philosophy/)

## Star History

[![Star History Chart](https://api.star-history.com/svg?repos=coollabsio/jean&type=Date)](https://star-history.com/#coollabsio/jean&Date)
