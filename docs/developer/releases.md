# Release System

A Jean release has two parts:

- **Desktop app:** built and packaged by MyGo (`mygo build`).
- **Headless server:** the `jean-server` binary (`cmd/jean-server`) for web access hosts.

The GitHub Actions workflows `.github/workflows/release.yml` (desktop) and `.github/workflows/server-release.yml` (server) build the release artifacts. Read those files for the current jobs and triggers.

## Version files

These files carry the release version. `scripts/release-versions.mjs` lists them, and all version scripts read that list:

| File                  | Field                                                                  |
| --------------------- | ---------------------------------------------------------------------- |
| `package.json`        | `"version"`                                                            |
| `mygo.json`           | `"version"` (MyGo links it into the app; `app_get_version` returns it) |
| `internal/app/app.go` | `var Version`                                                          |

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
3. The release workflows build the artifacts and upload them to the release.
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

## Troubleshooting

- **Workflow does not start:** make sure the tag starts with `v` (for example `v1.0.0`) and the release is published.
- **Build fails:** run `bun run check:all` and `bun run mygo:build` on your machine.
- **Version mismatch:** run `bun run release:assert-version vX.Y.Z` to see which file is wrong.

## Version strategy

Jean uses semantic versioning (`v1.0.0`):

- **Major** (1.x.x): breaking changes
- **Minor** (x.1.x): new features, backwards compatible
- **Patch** (x.x.1): bug fixes, backwards compatible
