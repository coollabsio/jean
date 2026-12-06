# Logging

## Go backend

The Go code uses the standard library `log` package:

```go
import "log"

log.Printf("Failed to remove worktree after merge: %v", err)
```

- `log` writes to stderr. There are no log levels and no log file.
- Log a failure that the code continues past (best-effort cleanup, a fallback). Return an error when the caller must know.
- `core.Dispatch` (`internal/core/dispatch.go`) logs `unported command: <name>` for each command name that is not in the registry.
- Do not log secrets, tokens, or prompt contents.

### Where Go logs go

| How Jean runs                                         | Where stderr goes                                            |
| ----------------------------------------------------- | ------------------------------------------------------------ |
| `bun run mygo:dev`                                    | The terminal, with the prefix `app │`                        |
| `bun run go:server`                                   | The terminal                                                 |
| `jean-go.service` (`bun run install:local:server:go`) | The systemd journal: `journalctl -u jean-go.service`         |
| Installed desktop app                                 | Nowhere visible. Start the binary from a terminal to see it. |

The desktop command `open_log_directory` (`internal/desktop/commands.go`) opens `<data dir>/logs` (`Runtime.LogDir` in `internal/core/runtime.go`). The Go code does not write files to that directory.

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
