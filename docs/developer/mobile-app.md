# Phone app

`mobile/` is a separate MyGo project: Jean's app for iPhone, iPad and Android (prototype). It shows the same page as the desktop app, with all machines on it (projects, sessions and the Inbox from every machine). Phones cannot run `git` or the agent CLIs, so the app has no local machine. Every machine is a remote Jean server (`jean --headless` or `jean-server`).

## How it works

1. The app bundles Jean's frontend (`frontendDist: "../dist"` in `mobile/mygo.json`). The page is the app's own page, so `window.mygo` is real and `isNativeApp()` is true. The page uses the desktop app's multi-server code: one WebSocket per saved machine (`src/lib/server-connections.ts`).
2. The page's local commands go to a phone core (`mobile/main.go`): Jean's command registry with only the preferences module (preferences, UI state, client id), the pairing commands (`mobile/pairing.go`), notifications (`mobile/notify.go`), push registration (`mobile/push.go`), and the shell commands in `mobile/shell.go`: `opener_open_url`, `write_clipboard_text`, `read_clipboard_text`, `clipboard_write_image`, `read_clipboard_image`, `app_get_version`, `set_mobile_theme` (the theme background for the native web view, which iOS 26 shows behind the status bar, and the status bar icon style; called by `ThemeProvider` through `src/lib/mobile-theme.ts`) (URL and PNG checks shared with the desktop in `internal/platform/external.go`). Other local commands answer "Unknown command", and the app logs them.
3. The machines are the frontend's remote connections (Machines dialog, `RemoteConnectionsDialog.tsx`). They are kept in the page's `localStorage`, as on the desktop.
4. The app adds `JeanMobile/<version>` to the user agent. `hasLocalMachine()` (`src/lib/mobile-shell.ts`) is false when it sees it.

## The two gates

- `hasLocalMachine()`: false in the phone app. Use it to leave "Local" out (machines list, server snapshots, projects, session sources, local dashboard) and to skip jobs that check or clean up the local machine (CLI checks and onboarding, `kill_all_terminals`, recovery, update checks).
- `isDesktopWindow()` (`src/lib/environment.ts`): `isNativeApp()` without the phone app. Use it for desktop window chrome (title bar controls, zoom, quit confirmation, rounded window).

Do not use `isNativeApp()` alone for a feature that needs the local machine or a desktop window.

With no machines saved, the start page asks the user to add one ("Add a machine").

## Pairing with a QR code

Jean's Settings › Web Access › "Pair a phone" shows a QR code of a pairing link, `jean://pair?url=<server>&token=<token>[&name=<name>]` (`buildPairingLink` in `src/lib/pairing-link.ts`, `PairPhoneField.tsx`). The user sets the address the phone reaches (LAN, Tailscale, `tailscale serve`). The code holds the token, so it stays hidden until "Show QR code".

The page reads the link with `parsePairingLink` (`src/lib/pairing-link.ts`). The Go side only checks the `jean://pair?` prefix and passes the link on. The link comes in three ways:

- **Scan QR code** in the Machines dialog's add form (phone app only). `scan_mobile_pair_code` shows a native camera screen over the page (MyGo `plugins/camera`) and returns the first pairing link it sees, or an empty string when the user closes the camera. It works on iOS and Android only.
- **A deep link**, for example from the iPhone Camera app. It reaches `App.OnOpenURL` (`urlSchemes: ["jean"]`), also when it starts the app. The app keeps the link and emits `mobile:pair-link`. `MobilePairing.tsx` takes it (`take_mobile_pair_link`) on mount and on the event, and opens the Machines dialog filled in.
- **Pasting the link** in the dialog's URL field fills the URL, token and name.

The link only fills the form. The user taps "Save & Connect". A code from someone else must not connect the app by itself.

## Commands

```sh
bun run mobile:ios:dev        # needs a Mac with Xcode and a booted iOS 26+ simulator (older runtimes lack libswiftWebKit)
bun run mobile:ios:build      # a signed .ipa; set ios.team in mobile/mygo.json
bun run mobile:android:dev    # the emulator or device that adb reaches
bun run mobile:android:build  # mobile/build/android/*.apk and *.aab
go test ./mobile/             # pairing link handoff, push device cache
```

Both build the frontend first (`dev` runs `bun run build`: `mobile/mygo.json` has no `devUrl`, so `mygo dev` embeds `dist/` as it is; restart it after frontend changes. `build` runs `buildCommand`). The bundled frontend has the app's version (`package.json`, not `mobile/mygo.json`). Each time the app connects to a server with a different version, it shows a "Jean version mismatch: <server>" toast, one for each server (`negotiate` in `src/lib/server-connections.ts`). The desktop app shows it only when you add a server.

