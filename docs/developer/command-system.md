# Command System

The command system provides a unified way to register and execute actions throughout the app, enabling consistent behavior across keyboard shortcuts, menus, and the command palette.

## Architecture Overview

The application has a **two-layer command architecture**:

1. **React Command System** - For UI-level actions (command palette, menus)
2. **Go Backend Commands** - For all data operations (`invoke()` calls)

```
┌────────────────────────────────────────────────────┐
│                   React Layer                       │
│  ┌──────────────┐  ┌──────────────┐  ┌──────────┐ │
│  │ Command      │  │ Keyboard     │  │ Native   │ │
│  │ Palette      │  │ Shortcuts    │  │ Menus    │ │
│  └──────┬───────┘  └──────┬───────┘  └────┬─────┘ │
│         │                 │               │        │
│         └────────────┬────┴───────────────┘        │
│                      ▼                             │
│              CommandContext                        │
│         (UI actions, event dispatch)               │
└────────────────────────────────────────────────────┘
                       │
                       ▼ invoke() (src/lib/transport.ts)
        ┌──────────────┴───────────────┐
        ▼                              ▼
  MyGo bridge                    WebSocket /ws
  Jean.Invoke (desktop)          (web access)
        └──────────────┬───────────────┘
                       ▼
┌────────────────────────────────────────────────────┐
│     core.Dispatch (internal/core/dispatch.go)       │
│     one registry, filled by package init()          │
│  internal/projects  internal/chat/...  internal/... │
└────────────────────────────────────────────────────┘
```

## React Command System

### Quick Start

#### Defining Commands

```typescript
// src/lib/commands/navigation-commands.ts
export const navigationCommands: AppCommand[] = [
  {
    id: 'toggle-sidebar',
    label: 'Toggle Sidebar',
    description: 'Show or hide the sidebar',
    icon: Sidebar,
    group: 'navigation',
    execute: (context: CommandContext) => {
      const { leftSidebarVisible, setLeftSidebarVisible } =
        useUIStore.getState()
      setLeftSidebarVisible(!leftSidebarVisible)
    },
    isAvailable: () => true,
  },
]
```

#### Registering Commands

```typescript
// src/lib/commands/index.ts
import { navigationCommands } from './navigation-commands'
import { settingsCommands } from './settings-commands'

export function getAllCommands(
  context: CommandContext,
  searchValue = ''
): AppCommand[] {
  const allCommands = [...navigationCommands, ...settingsCommands].filter(
    command => command.isAvailable(context)
  )

  // Filter by search
  if (searchValue) {
    const search = searchValue.toLowerCase()
    return allCommands.filter(
      cmd =>
        cmd.label.toLowerCase().includes(search) ||
        cmd.description?.toLowerCase().includes(search)
    )
  }

  return allCommands
}
```

### Command Structure

Each command follows this interface:

```typescript
interface AppCommand {
  id: string // Unique identifier
  label: string // Display name
  description?: string // Help text for command palette
  icon?: React.ComponentType // Icon for UI
  group: string // Grouping for organization
  execute: (context: CommandContext) => void | Promise<void>
  isAvailable: (context: CommandContext) => boolean
}
```

### Command Context

The context provides all state and actions commands need:

```typescript
export function useCommandContext(): CommandContext {
  const commandContext = useMemo(
    () => ({
      // Direct access to actions (stable references)
      openPreferences: () => {
        window.dispatchEvent(new CustomEvent('open-preferences'))
      },

      openCommitModal: () => {
        window.dispatchEvent(new CustomEvent('open-commit-modal'))
      },

      openPullRequest: () => {
        window.dispatchEvent(new CustomEvent('open-pull-request'))
      },

      showToast: (message: string, type: NotificationType = 'info') => {
        notifications[type]('Command Executed', message)
      },

      // ... other app-wide actions
    }),
    []
  )

  return commandContext
}
```

**Key Pattern**: Commands use `getState()` directly in their execute functions to avoid render cascades:

```typescript
// ✅ Good: Direct store access
execute: () => {
  const { leftSidebarVisible, setLeftSidebarVisible } = useUIStore.getState()
  setLeftSidebarVisible(!leftSidebarVisible)
}

// ❌ Bad: Would cause unnecessary re-renders
const { leftSidebarVisible, setLeftSidebarVisible } = useUIStore()
execute: () => {
  setLeftSidebarVisible(!leftSidebarVisible)
}
```

