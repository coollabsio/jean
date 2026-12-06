# HTTP server for Jean web mode

## Status

Done. Jean has Web Access in the Go app. This file keeps the task as a record.

## Goal

Run the Jean frontend in a browser from an HTTP server, with the same UI as the desktop app.

## What Jean has

- The HTTP and WebSocket server is in `internal/server`. It serves `/api/init`, `/api/auth`, `/ws`, and the frontend embedded in the binary (`webdist.go`; `JEAN_DIST_DIR` overrides it in development).
- Real-time updates use WebSocket (`/ws`), not HTTP polling as this task first planned.
- The frontend picks its transport in `src/lib/transport.ts`.
- The desktop app starts and stops the server with the `start_http_server` and `stop_http_server` commands (`internal/desktop/httpserver.go`). `get_http_server_status` is in `internal/server/commands.go`.
- Settings has a **Web Access** section for port, bind address, token, and auto-start.
- The headless server (`cmd/jean-server`) runs the same server without a window. See `docs/headless-server.md`.
