# Auto-Update System

The desktop app updates itself through the MyGo updater (`mygo.Updater`). Web access clients ask the host to update instead (see [Web access and headless hosts](#web-access-and-headless-hosts)).

## Desktop commands

The updater is two desktop-only commands in `internal/desktop/contract.go` (registered with `core.CommandLocal`, so they answer `Unknown command` over WebSocket). The MyGo calls are in `internal/desktop/native.go`.

| Command           | Result                             | What it does                                                                                                                                                                                                 |
| ----------------- | ---------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `updater_check`   | `{version, notes, date}` or `null` | Calls `mygo.Updater.Check`. Keeps the found update for `updater_install`.                                                                                                                                    |
| `updater_install` | `null`                             | Installs the update that the last `updater_check` found. Emits `updater:progress` `{downloaded, total}` during the download. Fails with `No update to install. Check for updates first.` when there is none. |

When the build cannot update itself (development builds, package-manager installs), `mygo.Updater.Check` returns `mygo.ErrUpdatesDisabled`. `updater_check` then returns `null`, so the UI shows "You are running the latest version".

The frontend relaunches with `app_relaunch` after an install.

## Update flow

```
App launch (native shell only)
    ↓ 5 seconds
updater_check
    ↓ update found
Update modal (version + release notes)
    ↓ user accepts
updater_install  ── updater:progress → loading toast with percent
    ↓
Toast "Update <version> installed" with a Restart action
    ↓
app_relaunch
```

The code is in `src/App.tsx`:

- `checkForUpdates` runs 5 seconds after launch. `shouldOfferUpdateCheck` skips the check while an update is deferred, downloading, or already installed.
- `installAppUpdate` runs `updater_install`, shows progress from `updater:progress`, and then sets `updateReadyVersion` in the UI store. After that, update actions relaunch the app. They do not download again.
- After an install, it runs `install_missing_codex_code_mode_host` to add a Codex helper that older Jean versions did not install.

Manual checks:

- **Menu:** Jean → Check for Updates (macOS only), handled by `menu-check-updates` in `src/hooks/useMainWindowEventListeners.ts`.
- **Title bar:** `src/components/titlebar/UpdatesIndicator.tsx` shows a pending or ready update.

## Configuration

MyGo reads the update settings from the `updates` section of `mygo.json`: the public key and where releases are published (`github` or `url`). `mygo build` signs the update archives with the private key in `MYGO_UPDATER_PRIVATE_KEY`, and writes one manifest per platform (`update-<os>-<arch>.json`).

Jean's `mygo.json` has `updates.publicKey` and `updates.github: coollabsio/jean`. Apps read `update-<os>-<arch>.json` (for example `update-darwin-universal.json`) from the latest GitHub release. The private key is the GitHub organization secret `MYGO_UPDATER_PRIVATE_KEY`. `.github/workflows/release.yml` gives it to `mygo build`, fails when it is missing, and uploads the manifests after the archives and deltas. If the private key is lost, installed apps can never update again: keep a backup offline.

See `updates.md` in the MyGo docs (`$(go env GOMODCACHE)/github.com/egoist/mygo@v0.11.1/docs/`) for key generation (`mygo keygen`), publishing, delta updates, and where an app can update itself. See [releases.md](./releases.md) for the release process.

## Apps that cannot update themselves

MyGo turns updates off when the app cannot write where it is installed: deb and rpm installs in `/opt/jean`, or a Mac app in `/Applications` for a user who is not an administrator. Then `updater_check` asks `serverupdate.NewerRelease`, which reads `server-latest.json` of the latest release, and returns the newer version with `manual: true`. The update modal then says that Jean cannot update this install, and its button opens jean.build (`JEAN_DOWNLOAD_URL` in `src/lib/app-update.ts`). Web access clients of such a host get `canUpdate: false` from `check_server_update`, and `apply_server_update` refuses.

## Web access and headless hosts

`internal/serverupdate` registers `check_server_update` and `apply_server_update` for clients of a remote Jean. `src/hooks/useServerUpdateCheck.ts` calls them:

- **Web access** checks the server it talks to, 8 seconds after it loads.
- **Native shells** (the desktop app and the phone app) always use their local core as the active connection, so they check each remote server when its connection comes online (`serverConnectionManager`), and again every 6 hours. Each server gets its own row in the updates indicator (`pendingServerUpdates` in `ui-store`, keyed by server id), and **Update & restart** runs on that server only. A remote desktop host gets a row too, not the local update modal.

- **Headless server** (`jean --headless`, `jean-server`): reads `server-latest.json` from the latest GitHub release, downloads the archive for its platform, checks the SHA-256, replaces the binary, and restarts through systemd or re-exec. It does not update in a container.
- **Desktop host:** asks the MyGo updater (`serverupdate.CheckDesktopUpdate`, set by `internal/desktop`), so web clients see the same update as the native shell. `apply_server_update` emits `host:install-desktop-update`, and the native shell runs its own updater, then restarts by itself (`runNativeDesktopUpdateInstall` in `src/App.tsx`): nobody may be at the host to click Restart. Only the host's own core triggers it (`listenLocal`), never a remote server's event.

## Background CLI upgrades

Managed CLI installs and updates can be minimized after the process starts. `CliReinstallModal` keeps its setup hook mounted, and terminal-based updates keep the PTY and exit listener mounted while only the dialog portal is removed. The shared `minimizedCliUpdate` value in `ui-store` drives a compact titlebar indicator. Selecting the indicator restores the dialog. A completed minimized operation clears the state and reports success or failure with a toast.

Login commands stay modal because they can require user input. Only terminal actions marked as `update` or `install` show the minimize control.

## Troubleshooting

- **No update found:** make sure the release has `update-<os>-<arch>.json` files (the build had `MYGO_UPDATER_PRIVATE_KEY`), that the release is published (not a draft, not a prerelease), and that the release is the latest one.
- **`updater_check` always returns `null` in development:** expected. Development builds cannot update.
- **Install fails:** the app must be able to write where it is installed. Package-manager installs (for example the Debian package) are updated by the package manager.

## Jean 1.0 (Tauri) bridge

Jean 1.0 apps use the Tauri updater: they read `latest.json` from the latest GitHub release and accept only files signed with the Tauri key (secrets `TAURI_PRIVATE_KEY` and `TAURI_SIGNING_PRIVATE_KEY_PASSWORD`). The `tauri-bridge` job in `.github/workflows/release.yml` runs after the desktop uploads. It signs the Go app's files with the Tauri key, and `scripts/tauri-bridge-latest-json.mjs` writes `latest.json` that points to them. After the update, the app uses only the MyGo manifests.

| Platform                      | `latest.json` key                             | File                                                       | What the Tauri updater does                                                                                                                                                                                                                                                                                                                                                                                                                                                                                             |
| ----------------------------- | --------------------------------------------- | ---------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| macOS                         | `darwin-{aarch64,x86_64}[-app]`               | `jean-<version>-darwin-universal.tar.gz`                   | Unpacks it, replaces the installed `Jean.app`, and starts the executable that `Info.plist` names.                                                                                                                                                                                                                                                                                                                                                                                                                       |
| Windows (NSIS or MSI install) | `windows-x86_64-{nsis,msi}`, `windows-x86_64` | `jean-setup-<version>-amd64.exe`                           | Runs it as an installer (Tauri picks the method from the file, not the install type) and quits. The MyGo installer installs to `%LOCALAPPDATA%\Programs\Jean`, then `scripts/windows/installer.nsh` removes Jean 1.0: the NSIS install (`%LOCALAPPDATA%\Jean`) with its uninstaller in silent mode, the MSI install (Program Files, found by name `Jean` and publisher `Andras Bacsai`) with `msiexec /x`, which asks for administrator rights. If the user says no, the installer tells them to remove it in Settings. |
| Linux deb / rpm               | `linux-{x86_64,aarch64}-{deb,rpm}`            | `jean_<version>_<arch>.deb`, `jean-<version>-1.<arch>.rpm` | Installs it with `pkexec dpkg -i` / `pkexec rpm -U`. Both packages are named `jean`, so the package manager replaces Jean 1.0. `linux.command: "jean"` keeps `/usr/bin/jean`, which Tauri restarts.                                                                                                                                                                                                                                                                                                                     |

Data stays where Jean 1.0 kept it:

- App data: the same `com.jean.desktop` folders.
- localStorage: the page keeps the Jean 1.0 origin (`internal/desktop/window/origin.go`). On Windows, `ApplyWindowsWebView2Env` sets `WEBVIEW2_USER_DATA_FOLDER` to `%LOCALAPPDATA%\com.jean.desktop`, where Tauri kept WebView2 data. MyGo's default would be `%LOCALAPPDATA%\Jean\WebView2`. On Linux, Tauri kept WebKitGTK data in `~/.local/share/com.jean.desktop`, and WebKitGTK keeps the Go app's in `~/.local/share/<executable name>` (`jean`). `MigrateLinuxWebKitData` copies `localstorage/` and `storage/` once, at startup, when the Go app has none yet.
- Worktrees: `~/jean`, or in WSL mode `~/jean` inside the distro (`projects.WorktreesBaseDir`), as in Jean 1.0.
- Window position and size: migrated once from Tauri's `.window-state.json` (`MigrateWindowState`).
- Jean MCP entries in other CLIs' configs (`~/.claude.json`, `~/.codex/config.toml`, …): the Go app rewrites them at startup with its own executable path.
- The Jean 1.0 NSIS uninstaller deletes user data only when the user ticks a box on its confirm page. The silent run (`/S`) shows no pages, so it keeps the data. The Jean 1.0 MSI has no step that deletes data.

Linux AppImages do not get the Go app, because MyGo makes no AppImage. The bridge gives them the last Tauri AppImage (v1.0.21, `tauri_last` in the job), with the signature that the v1.0.21 release already has. Jean 1.0.21 shows a notice with a link to jean.build when a newer release exists, and it never installs the Go app as an AppImage. If v1.0.21 has no AppImage, the job shows a warning, and those apps stay on their version.

The Go app needs macOS 12 or later (Go 1.27 and MyGo). Jean 1.0 supports macOS 10.15 and later. The Tauri updater cannot check the macOS version, so on macOS 10.15 and 11 the bridge installs an app that does not open. This is an accepted cost: these users download Jean 1.0.21 again from the [v1.0.21 release](https://github.com/coollabsio/jean/releases/tag/v1.0.21). The Homebrew cask for 1.1 and later requires `:monterey`.

After the bridge, deb and rpm users update by hand (see [Apps that cannot update themselves](#apps-that-cannot-update-themselves)). The Tauri rpm update fails on systems that accept only signed packages (Fedora 45 sets `_pkgverify_level` to `all`); Jean 1.0 rpm updates fail there too.

Keep the bridge job until most users have moved, then remove it, `scripts/tauri-bridge-latest-json.mjs`, and the Tauri secrets. Keep `scripts/windows/installer.nsh` longer: users who install the Go app by hand over Jean 1.0 also need it.

## CLI and Opinionated updates

Each Jean server updates its own tools. No app has to be connected, so this also works for headless servers.

- **CLIs and Agent Browser** (`internal/cliupdate/autoupdate.go`): 30 seconds after start and then each hour, when `auto_update_ai_backends` is on. Only installs that Jean manages are updated. CLIs on `PATH` and disabled backends are not. An install that fails while a session runs is tried again at the next check. Another failed release is not tried again until Jean restarts.
- **Opinionated tools** (`internal/opinionated/autoupdate.go`): 2 minutes after start and then each hour, for the tools in `opinionated_auto_update`. A missing preference enables the six current tools. An empty list disables all of them. Background updates refresh registered plugins and existing skill copies. Use the manual installer to add skills or install a pack for another backend.

### Updates that the user starts

`checkServersRegularly` (`src/lib/server-checks.ts`) runs each check for all connected servers: the local machine, online remote servers, or the server of a web access page. The settings of that server decide, not the settings of the app, and the update runs on that server.

- **CLIs** (`src/hooks/useCliVersionCheck.ts`): the server command `list_cli_updates` returns the newer releases of Jean-managed and `PATH` CLIs, without disabled backends. The updates indicator lists them for each server.
- **Agent Browser** (`src/hooks/useAgentBrowserUpdateCheck.ts`): a toast for an install on `PATH`, or for any install with auto-update off.
- **pstack and Caveman** with auto-update off (`src/hooks/useSkillPackUpdateCheck.ts`): a toast.

Agent Browser reports `managedInstall` with its update status. On Unix, Jean records its RTK installs because other installers can use the same directory. Older Unix RTK installs need one manual install through Jean before automatic updates can start.

### Update notices

`internal/updatenotice` stores the last 50 results in `update-notices.json` in the app data folder and emits `opinionated:auto-updated`. The event keeps its old name because released apps listen for it.

`src/hooks/useUpdateNotices.ts` keeps the last notice id of each server in `localStorage`. It calls `list_update_notices {since}` when a server comes online and when the event arrives. Thus an update that ran while the app was closed, or suspended by iOS, shows at the next connect. A client without a stored id gets only the latest id, not the old notices. A server without this command sends the event without an id, and the app shows that event directly.
