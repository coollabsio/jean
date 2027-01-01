# Performance Patterns

### The `getState()` Pattern (Critical)

**Problem**: Subscribing to frequently-changing store data in component callbacks causes render cascades.

**Solution**: Subscribe only to data that should trigger re-renders. For callbacks that need current state, use `getState()`.

```typescript
// ❌ BAD: Causes render cascade on every keystroke
const { currentFile, isDirty, saveFile } = useEditorStore()

const handleSave = useCallback(() => {
  if (currentFile && isDirty) {
    void saveFile()
  }
}, [currentFile, isDirty, saveFile]) // Re-creates on every change!

// ✅ GOOD: No cascade, stable callback
const { setEditorContent } = useEditorStore() // Only subscribe to needed actions

const handleSave = useCallback(() => {
  const { currentFile, isDirty, saveFile } = useEditorStore.getState()
  if (currentFile && isDirty) {
    void saveFile()
  }
}, []) // Stable dependency array
```

### When to Use `getState()` Pattern

1. **In useCallback dependencies**: When you need current state but don't want re-renders
2. **In event handlers**: For accessing latest state without subscriptions
3. **In useEffect with empty deps**: When you need current state on mount only
4. **In async operations**: When state might change during execution

### Store Subscription Optimization

```typescript
// ❌ BAD: Object destructuring triggers re-renders
const { currentFile } = useEditorStore()

// ✅ GOOD: Primitive selectors only change when needed
const hasCurrentFile = useEditorStore(state => !!state.currentFile)
const currentFileName = useEditorStore(state => state.currentFile?.name)
```

### CSS Visibility vs Conditional Rendering

For stateful UI components (like `react-resizable-panels`), use CSS visibility:

```typescript
// ❌ BAD: Conditional rendering breaks stateful components
{sidebarVisible ? <ResizablePanel /> : null}

// ✅ GOOD: CSS visibility preserves component tree
<ResizablePanel className={sidebarVisible ? '' : 'hidden'} />
```

### Strategic React.memo Placement

Use React.memo to break render cascades at component boundaries:

```typescript
// ✅ GOOD: Breaks cascade propagation
const EditorArea = React.memo(({ panelVisible }) => {
  // Component only re-renders when panelVisible changes
  // Not affected by parent re-renders from unrelated state
})
```

---

### Store no-op guards on hot UI paths

Zustand `set()` notifies subscribers even for logically unchanged values. On hot app surfaces (sidebar rows, chat session state, modal visibility, canvas state), guard primitive/record setters before allocating new objects:

```typescript
set(state => (state.modalOpen === open ? state : { modalOpen: open }))
```

For per-session/worktree records, preserve existing object references when the target value is unchanged. This is especially important for selectors used by `ChatWindow`, `WorktreeItem`, and `ProjectCanvasView`.

### Sidebar row selectors should return primitives

Rows rendered many times (for example `WorktreeItem`) should not subscribe to full global maps like `activeToolCalls`, `sessionWorktreeMap`, or `sendingSessionIds` unless they render the whole map. Prefer a selector that computes and returns the row's primitive status:

```typescript
const isWaiting = useChatStore(state => {
  for (const [sessionId, calls] of Object.entries(state.activeToolCalls)) {
    if (state.sessionWorktreeMap[sessionId] !== worktreeId) continue
    if (calls.some(isWaitingCall)) return true
  }
  return false
})
```

This still re-evaluates on store updates, but unaffected rows avoid re-rendering because their selected boolean remains equal.

### Lazy project data queries

Sidebar rows may render for every project, but they must not load every
project's worktrees or sessions. Use the lightweight project-list summary for
row affordances such as worktree counts and base-session presence. Gate the
full worktree query behind the selected/expanded project, and keep session-list
bootstrap in the project canvas only.

Global indicators should use scalar or summary commands. For example, the
unread badge uses a count-only query; the full cross-project session query is
enabled only while the unread popover is open. TanStack Query garbage
collection is not a substitute for `enabled`: an active observer keeps its
data live regardless of `gcTime`.

When a view creates one query definition per worktree, memoize that definitions
array from the worktree list. Streaming/store updates can re-render the view
without changing the worktree list; rebuilding every `queryKey` and `queryFn`
in that path adds avoidable query-observer diffing.

Unread counts should read compact `SessionUnreadSummary` values from the
worktree session index. Session metadata remains authoritative and updates the
summary only when unread-relevant state changes; indexes written by older
versions are migrated lazily by the count command. This keeps the normal badge
path from deserializing every session's run history while preserving the full
session query for the popover.

### Lazy views and modals

Modals, views, and large surfaces load with `lazyWithPreload`
(`src/lib/lazy-preload.ts`) and are fetched when the app is idle with
`preloadWhenIdle`. A lazy chunk renders only after all of its static imports
have loaded, so a view must not statically import a surface that it only
shows on request. `ProjectCanvasView` imports `SessionChatModal` lazily (it
holds the whole chat window), and `ChatWindow` imports the terminal surfaces
(xterm) lazily. Before this, the canvas waited for about 3 MB of JS. To get
such a surface early, request it right after the view's own import (see
`MainWindowContent`), not before it.

