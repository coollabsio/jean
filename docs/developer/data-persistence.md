# Data Persistence

Patterns for saving and loading data to disk, including preferences, emergency data recovery, and cleanup strategies.

## Quick Start

### Preferences Pattern

```typescript
// Loading preferences
const { data: preferences, isLoading } = useQuery({
  queryKey: ['preferences'],
  queryFn: () => invoke<AppPreferences>('load_preferences'),
})

// Saving preferences
const updatePreferences = useMutation({
  mutationFn: (prefs: AppPreferences) =>
    invoke('save_preferences', { preferences: prefs }),
  onSuccess: () => {
    queryClient.invalidateQueries({ queryKey: ['preferences'] })
  },
})
```

### Emergency Data Pattern

```typescript
// Save emergency data
await invoke('save_emergency_data', {
  filename: 'unsaved-work',
  data: { content: 'user data', timestamp: Date.now() },
})

// Load emergency data
const recoveryData = await invoke('load_emergency_data', {
  filename: 'unsaved-work',
})
```

`invoke` comes from `@/lib/transport`. The frontend helpers for emergency data are in `src/lib/recovery.ts`.

## Architecture

### Data directory

All data is in one directory, resolved by `core.RuntimeFromEnvironment` (`internal/core/runtime.go`):

- `JEAN_DATA_DIR`, when set.
- Otherwise `<user data dir>/com.jean.desktop`:
  - macOS: `~/Library/Application Support/com.jean.desktop`
  - Windows: `%APPDATA%\com.jean.desktop`
  - Linux: `$XDG_DATA_HOME/com.jean.desktop`, or `~/.local/share/com.jean.desktop`

Commands get the path as `rt.DataDir`. Do not compute it again in a package.

```
<data dir>/
├── preferences.json          # App preferences (internal/preferences)
├── ui-state.json             # Shared UI state: pins, canvas labels
├── ui-clients/<client>.json  # Navigation state per client
├── projects.json             # Project registry (internal/projects), with .bak rotation
└── recovery/                 # Emergency data (internal/appcmds/recovery.go)
```

The Go backend does all file operations. The frontend never writes files directly.

## Atomic Writes

Use `platform.WriteFileAtomically(path, data)` (`internal/platform/fs.go`) for every file that Jean persists. It:

- Writes to a unique sibling temp file (`<name>.tmp-<random>`).
- Keeps the mode of an existing file.
- Calls `Sync` on the temp file, renames it over the destination, and syncs the parent directory.
- On Windows, uses `ReplaceFileW`, because a plain rename cannot replace an existing file there.

A rename replaces a symlink itself, so `WriteFileAtomically` first resolves a symlinked destination (`platform.ResolveWriteTarget`) and replaces the link target. Dangling links and cycles return an error and leave the link unchanged. For user config files that need a backup (MCP installers), use `platform.WriteFileAtomicallyWithBackup`. It puts a timestamped `.bak` copy next to the resolved target.

Do not use `os.WriteFile` for persisted data. A crash during the write leaves a partial file.

### Durable Writes and Recovery for Critical Data

For user data where a lost file makes the application look empty, use the stronger pattern of the project registry (`projects.json`, `SaveProjectsData` and `LoadProjectsData` in `internal/projects/storage.go`):

- Write to a unique sibling temporary file, sync it, and replace the destination atomically. Sync the parent directory.
- Keep three rotating backups (`projects.json.bak`, `.bak.1`, and `.bak.2`).
- If the primary JSON is invalid, validate the backups and leftover temporary files, keep the corrupt primary, and restore the first valid candidate.
- If recovery is impossible, return an error. Never change a failed read into an empty collection in the UI or an API response.

Use this pattern for other critical persisted data. Do not silently fall back to defaults after a parse failure.

## Preferences System

### Data Structure

`AppPreferences` is in `internal/preferences/types_gen.go`. The file name is historical: the file is maintained by hand. Persisted structs use snake_case `json` tags, because the files on disk and the TypeScript types (`src/types/preferences.ts`) use snake_case:

```go
type AppPreferences struct {
	Theme         string `json:"theme"`
	SelectedModel string `json:"selected_model"`
	// ...
}
```

To add a preference:

1. Add the field to `AppPreferences` in `internal/preferences/types_gen.go`.
2. Give it a default in `defaultAppPreferences()` in the same file. `AppPreferences.UnmarshalJSON` uses the defaults for keys that are missing, so old `preferences.json` files still load.
3. Add the field to `src/types/preferences.ts` with the same snake_case name.
4. Run `go test ./internal/preferences/...`.