### TestFlight

`ios.distribution` is `app-store`, which is also TestFlight's (`mygo dev` still signs with a development profile).

`.github/workflows/testflight.yml` releases to TestFlight on a GitHub macOS runner, as Orbit does. It runs on "Run workflow", on pushes to `main` that change the phone app, the bundled frontend, or the Go packages it imports, and when a GitHub release is published (the same `release: published` event as `release.yml`). It sets `ios.buildNumber` to `<run number>.<attempt>`, runs `mygo build` and `mygo publish`, then `.github/scripts/testflight-distribute.ts` waits until App Store Connect reports the build as `VALID`. The script looks up TestFlight groups by name and adds every build to the internal group "coolLabs Team". Only a published release also adds the build to the external group "Public" and submits it for Beta App Review. A push to `main` stays in "coolLabs Team" only, including the version-bump commit that lands before the release is published. A manual run leaves `external` off unless someone turns it on. If the build is already submitted or approved, or Apple returns a conflict because another build of that version is in review or Test Information is incomplete, the script logs a warning and the internal distribution still succeeds. Later builds of an approved marketing version are auto-approved. The secrets are listed at the top of the workflow.

One-time setup in App Store Connect: make the app for `io.coollabs.jean` (its Apple ID is `ASC_APP_ID`), the two TestFlight groups, and TestFlight › Test Information.

To upload from a Mac instead: install an "Apple Distribution" certificate and an "App Store" provisioning profile of `ios.team` for the identifier, make `ios.buildNumber` larger than the last uploaded build of this `version`, and run `go tool mygo build -platform ios mobile`, then `go tool mygo publish -platform ios mobile` with `MYGO_ASC_KEY_ID`, `MYGO_ASC_ISSUER_ID` and `MYGO_ASC_KEY` (path of the App Store Connect API key `.p8`).

`ios.minimumSystemVersion` is `26.0`: MyGo's host imports WebKit in Swift, and a build with the iOS 26 SDK needs `libswiftWebKit`, which iOS 18 does not have (the app stops at launch).

`mobile/icon.png` is `resources/icon.png` with its transparent corners filled with the icon background (the iOS dark icon gradient, `#1f1f1f` top to `#0f0f0f` bottom, because MyGo 0.11.1 cannot give iOS a transparent dark icon): App Store Connect refuses icons with transparency, and iOS rounds the corners itself. Make it again when the Jean icon changes. After the upgrade to MyGo 1.0, set `ios.darkIcon` in `mobile/mygo.json` to a transparent PNG, so iOS draws its own background in dark mode.

`ITSAppUsesNonExemptEncryption: false` answers the export compliance question: the app uses only standard TLS.

`mobile/mygo.json` sets `NSAllowsArbitraryLoadsInWebContent` and `NSAllowsLocalNetworking`, so the page can reach `http://` servers (LAN, Tailscale). App Store review asks why: prefer `https://` servers for a release.

## Android

Android builds on any system. It needs the Android SDK (platform 36), the NDK, `adb` and JDK 17 or later; `go tool mygo doctor` checks them. MyGo finds the SDK in `ANDROID_HOME` or its usual place, the newest NDK in it, and the JDK in `JAVA_HOME`. Without Android Studio:

```sh
# cmdline-tools from https://developer.android.com/studio#command-line-tools-only, in $ANDROID_HOME/cmdline-tools/latest
sdkmanager "platform-tools" "platforms;android-36" "build-tools;36.1.0" "ndk;28.2.13676358" \
  "emulator" "system-images;android-36;google_apis;x86_64"
avdmanager create avd -n jean_pixel -k "system-images;android-36;google_apis;x86_64" -d pixel_7
emulator -avd jean_pixel -no-window -gpu swiftshader_indirect &   # needs /dev/kvm
```

On the emulator, `10.0.2.2` is the host's `127.0.0.1`: pair with `http://10.0.2.2:<port>`. Test with a server that has a token: a `--no-token` server refuses WebSockets from other origins, so the app (and the desktop app) cannot connect to it. To inspect the page, build with `-debug` (`go tool mygo build -platform android/amd64 -skip-build-command -debug mobile`), then `adb forward tcp:9333 localabstract:webview_devtools_remote_$(adb shell pidof io.coollabs.jean)` and use the Chrome DevTools protocol on port 9333.

Android's web view serves the page at `https://mygo.localhost` (not `mygo://localhost`):

