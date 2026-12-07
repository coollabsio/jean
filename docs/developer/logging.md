# Logging

## Go backend

The Go code uses the standard library `log` package:

```go
import "log"

log.Printf("Failed to remove worktree after merge: %v", err)
```

- `log` writes to stderr. The desktop app also writes it to `Jean.log` (see below). There are no log levels.
- Log a failure that the code continues past (best-effort cleanup, a fallback). Return an error when the caller must know.
- `core.Dispatch` (`internal/core/dispatch.go`) logs `unported command: <name>` for each command name that is not in the registry.
- Do not log secrets, tokens, or prompt contents. The desktop log is a file on disk that users attach to bug reports. Do not log raw config text either (an MCP config can hold server tokens).

### Where Go logs go

| How Jean runs                                          | Where the log goes                                      |
| ------------------------------------------------------ | ------------------------------------------------------- |
| `bun run mygo:dev`                                     | `Jean.log`, and the terminal with the prefix `app │`    |
| Installed desktop app                                  | `Jean.log` ("Open log directory" in Settings → General) |
| `bun run go:server`, `jean --headless`                 | stderr only: the terminal                               |
| `jean-server.service` (`bun run install:local:server`) | stderr only: `journalctl -u jean-server.service`        |

The desktop app (`cmd/jean/main.go`) calls `logging.ToFile(rt.LogDir)` (`internal/logging`). `Runtime.LogDir` (`internal/core/runtime.go`) follows Tauri's `app_log_dir`, with `core.DataDirName` as the identifier, so a side-by-side build keeps its own log:

- macOS: `~/Library/Logs/<DataDirName>/`
- Linux: `$XDG_DATA_HOME` or `~/.local/share`, then `<DataDirName>/logs/`
- Windows: `%LOCALAPPDATA%\<DataDirName>\logs\`
- With `JEAN_DATA_DIR` set: `$JEAN_DATA_DIR/logs/`

`Jean.log` rotates before it passes 5 MB to `Jean.1.log`, then `Jean.2.log`. Older files are deleted. The desktop command `open_log_directory` (`internal/desktop/commands.go`) opens `Runtime.LogDir`.

## TypeScript frontend

```typescript
import { logger } from '@/lib/logger'

logger.info('User action completed')
logger.debug('Debug data', { userId: 123, action: 'click' })
logger.warn('Performance warning')
logger.error('Request failed', { error: response.error })
```

- The logger is in `src/lib/logger.ts`.
- `debug`, `info`, and `warn` are no-ops. Only `error` writes, to the browser console (`console.error`).
- `logger.tag('name')` returns a logger that adds `[name]` to each line.
- Frontend logs stay in the browser. They are not sent to the backend.

To see frontend logs, open the developer tools of the web view (`bun run mygo:dev` keeps the web inspector) or of the browser (web access).

## Best practices

1. Include context: the IDs and the error value.
2. Keep messages short and specific.
3. Never log passwords, tokens, or API keys.
