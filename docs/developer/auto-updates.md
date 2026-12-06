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

`mygo.json` has no `updates` section now. Until it has one, every build reports that no update is available.

See `updates.md` in the MyGo docs (`$(go env GOMODCACHE)/github.com/egoist/mygo@v0.11.1/docs/`) for key generation (`mygo keygen`), publishing, delta updates, and where an app can update itself. See [releases.md](./releases.md) for the release process.

## Web access and headless hosts

`internal/serverupdate` registers `check_server_update` and `apply_server_update` for web access clients. `src/hooks/useServerUpdateCheck.ts` calls them.

- **Headless server** (`jean --headless`, `jean-server`): reads `server-latest.json` from the latest GitHub release, downloads the archive for its platform, checks the SHA-256, replaces the binary, and restarts through systemd or re-exec. It does not update in a container.
- **Desktop host:** reads the desktop `latest.json` from the latest GitHub release. `apply_server_update` emits `host:install-desktop-update`, and the native shell runs its own updater (`runNativeDesktopUpdateInstall` in `src/App.tsx`).

## Background CLI upgrades

Managed CLI installs and updates can be minimized after the process starts. `CliReinstallModal` keeps its setup hook mounted, and terminal-based updates keep the PTY and exit listener mounted while only the dialog portal is removed. The shared `minimizedCliUpdate` value in `ui-store` drives a compact titlebar indicator. Selecting the indicator restores the dialog. A completed minimized operation clears the state and reports success or failure with a toast.

Login commands stay modal because they can require user input. Only terminal actions marked as `update` or `install` show the minimize control.

## Troubleshooting

- **No update found:** make sure `mygo.json` has an `updates` section, that the build was signed (`MYGO_UPDATER_PRIVATE_KEY` was set), and that the release is published (not a draft).
- **`updater_check` always returns `null` in development:** expected. Development builds cannot update.
- **Install fails:** the app must be able to write where it is installed. Package-manager installs (for example the Debian package) are updated by the package manager.