### Loading with Defaults

`preferences.Load(rt)` (`internal/preferences/preferences.go`) returns `preferences.Default()` when `preferences.json` does not exist. A file that cannot be parsed is an error, not a silent reset.

### React Integration

Use TanStack Query for preferences management:

```typescript
// src/services/preferences.ts
import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import { invoke } from '@/lib/transport'

export interface AppPreferences {
  theme: string
}

export function usePreferences() {
  return useQuery({
    queryKey: ['preferences'],
    queryFn: () => invoke<AppPreferences>('load_preferences'),
    staleTime: 1000 * 60 * 5, // 5 minutes
  })
}

export function useUpdatePreferences() {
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

The `save_preferences` command also calls `rt.EmitCacheInvalidation("preferences")`, so other clients (web access, other windows) refetch.

## Emergency Data Recovery

### Use Cases

- Save unsaved work before the app crashes
- Store temporary data during long operations
- Back up user data before risky operations

### Implementation

`internal/appcmds/recovery.go` implements the three commands:

| Command                      | What it does                                                                                                |
| ---------------------------- | ----------------------------------------------------------------------------------------------------------- |
| `save_emergency_data`        | Validates `filename`, then writes `<data dir>/recovery/<filename>.json` with `platform.WriteFileAtomically` |
| `load_emergency_data`        | Reads `<data dir>/recovery/<filename>.json`                                                                 |
| `cleanup_old_recovery_files` | Removes `.json` files in `recovery/` that are older than 7 days. Returns the number removed                 |

### React Usage

```typescript
// Save emergency data before risky operation
const saveEmergencyData = async (data: any) => {
  try {
    await invoke('save_emergency_data', {
      filename: `backup-${Date.now()}`,
      data,
    })
  } catch (error) {
    console.error('Failed to save emergency data:', error)
  }
}

// Recovery on app startup
const checkForRecoveryData = async () => {
  try {
    const recoveryData = await invoke('load_emergency_data', {
      filename: 'unsaved-work',
    })
    if (recoveryData) {
      // Show recovery dialog to user
      setRecoveryData(recoveryData)
      setShowRecoveryDialog(true)
    }
  } catch (error) {
    // No recovery data available - this is normal
  }
}
```

## Cleanup Strategies

### Scheduled Cleanup

```typescript
// Run cleanup on app startup
useEffect(() => {
  const runCleanup = async () => {
    try {
      const removedCount = await invoke<number>('cleanup_old_recovery_files')
      if (removedCount > 0) {
        logger.info(`Cleaned up ${removedCount} old recovery files`)
      }
    } catch (error) {
      logger.error('Failed to cleanup old recovery files:', error)
    }
  }

  // Run cleanup 5 seconds after app start
  const timer = setTimeout(runCleanup, 5000)
  return () => clearTimeout(timer)
}, [])
```

Cleanup that does not need the UI goes in a Go start hook instead: `core.OnStart(fn)` in the package `init()`. Both binaries run the start hooks. Never start goroutines from `init()` itself.

## Security Considerations

### Filename Validation

Validate every file name that comes from a client, to prevent path traversal. `validateFilename` in `internal/appcmds/recovery.go` is the pattern:

```go
var filenamePattern = regexp.MustCompile(`^[a-zA-Z0-9_-]+(\.[a-zA-Z0-9]+)?$`)

func validateFilename(filename string) error {
	switch {
	case filename == "":
		return errors.New("Filename cannot be empty")
	case len(filename) > 100:
		return errors.New("Filename too long (max 100 characters)")
	case !filenamePattern.MatchString(filename):
		return errors.New("Invalid filename: only alphanumeric characters, dashes, underscores, and dots allowed")
	}
	return nil
}
```

### Directory Creation

Create a directory before the first write, and return the error:

```go
dir := filepath.Join(rt.DataDir, "recovery")
if err := os.MkdirAll(dir, 0o755); err != nil {
	return "", fmt.Errorf("Failed to create recovery directory: %v", err)
}
```

## Adding New Data Types

### Step 1: Define the Go struct

Use snake_case `json` tags, because this is persisted data:

```go
type MyDataType struct {
	Field1 string `json:"field1"`
	Field2 int    `json:"field2"`
}
```

### Step 2: Register commands

```go
func init() {
	core.Command("load_my_data", func(_ context.Context, rt *core.Runtime, _ struct{}) (MyDataType, error) {
		// Read <rt.DataDir>/my-data.json. Return defaults when the file does not exist.
	})
	core.CommandRequired("save_my_data", []string{"data"}, func(_ context.Context, rt *core.Runtime, a struct {
		Data MyDataType `json:"data"`
	}) (any, error) {
		// Encode a.Data and write it with platform.WriteFileAtomically.
		rt.EmitCacheInvalidation("my-data")
		return nil, nil
	})
}
```

For a new package, add a blank import to `internal/modules/modules.go`. See [command-system.md](./command-system.md).

### Step 3: Create React Hooks

```typescript
// src/services/my-data.ts
export function useMyData() {
  return useQuery({
    queryKey: ['my-data'],
    queryFn: () => invoke<MyDataType>('load_my_data'),
  })
}