Icons that only lazy code uses go into one lazy `icons` chunk
(`manualChunks` in `vite.config.ts`). Without it, Rollup makes a tiny shared
chunk per icon group, and a lazy view waits for dozens of requests (about 40%
of its chunks). `findBootIcons` keeps the icons that boot code imports by name
in the entry. If boot starts to load the `icons` chunk, the build warns
(`jean-icons-chunk-check`). Then find the import that `findBootIcons` misses.

### Streamed reply text

Backends send reply text as `chat:chunk` deltas, and the chat store always
holds all of it. The view shows it by finished paragraph, for every backend:
`PacedStreamingTicker` hides the unfinished end of the last text block
(`holdUnfinishedText` in `src/lib/streaming-paragraphs.ts`). A list item, a
table row, and a closed code block also count as finished. Unfinished text
shows after 1.5 s without new text, when a tool call follows, or when only a
Monitor keeps the run open. Do not add pacing to a backend.

Claude sends each text twice: as `stream_event` deltas, then in the complete
`assistant` message. The tailer (`textStream` in `internal/chat/claude/tail.go`)
emits the deltas, and the complete message adds only what was not shown.

### Session history loads

`get_session` and `load_older_session_messages` rebuild chat history from run
logs (`store.LoadSessionMessagesWindow`). A long session holds hundreds of MB
of JSONL, and every run end, reconnect, and other-client refresh loads
history again. Four rules keep this cheap:

- Do not decode lines that history does not use. The Claude parser skips
  `stream_event` lines before the JSON decode (they are most lines of a run).
  It keeps the raw delta lines of the one text block that has no complete
  message yet, and decodes them only to build a message (`partialText`).
- Parse a finished run once. `parsedRuns` (`internal/chat/store/runcache.go`)
  is an in-memory LRU of parsed assistant messages, keyed by log path and
  checked against the log's size and modification time and the run entry.
  A parser must stay a pure function of
  the log lines and the run entry, or the cache serves stale history.
- Continue the parse of a run that still streams. One Claude run can stream
  for hours and write 150 MB. `parseClaudeRunLog`
  (`internal/chat/store/runparse.go`) keeps the `claudeRunParser` of a log over
  1 MB with its offset, so a load reads only the new lines. Other backends
  parse the whole log of an unfinished run on each load.
- Encode nested model types in one pass. A type in `internal/chat/model`
  that needs custom encoding implements `MarshalJSONTo(*jsontext.Encoder)`
  and writes through `marshalTo`, not `MarshalJSON`. The bytes that a
  `MarshalJSON` method returns are validated and copied again by every
  enclosing level, which made a session encode about 3x slower.

`BenchmarkRealSessionLoad` (`internal/chat/store/real_data_bench_test.go`)
measures these paths on copies of real sessions.

The client also keeps the bytes small, because a phone gets them over one
WebSocket. A long autonomous run can hold thousands of tool calls, and one
session measured 39 MB:

- A session opens with its latest run only. Older runs load 10 at a time
  when the view comes within 800 px of the top, or when the loaded runs do
  not fill the view (`useLoadOlderRuns`, `loadOlderSessionRuns`). A "Load
  earlier messages" button at the top does the same. Chat search finds only
  the loaded runs.
- A cached session never loads its full history again. `loadSession`
  (`src/services/chat.ts`) loads the newest run (`limit: 1`, then 10) and
  `mergeSessionTail` (`src/services/session-tail.ts`) puts it in place of the
  cached copy of that run, matched by the run's prompt id. The full history
  loads only when the cache misses more runs than the longest tail. The
  reconnect resync uses the same merge and does not refetch a session that
  it merged.
- The app sends `previewToolOutputs: true`. Long outputs of tools that only
  show text (Bash, Read, Grep, Glob, WebFetch, `mcp__*`) then come as a short
  head and tail with `full_output_length`. `ToolOutputText` loads the rest
  with `get_tool_call_output` when the user asks for it. Tools whose output
  the client parses (agent reports, questions, file changes) always come in
  full. MCP clients (`read_session_messages`) get no tool inputs or outputs,
  only a count per tool, unless they send `detail: "full"`.
- The app sends `holdBackSubagentCalls: true`. One turn that runs many
  subagents can hold 10,000 calls under a few collapsed Agent rows (35 MB with
  previews). `model.HoldBackSubagentCalls` leaves these calls and their blocks
  out, and sets `sub_tool_count` on the Agent call. `useSubagentToolCalls`
  loads them with `get_subagent_tool_calls` when the row opens. Calls that the
  client reads elsewhere stay in the message (file changes, questions, todos,
  nested agents, `mcp__jean*`), and so do calls without a result. Do not count
  `tool_calls` for a label: use `countToolCalls`.
- `/api/init` sends the same: the latest run, previews, and no held-back calls
  (`sessions.TrimHistory`).
