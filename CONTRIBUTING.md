# Contributing to Jean

## Prerequisites

- [Go](https://go.dev/dl/), the version in `go.mod`
- [Bun](https://bun.sh)
- [Node.js](https://nodejs.org/) LTS (v20+), for some scripts and tests

Jean runs on [MyGo](https://mygo.run). MyGo is pure Go and needs no cgo, so you do
not need a C compiler or system development packages to build Jean.

The desktop app uses the system webview at run time:

- **Linux** needs GTK 3 and WebKitGTK 4.1.
  - Debian and Ubuntu: `sudo apt install libwebkit2gtk-4.1-0`
  - Arch Linux: `sudo pacman -S webkit2gtk-4.1`
- **Windows 10** needs the [WebView2 Runtime](https://developer.microsoft.com/microsoft-edge/webview2/). Windows 11 includes it.
- **macOS** needs nothing more.

The headless server (`cmd/jean-server`) needs no webview.

## Quick start

```bash
git clone https://github.com/coollabsio/jean.git
cd jean
bun install
bun run mygo:dev
```

`bun run mygo:dev` starts the Vite dev server and opens the desktop app.

To run the headless server instead, build the frontend first. The server serves
`dist/` from the current directory.

```bash
bun run build
bun run go:server -- --host 127.0.0.1 --port 3456
```

## Project structure

```
jean/
├── cmd/
│   ├── jean/               # Desktop app (also `jean --headless`)
│   └── jean-server/        # Headless server
├── internal/               # Go backend
│   ├── app/                # Startup and CLI flags
│   ├── core/               # Command dispatch and runtime directories
│   ├── server/             # HTTP and WebSocket server (Web Access)
│   ├── chat/               # Chat orchestration and AI backends
│   ├── projects/           # Projects, worktrees, and git
│   ├── terminal/           # PTY terminals
│   └── preferences/        # Preferences and UI state
├── src/                    # React frontend
│   ├── components/         # UI components
│   ├── hooks/              # Custom React hooks
│   ├── services/           # TanStack Query hooks
│   ├── store/              # Zustand stores
│   └── types/              # TypeScript interfaces
├── docs/developer/         # Architecture documentation
├── mygo.json               # MyGo app configuration
└── package.json
```

Jean keeps its data in the `com.jean.desktop` app-data directory. Set `JEAN_DATA_DIR` to use a different directory.

## Development commands

| Command              | Description                                          |
| -------------------- | ---------------------------------------------------- |
| `bun run mygo:dev`   | Start the desktop app in development mode            |
| `bun run mygo:build` | Build the desktop app packages into `build/`         |
| `bun run go:server`  | Run the headless server (`go run ./cmd/jean-server`) |
| `bun run check:all`  | **Run all quality checks (must pass before PR)**     |
| `bun run go:test`    | Run `go vet ./...` and `go test ./...`               |
| `bun run typecheck`  | TypeScript type checking                             |
| `bun run lint`       | ESLint (zero warnings enforced)                      |
| `bun run lint:fix`   | Auto-fix lint issues                                 |
| `bun run format`     | Format code with Prettier                            |
| `bun run test`       | Run Vitest in watch mode                             |
| `bun run test:run`   | Run tests once                                       |

### Install a local build

- **macOS**: `bun run install:local` builds the universal app and installs it as `/Applications/Jean.app`. It replaces the installed Jean and uses its data. `bun run install:local -- --arch` builds only for your Mac's CPU, which is faster, but that app cannot update itself: releases publish only the universal update.
- **Linux server**: `bun run install:local:server` builds the server, replaces `/usr/local/bin/jean-server`, and restarts the `jean-server.service` systemd unit. `bun run install:local:dev` does the same for `/usr/local/bin/jean-server-dev` and `jean-dev.service`.

## Code Style

### TypeScript/React

- **Strict mode** enabled
- **ESLint** with zero warnings tolerance
- **Prettier** formatting:
  - No semicolons
  - Single quotes
  - 2-space indentation
  - Trailing commas (ES5)

### Go

- **gofmt** for formatting
- **go vet** with no findings

## Key Patterns

Before contributing, familiarize yourself with these patterns (see `docs/developer/` for details):

### State Management

```
useState (component) → Zustand (global UI) → TanStack Query (persistent data)
```

### Callback Pattern (Important!)

Use `getState()` in callbacks to avoid render cascades:

```typescript
// Good - stable callback
const handleAction = useCallback(() => {
  const { data, setData } = useStore.getState()
  setData(newData)
}, [])

// Bad - re-creates on every state change
const { data, setData } = useStore()
const handleAction = useCallback(() => setData(newData), [data, setData])
```

### Backend Communication

The frontend calls Go commands through `src/lib/native-bridge.ts`. TanStack Query hooks in `src/services/` wrap these calls.

## Testing

- **Frontend**: Vitest + React Testing Library
- **Backend**: `go test ./...`
- **Run before PR**: `bun run check:all`

## Linux remote development (RDP and xrdp)

In a VM or an RDP session, GPU acceleration is often not available. WebKitGTK
can then log EGL, Mesa, or ZINK warnings. To use software rendering, run:

```bash
LIBGL_ALWAYS_SOFTWARE=1 GDK_BACKEND=x11 bun run mygo:dev
```

## Submitting Changes

1. Fork the repository
2. Create a feature branch: `git checkout -b feature/my-feature`
3. Make your changes
4. Run `bun run check:all` - all checks must pass
5. Commit with clear messages
6. Push and open a Pull Request

## Documentation

- `docs/developer/architecture-guide.md` - High-level architecture
- `docs/developer/state-management.md` - State patterns
- `docs/developer/command-system.md` - Command architecture
- `docs/developer/testing.md` - Testing guidelines

## Questions?

Open an issue or reach out to [@heyandras](https://x.com/heyandras).
