# E2E testing setup for the local desktop app

## Overview

Set up E2E tests that run real UI workflows against a running Jean app.

## Option A: Playwright with mocked backend (done)

Jean already has this setup in `e2e/`:

- `e2e/playwright.config.ts` starts `bun run dev:e2e` and runs the specs in `e2e/tests/`.
- `e2e/stubs/` replaces native modules in the browser build.
- Run it with `bun run test:e2e`.

These tests run on every platform, but they do not run the Go backend.

## Option B: full E2E with the Go backend (to do)

Drive the built MyGo app, so the tests also run the Go backend. MyGo has an
automation plugin for this (`github.com/egoist/mygo/plugins/automation`). See
`docs/plugins/automation.md` in the MyGo module
(`$(go env GOMODCACHE)/github.com/egoist/mygo@<version>/docs/`).

1. Add a file to `cmd/jean` that imports the plugin under a build tag, so that release builds do not include it:

   ```go
   //go:build e2e

   package main

   import _ "github.com/egoist/mygo/plugins/automation"
   ```

2. Build and start the app with the automation socket:

   ```bash
   bun run build
   go build -tags e2e -o /tmp/jean-e2e ./cmd/jean
   MYGO_AUTOMATION=/tmp/jean-e2e.sock JEAN_DATA_DIR=/tmp/jean-e2e-data /tmp/jean-e2e
   ```

3. Write a test client that sends the plugin's JSON protocol over the socket, or use the `mygo-automation` command-line client.
4. Use a separate `JEAN_DATA_DIR` for each run, so tests do not change real data.

The plugin works on macOS, Linux, and Windows.

Alternative for the browser UI only: start `jean-server` and point Playwright at
the Web Access URL. This runs the Go backend without the desktop window.

## References

- [MyGo documentation](https://mygo.run)
- [Playwright](https://playwright.dev/)
