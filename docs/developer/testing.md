# Testing

Testing patterns and utilities for the Go backend and the TypeScript frontend, with quality gates.

## Quick Start

### Running Tests

```bash
# Run all tests and checks
bun run check:all

# Individual test commands
bun run test        # TypeScript tests (watch mode)
bun run test:run    # TypeScript tests (single run)
bun run test:e2e    # E2E browser tests (Playwright)
bun run go:test     # Go tests: go vet ./... && go test ./...
```

### Writing a Simple Test

```typescript
// src/components/ui/Button.test.tsx
import { render, screen } from '@testing-library/react'
import { Button } from './Button'

test('renders button with text', () => {
  render(<Button>Click me</Button>)
  expect(screen.getByRole('button', { name: 'Click me' })).toBeInTheDocument()
})
```

## E2E Testing

### Architecture

E2E tests run **Playwright against a Vite dev server**, not the desktop app and not the Go backend. The backend is mocked in the browser:

1. Vite serves the React app on port **1421** using `e2e/vite.config.e2e.ts`
2. `window.__JEAN_E2E_MOCK__` flag is set via `page.addInitScript()`
3. `src/lib/transport.ts` detects the flag and routes `invoke()` / `listen()` to mock handlers instead of the MyGo bridge or the WebSocket

### File Structure

```
e2e/
├── fixtures/
│   ├── backend-mock.ts      # Playwright fixtures: mockPage, emitEvent, responseOverrides
│   ├── invoke-handlers.ts   # Static command→response map (all backend commands)
│   └── mock-data.ts         # Mock preferences, worktrees, projects, models
├── tests/
│   ├── app-loads.spec.ts
│   ├── chat-messaging.spec.ts
│   ├── ...
│   └── worktree-drag-reorder.spec.ts
├── playwright.config.ts
└── vite.config.e2e.ts
```

### Running Tests

```bash
bun run test:e2e              # Run all E2E tests
bun run test:e2e -- --ui      # Open Playwright UI mode
bun run test:e2e -- tests/chat-messaging.spec.ts  # Run specific file
```

The dev server starts automatically on port 1421. If you already have it running (`bun run dev:e2e`), Playwright reuses it (`reuseExistingServer: true` when not in CI).

### Seed Fixtures

`backend-mock.ts` can seed the `fuzzy-tiger` worktree with an opt-in fixture from `sessionFixtures` in `invoke-handlers.ts`. Open the page with a `fixture` query parameter:

- `/?fixture=delegation`: a lead session with one running and one finished sub-session (the finished one carries a reported `delegated_by.outcome`, shown in the lead's sub-session strip), plus one normal session. Also mocks `get_recent_worktrees` so Recent shows the rows.
- `/?fixture=delegation-finished`: the same, with both sub-sessions finished, so the lead can collapse.
- `/?fixture=delegation-worktree`: the `delegation` fixture plus a finished sub-session of the same lead in the second worktree.

Without the parameter the worktree starts empty, so specs that count sessions are not affected. See `e2e/tests/sub-sessions.spec.ts`.

### Writing a New Test

```typescript
// e2e/tests/my-feature.spec.ts
import { test, activateWorktree } from '../fixtures/backend-mock'
import { expect } from '@playwright/test'

test.describe('My Feature', () => {
  test('does something', async ({ mockPage }) => {
    // mockPage is a regular Playwright Page with mocks pre-injected
    await activateWorktree(mockPage, 'My Worktree')

    // Interact with the app
    await mockPage.getByRole('button', { name: 'Click me' }).click()
    await expect(mockPage.getByText('Result')).toBeVisible()
  })
})
```

### Mock Transport System

#### Static Handlers (`invoke-handlers.ts`)

Every backend command that the app calls needs an entry here, even if the response is `null`. This is the default response map:

```typescript
// e2e/fixtures/invoke-handlers.ts
export const defaultResponses: Record<string, unknown> = {
  load_preferences: null, // Overridden by mock-data.ts
  get_worktrees: [], // Overridden by mock-data.ts
  get_sessions: { sessions: [], active_session_id: null },
  rename_session: null,
  send_chat_message: null,
  // ... all other commands
}
```

When adding a new backend command to the app, add its default response here or tests will fail with an unhandled invoke error.

#### Dynamic Handlers (`backend-mock.ts`)

Some commands need stateful behavior (e.g., creating sessions updates the session list). These are defined as dynamic handlers inside `backend-mock.ts`'s `addInitScript`:

```typescript
// Inside addInitScript — runs in browser context
if (cmd === 'create_session') {
  const newSession = { id: `session-${Date.now()}`, name: 'New Session', ... }
  store.sessions.push(newSession)
  store.active_session_id = newSession.id
  return newSession
}
```

Current dynamic handlers: `get_sessions`, `create_session`, `rename_session`, `set_active_session`, `set_session_model`, `get_session`, `send_chat_message`.

#### Override Precedence

`responseOverrides` (per-test) > dynamic handlers > static handlers:

```typescript
test('with custom sessions', async ({ mockPage }) => {
  // This test's responseOverrides will be merged in the fixture
})

// Use the responseOverrides fixture to override specific commands:
test.use({
  responseOverrides: {
    get_sessions: { sessions: [customSession], active_session_id: 'custom-id' },
  },
})
```

### Event Simulation

Backend events (like chat streaming) are simulated via the `emitEvent` fixture:

```typescript
test('streaming response', async ({ mockPage, emitEvent }) => {
  const sessionId = 'session-1'

  // Simulate chat streaming lifecycle
  await emitEvent('chat:sending', {
    session_id: sessionId,
    worktree_id: 'wt-1',
  })
  await emitEvent('chat:chunk', { session_id: sessionId, content: 'Hello ' })
  await emitEvent('chat:chunk', { session_id: sessionId, content: 'world!' })

  // Check streaming content BEFORE chat:done (content is in Zustand streaming state)
  await expect(mockPage.getByText('Hello world!')).toBeVisible()

  await emitEvent('chat:done', { session_id: sessionId, worktree_id: 'wt-1' })
})
```

**Important**: Verify streaming content _before_ `chat:done`. After `chat:done`, TanStack Query refetches `get_session` which may return empty messages (unless the dynamic handler has the messages stored).

### Common Patterns

#### Activating a Worktree

Most tests need an active worktree before interacting with sessions/chat:

```typescript
import { activateWorktree } from '../fixtures/backend-mock'

await activateWorktree(mockPage, 'My Worktree')
// Now the chat view is visible with session tabs, toolbar, textarea
```

#### Shadcn Select/Combobox Selectors

Shadcn `<Select>` renders as `button[role="combobox"]`. Find by current value text:

```typescript
// Find the theme selector showing "System"
const themeSelect = mockPage.locator('button[role="combobox"]', {
  hasText: 'System',
})
await themeSelect.click()
await mockPage.getByRole('option', { name: 'Dark' }).click()
```

#### Force-clicking DnD Sortable Elements

Session tabs use DnD sortable which intercepts pointer events. Use `force: true`:

```typescript
await input.click({ force: true })
await mockPage.keyboard.type('New Name')
await mockPage.keyboard.press('Enter')
```

### Key Mock Data Settings

## TypeScript Testing

### Test Framework: Vitest + Testing Library

**Setup:**

- **Vitest**: Fast test runner with Jest-compatible API
- **@testing-library/react**: React component testing utilities
- **@testing-library/jest-dom**: Additional matchers

### Test Structure

```typescript
// src/lib/utils.test.ts
import { describe, it, expect } from 'vitest'
import { cn } from './utils'

describe('cn utility', () => {
  it('combines classes correctly', () => {
    expect(cn('class1', 'class2')).toBe('class1 class2')
  })

  it('handles conditional classes', () => {
    expect(cn('base', false && 'hidden', 'visible')).toBe('base visible')
  })
})
```

### Component Testing

```typescript
// src/components/layout/MainWindow.test.tsx
import { render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MainWindow } from './MainWindow'

// Test wrapper with providers
function TestWrapper({ children }: { children: React.ReactNode }) {
  const queryClient = new QueryClient({
    defaultOptions: {
      queries: { retry: false },
      mutations: { retry: false },
    },
  })

  return (
    <QueryClientProvider client={queryClient}>
      {children}
    </QueryClientProvider>
  )
}

test('renders main layout components', () => {
  render(
    <TestWrapper>
      <MainWindow />
    </TestWrapper>
  )

  expect(screen.getByRole('banner')).toBeInTheDocument() // Title bar
  expect(screen.getByRole('complementary')).toBeInTheDocument() // Sidebar
})
```

### Hook Testing

```typescript
// src/hooks/useUIStore.test.ts
import { renderHook, act } from '@testing-library/react'
import { useUIStore } from './useUIStore'

test('toggles sidebar visibility', () => {
  const { result } = renderHook(() => useUIStore())

  expect(result.current.leftSidebarVisible).toBe(true)

  act(() => {
    result.current.setLeftSidebarVisible(false)
  })

  expect(result.current.leftSidebarVisible).toBe(false)
})
```

### Mocking the Backend

Mock `@/lib/transport` in the test file. All backend calls go through it:

```typescript
import { vi } from 'vitest'

const mockInvoke = vi.fn()
vi.mock('@/lib/transport', () => ({
  invoke: mockInvoke,
}))
```

For code that uses the desktop window (desktop-only commands, `jean:event`, window controls), use `installNativeBridge()` from `src/test/native-bridge.ts`. It installs a fake MyGo bridge (`globalThis.mygo`) until the test finishes:

```typescript
import { installNativeBridge } from '@/test/native-bridge'

const bridge = installNativeBridge()
bridge.onInvoke(command => (command === 'app_get_version' ? '1.0.0' : null))
bridge.emit('menu-preferences', null)
```

### Testing Async Operations

```typescript
// src/services/preferences.test.ts
import { renderHook, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { vi } from 'vitest'
import { invoke } from '@/lib/transport'
import { usePreferences } from './preferences'

vi.mock('@/lib/transport', () => ({ invoke: vi.fn() }))
const mockInvoke = vi.mocked(invoke)

test('loads preferences successfully', async () => {
  const mockPreferences = { theme: 'dark' }
  mockInvoke.mockResolvedValue(mockPreferences)

  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })

  const wrapper = ({ children }: { children: React.ReactNode }) => (
    <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  )

  const { result } = renderHook(() => usePreferences(), { wrapper })

  await waitFor(() => {
    expect(result.current.isSuccess).toBe(true)
  })

  expect(result.current.data).toEqual(mockPreferences)
  expect(mockInvoke).toHaveBeenCalledWith('load_preferences')
})
```

### Configuration

```typescript
// vitest.config.ts
import { defineConfig } from 'vitest/config'
import react from '@vitejs/plugin-react'
import path from 'path'

export default defineConfig({
  plugins: [react()],
  test: {
    globals: true,
    environment: 'jsdom',
    setupFiles: ['./src/test/setup.ts'],
  },
  resolve: {
    alias: {
      '@': path.resolve(__dirname, './src'),
    },
  },
})
```

## Go Testing

Go tests sit next to the code (`internal/<pkg>/*_test.go`) and use the standard `testing` package.

```bash
bun run go:test                          # go vet ./... && go test ./...
go test ./internal/projects/...          # one package and its subpackages
go test ./internal/projects -run TestAddProject   # one test
```

### Runtime on a temporary data directory

Never use the real data directory in a test. Create a runtime on `t.TempDir()`:

```go
func newRuntime(t *testing.T) *core.Runtime {
	t.Helper()
	rt, err := core.NewRuntime(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	return rt
}
```

### Testing commands

Call a command through `core.Dispatch`, as the bridge and the WebSocket server do. This tests the argument decoding (camelCase keys, required fields) and the JSON result that the frontend gets:

```go
out, err := core.Dispatch(context.Background(), rt, "list_worktrees",
	json.RawMessage(`{"projectId":"p1"}`))
```

Use `core.WithLocal(ctx)` to call a desktop-only command (`core.CommandLocal`). Without it, `Dispatch` answers `Unknown command`, as the WebSocket server does.

### Testing events

Subscribe to the runtime to see what a command emits:

```go
unsubscribe := rt.Subscribe(func(name string, payload json.RawMessage) {
	events <- event{name, string(payload)}
})
t.Cleanup(unsubscribe)
```

See `newRuntime` and `waitFor` in `internal/chat/naming/naming_test.go`.

### Fakes for the outside world

- **Desktop shell:** `internal/desktop` calls MyGo through the package variable `native` (an interface). Tests replace it with a fake (`fakeShell` in `internal/desktop/desktop_test.go`), so they do not open dialogs or windows.
- **Hooks:** lower packages expose `SetXxx` hooks or function variables (see [architecture-guide.md](./architecture-guide.md)). Tests can replace them and restore the old value with `t.Cleanup`.
- **External CLIs and HTTP:** start a local server (`httptest`) or a fake binary in `t.TempDir()`. Do not call the network.

### Golden files

Some packages compare output with files in `testdata/` (for example `internal/chat/model/golden_test.go`). These files were recorded from the previous implementation and are now plain fixtures. Update a golden file only when the change in output is intended.

## Quality Gates

### The `check:all` Command

Run `bun run check:all` before you finish a significant change. It runs the TypeScript checks (typecheck, lint, Vitest) and the Go checks. See `package.json` for the exact list.

### CI Integration

The GitHub Actions workflows in `.github/workflows/` run the same checks. See those files for the current jobs.

## Test Organization

### File Structure

```
src/
├── components/
│   ├── ui/
│   │   ├── Button.tsx
│   │   └── Button.test.tsx
│   └── layout/
│       ├── MainWindow.tsx
│       └── MainWindow.test.tsx
├── hooks/
│   ├── useUIStore.ts
│   └── useUIStore.test.ts
├── services/
│   ├── preferences.ts
│   └── preferences.test.ts
└── test/
    ├── setup.ts          # Global test setup
    ├── utils.ts          # Test utilities
    └── mocks/            # Mock data
        └── preferences.ts

internal/
└── <pkg>/
    ├── commands.go
    ├── commands_test.go  # Go tests next to the code
    └── testdata/         # Fixtures and golden files
```

### Test Utilities

```typescript
// src/test/utils.ts
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { ReactNode } from 'react'

export function createTestQueryClient() {
  return new QueryClient({
    defaultOptions: {
      queries: {
        retry: false,
        gcTime: 0, // TanStack Query v5 renamed cacheTime to gcTime
      },
      mutations: {
        retry: false,
      },
    },
  })
}

export function TestProviders({ children }: { children: ReactNode }) {
  const queryClient = createTestQueryClient()

  return (
    <QueryClientProvider client={queryClient}>
      {children}
    </QueryClientProvider>
  )
}
```

### Mock Data

```typescript
// src/test/mocks/preferences.ts
export const mockPreferences = {
  theme: 'dark',
  // Add other mock preference fields
}

export const mockPreferencesDefault = {
  theme: 'system',
}
```

## Testing Patterns

### Testing State Management

```typescript
// Test Zustand store
test('store state updates correctly', () => {
  const { result } = renderHook(() => useUIStore())

  act(() => {
    result.current.setLeftSidebarVisible(false)
  })

  expect(result.current.leftSidebarVisible).toBe(false)
})
```

### Testing Commands

```typescript
// Test command execution
test('command executes correctly', () => {
  const mockContext = {
    showToast: vi.fn(),
    openPreferences: vi.fn(),
  }

  const command = navigationCommands.find(cmd => cmd.id === 'toggle-sidebar')
  command?.execute(mockContext)

  // Assert expected behavior
})
```

### Testing Error Handling

```typescript
test('handles API errors gracefully', async () => {
  mockInvoke.mockRejectedValue(new Error('Network error'))

  const { result } = renderHook(() => usePreferences(), {
    wrapper: TestProviders,
  })

  await waitFor(() => {
    expect(result.current.isError).toBe(true)
  })

  expect(result.current.error).toBeInstanceOf(Error)
})
```

## Best Practices

### TypeScript Testing

1. **Use Testing Library**: Prefer user-centric testing with @testing-library
2. **Mock external dependencies**: Mock `@/lib/transport` and external services
3. **Test user interactions**: Focus on how users interact with components
4. **Avoid implementation details**: Test behavior, not internal implementation
5. **Use proper cleanup**: Ensure tests don't affect each other

### Go Testing

1. **Test through `core.Dispatch`**: Test what the frontend sees, not internal helpers only
2. **Use temporary directories**: `t.TempDir()` for the data directory and other files
3. **Test error conditions**: Check the exact error text when the frontend matches on it
4. **Fake external dependencies**: Replace hooks and package variables, and restore them with `t.Cleanup`
5. **Do not sleep to wait**: Wait for an event or a condition with a timeout (see `waitFor` in `internal/chat/naming/naming_test.go`)

### General Testing

1. **Write tests first**: Consider TDD for complex features
2. **Keep tests simple**: One assertion per test when possible
3. **Use descriptive names**: Test names should explain the scenario
4. **Test edge cases**: Include boundary conditions and error cases
5. **Maintain test coverage**: Aim for high coverage of critical paths

The testing system ensures code quality and reliability while making it easy to add tests for new features as the application grows.