export function useUpdateMyData() {
  const queryClient = useQueryClient()

  return useMutation({
    mutationFn: (data: MyDataType) => invoke('save_my_data', { data }),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ['my-data'] })
    },
  })
}
```

## UI State Persistence

The app persists UI state (sidebar sizes, active worktree, expanded folders) across restarts using the `useUIStatePersistence` hook.

### Architecture

```
┌─────────────────────────────────────────────────────────────────┐
│                    React Zustand Stores                          │
│  useChatStore / useUIStore / useProjectsStore                    │
└───────────────────────────┬─────────────────────────────────────┘
                            │ subscribe + debounce (500ms)
                            ▼
┌─────────────────────────────────────────────────────────────────┐
│                useUIStatePersistence hook                        │
│  - Tracks previous values to detect changes                     │
│  - Converts Sets to arrays for JSON serialization               │
│  - Debounces saves to avoid excessive writes                    │
└───────────────────────────┬─────────────────────────────────────┘
                            │ invoke('save_ui_state', { clientId })
                            ▼
┌─────────────────────────────────────────────────────────────────┐
│                 Go backend (internal/preferences)                │
│  ui-clients/<client-id>.json  navigation for this client        │
│  ui-state.json                shared pins and canvas labels     │
└─────────────────────────────────────────────────────────────────┘
```

### Key Implementation Details

```typescript
// src/hooks/useUIStatePersistence.ts

// Debounce saves to avoid excessive disk writes
const debouncedSave = debounce((state: UIState) => {
  saveUIState(state)
}, 500)

// Convert Sets to arrays for JSON serialization
const getCurrentUIState = (): UIState => {
  const { fixedReviewFindings } = useChatStore.getState()

  return {
    // ...other fields
    fixed_review_findings: Object.fromEntries(
      Object.entries(fixedReviewFindings).map(([k, v]) => [k, Array.from(v)])
    ),
  }
}

// Track previous values to detect actual changes
let prevExpandedProjectIds = useProjectsStore.getState().expandedProjectIds
const unsubProjects = useProjectsStore.subscribe(state => {
  if (state.expandedProjectIds !== prevExpandedProjectIds) {
    prevExpandedProjectIds = state.expandedProjectIds
    debouncedSave(getCurrentUIState())
  }
})
```

### Keybindings Persistence

Keybindings are stored in preferences.json with a migration pattern:

```typescript
// src/services/preferences.ts

// Old defaults that have changed - used for migration
const MIGRATED_KEYBINDINGS: Partial<Record<string, string>> = {
  toggle_left_sidebar: 'mod+1', // Changed to 'mod+b'
}

// Migrate: if stored value matches old default, use new default
function migrateKeybindings(
  stored: KeybindingsMap | undefined
): KeybindingsMap {
  if (!stored) return DEFAULT_KEYBINDINGS

  const migrated = { ...stored }
  for (const [action, oldDefault] of Object.entries(MIGRATED_KEYBINDINGS)) {
    if (stored[action] === oldDefault) {
      migrated[action] = DEFAULT_KEYBINDINGS[action]
    }
  }
  return migrated
}
```

## Best Practices

1. **Use durable atomic writes**: `platform.WriteFileAtomically` for all persisted files
2. **Validate inputs**: Check filenames and data before writing
3. **Handle defaults**: Provide defaults when files don't exist, but return an error when a file cannot be parsed
4. **Use TanStack Query**: Let TanStack Query handle caching and state management
5. **Invalidate caches**: Call `rt.EmitCacheInvalidation` after a mutation, so other clients refetch
6. **Regular cleanup**: Remove old temporary and recovery data
7. **Error handling**: Return clear error messages