- A running turn sends the same previews: `Events.ToolResult` cuts the
  `chat:tool_result` output and sets `full_output_length`. It finds the tool
  name in the live reply (`store.LiveToolCall`), which also keeps the full
  output for `get_tool_call_output` until the run log has it. A run with no
  live reply (a run recovered after a restart) sends full outputs.

### Git-status polling and cache writes

`get_branch_status` runs several Git subprocesses and must not be launched more
than once for the same worktree at a time. Background polling and project
bootstrap use the per-worktree single-flight helper; a duplicate request skips
its work because the in-flight request will emit the result.

Project bootstrap keeps its worker pool bounded and sends completed statuses to
one coordinator, which writes the cached Git values to `projects.json` once per
batch. Individual cached-status updates compare supplied values with the
stored values before saving or emitting project-cache invalidation. Frontend
status listeners use the same meaningful fields and ignore `checked_at`-only
events. Bootstrap events carry a cache-persisted marker so they do not trigger
a second frontend write, preventing stable polling from causing React
notifications and disk writes.

Non-active worktrees are refreshed by sweeps in `internal/background/manager.go`.
Every 2 minutes the git status sweep refreshes every listed worktree, with 4
workers. Every 5 minutes the PR sweep refreshes every listed PR, with 2 workers,
through the GitHub quota guard. Each sweep runs on its own goroutine behind an
in-flight flag, so it never delays active-worktree polling or overlaps its
previous run. Both sweeps use `forEachBounded`, and `fetch_worktrees_status`
(`internal/projects/gitstatus.go`) uses its own worker cap. Both caps keep fd
usage flat.

Polling pauses only when every UI client has blurred. Focus and the selected
(active) worktree are tracked per client (`UiClient`): the native window and
each WebSocket connection. Each focused client's active worktree gets fast
polling (git every 10s, PR every 30s), once per worktree even when several
clients select it. A blurred client's worktree falls back to the sweeps. A
closed connection drops both its focus and its active worktree. Before any
client reports focus, polling runs for every client's active worktree, which
covers a headless server with no UI attached yet.

The global sweep list should be limited to worktrees with no cached status yet,
recent user activity, cached local/unpushed changes, or an open PR. Clean,
inactive worktrees are refreshed when their project is opened instead of being
polled continuously in the background.

### Terminal renderer retention

`TerminalPanel` should mount the active worktree's terminal surface only. The
terminal store can retain logical tab metadata, but inactive xterm/Ghostty DOM
surfaces should be detached when switching worktrees. Detached, non-running
renderers are capped by `MAX_DETACHED_TERMINAL_INSTANCES`; running PTYs are
rehydrated later, but their detached renderer is evicted after
`RUNNING_RENDERER_IDLE_MS`. The logical PTY stays alive and output received
while it is detached is retained in the bounded `DETACHED_OUTPUT_BUFFER_CHARS`
buffer; the visible screen is snapshotted before disposal so a quiet prompt is
not recreated as a blank terminal. Keep renderer scrollback bounded with
`TERMINAL_SCROLLBACK_LINES` so output-heavy shells do not grow their
browser-side buffers indefinitely.

### Canvas rows: no `content-visibility`

Do not put `content-visibility: auto` on project canvas rows. WebKit (iOS
Safari, macOS WKWebView) sometimes does not paint a skipped row again when it
comes back into view, for example after the worktree modal closes. The row then
shows as an empty gap. See https://bugs.webkit.org/show_bug.cgi?id=264989 and
https://bugs.webkit.org/show_bug.cgi?id=281570.

### Mobile title bar: own compositing layer

On mobile, the title bar is in the layout flow with an opaque background, not
an absolute overlay above the content, and it has `will-change: transform`.
iOS WebKit can stop painting an overlay above the scrolling worktree list (or
only its SVG icons), until the bar re-renders. Keep the bar's content stable
too: the Details button always shows on the mobile worktree list (with MCP
Servers in its menu), so it does not come and go when CLI status queries
refetch.

Canvas session-card derivation is cached by immutable session object and
session-specific live-state entries. An update for one session therefore does
not rescan message history for every other worktree, and the weak cache keys do
not retain sessions after their query data is released.

Canvas rows keep their DOM nodes mounted for drag-and-drop and keyboard
navigation, but Git-status queries and run-terminal subscriptions are gated by
an `IntersectionObserver` with a small look-ahead margin. Rows far outside the
viewport therefore do not keep per-row live observers or terminal-store scans
active; status data remains in the query cache and is read immediately when a
row becomes visible again. Event-backed Git-status entries use the same
two-minute inactive cache horizon as session data so status for abandoned
projects is not retained indefinitely.

### Session and worktree state cleanup

Closing a session must remove every session-keyed record in the
chat store, including drafts, streaming blocks, queues, permissions, review
results, model settings, and status flags. Worktree lifecycle cleanup also
removes session-to-worktree mappings, paths, loading state, terminal metadata,
auto-open/auto-investigate markers, and session scroll snapshots. Keep this in
centralized idempotent cleanup actions so deletion events received from another
client cannot leave stale state behind. Remove the corresponding TanStack
Query session caches at the same lifecycle boundary; invalidation alone keeps
the old payload in memory until garbage collection.