- The server's CORS list allows that origin (`nativeClientOrigins`, `internal/server/server.go`).
- Android blocks `http://` from an `https://` page (mixed content) and all cleartext traffic. Jean servers on a LAN or Tailscale are often `http://`. `mobile/androidweb` is a MyGo native module in Kotlin: its library manifest sets `usesCleartextTraffic` (Gradle merges it into the app's manifest), and `WebPolicy.AllowHTTP` sets the window's web view to allow mixed content. `mobile/main.go` calls it after it opens the window; other systems lack the module. This is the Android form of iOS's `NSAllowsArbitraryLoadsInWebContent`.

Local builds are signed with the debug key. Google Play refuses it, and an installed app refuses an update with another key.

### Release APK

The `publish-android` job of `.github/workflows/release.yml` adds `jean-android-<version>-arm64.apk` to each GitHub release. It sets `mobile/mygo.json`'s `version` to the release version (so the app and servers of the release match, and `versionCode` grows), and `android.keystore` and `android.keyAlias` from the secrets. It refuses an APK signed with the debug key. On `coollabsio/jean` it fails without the secrets; on forks it is skipped.

Make the upload key once, and keep a backup: a lost key means users must uninstall the app to get updates.

```sh
keytool -genkeypair -keystore jean-upload.jks -alias upload -keyalg RSA -keysize 4096 -validity 10000
gh secret set ANDROID_KEYSTORE_BASE64 < <(base64 -w0 jean-upload.jks)
gh secret set ANDROID_KEY_ALIAS --body upload
gh secret set ANDROID_KEYSTORE_PASSWORD   # prompts
gh secret set ANDROID_KEY_PASSWORD        # prompts; the store password, unless you gave the key its own
```

For Google Play later, upload this key in Play App Signing, so the APK and Play's builds have the same signature. `go tool mygo publish -platform android mobile` uploads the `.aab` with `MYGO_PLAY_SERVICE_ACCOUNT`, after the first upload in Play Console.

## Push notifications

The app gets "Session finished", "Needs your input" and "Session failed" also while iOS suspends it or it is closed. Only pushes signed with the coollabs APNs key reach the store app, and every Jean server is self-hosted, so a relay that coollabs hosts (`https://api.jean.build`) holds the key. The servers never see the APNs token.

1. The page calls the phone core's `get_push_device` (`mobile/push.go`). It asks for permission and gets the APNs token (MyGo `plugins/push`, enabled by importing it), and posts `{token, environment}` to the relay's `/push/v1/devices` (`sandbox` when `mygo.IsDev()`, else `production`). The relay answers with a sealed `device` blob. The core keeps `{token, environment, device}` in `<DataDir>/push-device.json` (0600) and asks the relay again only when the token or environment changes.
2. The page (`src/lib/push-registration.ts`, started by `usePushRegistration` in `App.tsx`, phone app only) sends the blob to every online machine with `register_push_device {installationId, device, label, serverRef, hideContent, mutedKinds, awayMinutes}`. `installationId` is the app's client id (`getClientId()`). `serverRef` is the page's `ServerId` for that machine. `hideContent` is Settings › Notifications › Hide session names (`push_hide_session_names`, a client preference, off by default). `mutedKinds` comes from the switches for each type under it (Needs your input, Plan ready for review, Session finished, Session failed; `push_muted_kinds`, a client preference, all on by default). `awayMinutes` is Settings › Notifications › Send pushes (`push_away_minutes`: Always, or away from a computer for 1 (default), 5 or 15 minutes; see [push-notifications.md](push-notifications.md) › Desktop activity). A change of any of them registers again. When Settings › Notifications is off (`desktop_notifications_enabled`, a client preference), it sends `unregister_push_device` instead. It runs again when a machine comes online, when the preference changes, and when the core emits `mobile:push-device-changed` (iOS gave a new token: `watchPushToken` in `mobile/push.go`, wired in `mobile/main.go`, deletes the cache).
3. While the page is visible, it sends `set_push_presence {installationId, active: true}` to each online machine now and every 30 s, and `active: false` when it is hidden. A machine does not push to a device that is active: the page notifies by itself then (`send_native_notification`).
4. The machine sends a push through the relay (`/push/v1/push`).
5. A tap on the push: the phone core (`watchPushOpened` in `mobile/push.go`) keeps `{serverRef, sessionId, worktreeId}` and emits `mobile:push-opened`. The page (`src/lib/push-open.ts`) takes it with `take_push_open`, also once at start for the tap that launched the app. It waits up to 20 s for that machine to be online, gets the worktree (`get_worktree`), and opens the session with `openSessionInWorktree`. If the session is gone, it opens only the worktree. A push without `serverRef` (older machine) only opens the app.

Machines older than the push commands answer "Unknown command"; the page only logs it. Relay: [push-relay.md](push-relay.md). Server side: [push-notifications.md](push-notifications.md).

**iOS capability.** The push plugin adds `aps-environment: development` to the entitlements, but a device build is signed with the entitlements of its provisioning profile. The App ID `io.coollabs.jean` needs the Push Notifications capability turned on in the Apple Developer account, and the App Store (and development) provisioning profiles must be made again after that. This needs a person with access to the Apple account. Without it, `get_push_device` fails and the app has only the local notifications.

## End-to-end test on Linux

The same Go code runs on desktops, so the flows can be tested without a Mac. `mobile/automation_e2e.go` adds MyGo's automation plugin with the `e2e` tag:

```sh
bun run build
GOFLAGS=-tags=e2e go tool mygo build -platform linux/amd64 -skip-installer -skip-build-command -debug -o /tmp/jm mobile
MYGO_AUTOMATION=/tmp/jm.sock xvfb-run -a /tmp/jm/linux-amd64/jean-mobile ['jean://pair?url=…&token=…'] &
go run github.com/egoist/mygo/plugins/automation/cmd/mygo-automation open --socket /tmp/jm.sock
# then: mygo-automation eval '<script>' / screenshot <file.png>
```

A `jean://` argument tests the deep link at start. The page is a web page for the automation plugin: use `eval`, not `snapshot`.

## Known limits

- A command with no server-scoped id goes to the phone core, which answers "Unknown command". For each call, do one of these: send a scoped id (`worktreeId`, `projectId`, `sessionId`), use `invokeForServer` / `invokeForOptionalServer` with the owner server (for example the git init modal, Sentry token test, server-wide skill lists, `list_pending_wakeups` for each server that comes online), or skip the call when `!hasLocalMachine()` (update checks, cleanup, `get_app_data_dir`, `get_active_terminals`, emergency data, `set_app_focus_state`, clearing `set_active_worktree_for_polling`, the local entry of `connectedServerIds()`). `triggerImmediateGitPoll` / `triggerImmediateRemotePoll` take the worktree id; with no id, the phone app skips them. Still unrouted and harmless: CLI install and version checks, `list_ssh_tunnel_status`.
- iOS suspends the app soon after it goes to the background, and its sockets die. The app cannot keep them open. When the app comes back, each machine's `WsTransport` reconnects by itself: the wake checks a socket that still reports OPEN (`checkConnectionAfterWake`: a reply, or a drop after 1.5 s when HTTP answers and the socket stays silent), the wake aborts a sign-in probe that hangs on the old network path, and a socket that was up for a while retries at once. A reconnect after a socket that was open skips the HTTP sign-in probe (`probeAuthFirst`) and has a 5 s connect timeout; an attempt that fails to open probes again, so a refused token still shows as an auth error. A socket that the transport finds dead is dropped at once (`dropSocket`): iOS can keep it CLOSING for minutes without a `close` event, and the reconnect and resync must not wait for that event. Meanwhile the page keeps the last data, and after 0.4 s a small `ReconnectingPill` shows at the top (iOS app and mobile web). When the socket is open again, the transport holds that server's live events while `resyncAfterReconnect(queryClient, serverId)` loads the run states and the tails of the open, running, and queued sessions (the same resync as Web Access). The server snapshot shows `syncing` meanwhile, and the pill says "Syncing with <machine>…". The full `ServerOfflineView` shows only for a first connect, an auth error, or an incompatible server. Actions that change data (Send, plan approvals, commit) call `blockWhileOffline` (`src/lib/server-reachability.ts`) first, because they would act on old data.
- SSH remotes are not supported: their tunnel runs in the local core. The add form shows only the URL mode.
- Tokens are in the page's `localStorage`, as on the desktop. `mygo.Secrets` (Keychain) would be safer.
- The phone core shows local notifications (`send_native_notification`, `mobile/notify.go`) when a session finishes or waits for input while the app is open. iOS asks for permission the first time. `opener_open_url` opens links in Safari or the app for the link, and the clipboard commands read and write text and PNG images (`mobile/shell.go`).
- `isLocalBackend()` is true in the phone app (the active connection is the phone core), so it does not mean "this device can open apps". `canOpenNativeApps()` and `canOpenInFinder()` also check `hasLocalMachine()`. Gate local-only features (native file pickers, the Browser tab, SSH install, terminal file links, the desktop updater) with `hasLocalMachine()` too.
- Not built or run on iOS yet: that needs a Mac with Xcode. Android is built and run on an emulator only, not on a phone or in Google Play yet.