## Go Backend Commands

All data operations go through Go commands. One registry in `internal/core/dispatch.go` serves both transports:

- **Desktop:** the page calls `Jean.Invoke(command, args)` over the MyGo bridge (`cmd/jean/main.go`).
- **Web access:** the page sends `{type: "invoke"}` messages on the WebSocket `/ws` (`internal/server/`).

Both call `core.Dispatch`, so a command registered once works in both. There is no second registration. For the architecture (package rules, lifecycle hooks, host modes, desktop command contract), see [architecture-guide.md](./architecture-guide.md).

### Where commands live

Each Go package registers its commands in an `init()` function. `internal/modules/modules.go` imports every package with a blank import, so both binaries link them. Desktop-only packages (`internal/desktop/...`) are imported by `cmd/jean` only.

To list every command that a binary links:

```bash
go run ./cmd/jean --list-commands
```

Each package's `doc.go` says what the package does. `grep -rn "^// Package" internal` lists them.

### Registration functions

| Function                                        | Use                                                                                                            |
| ----------------------------------------------- | -------------------------------------------------------------------------------------------------------------- |
| `core.Command(name, fn)`                        | Typed handler. `fn(ctx, rt, args A) (R, error)`. Arguments decode into `A`                                     |
| `core.CommandRequired(name, required, fn)`      | Like `Command`, but fails with `Missing field: <name>` when a listed argument (snake_case) is absent or `null` |
| `core.CommandLocal(name, fn)`                   | Desktop-only command (dialogs, clipboard, window, updater). Over WebSocket it answers `Unknown command`        |
| `core.Register(name, h)` / `core.RegisterLocal` | Untyped handler that gets the raw JSON arguments                                                               |

Argument rules:

- `core.Dispatch` changes top-level argument keys to camelCase before it decodes them. Argument structs use camelCase `json` tags only (`json:"projectId"`).
- Persisted structs (preferences, UI state, files on disk) keep snake_case `json` tags.
- Use `struct{}` for a command without arguments.

### Invoking commands from React

Wrap `invoke()` from `@/lib/transport` in TanStack Query hooks:

```typescript
// src/services/preferences.ts
import { useQuery, useMutation } from '@tanstack/react-query'
import { invoke } from '@/lib/transport'

export function usePreferences() {
  return useQuery({
    queryKey: ['preferences'],
    queryFn: () => invoke<AppPreferences>('load_preferences'),
    staleTime: 1000 * 60 * 5,
    gcTime: 1000 * 60 * 10,
  })
}

export function useSavePreferences() {
  const queryClient = useQueryClient()

  return useMutation({
    mutationFn: (preferences: AppPreferences) =>
      invoke('save_preferences', { preferences }),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ['preferences'] })
    },
  })
}
```

### Background Operations with Toast Pattern

For operations that run outside of chat (background operations), use toast notifications:

```typescript
const handleBackgroundOperation = useCallback(async () => {
  const toastId = toast.loading('Operation in progress...')

  try {
    const result = await invoke<ResultType>('backend_command', { args })

    // Invalidate relevant queries to refresh UI
    queryClient.invalidateQueries({ queryKey: ['relevant-query'] })

    toast.success(`Success: ${result.message}`, { id: toastId })
  } catch (error) {
    toast.error(`Failed: ${error}`, { id: toastId })
  }
}, [queryClient])
```

**Current background operations using this pattern:**

- `handleOpenPr` - creates PR with AI-generated title/body
- `handleCommit` - creates commit with AI-generated message
- `handleReview` - runs AI code review

Operations that must survive a web/mobile disconnect use a backend-owned job
instead of keeping the original `invoke()` pending. In web access, Magic Commit
starts through `POST /api/commit-jobs` using both `sendBeacon` and Fetch
`keepalive` so iOS can finish delivering the start request while the page is
being suspended. The client supplies an idempotency id, preventing the two
requests or later retries from starting duplicate work.
Native access uses `start_commit_job`. Completion is reported through
`commit-job:updated`; `get_commit_job` closes the listener-registration race.

## Integration Points

### Command Palette

Commands automatically appear in the command palette (Cmd+K):

