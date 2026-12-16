# Release System

A Jean release has two parts:

- **Desktop app:** built and packaged by MyGo (`mygo build`).
- **Headless server:** the `jean-server` binary (`cmd/jean-server`) for web access hosts.

The GitHub Actions workflows `.github/workflows/release.yml` (desktop) and `.github/workflows/server-release.yml` (server) build the release artifacts. Read those files for the current jobs and triggers.

## Version files

These files carry the release version. `scripts/release-versions.mjs` lists them, and all version scripts read that list:

| File                  | Field                                                                       |
| --------------------- | --------------------------------------------------------------------------- |
| `package.json`        | `"version"`                                                                 |
| `mygo.json`           | `"version"` (MyGo links it into the app; `app_get_version` returns it)      |
| `mobile/mygo.json`    | `"version"` (the iPhone app version in TestFlight; `testflight.yml` builds) |
| `internal/app/app.go` | `var Version`                                                               |

Scripts:

- `bun run version:bump`: change the version in all version files.
- `bun run release:assert-version vX.Y.Z`: fail when a version file does not match.
- `bun run release:prepare vX.Y.Z`: see below.

## Release process

1. Prepare the release:

   ```bash
   bun run release:prepare v1.0.0
   ```

   `scripts/prepare-release.js` does these steps:
   - Makes sure the git working tree is clean.
   - Runs `bun run check:all`.
   - Writes the new version to all version files.
   - Runs `go build ./cmd/jean ./cmd/jean-server`.
   - Asks if it must commit and push.

2. On GitHub, create the release with the tag `v1.0.0`, write the release notes, and publish it.
3. The release workflows build the artifacts and upload them to the release. Publishing the release also starts `.github/workflows/testflight.yml` for that tag. That iOS build is the one added to the external TestFlight group "Public" and submitted for Beta App Review. Pushes to `main`, including the version-bump commit, stay in the internal group "coolLabs Team".
4. Before you announce the release, make sure the release commit passed CI.

## Desktop build (MyGo)

`bun run mygo:build` runs `go tool mygo build` with `MYGO_LDFLAGS='-X github.com/coollabsio/jean/internal/jeanmcp.BuildMode=prod'`. MyGo reads `mygo.json` (name `Jean`, identifier `com.jean.desktop`, `main: ./cmd/jean`). It:

1. Runs `buildCommand` (`bun run build`), which builds the frontend into `dist/`.
2. Compiles `cmd/jean`. The root package `jean` (`webdist.go`) embeds `dist/`, and `internal/desktop` serves it in the window (`mygo.SetFrontend`) and through Web Access. `mygo.json` has no `frontendDist`, so MyGo does not embed a second copy. The build is pure Go (no cgo), so one machine can compile for all platforms.
3. Packages the app in `build/<os>-<arch>/`.
4. Signs what it can. With `MYGO_UPDATER_PRIVATE_KEY` set (the release workflow sets it from the organization secret), it also writes signed update archives, deltas, and per-platform manifests (`update-<os>-<arch>.json`). See [auto-updates.md](./auto-updates.md).

| Platform | Output in `build/<os>-<arch>/`                                                                                 |
| -------- | -------------------------------------------------------------------------------------------------------------- |
| macOS    | `Jean.app` and a `.dmg` (disk images are made on macOS only)                                                   |
| Windows  | `Jean.exe` and an NSIS installer                                                                               |
| Linux    | The executable, a `.desktop` entry, a `.tar.gz` with `install.sh`, and `.deb`, `.rpm`, and `PKGBUILD` packages |

Use `-platform` for other targets, for example `-platform darwin/universal,linux/amd64`. The Linux desktop app needs GTK 3 and WebKitGTK 4.1 at run time. The headless server needs neither.

See `distribution.md`, `updates.md`, and `cli.md` in the MyGo docs (`$(go env GOMODCACHE)/github.com/egoist/mygo@v0.11.1/docs/`) for signing, notarization, installers, and `mygo build -upload`.

## Update signing

Installed apps accept only updates signed with the private key that matches the public key in the `updates` section of `mygo.json`:

1. Run `go tool mygo keygen` once. It writes `mygo-update.key` (private) and `mygo-update.pub` (public).
2. Put the public key and the release location in `mygo.json` `updates`.
3. Keep the private key out of the repository. Give it to the build as the `MYGO_UPDATER_PRIVATE_KEY` secret.

`mygo.json` has no `updates` section now, so builds do not write update files. See [auto-updates.md](./auto-updates.md).

## Windows code signing

The release signs the Windows executables with Azure Artifact Signing, so that SmartScreen shows the publisher (issue #384).

- The Windows job of `release.yml` downloads jsign 7.6 (pinned by SHA-256) and sets `windows.signCommand` in `mygo.json` to `node scripts/windows/sign.mjs %1`. Local builds stay unsigned.
- `mygo build` runs that command for `Jean.exe`, the uninstaller, and the installer. It signs before it writes the update archives and manifests, so the update hashes cover the signed files.
- `server-release.yml` signs `jean-server-windows-*.exe` on Linux with the same script, before it makes the zip archives and their `.sha256` files.
- The step "Verify Windows signatures" (desktop only) stops the upload if an executable has no valid, timestamped signature from `AZURE_TRUSTED_SIGNING_PUBLISHER_NAME`.
- Secrets: `AZURE_TENANT_ID`, `AZURE_CLIENT_ID`, `AZURE_CLIENT_SECRET` (an Entra app with the "Artifact Signing Certificate Profile Signer" role on the profile), `AZURE_TRUSTED_SIGNING_ENDPOINT`, `AZURE_TRUSTED_SIGNING_ACCOUNT_NAME`, `AZURE_TRUSTED_SIGNING_CERTIFICATE_PROFILE_NAME`, and `AZURE_TRUSTED_SIGNING_PUBLISHER_NAME`. In `coollabsio/jean` a missing secret fails the release. Forks build unsigned files.
- The client secret expires (24 months at most). Make a new one in the Entra app and update `AZURE_CLIENT_SECRET` before then.
- SmartScreen reputation still grows over time: new releases can show a warning for some days, but with the publisher name.

## Troubleshooting

- **Workflow does not start:** make sure the tag starts with `v` (for example `v1.0.0`) and the release is published.
- **Build fails:** run `bun run check:all` and `bun run mygo:build` on your machine.
- **Version mismatch:** run `bun run release:assert-version vX.Y.Z` to see which file is wrong.

## Version strategy

Jean uses semantic versioning (`v1.0.0`):

- **Major** (1.x.x): breaking changes
- **Minor** (x.1.x): new features, backwards compatible
- **Patch** (x.x.1): bug fixes, backwards compatible
