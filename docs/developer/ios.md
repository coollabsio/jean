# Run Jean on the iOS simulator

The iOS app is the same React UI as desktop, built as a Tauri v2 iOS shell. It does not run Jean core. It connects to a jean-server or a desktop Web Access host with the same saved-server list the desktop app uses.

You need a Mac with Xcode, the Rust iOS simulator target, and Bun. Xcode 27 requires iOS 15.0 as the minimum deployment target (`bundle.iOS.minimumSystemVersion` in `src-tauri/tauri.ios.conf.json`). Building the iOS shell on Xcode 27 also needs the vendored `swift-rs` patch in `src-tauri/patches/swift-rs` (upstream 1.0.7 still uses `--arch`, which compiles against the macOS SDK). Install the Rust `llvm-tools` component so the patch can globalize `@_cdecl` symbols.

## Run it

From the repository root:

```bash
rustup target add aarch64-apple-ios aarch64-apple-ios-sim
bun install
bunx tauri ios init --ci
bunx tauri ios dev --target aarch64-sim
```

`tauri ios dev` builds the frontend with `VITE_JEAN_MOBILE_REMOTE_ONLY=true` (see `src-tauri/tauri.ios.conf.json`) and opens the simulator. The first screen is the server list. Add a server URL and access token, then connect. Add more than one. Connect switches the open WebSocket to the server you pick and closes the previous one.

A release-style simulator build without signing:

```bash
bunx tauri ios build --target aarch64-sim --debug --no-sign --ci
```

CI uses `--debug` because the release profile enables fat LTO. `--no-sign` skips the Apple team. Device and App Store builds need a team id. Set `bundle.iOS.developmentTeam` in `src-tauri/tauri.ios.conf.json` or export `APPLE_DEVELOPMENT_TEAM`. The bundle id is `com.jean.desktop`.

`src-tauri/gen/apple` is created by `tauri ios init` on macOS. It is not in git. CI runs init when the Xcode project is missing.

## Remote-only shell

`isRemoteOnlyShell()` is true when `VITE_JEAN_MOBILE_REMOTE_ONLY=true`. On that build `isNativeApp()` is false, so the UI follows the Web Access phone layout and does not call `dispatch_core_command`. The phone header is in normal flow: its only top padding is `env(safe-area-inset-top)`, then a 44px row (sidebar, settings, server switcher, title, right panel). The main column is not padded by that inset again. The page uses `viewport-fit=cover`. On iOS the shell sets the web view scroll inset adjustment to never, so UIKit does not add a second safe area on top of the CSS inset. The main column keeps `env(safe-area-inset-bottom)` so content stays above the home indicator. Window drag regions and desktop window controls are not used. Saved servers live in the same `localStorage` records as desktop (`src/lib/remote-connections.ts`). The connection dialog is `RemoteConnectionsDialog`.

The simulator job builds with `VITE_JEAN_E2E=true`. That flag is not in `tauri.ios.conf.json`, so a normal `tauri ios build` does not read the tour. The CI app reads `e2eView` from `JEAN_IOS_REMOTES` and opens welcome, the sidebar, settings, the server list, a seeded project, a chat with two messages, and the right panel. `scripts/ios-seed-demo.mjs` adds the git project through the server's WebSocket API. Release builds leave the flag unset and ignore `e2eView`.

Only the active server has a socket. `startNativeServerConnections` registers that socket with `ServerConnectionManager` and calls `retargetLegacyTransport()` when the active id, URL, or token changes. That closes the old `WsTransport` and opens the new one.

Launchers can preconfigure servers with the environment variable `JEAN_IOS_REMOTES`. The iOS shell exposes it through the `mobile_bootstrap_remotes` command. The JSON looks like this.

```json
{
  "connections": [
    { "name": "One", "url": "http://127.0.0.1:18761", "token": "token-one" },
    { "name": "Two", "url": "http://127.0.0.1:18762", "token": "token-two" }
  ],
  "active": "One",
  "switchTo": "Two",
  "switchAfterSecs": 8
}
```

`switchTo` selects that saved server after the first socket opens and `switchAfterSecs` elapses. The simulator job uses it. `simctl` passes the variable as `SIMCTL_CHILD_JEAN_IOS_REMOTES`.

## What this build does not do

Push notifications and APNs, a local terminal, SSH tunnels, QR pairing, Keychain token storage, and App Store signing are out of scope. Tokens for direct URL servers stay in the web view's `localStorage`, same as the desktop URL profiles. Clipboard and notification plugins are not linked. The shell is Tauri plus the bootstrap command.

## Local HTTP

iOS blocks cleartext HTTP in WKWebView unless App Transport Security allows it. `src-tauri/Info.ios.plist` is merged into the app Info.plist and sets:

- `NSAllowsLocalNetworking` for localhost and LAN addresses
- `NSAllowsArbitraryLoads` and `NSAllowsArbitraryLoadsInWebContent` so a `http://` jean-server on the same machine or LAN loads in the web view

The simulator shares the Mac network stack, so `http://127.0.0.1` on the simulator reaches jean-server on the Mac. Tighten these keys before an App Store submission if you only want specific hosts.

## Check the desktop target

iOS code is behind `cfg(any(target_os = "ios", target_os = "android"))`. Desktop dependencies, including `jean-core`, stay on `cfg(not(any(target_os = "ios", target_os = "android")))`. A desktop `cargo check` in `src-tauri` should not see the iOS entry.