```typescript
// src/components/command-palette/CommandPalette.tsx
export function CommandPalette() {
  const [searchValue, setSearchValue] = useState('')
  const commandContext = useCommandContext()
  const commands = getAllCommands(commandContext, searchValue)

  return (
    <Command>
      <CommandInput value={searchValue} onValueChange={setSearchValue} />
      <CommandList>
        {commands.map(command => (
          <CommandItem
            key={command.id}
            onSelect={() => command.execute(commandContext)}
          >
            {command.icon && <command.icon />}
            <span>{command.label}</span>
            {command.description && <span>{command.description}</span>}
          </CommandItem>
        ))}
      </CommandList>
    </Command>
  )
}
```

### Keyboard Shortcuts

See [keyboard-shortcuts.md](./keyboard-shortcuts.md) for details on the keybinding system that triggers commands.

### Native Menus

Menu events trigger commands through the event system. See [menus.md](./menus.md) for details.

## Adding New Commands

### For UI Actions (Command Palette/Menu)

#### Step 1: Create Command

```typescript
// src/lib/commands/my-feature-commands.ts
export const myFeatureCommands: AppCommand[] = [
  {
    id: 'my-action',
    label: 'My Action',
    description: 'Does something useful',
    group: 'my-feature',
    execute: context => {
      // Your logic here
      context.showToast('Action executed!')
    },
    isAvailable: () => true,
  },
]
```

#### Step 2: Register Commands

```typescript
// src/lib/commands/index.ts
import { myFeatureCommands } from './my-feature-commands'

export function getAllCommands(context: CommandContext, searchValue = '') {
  const allCommands = [
    ...navigationCommands,
    ...myFeatureCommands, // Add here
    ...settingsCommands,
  ]
  // ... rest of function
}
```

### For Data Operations (Go Command)

#### Step 1: Register the command in the package's `init()`

```go
// internal/mymodule/commands.go
package mymodule

import (
	"context"

	"github.com/coollabsio/jean/internal/core"
)

type myCommandArgs struct {
	ProjectID string `json:"projectId"`
}

func init() {
	core.CommandRequired("my_command", []string{"project_id"},
		func(ctx context.Context, rt *core.Runtime, a myCommandArgs) (MyResult, error) {
			result, err := doWork(rt, a.ProjectID)
			if err != nil {
				return MyResult{}, err
			}
			// Tell all clients to refetch, if the command changed data.
			rt.EmitCacheInvalidation("my-query")
			return result, nil
		})
}
```

#### Step 2: Link the package

For a new package, add a blank import to `internal/modules/modules.go`:

```go
_ "github.com/coollabsio/jean/internal/mymodule"
```

A desktop-only package goes in `internal/desktop/...` and is imported by `cmd/jean/main.go` instead.

#### Step 3: Test it

Call the command through `core.Dispatch` with a runtime on a temporary data directory, and run `go test ./internal/mymodule/...`. See [testing.md](./testing.md).

#### Step 4: Create TanStack Query Hook

```typescript
// src/services/my-service.ts
export function useMyQuery() {
  return useQuery({
    queryKey: ['my-query'],
    queryFn: () => invoke<MyResult>('my_command', { projectId: 'value' }),
  })
}
```

### Events

Commands and background work send events with `rt.Emit(name, payload)`. The runtime sends each event to the desktop window (MyGo event `jean:event`) and to every WebSocket client. `rt.EmitCacheInvalidation(keys...)` tells all clients to invalidate those TanStack Query keys. React receives events with `listen()` from `@/lib/transport`.

## Command Groups

Organize commands into logical groups:

- **navigation**: Sidebar toggles, navigation actions
- **settings**: Preferences, configuration
- **git**: Commit, PR, diff operations
- **chat**: Session management, message operations
- **file**: File operations (when implemented)

## Best Practices

1. **Keep commands pure**: Commands should only call actions, not contain complex logic
2. **Use descriptive labels**: Clear, action-oriented names for the command palette
3. **Group logically**: Related commands should share a group
4. **Check availability**: Use `isAvailable` to hide commands when they don't apply
5. **Provide feedback**: Use `context.showToast()` or toast notifications for confirmation
6. **Stay consistent**: Follow established patterns for similar commands
7. **Wrap invoke() in TanStack Query**: Never call `invoke()` directly in components
8. **Use background toast pattern**: For non-chat operations that take time

## Command Context Performance

The command context is designed to be performance-optimized:

- Uses `useMemo` to create stable object references
- Commands access store state via `getState()` to avoid subscriptions
- Event-driven patterns (like `dispatchEvent`) prevent tight coupling

This ensures the command system doesn't cause render cascades or performance issues.
