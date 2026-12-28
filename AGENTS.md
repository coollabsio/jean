# AI Agents

## Current Status

@CLAUDE.local.md

## Overview

Jean is a Go + React desktop app (with web access and mobile views) for running AI coding agents (Claude, Codex, Cursor, OpenCode, Pi, and others) in parallel, each in its own git worktree. The desktop shell uses [MyGo](https://mygo.run). The backend is Go: `cmd/jean` (desktop app; `jean --headless` runs the server only), `cmd/jean-server` (headless web access server), and one package per module under `internal/`. The React frontend is in `src/`.

Read the "Go Backend" section of `docs/developer/architecture-guide.md` before you change `cmd/`, `internal/`, `src/lib/transport.ts`, or `src/lib/native-bridge.ts`.

## Core Rules

### Codex App Server schema

If you need to check some codex app-server related things, use "codex app-server generate-json-schema --out ./codex-schema" to generate schema and check local dir ./codex-schema for schemas.

### New Sessions

- Read @docs/tasks.md for task management
- Review `docs/developer/architecture-guide.md` for high-level patterns
- Check `docs/developer/` for system-specific patterns (command-system.md, performance-patterns.md, etc.)
- Check git status and project structure

### Development Practices

1. **Follow Established Patterns**: Use patterns from this file and `docs/developer`
2. **Test Coverage**: Write tests for business logic
3. **Quality Gates**: Run `bun run check:all` after significant changes. For Go only: `bun run go:test` (`go vet ./... && go test ./...`)
4. **Dev Server**: You may start the desktop dev app (`bun run mygo:dev`) or the headless server (`bun run go:server`) when needed
5. **No Unsolicited Commits**: Only when explicitly requested
6. **Documentation**: Update relevant `docs/developer/` files for new patterns
7. **Removing files**: Use `rm -f`

Format Go code with `gofmt`. Keep `go vet ./...` clean. For MyGo APIs, read https://mygo.run (local copy: `$(go env GOMODCACHE)/github.com/egoist/mygo@<version from go.mod>/docs/`).

## Architecture Patterns

### State Management Onion

```
useState (component) → Zustand (global UI) → TanStack Query (persistent data)
```

**Decision**: Is data needed across components? → Does it persist between sessions?

### Performance Pattern

```typescript
// ✅ GOOD: Use getState() to avoid render cascades
const handleAction = useCallback(() => {
  const { data, setData } = useStore.getState()
  setData(newData)
}, []) // Empty deps = stable

// ❌ BAD: Store subscriptions cause cascades
const { data, setData } = useStore()
const handleAction = useCallback(() => {
  setData(newData)
}, [data, setData]) // Re-creates constantly
```

### Event-Driven Bridge

- **Go → React**: `rt.Emit("event-name", payload)` → `listen("event-name", handler)` from `@/lib/transport`
- **React → Go**: `invoke("command_name", args)` from `@/lib/transport`, with TanStack Query
- **Transport**: desktop calls go through the MyGo bridge (`Jean.Invoke`, events on `jean:event`, see `src/lib/native-bridge.ts`); web access uses the WebSocket `/ws`. Both reach the same `core.Dispatch` registry.
- **Commands**: All actions flow through centralized command system

### Documentation & Versions

- **Context7 First**: Always use Context7 for framework docs before WebSearch
- **Version Requirements**: Go (version in `go.mod`), MyGo (version in `go.mod`), shadcn/ui v4.x, Tailwind v4.x, React 19.x, Zustand v5.x, Vite v7.x, Vitest v4.x

### Important Findings & Learnings

**Document discoveries here.** When encountering major/minor findings during development, ask the user if they should be saved to this file for future reference.

#### Go-TypeScript Serialization Convention

**CRITICAL:** The frontend sees the `json` tags of Go structs. There are two patterns. Pick ONE per struct and be consistent.

**Pattern A: snake_case (for persisted/settings data)**

- Used for: `AppPreferences`, `UIState` (`internal/preferences/types_gen.go`), `Project` (`internal/projects/types.go`), and other persisted data
- Go fields use snake_case tags (e.g., `json:"active_worktree_id"`)
- TypeScript interfaces must match exactly (e.g., `active_worktree_id`, NOT `activeWorktreeId`)
- See `src/types/preferences.ts` and `src/types/ui-state.ts` for examples
- The files on disk keep these names. Do not rename a tag: old data files stop loading.

**Pattern B: camelCase (for API/command data)**

- Used for: command arguments, and data passed between frontend and commands (e.g., `IssueContext`, `PullRequestContext` in `internal/integrations/github`)
- Go fields use camelCase tags (e.g., `json:"headRefName"`)
- TypeScript uses standard camelCase (e.g., `headRefName`, `baseRefName`)

**Command arguments:** `core.Dispatch` converts top-level argument keys to camelCase before it decodes them, so the frontend can send `worktree_id` or `worktreeId`. Declare camelCase tags only on argument structs (`json:"worktreeId"`). Nested objects are not converted.

**Common error:** `Missing field: field_name`

- `core.CommandRequired` lists the required keys in snake_case and returns this error when one is absent or `null`
- Fix: send the field from the frontend, or remove it from the required list if it is optional

#### UI State Persistence Pattern

Session-specific UI state (e.g., answered questions, fixed review findings) must be persisted via the existing backend system, not Zustand middleware:

1. **Add fields to** `src/types/ui-state.ts` (TypeScript interface, use `snake_case`)
2. **Add fields to** the `UIState` struct in `internal/preferences/types_gen.go` (snake_case `json` tag; give a missing field a safe zero value or a default)
3. **Update** `src/hooks/useUIStatePersistence.ts`:
   - Extract state in `getCurrentUIState()` (map camelCase store → snake_case UIState, convert Sets to arrays)
   - Restore state in initialization effect (map snake_case UIState → camelCase store, convert arrays back to Sets)
   - Track changes in subscription effect to trigger saves

**Key insight**: The `hasFollowUpMessage` check in `ChatWindow.tsx` (checks if a user message follows an assistant message) is meant as a fallback but may have timing issues with TanStack Query. Persisting state directly provides reliable rendering.

#### Zustand Getter Function Anti-Pattern

**CRITICAL:** Never subscribe to a getter function and call it directly in JSX. This creates NO subscription to the underlying data.

```typescript
// BAD: Subscribes to function reference (stable), NOT to viewingLogsTab data
const isViewingLogs = useChatStore(state => state.isViewingLogs)
return isViewingLogs(worktreeId) ? <LogsView /> : <ChatView />
// viewingLogsTab changes will NOT trigger re-render!

// GOOD: Subscribes to actual data - triggers re-render when data changes
const isViewingLogsTab = useChatStore(state =>
  state.activeWorktreeId ? state.viewingLogsTab[state.activeWorktreeId] ?? false : false
)
return isViewingLogsTab ? <LogsView /> : <ChatView />
```

**When getter functions ARE okay:**

- Passing to memoized children as props (children handle their own rendering)
- Using inside `useMemo` with proper data dependencies
- Using inside callbacks obtained via `getState()`

**The bug:** Zustand selectors subscribe to whatever the selector returns. If you return a function, you subscribe to that function reference (which never changes), not the data the function reads internally.

#### Zustand Store Mutation Guards

**CRITICAL:** Every Zustand `set()` call notifies ALL subscribers, even if the value didn't change. `useShallow` only prevents re-renders if the selected field references are identical. Store mutations that spread new objects (`{...state.field, [id]: value}`) without checking whether the value actually changed will cause unnecessary re-renders across every component subscribing to that store.

```typescript
// ✅ GOOD: Guard against no-op updates
addSendingSession: sessionId =>
  set(state => {
    if (state.sendingSessionIds[sessionId]) return state // No new ref
    return {
      sendingSessionIds: { ...state.sendingSessionIds, [sessionId]: true },
    }
  })

// ❌ BAD: Always creates new object reference, triggers all subscribers
addSendingSession: sessionId =>
  set(state => ({
    sendingSessionIds: { ...state.sendingSessionIds, [sessionId]: true },
  }))
```

**Guard patterns by type:**

- **Boolean Records:** `if (state.field[id]) return state` / `if (!(id in state.field)) return state`
- **Value Records:** `if (state.field[id] === value) return state`
- **Array fields:** `if (!existing || existing.output === output) return state`
- **Set fields:** `if (existingSet.has(value)) return state`

#### Debugging Re-renders with WDYR

To diagnose unnecessary re-renders, temporarily install [why-did-you-render](https://github.com/welldone-software/why-did-you-render):

1. `bun add -d @welldone-software/why-did-you-render`
2. Create `src/wdyr.ts`:
   ```typescript
   if (import.meta.env.DEV) {
     const whyDidYouRender = (
       await import('@welldone-software/why-did-you-render')
     ).default
     whyDidYouRender(React, { trackAllPureComponents: false })
   }
   ```
3. Import at top of `src/main.tsx`: `import './wdyr'`
4. Annotate suspect components: `MyComponent.whyDidYouRender = true`
5. Check browser console for "Re-rendered because of hook changes" / "different objects that are equal by value"
6. **Before releasing:** Remove all annotations, `wdyr.ts`, its import, and `bun remove @welldone-software/why-did-you-render`

#### PI CLI JSON Output Format

**Read this before changing PI chat parsing** (`internal/chat/pi`).

Interactive Jean chat runs PI through Jean's detached PI RPC host on Unix/macOS:
Jean launches itself with `--jean-pi-rpc-host` (registered with `core.RegisterHostMode`);
that host owns a `pi --mode rpc` child, keeps stdin open after Jean quits, writes
PI stdout JSONL into Jean's run log, and accepts local socket commands for
`prompt`, `steer`, and `abort`. The socket lives under Jean's app-data directory
with a short filename (`backend.HostSocketPath`) to stay within macOS Unix
socket path limits. This is required because PI RPC exits when stdin closes.
Windows/non-detached fallbacks use direct child execution and are non-survivable.

Jean persists its own session/run JSONL (run logs) — PI's event/session format
is only used to parse PI output before writing Jean history. References:
https://pi.dev/docs/latest/rpc and https://pi.dev/docs/latest/session-format

- **Streaming assistant text** arrives as `message_update` / `assistant` events.
  Deltas are read from `assistantMessageEvent.delta` (type `text_delta`), or a
  top-level `delta`/`text` field. Thinking deltas use `delta.type == "thinking_delta"`.
- **Final assistant content** (text, thinking, tool calls), tool results, and
  usage are nested under `type: "message"` lifecycle entries — `message.role` is
  `assistant` (content blocks: `text`, `thinking`, `toolCall`) or `toolResult`.
- **Tool lifecycle** also emitted as discrete `tool_execution_start` / `tool_call`
  and `tool_execution_end` / `tool_result` events.
- **Session id** comes from `session_id` / `sessionId`, or a `type: "session"`
  entry's `id`. This becomes Jean's `pi_session_id` resume id.
- **Usage** is read from `usage` / `token_usage` on `message`, `message_end`,
  `turn_end`, `agent_end`, or `result` events.
- **Steering** uses the `steer_pi_turn` command, which sends the RPC `steer`
  command. Only plain queued prompts (no files/images/skills/text attachments)
  are steerable.
- **Background recovery** mirrors Codex's survivable app-server pattern:
  host-backed PI runs store the host PID on the run, are treated as detached
  survivable sessions, and resume tails the run JSONL with the PI parser after
  Jean restarts. The host appends a synthetic `type: "result"` marker when the
  run ends, so completed-while-closed runs recover as completed. The tailer
  stops only at that marker.
- **Run end** is `agent_settled`, not `agent_end`. `agent_end` ends one
  low-level run; PI can still retry, compact, or run follow-ups after it.
  PI before 0.80.4 has no `agent_settled`: there the host ends at `agent_end`
  unless it has `willRetry: true` (`lineEndsRun` in `internal/chat/pi/parse.go`, issue #966).

**Parsing is incremental:** `streamer.merge()` (`internal/chat/pi/stream.go`)
merges one parsed line into the accumulating response. Both the live parser
(`parseStream`) and the run-log tailer (`tailOutput`) call it per line — never
re-parse the whole accumulated buffer (avoids O(n²) on long sessions).

#### OpenCode 1.x and 2.x

**Read this before changing OpenCode code.** OpenCode 2.x (2.2.0+) has a different HTTP API, auth, event stream and MCP config shape than 1.x. Both live in `internal/chat/opencode`: 1.x in the `v1_*.go` files, 2.x in the `v2_*.go` files. The shared server process is `internal/opencodeserver`. Branch on the server's API version; never add 2.x paths to the 1.x code. Details, and the steps to support a new 2.x minor: `docs/developer/architecture-guide.md` → "OpenCode 1.x and 2.x".

#### Claude CLI Mid-Turn Steering (Detached Host)

**Read this before changing Claude run spawning or the Claude run-log tailer (`internal/chat/claude/tail.go`).**

When `claude_auto_steer_enabled` is on (Unix only, CLI must list `--replay-user-messages`), Claude runs go through Jean's detached Claude host (`internal/chat/claude/host.go`, argv `--jean-claude-host`) instead of `cat input | claude`. The host keeps Claude's stdin open and accepts `steer` requests on `<app_data>/r/c<sid8><run8>.sock` (`steer_claude_turn`).

- The host writes `steered_user_message` to the run log when it accepts a steer (the CLI can consume it minutes later, after the current tool), so reloads and other clients see it at once. It drops all replayed user lines (`isReplay: true`: the initial prompt and steer echoes). Never parse replayed user lines elsewhere.
- The host closes stdin on `result` only when no steer is pending, then writes `jean_claude_host_exit`. The tailer treats runs with `jean_claude_host_start` as host-backed and ends at the exit marker, not the first `result` (`store.ClaudeHostStartType` / `ClaudeHostExitType`).
- `steer_claude_turn` emits `chat:steered` as soon as the host accepts the steer. It marks the text as announced first, so the tailer skips its own `chat:steered` for the host's line. After a Jean restart nothing is marked, so recovered runs emit from the tailer.
- Details and limitations: `docs/developer/architecture-guide.md` → "Claude CLI mid-turn steering".

#### Claude CLI JSON Schema Pattern

**CRITICAL:** When using `--json-schema` with Claude CLI, structured output is returned via a tool call, not plain text.

- Claude uses a synthetic `StructuredOutput` tool to return JSON schema responses
- The data is in `message.content[].input` where `content[].name == "StructuredOutput"`
- Regular text blocks may still appear before the tool call (e.g., "I'll create...")
- The `result` field does NOT contain the structured data

**Stream-JSON output structure:**

```json
{
  "type": "assistant",
  "message": {
    "content": [
      { "type": "text", "text": "I'll create a structured summary..." },
      {
        "type": "tool_use",
        "id": "toolu_xxx",
        "name": "StructuredOutput",
        "input": { "slug": "my-slug", "summary": "..." }
      }
    ]
  }
}
```

**Extraction pattern** (shared helper `extractStructuredOutput` in `internal/chat/claude/oneshot.go`):

- Prefer the final `result` event's `structured_output` field (the CLI validates it against the schema)
- Fall back to the LAST `StructuredOutput` tool_use input (the model may retry after a validation failure, so the first call can be invalid)

**Usage in this codebase:**

- Context summarization (`internal/chat/naming/summary.go`) uses `--json-schema` to get `{summary, slug}`
  - Schema constant: `contextSummarySchema` in `internal/chat/naming/prompts.go`
- PR content generation uses `--json-schema` to get `{title, body}`
  - Schema constant: `prContentSchema` in `internal/projects/aiops/pr.go`
  - Command: `create_pr_with_ai_content` - creates PR with AI-generated title/body

#### Background Operations with Toast Notifications

**Pattern:** For operations that run in the background (not in chat), use toast notifications instead of inline UI state indicators.

```typescript
// ✅ GOOD: Toast-based feedback for background operations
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

// ❌ BAD: Zustand state for loading indicators
const [isLoading, setIsLoading] = useState(false)
// ... requires passing state through props, tracking lifecycle, etc.
```

**Key points:**

- Use `toast.loading()` at start, update with `toast.success/error()` using same `id`
- For opening URLs, use `openExternal` from `@/lib/platform` (not `window.open`). It uses the system opener in the native app.
- Close modals immediately after dispatching action (don't wait for completion)
- Invalidate TanStack Query caches after mutations to refresh UI

**Current background operations using this pattern** (in `src/components/chat/hooks/useGitOperations.ts`):

- `handleOpenPr` - creates PR with AI-generated title/body
- `handleCommit` - creates commit with AI-generated message (uses `create_commit_with_ai` command with JSON schema)
- `handleReview` - runs AI code review, stores results in Zustand/UI state, shows in ReviewResultsPanel (uses `run_review_with_ai` command with JSON schema)

**Toast action buttons:**

```typescript
toast.success('PR created', {
  id: toastId,
  action: {
    label: 'Open',
    onClick: () => openExternal(result.url), // Not window.open
  },
})
```

#### Windows Console Window Flash Prevention

**CRITICAL:** On Windows, every `exec.Command()` child opens a visible console window that briefly flashes on screen unless `CREATE_NO_WINDOW` is set.

**Use `platform.SilentCommand()` for all background operations:**

```go
import "github.com/coollabsio/jean/internal/platform"

// ✅ GOOD: No console window flash
cmd := platform.SilentCommand("git", "status", "--porcelain")
cmd.Dir = repoPath
out, err := cmd.Output()

// ❌ BAD: Flashes a console window on Windows
cmd := exec.Command("git", "status", "--porcelain")
```

`SilentCommand` also loads the login-shell `PATH` on macOS first, so CLIs installed by the user resolve.

**Keep `exec.Command()` ONLY for commands that intentionally open UI:**

- File managers: `open`, `explorer`, `xdg-open`
- Terminals: `wt`, `powershell`, `cmd`, terminal emulators
- Editors: `code`, `cursor`, `xed`
- macOS automation: `osascript`

**For detached processes:** use `proc.SpawnDetachedProcess` (`internal/chat/proc/detached.go`). It sets the OS detach attributes on top of `SilentCommand`.

**For opening URLs in the browser:** use `platform.OpenURLInBrowser()` (not raw `cmd /c start`).

**To stop a child:** use `platform.KillAndReap()`, or set `cmd.WaitDelay`. Go's `Wait` waits for output pipes that a grandchild can still hold.

The helpers are in `internal/platform/process.go` (OS-specific parts in `process_windows.go` and `process_unix.go`).

#### Canvas Views Architecture

**"Canvas"** refers to **ProjectCanvasView** (`src/components/dashboard/ProjectCanvasView.tsx`):

- Project-level canvas showing worktrees as compact list rows (with section headers)
- Sessions are opened via `SessionChatModal` overlay
- Navigation: clicking "back" from ChatWindow returns to ProjectCanvasView via `clearActiveWorktree()`
- Clicking a worktree in the sidebar stays on ProjectCanvasView (does not open ChatWindow)

**Shared Hooks** (in `src/components/chat/hooks/`):

- `useCanvasKeyboardNav.ts` - Arrow key navigation (up/down), Enter selection
- `useCanvasShortcutEvents.ts` - Event handlers for `open-recap`, `approve-plan`, etc.
- `useCanvasStoreState.ts` - Subscribes to chat store state needed for `SessionCardData`

**Shared Components**:

- `session-card-utils.tsx` - `computeSessionCardData()`, `SessionCardData`, and `SessionCardProps` types

#### Feature Parity: Native, Web Access, and Mobile

**CRITICAL:** A feature added to the native app must also work in web access mode.

- Commands registered with `core.Command` work in both. Commands registered with `core.CommandLocal` (desktop-only, `internal/desktop/...`) answer `Unknown command` over WebSocket: give web access its own path for them.
- Magic menu (`src/components/magic/MagicModal.tsx`): a new native action must also be available and work in web access.
- Mobile has its own UI, different from native desktop. Add the feature to the mobile views separately, and verify it there. Do not assume the desktop component is used on mobile.
- Verify the change in native desktop, web access, and mobile before you mark it done.

#### Keyboard Affordances in Web/Mobile

Keyboard-only affordances are native-desktop only by default:

- Hide `<Kbd>` shortcut hints in web access and mobile views unless the shortcut is explicitly useful there.
- Disable matching keyboard-only default actions in web access/mobile (examples: toast default action `Alt+Enter`, unread session mark-read `R`).
- Keep the click/tap action available; only gate the desktop keyboard hint/handler.
- `src/App.css` hides every `<kbd>` outside the native app. To show a hint in web access (desktop width), add `data-web-visible` to the `<kbd>` (example: Magic menu letters). Mobile width still hides all `<kbd>`.
- Use `isNativeApp()` plus `useIsMobile()`/viewport width for gating, and add tests for native desktop, web access, and mobile.

#### Image Processing on Paste/Drop

Images pasted or dropped into chat are processed before saving (`processImage()` in `internal/chat/files/image.go`):

- **Resize**: Max 1568px on longest side (Claude's internal limit — anything larger gets downscaled by Claude anyway, wasting bandwidth). Images below 200px on any edge may degrade Claude's vision performance.
- **Compress**: Opaque PNGs → JPEG at 85% quality (typically 5-10x smaller). PNGs with transparency stay PNG.
- **Skip**: GIFs (may be animated), images < 50KB, already-compressed formats (JPEG/WebP below 1568px).
- **Performance**: Uses a bilinear filter (`draw.BiLinear` from `golang.org/x/image/draw`) for resize.
- **Token cost**: `(width × height) / 750` tokens per image. Max optimal size (~1568×1568) ≈ 3,280 tokens.
- **Reference**: https://platform.claude.com/docs/en/build-with-claude/vision

#### Adding a New Claude Model

Three files need updating when adding a new model option:

1. **`src/types/preferences.ts`** — Add to `ClaudeModel` type union and `modelOptions` array (full labels like "Claude Fable 5.2" or "Claude Sonnet 4.6"). Current first-party Claude Code model IDs use API-style names such as `claude-fable-5-2`, `claude-opus-4-8[1m]`, and `claude-sonnet-4-6[1m]`; legacy/provider aliases may still use `opus`, `sonnet`, or `haiku`.
2. **`src/components/chat/toolbar/toolbar-options.ts`** — Add to `MODEL_OPTIONS` array (short labels like "Sonnet 4.6")

`src/store/chat-store.ts` re-exports `ClaudeModel` from `src/types/preferences.ts`; no change needed there.

3. **`internal/mcpserver/tools_models.go`** — Add to `bundledModels`, which the Jean MCP `list_models` tool returns (a test compares it with `preferences.ts`)

No other Go changes needed — model is stored as `string` in `AppPreferences` and passed directly to `--model` CLI flag.

#### Adding a New AI Backend

When adding a backend like Claude, Codex, OpenCode, Cursor, Pi, Command Code, or a future CLI/API backend, verify the integration is complete across Go, TypeScript, UI, persistence, and web access. The package rules (which package may import which) are in `docs/developer/architecture-guide.md` → "Go Backend"; the per-backend contract is in `internal/chat/backend/doc.go`.

**Backend capability classification:**

- [ ] Classify transport shape: persistent server/API, streaming CLI, final-output CLI, or non-chat helper
- [ ] Document capability flags: streaming, structured tool calls, resume/session id, cancellation, interactive approvals, MCP, model listing, usage, images/files
- [ ] Define MVP fallback behavior for unsupported capabilities before wiring UI affordances
- [ ] If backend is final-output-only, emit one synthetic final `chat:chunk` and persist Jean-managed transcript/context
- [ ] If backend has no resume/session id, do not fake resume support; store Jean session id only
- [ ] If backend has no structured tool events, skip tool-call UI or synthesize only safe high-level placeholders

**Backend identity and preferences:**

- [ ] Add backend enum value in Go (`model.Backend` in `internal/chat/model/enums.go`) and TypeScript (`src/types/chat.ts`, `src/types/preferences.ts`)
- [ ] Add backend label/icon/model options (`src/components/ui/backend-label.tsx`, `src/components/icons/`, `ChatToolbar.tsx`)
- [ ] Add persisted preferences for default backend, selected model, reasoning/effort, source (`jean` vs `path`) when applicable
- [ ] Add project-level `default_backend` support and build/yolo backend/model/effort overrides
- [ ] Add the backend to `CLI_BACKEND_PANES` (`BackendsPane.tsx`) and to `useInstalledBackends`, so the user can disable it (`disabled_backends`). Chat turns (`runTurn`) and one-shots (`backend.RunOneShot`, naming) call `backend.CheckEnabled`; a new spawn path for chat or one-shot work must call it too
- [ ] Keep persisted preference fields in `snake_case` and give new fields a safe default (`internal/preferences/types_gen.go`, `defaults.go`, `migrations.go`)

**Install, status, auth, and login:**

- [ ] Add CLI package (`internal/cli/<backend>/`) with config/status/auth/install/update commands as needed, and export `ResolveBinary(rt *core.Runtime) string`
- [ ] Avoid binary-name ambiguity; support canonical binary and documented aliases when applicable (e.g. `cmd`, `command-code`)
- [ ] For npm-distributed CLIs, decide PATH-only vs Jean-managed npm install/update/uninstall before adding Settings controls
- [ ] Detect whether backend is installed before checking auth
- [ ] Add auth status command and frontend hook/types (e.g. `check_<backend>_cli_auth`, `use<Backend>CliAuth`, `src/types/<backend>-cli.ts`)
- [ ] Auth result distinguishes installed+authenticated, installed+unauthenticated, not installed, command failed, and unknown/error
- [ ] Add login/relogin commands if the backend supports them
- [ ] If login requires terminal/browser, open the terminal login command, auth URL, or backend-native login flow
- [ ] Add Settings → General login/relogin buttons with loading state and toast feedback
- [ ] Re-fetch auth status after login/relogin
- [ ] Include backend auth readiness in onboarding; do not mark backend ready unless installed and authenticated
- [ ] Support both Jean-managed binary and system PATH binary login flows
- [ ] Register CLI detection with `preferences.RegisterCLISourceDetector` if the backend has a `jean`/`path` source
- [ ] Add tests/mocks for authenticated, unauthenticated, not installed, login failure, and `jean` vs `path` source

**Main chat execution:**

- [ ] Create backend package (`internal/chat/<backend>/`). Implement `backend.Backend` and register it with `backend.Register(model.Backend<Name>, impl)` in `init()`. Add a blank import in `internal/modules/modules.go`
- [ ] Return the common `backend.TurnResult`: content, backend resume id, tool calls, content blocks, cancelled flag, usage, and error state if needed
- [ ] Store backend resume id on the Go and TS `Session` (`internal/chat/model`, `src/types/chat.ts`) and persist/restore it
- [ ] Map backend streaming to the common events in `internal/chat/backend/events.go`: `chat:chunk`, `chat:tool_use`, `chat:tool_result`, `chat:tool_block`, `chat:thinking`, `chat:done`, `chat:error`, `chat:cancelled`
- [ ] Preserve ordered `ContentBlock[]`, normalize tool call IDs/names, and attach outputs to matching tool calls
- [ ] Add cancellation support through `internal/chat/registry` (process kill, interrupt request, or cancel flag)
- [ ] Register a run-log parser with `store.RegisterBackendLog` in `init()`. Update incomplete-run recovery (`backend.Resumer`), synthetic plan injection, and session resume behavior
- [ ] If the backend needs a detached helper process, register it with `core.RegisterHostMode` and start it with `proc.SpawnDetachedProcess`

**System prompts, modes, and context:**

- [ ] Assemble prompts with project custom prompt, global system prompt, execution-mode instruction, `RECAP_INSTRUCTION`, language preference, and parallel-execution prompt (always on) (`internal/chat/prompts.go`)
- [ ] Use the backend-native system prompt mechanism when available; otherwise use a safe fallback
- [ ] Map Jean execution modes (`plan`, `build`, `yolo`) to backend-native sandbox/approval controls
- [ ] Update `getSupportedExecutionModes`, `isExecutionModeSupported`, and `normalizeExecutionModeForBackend`
- [ ] Support backend-native plan tool/approval flow or synthesize a Jean-compatible plan tool call
- [ ] Apply build/yolo backend/model/effort overrides when approving plans
- [ ] Merge all relevant context: project/worktree, GitHub issue/PR/security/advisory, Linear issue, saved context files, linked projects, attached files/images, and denied-message re-send context
- [ ] Embed context directly when the backend cannot access external files/APIs

**Permissions, magic prompts, providers, MCP, and UI:**

- [ ] Add permission/user-input approval structs, events, UI, persistence, and approve/deny commands if backend supports them (`backend.PermissionAsker`)
- [ ] Add one-shot execution support for all magic prompt operations (session naming, context summary, PR content, commit message, code review, resolve conflicts, release notes, investigations, review comments) (`backend.OneShotter`, `backend.NamingOneShotter`)
- [ ] Add robust structured JSON extraction for one-shot outputs; define the backend-specific strategy (native JSON schema/tool call, strict JSON text, repair pass, or unsupported-with-UI-disable). `backend.ExtractJSONObject` is the shared tolerant extractor
- [ ] For non-JSON-capable backends, wrap prompts with strict JSON instructions and implement tolerant extraction/failure messages
- [ ] Update Magic Prompts UI backend/model/default presets and per-prompt backend/provider/model/effort resolution
- [ ] Add provider/profile support if backend supports custom routing; respect project/global/per-prompt provider precedence
- [ ] Add MCP discovery/health/toggle support if backend supports MCP (`internal/chat/mcp`), including settings-pane grouping, chat status dots, and backend-specific auth hints
- [ ] Update frontend chat/settings/onboarding/usage UI and backend-specific pending request components
- [ ] Add backend to favorite models and fast-mode model handling if relevant
- [ ] Update toolbar/model picker behavior for backend tabs, locked sessions, search scoping, keyboard shortcuts, favorites, and fast-mode controls

**Web access, tests, and docs:**

- [ ] Register every new command once with `core.Command` / `core.CommandRequired` (see "Adding New Commands" below); call `rt.EmitCacheInvalidation(...)` for mutations
- [ ] Use `platform.SilentCommand()` for background processes to avoid Windows console flashes
- [ ] Add the user's extra CLI args (`cli_extra_args`, `proc.BuildExtraArgs`) at every chat and one-shot spawn site, and list the backend's reserved flags (`docs/developer/cli-extra-args.md`)
- [ ] Add Go tests for parsing, default backend resolution, cancellation, one-shot JSON extraction, and auth/login (a fake CLI script in the test, as in `internal/chat/claude/fake_test.go`)
- [ ] Add TS/component/E2E tests for preferences, auth/login UI, execution mode normalization, backend selection, plan approval, cancellation, and magic prompt overrides
- [ ] Update developer docs, user docs, troubleshooting, and all comments that list supported backends

#### Per-Project Worktrees Location

Projects have an optional `worktrees_dir` field that overrides the default `~/jean` base directory for worktree creation.

- **Go**: `Project.WorktreesDir *string` (`json:"worktrees_dir"`) in `internal/projects/types.go`
- **TypeScript**: `Project.worktrees_dir` in `src/types/projects.ts`
- **Path resolution**: `projects.ProjectWorktreesDir(projectName, customBaseDir)` in `internal/projects/storage.go`
  - When set → `<dir>/<project-name>/<worktree-name>`
  - When empty → `~/jean/<project-name>/<worktree-name>`
  - The `<project-name>` subdirectory is always appended to prevent collisions when multiple projects share the same custom base dir
- **UI**: "Worktrees Location" section in `src/components/projects/panes/GeneralPane.tsx` (Browse + Save + Reset)
- **Saved via**: `update_project_settings` command, `worktreesDir` arg: absent = not updating, empty string = clear, value = set

#### Adding New Commands (Web Access Dispatch)

One registry (`core.Dispatch` in `internal/core/dispatch.go`) serves the desktop MyGo bridge and the WebSocket server. Register a command once; it works in both. There is no second registration.

```go
// In the module package, e.g. internal/projects/commands.go
func init() {
	core.CommandRequired("my_new_command", []string{"worktree_id", "name"}, myNewCommand)
}

type myNewCommandArgs struct {
	WorktreeID string  `json:"worktreeId"` // camelCase tags only
	Name       string  `json:"name"`
	Model      *string `json:"model"`      // optional
}

func myNewCommand(ctx context.Context, rt *core.Runtime, a myNewCommandArgs) (*Result, error) {
	// ...
	rt.EmitCacheInvalidation("sessions", "session") // if other clients must refresh
	return result, nil
}
```

**Registration helpers** (`internal/core/dispatch.go`):

- `core.Command(name, fn)` — typed handler; args decode from JSON, the result encodes to JSON
- `core.CommandRequired(name, requiredSnakeKeys, fn)` — same, and returns `Missing field: <key>` when a required key is absent or `null`
- `core.CommandLocal(name, fn)` / `core.RegisterLocal(name, h)` — desktop-only commands (dialogs, clipboard, window, opener). Put them under `internal/desktop/...`. Over WebSocket they answer `Unknown command`
- `core.Register(name, h)` — raw handler that gets `json.RawMessage`

**Checklist for new commands:**

- [ ] Register the command in an `init()` of its package
- [ ] If the package is new, add a blank import in `internal/modules/modules.go` (desktop-only packages: in `cmd/jean/main.go`)
- [ ] Use camelCase `json` tags on the argument struct
- [ ] Call `rt.EmitCacheInvalidation()` if the command mutates data that other clients should refresh
- [ ] Never start goroutines from `init()`. Use `core.OnStart(fn)` for pollers and startup scans, and `core.OnStop(fn)` for exit cleanup
