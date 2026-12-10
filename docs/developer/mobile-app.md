# Phone app

`mobile/` is a separate MyGo project: Jean's app for iPhone and iPad (prototype). It shows the same page as the desktop app, with all machines on it (projects, sessions and the Inbox from every machine). Phones cannot run `git` or the agent CLIs, so the app has no local machine. Every machine is a remote Jean server (`jean --headless` or `jean-server`).

## How it works

1. The app bundles Jean's frontend (`frontendDist: "../dist"` in `mobile/mygo.json`). The page is the app's own page, so `window.mygo` is real and `isNativeApp()` is true. The page uses the desktop app's multi-server code: one WebSocket per saved machine (`src/lib/server-connections.ts`).
2. The page's local commands go to a phone core (`mobile/main.go`): Jean's command registry with only the preferences module (preferences, UI state, client id) and the pairing commands (`mobile/pairing.go`). Other local commands answer "Unknown command", and the app logs them.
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
bun run mobile:ios:dev    # needs a Mac with Xcode and a booted iOS 26+ simulator (older runtimes lack libswiftWebKit)
bun run mobile:ios:build  # a signed .ipa; set ios.team in mobile/mygo.json
go test ./mobile/         # pairing link handoff
```

Both build the frontend first (`dev` runs `bun run build`: `mobile/mygo.json` has no `devUrl`, so `mygo dev` embeds `dist/` as it is; restart it after frontend changes. `build` runs `buildCommand`). The bundled frontend has the app's version: a server with a different version shows the "Jean version mismatch" toast, as on the desktop.

### TestFlight

`ios.distribution` is `app-store`, which is also TestFlight's (`mygo dev` still signs with a development profile). Before an upload:

1. Set `ios.team` and an `identifier` that your Apple team owns. Install an "Apple Distribution" certificate and an "App Store" provisioning profile for it on the Mac.
2. Make `ios.buildNumber` larger than the last uploaded build of this `version`.
3. Run `go tool mygo build -platform ios mobile`, then `go tool mygo publish -platform ios mobile` with `MYGO_ASC_KEY_ID`, `MYGO_ASC_ISSUER_ID` and `MYGO_ASC_KEY` (path of the App Store Connect API key `.p8`).

`mobile/icon.png` is `resources/icon.png` with its transparent corners filled black: App Store Connect refuses icons with transparency, and iOS rounds the corners itself. Make it again when the Jean icon changes.

`ITSAppUsesNonExemptEncryption: false` answers the export compliance question: the app uses only standard TLS.

`mobile/mygo.json` sets `NSAllowsArbitraryLoadsInWebContent` and `NSAllowsLocalNetworking`, so the page can reach `http://` servers (LAN, Tailscale). App Store review asks why: prefer `https://` servers for a release.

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

- Local commands with no server id fail on the phone ("Unknown command" in the log): CLI install and version checks, `get_app_data_dir`, `list_ssh_tunnel_status`, polling (`set_*_for_polling`, `set_app_focus_state`), `list_pending_wakeups`, plugin checks. The page works without them. Gate a call with `hasLocalMachine()` when its failure shows in the UI.
- SSH remotes are not supported: their tunnel runs in the local core. The add form shows only the URL mode.
- Android: the server's CORS list allows `mygo://localhost` (iOS) but not `https://mygo.localhost` (Android).
- Tokens are in the page's `localStorage`, as on the desktop. `mygo.Secrets` (Keychain) would be safer.
- No clipboard, notification or opener commands in the phone core yet. No push notifications (MyGo `plugins/push` and a server-side sender are needed).
- Not built or run on iOS yet: that needs a Mac with Xcode.
