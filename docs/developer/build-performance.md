# Build Performance (Local)

Jean is pure Go (no cgo) plus a Vite frontend. You need Go (the version in `go.mod`) and Bun. Go caches compiled packages in `GOCACHE` (`go env GOCACHE`), so a second build compiles only the packages that changed. There is no build profile or compiler cache to set up.

## Pick the smallest build that tests your change

| Goal                         | Command                                 | Notes                                                                               |
| ---------------------------- | --------------------------------------- | ----------------------------------------------------------------------------------- |
| Compile check                | `go build ./cmd/jean ./cmd/jean-server` | No frontend build, no packaging                                                     |
| Go tests                     | `bun run go:test`                       | `go vet ./... && go test ./...`. Use `go test ./internal/<pkg>/...` for one package |
| Backend with the web UI      | `bun run go:server`                     | Headless server (`go run ./cmd/jean-server`), no window                             |
| Desktop app with live reload | `bun run mygo:dev`                      | Runs the Vite dev server and rebuilds and restarts the app when Go code changes     |
| Release-like desktop app     | `bun run mygo:build`                    | Builds the frontend, compiles, and packages for this machine only                   |

`bun run mygo:dev` builds a development app named `Jean Dev` with the identifier `com.jean.desktop.dev`, so its MyGo state (single-instance lock, web view profile) stays apart from an installed Jean. Jean's own data directory is shared: it is `com.jean.desktop` (`internal/core/runtime.go`) unless you set `JEAN_DATA_DIR`. See `cli.md` in the MyGo docs (`$(go env GOMODCACHE)/github.com/egoist/mygo@v0.11.1/docs/`).

## Make `mygo build` faster

`bun run mygo:build` runs `go tool mygo build`. These flags skip packaging steps that a local test does not need. Pass them after `--`, for example `bun run mygo:build -- -skip-dmg`:

- `-skip-dmg`: do not make the macOS disk image. The `.app` is still in `build/darwin-<arch>/`.
- `-skip-notarize`: do not notarize.
- `-skip-installer`: do not make the Windows installer.
- `-skip-build-command`: do not run `bun run build`. Use it when `dist/` is already current.

`mygo build` builds for this machine by default. Do not pass `-platform darwin/universal` for a local test, because it compiles the app two times (arm64 and amd64).

## Install a local build

- macOS: `bun run install:local:go` builds the app and installs it as `/Applications/Jean Go.app`.
- Linux server: `bun run install:local:server:go` installs `/usr/local/bin/jean-server-go` and the `jean-go.service` unit.
