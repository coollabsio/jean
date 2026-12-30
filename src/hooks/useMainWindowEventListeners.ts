import { useEffect, useRef } from 'react'
import { listen, listenLocal, invoke } from '@/lib/transport'
import { isNativeApp, hasBackend } from '@/lib/environment'
import { notify } from '@/lib/notifications'
import { useQueryClient, type QueryClient } from '@tanstack/react-query'
import { useUIStore } from '@/store/ui-store'
import { currentRightPanelWorktreeId } from '@/lib/right-panel'
import { useProjectsStore } from '@/store/projects-store'
import { useChatStore } from '@/store/chat-store'
import { isPanelTerminal, useTerminalStore } from '@/store/terminal-store'
import { useBrowserStore } from '@/store/browser-store'
import { projectsQueryKeys } from '@/services/projects'
import { magicQueryKeys } from '@/services/magic'
import { orbitQueryKeys } from '@/services/orbit'
import {
  chatQueryKeys,
  restoreReturnedQueuedMessage,
  subSessionWorktreesKey,
} from '@/services/chat'
import { MCP_SERVERS_KEY } from '@/services/mcp'
import { claudeCliQueryKeys } from '@/services/claude-cli'
import type {
  AllSessionsResponse,
  QueuedMessage,
  Session,
  WorktreeSessions,
} from '@/types/chat'
import type { RecentWorktreeItem, ReviewJob } from '@/types/projects'
import {
  isSessionCurrentlyViewed,
  notifySessionNeedsAttention,
} from '@/lib/session-notifications'
import { markSessionOpenedWhenSeen } from '@/lib/session-read'
import { refreshRecentWorktrees } from '@/lib/recent-worktree-cache'
import { disposeTerminal, startHeadless } from '@/lib/terminal-instances'
import { toast } from 'sonner'
import { useCommandContext } from './use-command-context'
import { useLatestRef } from './useLatestRef'
import { usePreferences, preferencesQueryKeys } from '@/services/preferences'
import type { AppPreferences } from '@/types/preferences'
import { playWaitingSound } from '@/lib/sounds'
import { logger } from '@/lib/logger'
import {
  eventToShortcutString,
  isModKeyEvent,
  DEFAULT_KEYBINDINGS,
  KEYBINDING_DEFINITIONS,
  type KeybindingAction,
  type KeybindingsMap,
} from '@/types/keybindings'
import { installWindowKeyboardFocusRestore } from '@/lib/restore-keyboard-focus'
import { useIsMobile } from '@/hooks/use-mobile'
import { openWorktreeDraftForSelectedProject } from '@/components/chat/open-worktree-draft'
import { normalizeReleaseNotes } from '@/lib/app-update'

/** `updater_check` result (desktop command contract, docs/go-rewrite/PLAN.md). */
interface AppUpdate {
  version: string
  notes: string | null
  date: string | null
  manual: boolean
}

const PLAN_DIALOG_APPROVAL_ACTIONS = new Set<KeybindingAction>([
  'approve_plan',
  'approve_plan_yolo',
  'approve_plan_clear_context',
  'approve_plan_clear_context_build',
  'approve_plan_worktree_build',
  'approve_plan_worktree_yolo',
])

interface RunEnvironmentStartedEvent {
  worktreeId: string
  terminalId: string
  command: string
}

export function handleRunEnvironmentStarted(
  payload: RunEnvironmentStartedEvent
): void {
  useTerminalStore
    .getState()
    .registerStartedRun(payload.worktreeId, payload.terminalId, payload.command)
}

export function shouldLetPlanDialogHandleAction(
  action: KeybindingAction,
  planDialogOpen: boolean
): boolean {
  return planDialogOpen && PLAN_DIALOG_APPROVAL_ACTIONS.has(action)
}

/** Native undo/redo chords, owned by focused text fields (issue #777). */
const TEXT_EDITING_SHORTCUTS = new Set([
  'mod+z',
  'mod+shift+z', // Redo on macOS
  'mod+y', // Redo on Windows and Linux
])

export function shouldLetEditableHandleShortcut(
  shortcut: string,
  target: EventTarget | null
): boolean {
  if (!TEXT_EDITING_SHORTCUTS.has(shortcut)) return false
  return (
    target instanceof HTMLInputElement ||
    target instanceof HTMLTextAreaElement ||
    (target instanceof HTMLElement && target.isContentEditable === true)
  )
}

/** Shift+Tab toggles Plan only from the composer, not from the rest of the app. */
export function isChatComposerTarget(target: EventTarget | null): boolean {
  return (
    target instanceof Element && target.closest('[data-chat-input]') !== null
  )
}

export function shouldLetChatInputHandleAction(
  action: KeybindingAction,
  target: EventTarget | null,
  planDialogOpen: boolean
): boolean {
  if (action === 'next_session' || action === 'previous_session') {
    // Cmd/Ctrl+Arrow moves the caret in text fields. Switch sessions only
    // when the caret already sits at the edge of the text in that direction,
    // so the first press moves the caret and the next press switches.
    return canCaretMove(target, action === 'next_session' ? 'end' : 'start')
  }
  return (
    action === 'approve_plan' &&
    !planDialogOpen &&
    target instanceof Element &&
    // Other fields that send on Cmd/Ctrl+Enter (e.g. GitHub comments) opt in
    target.closest('[data-chat-input], [data-mod-enter-submit]') !== null
  )
}

function canCaretMove(
  target: EventTarget | null,
  toward: 'start' | 'end'
): boolean {
  if (
    target instanceof HTMLInputElement ||
    target instanceof HTMLTextAreaElement
  ) {
    const { selectionStart, selectionEnd, value } = target
    // Inputs without selection support (e.g. type="number") cannot report a
    // caret, so keep the old rule: any text means the field owns the key.
    if (selectionStart === null || selectionEnd === null) {
      return value.length > 0
    }
    if (selectionStart !== selectionEnd) return true
    return toward === 'start' ? selectionStart > 0 : selectionEnd < value.length
  }
  return (
    target instanceof HTMLElement &&
    target.isContentEditable === true &&
    (target.textContent ?? '').length > 0
  )
}

/** Cmd/Ctrl+1-9 opens Inbox sessions while the sidebar shows Inbox rows. */
export function isRecentSessionsShortcutActive(): boolean {
  return (
    useUIStore.getState().leftSidebarVisible &&
    useProjectsStore.getState().inboxHasRows
  )
}

const NATIVE_ONLY_ACTIONS = new Set(
  KEYBINDING_DEFINITIONS.filter(d => d.nativeOnly).map(d => d.action)
)

/** Web access leaves native-only shortcuts to the browser. */
export function withoutUnsupportedKeybindings(
  keybindings: KeybindingsMap,
  native: boolean
): KeybindingsMap {
  if (native) return keybindings
  return Object.fromEntries(
    Object.entries(keybindings).filter(
      ([action]) => !NATIVE_ONLY_ACTIONS.has(action as KeybindingAction)
    )
  )
}

export function findKeybindingAction(
  shortcut: string,
  keybindings: KeybindingsMap
): KeybindingAction | null {
  for (const [action, binding] of Object.entries(keybindings)) {
    if (
      binding &&
      Object.hasOwn(DEFAULT_KEYBINDINGS, action) &&
      binding === shortcut
    )
      return action as KeybindingAction
  }

  return null
}

export function useWindowKeyboardFocusRestore() {
  const isMobile = useIsMobile()

  useEffect(() => {
    if (!isNativeApp() || isMobile) return
    return installWindowKeyboardFocusRestore({
      subscribeToNativeFocus: async handler => {
        const { onWindowFocusChanged } = await import('@/lib/native-window')
        return onWindowFocusChanged(handler)
      },
    })
  }, [isMobile])
}

/**
 * Keybindings that intentionally re-fire while a key is held (OS key-repeat).
 * Everything else is one-shot: a held Ctrl+W must not cascade-close terminals
 * or sessions (GitHub issue #56).
 */
const KEYBINDING_ACTIONS_ALLOWING_REPEAT = new Set<KeybindingAction>([
  'scroll_chat_up',
  'scroll_chat_down',
  'scroll_chat_up_medium',
  'scroll_chat_down_medium',
  'scroll_chat_up_small',
  'scroll_chat_down_small',
  'next_session',
  'previous_session',
  'next_recent_session',
  'previous_recent_session',
])

/** Whether OS key-repeat should re-execute this keybinding action. */
export function allowsKeybindingRepeat(action: KeybindingAction): boolean {
  return KEYBINDING_ACTIONS_ALLOWING_REPEAT.has(action)
}

/**
 * Apply backend `cache:invalidate` keys to the React Query client.
 * Shared by the debounced multi-client sync listener.
 *
 * `sessions` also invalidates the finished/unread badge and popover queries,
 * which are intentionally outside the normal per-worktree cache.
 */
export function applyCacheInvalidationKeys(
  queryClient: QueryClient,
  keys: Iterable<string>
): void {
  for (const key of keys) {
    switch (key) {
      case 'sessions':
        queryClient.invalidateQueries({
          queryKey: chatQueryKeys.all,
        })
        // UnreadBell / useUnreadCount read from this separate key.
        queryClient.invalidateQueries({
          queryKey: ['all-sessions'],
        })
        queryClient.invalidateQueries({
          queryKey: chatQueryKeys.unreadSessionCount(),
        })
        refreshRecentWorktrees(queryClient)
        break
      case 'recent-worktrees':
        refreshRecentWorktrees(queryClient)
        break
      case 'agents':
        queryClient.invalidateQueries({ queryKey: ['agents'] })
        break
      case 'unread-sessions':
        // A new run started: the session is no longer "finished".
        queryClient.invalidateQueries({
          queryKey: chatQueryKeys.unreadSessionCount(),
        })
        queryClient.invalidateQueries({ queryKey: ['all-sessions'] })
        break
      case 'sub-sessions':
        queryClient.invalidateQueries({
          queryKey: subSessionWorktreesKey,
        })
        break
      case 'mcp-servers':
        // claude.ai connectors / plugin servers found by `claude mcp list`.
        queryClient.invalidateQueries({ queryKey: [MCP_SERVERS_KEY] })
        break
      case 'projects':
        queryClient.invalidateQueries({
          queryKey: projectsQueryKeys.all,
        })
        // Native sidebar also reads the multi-server project list.
        queryClient.invalidateQueries({
          queryKey: ['multi-server', 'projects'],
        })
        queryClient.invalidateQueries({ queryKey: magicQueryKeys.all })
        break
      case 'preferences':
        queryClient.invalidateQueries({
          queryKey: ['preferences'],
        })
        queryClient.invalidateQueries({ queryKey: magicQueryKeys.all })
        // Global Orbit URL/token changes from another client.
        queryClient.invalidateQueries({ queryKey: orbitQueryKeys.all })
        break
      case 'magic':
        queryClient.invalidateQueries({ queryKey: magicQueryKeys.all })
        break
      case 'ui-state':
        queryClient.invalidateQueries({
          queryKey: ['ui-state'],
        })
        break
      case 'claude-usage':
        queryClient.invalidateQueries({
          queryKey: claudeCliQueryKeys.usage(),
        })
        break
      case 'contexts':
        queryClient.invalidateQueries({
          queryKey: ['contexts'],
        })
        queryClient.invalidateQueries({
          queryKey: ['saved-contexts'],
        })
        // Issue contexts linked to a session (MCP `link_session_issue`).
        queryClient.invalidateQueries({
          queryKey: ['github', 'loaded-contexts'],
        })
        break
      case 'secret-request':
        queryClient.invalidateQueries({ queryKey: ['secret-request'] })
        break
      case 'diff-viewed':
        queryClient.invalidateQueries({ queryKey: ['diff-viewed'] })
        break
    }
  }
}

/**
 * Collect backend invalidation keys for 250ms, then apply them once. The
 * window starts at the first key and later keys do not extend it: with many
 * running sessions the events never stop, and the UI would not refresh.
 */
export function createCacheInvalidationBatch(queryClient: QueryClient) {
  const pendingKeys = new Set<string>()
  let timer: ReturnType<typeof setTimeout> | undefined
  return {
    add(keys: string[]) {
      for (const key of keys) pendingKeys.add(key)
      timer ??= setTimeout(() => {
        timer = undefined
        const keysToApply = [...pendingKeys]
        pendingKeys.clear()
        applyCacheInvalidationKeys(queryClient, keysToApply)
      }, 250)
    },
    stop() {
      clearTimeout(timer)
      timer = undefined
    },
  }
}

/**
 * Optimistically apply a session rename across all React Query caches that
 * display session names (tab bar, ProjectCanvas with-counts, all-sessions bell).
 * Used by the `session-renamed` event so web clients update immediately without
 * waiting for a refetch race against concurrent chat:done cache writes.
 */
export function applySessionRenamedToCaches(
  queryClient: QueryClient,
  worktreeId: string,
  sessionId: string,
  newName: string
): void {
  const patchWorktreeSessions = (
    old: WorktreeSessions | undefined
  ): WorktreeSessions | undefined => {
    if (!old) return old
    let changed = false
    const sessions = old.sessions.map(session => {
      if (session.id !== sessionId || session.name === newName) return session
      changed = true
      return { ...session, name: newName }
    })
    return changed ? { ...old, sessions } : old
  }

  queryClient.setQueryData<WorktreeSessions>(
    chatQueryKeys.sessions(worktreeId),
    patchWorktreeSessions
  )
  // ProjectCanvasView uses the with-counts variant — update it directly so the
  // dashboard list renames even before the invalidate refetch completes.
  queryClient.setQueryData<WorktreeSessions>(
    [...chatQueryKeys.sessions(worktreeId), 'with-counts'],
    patchWorktreeSessions
  )
  queryClient.setQueryData<Session>(chatQueryKeys.session(sessionId), old => {
    if (!old || old.name === newName) return old
    return { ...old, name: newName }
  })
  queryClient.setQueriesData<AllSessionsResponse>(
    { queryKey: ['all-sessions'] },
    old => {
      if (!old) return old
      let changed = false
      const entries = old.entries.map(entry => {
        let entryChanged = false
        const sessions = entry.sessions.map(session => {
          if (session.id !== sessionId || session.name === newName)
            return session
          entryChanged = true
          changed = true
          return { ...session, name: newName }
        })
        return entryChanged ? { ...entry, sessions } : entry
      })
      return changed ? { ...old, entries } : old
    }
  )
  queryClient.setQueriesData<{ items: RecentWorktreeItem[] }>(
    { queryKey: ['recent-worktrees'] },
    old => {
      if (!old) return old
      let changed = false
      const items = old.items.map(item => {
        if (item.session.id !== sessionId || item.session.name === newName) {
          return item
        }
        changed = true
        return { ...item, session: { ...item.session, name: newName } }
      })
      return changed ? { ...old, items } : old
    }
  )
}

/**
 * Apply a native-terminal lifecycle event to the chat store.
 *
 * Terminal sessions have no run transcript, so these events are the only thing
 * driving their status: `working` on prompt submit, `attention` when the CLI
 * finishes or asks for permission, `idle` when the CLI exits but the terminal
 * stays open. Attention mirrors `chat:done` — sound always, OS banner unless the
 * user is already looking at this session.
 */
export function applyTerminalLifecycleEvent(
  kind: 'working' | 'idle' | 'attention',
  payload: { sessionId?: string } | undefined,
  queryClient: QueryClient
): void {
  const sessionId = payload?.sessionId
  if (!sessionId) return

  const store = useChatStore.getState()
  if (kind === 'working') {
    store.addSendingSession(sessionId)
    store.setWaitingForInput(sessionId, false)
    return
  }

  store.removeSendingSession(sessionId)
  store.setWaitingForInput(sessionId, kind === 'attention')
  if (kind !== 'attention') return

  const prefs = queryClient.getQueryData<AppPreferences>(
    preferencesQueryKeys.preferences()
  )
  playWaitingSound(prefs)
  if (prefs?.desktop_notifications_enabled === false) return
  notifySessionNeedsAttention(
    sessionId,
    'Needs your input',
    queryClient.getQueryData<Session>(chatQueryKeys.session(sessionId))?.name
  )
}

export function shouldAllowKeybindingThroughOpenOverlay(
  action: KeybindingAction | null,
  uiState: ReturnType<typeof useUIStore.getState>
): boolean {
  // The command palette and the Issues & PRs view are dialogs themselves; their
  // shortcut must close them again.
  if (
    (action === 'open_command_palette' && uiState.commandPaletteOpen) ||
    (action === 'open_github_view' && uiState.githubViewOpen)
  ) {
    return true
  }

  // GitDiffModal is intentionally a full-screen workflow overlay, but users
  // still need the global "Open in..." picker from there (Cmd/Ctrl+O).
  if (
    uiState.sessionChatModalOpen &&
    (action === 'toggle_zen_mode' || action === 'clear_session_context')
  ) {
    return true
  }

  return action === 'open_in_modal' && uiState.gitDiffModalOpen
}

export function hasBlockingOpenOverlay(): boolean {
  return !!document.querySelector(
    '[role="dialog"][data-state="open"]:not([data-terminal-host]), [role="alertdialog"][data-state="open"], [role="menu"][data-state="open"], [role="listbox"][data-state="open"]'
  )
}

function getFocusedTerminalElement(): HTMLElement | null {
  const activeElement = document.activeElement
  if (!(activeElement instanceof HTMLElement)) return null

  return activeElement.closest('.xterm, [data-terminal-emulator]')
}

export function isPlainSessionTerminalFocused(): boolean {
  return !!getFocusedTerminalElement()?.closest(
    '[data-terminal-surface="session"]'
  )
}

export function blurFocusedTerminalForShortcut(): boolean {
  const terminalElement = getFocusedTerminalElement()
  if (!terminalElement) return false

  const activeElement = document.activeElement
  if (activeElement instanceof HTMLElement) {
    activeElement.blur()
  }

  document.body.focus({ preventScroll: true })
  return true
}

export function getTerminalShortcutWorktreeId(): string | null {
  if (!getFocusedTerminalElement()) return null

  const uiState = useUIStore.getState()
  const chatState = useChatStore.getState()
  const terminalState = useTerminalStore.getState()

  const worktreeId = uiState.sessionChatModalOpen
    ? (uiState.sessionChatModalWorktreeId ?? chatState.activeWorktreeId)
    : chatState.activeWorktreeId

  if (!worktreeId) return null

  const terminalOpen =
    terminalState.terminalPanelOpen[worktreeId] ||
    terminalState.modalTerminalOpen[worktreeId]

  return terminalOpen ? worktreeId : null
}

export function addTerminalTabForShortcut(): boolean {
  const worktreeId = getTerminalShortcutWorktreeId()
  if (!worktreeId) return false

  useTerminalStore.getState().addTerminal(worktreeId)
  return true
}

export function closeActiveTerminalTabForShortcut(): boolean {
  const worktreeId = getTerminalShortcutWorktreeId()
  if (!worktreeId) return false

  const terminalStore = useTerminalStore.getState()
  const activeTerminalId = terminalStore.activeTerminalIds[worktreeId]

  if (!activeTerminalId) return true

  // Running PTYs need an explicit confirm (issue #56). TerminalView listens
  // for this event and opens the same dialog as the tab close button.
  if (terminalStore.runningTerminals.has(activeTerminalId)) {
    window.dispatchEvent(
      new CustomEvent('confirm-close-terminal', {
        detail: { worktreeId, terminalId: activeTerminalId },
      })
    )
    return true
  }

  invoke('stop_terminal', { terminalId: activeTerminalId }).catch(() => {
    /* noop */
  })
  disposeTerminal(activeTerminalId)
  terminalStore.removeTerminal(worktreeId, activeTerminalId)

  const remaining = (
    useTerminalStore.getState().terminals[worktreeId] ?? []
  ).filter(isPanelTerminal)
  if (remaining.length === 0) {
    terminalStore.setTerminalPanelOpen(worktreeId, false)
    terminalStore.setTerminalVisibleForWorktree(worktreeId, false)
    terminalStore.setModalTerminalOpen(worktreeId, false)
  }

  return true
}

export function switchActiveTerminalTabByIndexForShortcut(
  index: number
): boolean {
  const worktreeId = getTerminalShortcutWorktreeId()
  if (!worktreeId) return false

  const terminalStore = useTerminalStore.getState()
  const terminals = (terminalStore.terminals[worktreeId] ?? []).filter(
    isPanelTerminal
  )
  const targetTerminal = terminals[index]

  if (targetTerminal) {
    terminalStore.setActiveTerminal(worktreeId, targetTerminal.id)
  }

  return true
}

/**
 * View → Toggle Browser and the `toggle_browser` shortcut: toggles the
 * right panel's Browser tab for the current worktree.
 */
export function toggleBrowserKeybinding(): void {
  const worktreeId = currentRightPanelWorktreeId()
  if (worktreeId) useBrowserStore.getState().toggleModal(worktreeId)
}

/**
 * Main window event listeners - handles global keyboard shortcuts and other app-level events
 *
 * This hook provides a centralized place for all global event listeners, keeping
 * the MainWindow component clean while maintaining good separation of concerns.
 */
// Execute a keybinding action
function executeKeybindingAction(
  action: KeybindingAction,
  commandContext: ReturnType<typeof useCommandContext>,
  queryClient: QueryClient
) {
  // Canvas-only actions: blocked when the session chat modal is open
  const CANVAS_ONLY_ACTIONS = new Set<KeybindingAction>(['focus_canvas_search'])
  if (
    CANVAS_ONLY_ACTIONS.has(action) &&
    useUIStore.getState().sessionChatModalOpen
  ) {
    return
  }

  switch (action) {
    case 'focus_chat_input':
      logger.debug('Keybinding: focus_chat_input')
      window.dispatchEvent(new CustomEvent('focus-chat-input'))
      break
    case 'toggle_left_sidebar': {
      logger.debug('Keybinding: toggle_left_sidebar')
      const { leftSidebarVisible, setLeftSidebarVisible } =
        useUIStore.getState()
      setLeftSidebarVisible(!leftSidebarVisible)
      break
    }
    case 'toggle_file_browser': {
      logger.debug('Keybinding: toggle_file_browser')
      const { fileBrowserVisible, setFileBrowserVisible } =
        useUIStore.getState()
      setFileBrowserVisible(!fileBrowserVisible)
      break
    }
    case 'toggle_zen_mode': {
      logger.debug('Keybinding: toggle_zen_mode')
      useUIStore.getState().toggleZenMode()
      break
    }
    case 'clear_session_context':
      logger.debug('Keybinding: clear_session_context')
      window.dispatchEvent(new CustomEvent('clear-session-context'))
      break
    case 'open_preferences':
      logger.debug('Keybinding: open_preferences')
      commandContext.openPreferences()
      break
    case 'open_commit_modal':
      logger.debug('Keybinding: open_commit_modal')
      commandContext.openCommitModal()
      break
    case 'open_git_diff':
      logger.debug('Keybinding: open_git_diff')
      window.dispatchEvent(new CustomEvent('open-git-diff'))
      break
    case 'execute_run': {
      logger.debug('Keybinding: execute_run')
      if (!hasBackend()) break

      // Skip if git diff modal is open
      const uiStore = useUIStore.getState()
      if (uiStore.gitDiffModalOpen) break

      const chatStore = useChatStore.getState()
      const sessionModalOpen = uiStore.sessionChatModalOpen

      // Resolve target worktree: modal > active worktree > selected worktree (canvas/dashboard)
      const targetWorktreeId =
        sessionModalOpen && uiStore.sessionChatModalWorktreeId
          ? uiStore.sessionChatModalWorktreeId
          : (chatStore.activeWorktreeId ??
            useProjectsStore.getState().selectedWorktreeId)

      // Resolve path: chat store first, then fall back to worktrees query cache (canvas)
      // The path must belong to targetWorktreeId: both go to get_run_scripts.
      let targetWorktreePath = targetWorktreeId
        ? (chatStore.worktreePaths[targetWorktreeId] ??
          (targetWorktreeId === chatStore.activeWorktreeId
            ? chatStore.activeWorktreePath
            : null))
        : null

      if (!targetWorktreePath && targetWorktreeId) {
        const projectId = useProjectsStore.getState().selectedProjectId
        if (projectId) {
          const worktrees = queryClient.getQueryData<
            { id: string; path: string }[]
          >(projectsQueryKeys.worktrees(projectId))
          targetWorktreePath =
            worktrees?.find(w => w.id === targetWorktreeId)?.path ?? null
        }
      }

      if (!targetWorktreeId || !targetWorktreePath) {
        notify('Open a worktree to run', undefined, { type: 'error' })
        break
      }

      const resolvedWorktreePath = targetWorktreePath

      // Always read jean.json from disk. A cached copy stays stale after
      // the branch is updated from latest or Settings saves a new command.
      ;(async () => {
        let runScripts: string[] = []
        try {
          runScripts = await queryClient.fetchQuery<string[]>({
            queryKey: ['run-scripts', targetWorktreeId, resolvedWorktreePath],
            queryFn: () =>
              invoke<string[]>('get_run_scripts', {
                worktreePath: resolvedWorktreePath,
                worktreeId: targetWorktreeId,
              }),
            staleTime: 0,
          })
        } catch {
          runScripts = []
        }

        const firstScript = runScripts?.[0]
        if (!firstScript) {
          const projectId = useProjectsStore.getState().selectedProjectId
          toast.error('No run script configured in jean.json', {
            action: projectId
              ? {
                  label: 'Configure',
                  onClick: () =>
                    useProjectsStore
                      .getState()
                      .openProjectSettings(projectId, 'jean-json'),
                }
              : undefined,
          })
          return
        }

        // Start run
        const terminalId = useTerminalStore
          .getState()
          .startRun(targetWorktreeId, firstScript)

        if (sessionModalOpen) {
          // Modal view: open terminal drawer
          useTerminalStore
            .getState()
            .setModalTerminalOpen(targetWorktreeId, true)
        } else {
          // Canvas view: start PTY headlessly (no terminal UI mounted yet)
          startHeadless(terminalId, {
            worktreeId: targetWorktreeId,
            worktreePath: resolvedWorktreePath,
            command: firstScript,
          })
        }
      })()
      break
    }
    case 'open_in_modal':
      logger.debug('Keybinding: open_in_modal')
      useUIStore.getState().setOpenInModalOpen(true)
      break
    case 'open_magic_modal': {
      logger.debug('Keybinding: open_magic_modal')
      const chatStore = useChatStore.getState()
      const uiStore = useUIStore.getState()
      const { activeWorktreeId, activeWorktreePath } = chatStore

      // Block only when there's no worktree context at all (e.g., project dashboard with nothing selected)
      const selectedWorktreeId = useProjectsStore.getState().selectedWorktreeId
      const worktreeIdToCheck = selectedWorktreeId ?? activeWorktreeId

      if (!worktreeIdToCheck && !activeWorktreePath) {
        notify('Select a worktree to use magic commands', undefined, {
          type: 'error',
        })
        break
      }

      uiStore.setMagicModalOpen(true)
      break
    }
    case 'new_session': {
      // When terminal is focused, CMD+T should create a terminal tab.
      if (addTerminalTabForShortcut()) break
      logger.debug('Keybinding: new_session')
      window.dispatchEvent(
        new CustomEvent('create-new-session', {
          detail: { intent: 'default' },
        })
      )
      break
    }
    case 'open_new_session_modal': {
      logger.debug('Keybinding: open_new_session_modal')
      window.dispatchEvent(
        new CustomEvent('create-new-session', {
          detail: { intent: 'picker' },
        })
      )
      break
    }
    case 'next_session':
      logger.debug('Keybinding: next_session')
      window.dispatchEvent(
        new CustomEvent('switch-session', { detail: { direction: 'next' } })
      )
      break
    case 'previous_session':
      logger.debug('Keybinding: previous_session')
      window.dispatchEvent(
        new CustomEvent('switch-session', { detail: { direction: 'previous' } })
      )
      break
    case 'next_recent_session':
    case 'previous_recent_session':
      window.dispatchEvent(
        new CustomEvent('open-adjacent-recent-session', {
          detail: { direction: action === 'next_recent_session' ? 1 : -1 },
        })
      )
      break
    case 'close_session_or_worktree': {
      // When terminal is focused, CMD+W should close the active terminal tab.
      if (closeActiveTerminalTabForShortcut()) break
      // Default: close session/worktree
      logger.debug('Keybinding: close_session_or_worktree')
      window.dispatchEvent(new CustomEvent('close-session-or-worktree'))
      break
    }
    case 'new_worktree':
      logger.debug('Keybinding: new_worktree')
      window.dispatchEvent(new CustomEvent('create-new-worktree'))
      break
    case 'new_worktree_draft':
      logger.debug('Keybinding: new_worktree_draft')
      openWorktreeDraftForSelectedProject()
      break
    case 'cycle_execution_mode': {
      logger.debug('Keybinding: cycle_execution_mode')
      window.dispatchEvent(new CustomEvent('cycle-execution-mode'))
      break
    }
    case 'approve_plan': {
      logger.debug('Keybinding: approve_plan')
      const planDialogOpen = useUIStore.getState().planDialogOpen
      if (planDialogOpen) break // Let PlanDialog handle it directly
      window.dispatchEvent(new CustomEvent('approve-plan'))
      window.dispatchEvent(new CustomEvent('answer-question'))
      break
    }
    case 'approve_plan_yolo': {
      logger.debug('Keybinding: approve_plan_yolo')
      const planDialogOpenYolo = useUIStore.getState().planDialogOpen
      if (planDialogOpenYolo) break // Let PlanDialog handle it directly
      window.dispatchEvent(new CustomEvent('approve-plan-yolo'))
      break
    }
    case 'deny_permission':
      logger.debug('Keybinding: deny_permission')
      window.dispatchEvent(new CustomEvent('deny-permission'))
      break
    case 'approve_plan_clear_context': {
      logger.debug('Keybinding: approve_plan_clear_context')
      const planDialogOpenClear = useUIStore.getState().planDialogOpen
      if (planDialogOpenClear) break // Let PlanDialog handle it directly
      window.dispatchEvent(new CustomEvent('approve-plan-clear-context'))
      break
    }
    case 'approve_plan_clear_context_build': {
      logger.debug('Keybinding: approve_plan_clear_context_build')
      const planDialogOpenClearBuild = useUIStore.getState().planDialogOpen
      if (planDialogOpenClearBuild) break // Let PlanDialog handle it directly
      window.dispatchEvent(new CustomEvent('approve-plan-clear-context-build'))
      break
    }
    case 'approve_plan_worktree_build': {
      logger.debug('Keybinding: approve_plan_worktree_build')
      const planDialogOpenWtBuild = useUIStore.getState().planDialogOpen
      if (planDialogOpenWtBuild) break
      window.dispatchEvent(new CustomEvent('approve-plan-worktree-build'))
      break
    }
    case 'approve_plan_worktree_yolo': {
      logger.debug('Keybinding: approve_plan_worktree_yolo')
      const planDialogOpenWtYolo = useUIStore.getState().planDialogOpen
      if (planDialogOpenWtYolo) break
      window.dispatchEvent(new CustomEvent('approve-plan-worktree-yolo'))
      break
    }
    case 'focus_canvas_search':
      logger.debug('Keybinding: focus_canvas_search')
      window.dispatchEvent(new CustomEvent('focus-canvas-search'))
      break
    case 'open_unread_sessions':
      logger.debug('Keybinding: open_unread_sessions')
      window.dispatchEvent(new CustomEvent('command:open-unread-sessions'))
      break
    case 'toggle_terminal': {
      logger.debug('Keybinding: toggle_terminal')
      const wid = currentRightPanelWorktreeId()
      if (wid) useTerminalStore.getState().toggleModalTerminal(wid)
      break
    }
    case 'toggle_browser': {
      logger.debug('Keybinding: toggle_browser')
      toggleBrowserKeybinding()
      break
    }
    case 'open_scripts_menu': {
      logger.debug('Keybinding: open_scripts_menu')
      const wid = currentRightPanelWorktreeId()
      if (wid) useUIStore.getState().setScriptsModalWorktreeId(wid)
      break
    }
    case 'open_provider_dropdown':
      logger.debug('Keybinding: open_provider_dropdown')
      window.dispatchEvent(new CustomEvent('open-provider-dropdown'))
      break
    case 'open_model_dropdown':
      logger.debug('Keybinding: open_model_dropdown')
      window.dispatchEvent(new CustomEvent('open-model-dropdown'))
      break
    case 'open_thinking_dropdown':
      logger.debug('Keybinding: open_thinking_dropdown')
      window.dispatchEvent(new CustomEvent('open-thinking-dropdown'))
      break
    case 'cancel_prompt':
      logger.debug('Keybinding: cancel_prompt')
      window.dispatchEvent(new CustomEvent('cancel-prompt'))
      break
    case 'scroll_chat_up':
      window.dispatchEvent(
        new CustomEvent('scroll-chat', { detail: { direction: 'up' } })
      )
      break
    case 'scroll_chat_down':
      window.dispatchEvent(
        new CustomEvent('scroll-chat', { detail: { direction: 'down' } })
      )
      break
    case 'scroll_chat_up_medium':
      window.dispatchEvent(
        new CustomEvent('scroll-chat', {
          detail: { direction: 'up', amount: 'medium' },
        })
      )
      break
    case 'scroll_chat_down_medium':
      window.dispatchEvent(
        new CustomEvent('scroll-chat', {
          detail: { direction: 'down', amount: 'medium' },
        })
      )
      break
    case 'scroll_chat_up_small':
      window.dispatchEvent(
        new CustomEvent('scroll-chat', {
          detail: { direction: 'up', amount: 'small' },
        })
      )
      break
    case 'scroll_chat_down_small':
      window.dispatchEvent(
        new CustomEvent('scroll-chat', {
          detail: { direction: 'down', amount: 'small' },
        })
      )
      break
    case 'search_chat': {
      logger.debug('Keybinding: search_chat')
      const uiStoreSearch = useUIStore.getState()
      if (!uiStoreSearch.chatSearchOpen) {
        uiStoreSearch.setChatSearchOpen(true)
      } else {
        // If open, dispatch event so the component can decide to close or re-focus
        window.dispatchEvent(new CustomEvent('chat-search-toggle'))
      }
      break
    }
    case 'open_quick_menu':
      window.dispatchEvent(new CustomEvent('toggle-quick-menu'))
      break
    case 'open_command_palette': {
      const { commandPaletteOpen, setCommandPaletteOpen } =
        useUIStore.getState()
      setCommandPaletteOpen(!commandPaletteOpen)
      break
    }
    case 'open_github_view': {
      const { githubViewOpen, setGitHubViewOpen } = useUIStore.getState()
      setGitHubViewOpen(!githubViewOpen)
      break
    }
    case 'toggle_session_label': {
      logger.debug('Keybinding: toggle_session_label')
      // Works when a session is active (modal open or in session view) or on project canvas
      const uiStoreForLabel = useUIStore.getState()
      const chatStoreForLabel = useChatStore.getState()
      const projectsStoreForLabel = useProjectsStore.getState()
      if (
        !uiStoreForLabel.sessionChatModalOpen &&
        !chatStoreForLabel.activeWorktreePath &&
        !projectsStoreForLabel.selectedProjectId
      )
        break
      window.dispatchEvent(new CustomEvent('toggle-session-label'))
      break
    }
  }
}

export function useMainWindowEventListeners() {
  const commandContext = useCommandContext()
  // Listeners read the latest context through a ref so they are registered
  // once instead of being torn down whenever the context object changes.
  const commandContextRef = useLatestRef(commandContext)
  const queryClient = useQueryClient()
  const { data: preferences } = usePreferences()

  // Keep keybindings in a ref so the event handler always has the latest
  const keybindingsRef = useRef<KeybindingsMap>(DEFAULT_KEYBINDINGS)

  // Update ref when preferences change
  useEffect(() => {
    keybindingsRef.current = withoutUnsupportedKeybindings(
      {
        ...DEFAULT_KEYBINDINGS,
        ...(preferences?.keybindings ?? {}),
      },
      isNativeApp()
    )
  }, [preferences?.keybindings])

  // After alt-tab / OS window reactivation, WebViews often leave the document
  // without keyboard focus until a click. Restore the last focused element
  // (or chat input / body) so typing and shortcuts like Ctrl/Cmd+L work again.
  // Issue #577.
  useWindowKeyboardFocusRestore()

  useEffect(() => {
    const handleKeyDown = (e: KeyboardEvent) => {
      // Convert the keyboard event to our shortcut string format
      const shortcut = eventToShortcutString(e)
      if (!shortcut) return

      // Skip single-key shortcuts (no modifier) when focus is in input/textarea
      const hasModifier = e.metaKey || e.ctrlKey || e.altKey || e.shiftKey
      if (!hasModifier) {
        const tag = document.activeElement?.tagName
        if (
          tag === 'INPUT' ||
          tag === 'TEXTAREA' ||
          (document.activeElement as HTMLElement)?.isContentEditable
        ) {
          return
        }
      }

      if (shortcut === 'mod+shift+escape' && blurFocusedTerminalForShortcut()) {
        e.preventDefault()
        e.stopPropagation()
        return
      }

      // A focused full-screen/plain terminal session should own all keybindings.
      // Side/modal terminals still use the terminal-specific remapping below.
      if (isPlainSessionTerminalFocused()) return

      const keybindings = keybindingsRef.current
      const matchedAction = findKeybindingAction(shortcut, keybindings)

      if (
        matchedAction &&
        shouldLetEditableHandleShortcut(shortcut, e.target)
      ) {
        return
      }

      // Cmd/Ctrl+Enter is also the chat input's explicit steer shortcut. The
      // global approve-plan binding runs in capture phase, so it must yield or
      // the textarea never receives Enter. A visible plan dialog still owns
      // the same shortcut.
      if (
        matchedAction &&
        shouldLetChatInputHandleAction(
          matchedAction,
          e.target,
          useUIStore.getState().planDialogOpen
        )
      ) {
        return
      }

      // OS key-repeat must not re-fire one-shot actions (issue #56: holding
      // Ctrl/Cmd+W cascade-closed every terminal/session under the cursor).
      // Consume the event so the browser does not handle the repeated shortcut.
      if (e.repeat && matchedAction && !allowsKeybindingRepeat(matchedAction)) {
        e.preventDefault()
        e.stopPropagation()
        return
      }

      // Cancel prompt should work even when modals are open
      if (matchedAction === 'cancel_prompt') {
        logger.debug('Cancel prompt shortcut matched', { shortcut })
        e.preventDefault()
        e.stopPropagation()
        executeKeybindingAction(
          'cancel_prompt',
          commandContextRef.current,
          queryClient
        )
        return
      }

      // Skip when any modal/dialog is open - let it handle its own shortcuts.
      // Covers all shadcn/Radix Dialog + AlertDialog instances automatically
      // (including future modals) via their data-state attribute.
      // Also skip when a Radix DropdownMenu / Select is open so its built-in
      // arrow-key navigation isn't hijacked (e.g. by scroll_chat_*).
      const uiState = useUIStore.getState()
      if (
        !shouldAllowKeybindingThroughOpenOverlay(matchedAction, uiState) &&
        hasBlockingOpenOverlay()
      )
        return
      if (
        !shouldAllowKeybindingThroughOpenOverlay(matchedAction, uiState) &&
        useProjectsStore.getState().projectSettingsDialogOpen
      )
        return

      // When terminal is focused, remap shortcuts for terminal-specific actions
      // and block all others so they don't interfere with terminal usage.
      {
        const terminalShortcutWorktreeId = getTerminalShortcutWorktreeId()

        if (terminalShortcutWorktreeId) {
          const kb = keybindingsRef.current
          const digitMatch = e.code.match(/^Digit(\d)$/)
          const digit = digitMatch?.[1] ? parseInt(digitMatch[1], 10) : NaN

          if (
            isModKeyEvent(e) &&
            !e.shiftKey &&
            !e.altKey &&
            digit >= 1 &&
            digit <= 9
          ) {
            e.preventDefault()
            e.stopPropagation()
            switchActiveTerminalTabByIndexForShortcut(digit - 1)
            return
          }

          if (shortcut === kb.new_session) {
            e.preventDefault()
            e.stopPropagation()
            addTerminalTabForShortcut()
            return
          }
          if (shortcut === kb.close_session_or_worktree) {
            e.preventDefault()
            e.stopPropagation()
            closeActiveTerminalTabForShortcut()
            return
          }
          if (
            shortcut === kb.toggle_terminal ||
            shortcut === kb.toggle_browser ||
            shortcut === kb.open_scripts_menu ||
            shortcut === kb.open_new_session_modal ||
            shortcut === kb.cancel_prompt
          ) {
            // Let these fall through to the normal keybinding handler below
          } else {
            // Block all other shortcuts
            return
          }
        }
      }

      // Mod+1–9: Inbox sessions (when the Inbox shows rows), session tabs (when modal open), or worktree by index
      // Use platform mod (Cmd on macOS native, Ctrl elsewhere) so Ctrl+digit reaches terminals.
      if (isModKeyEvent(e) && !e.shiftKey && !e.altKey) {
        // Use e.code (physical key) since e.key can vary with CMD held on macOS
        const digitMatch = e.code.match(/^Digit(\d)$/)
        const digit = digitMatch?.[1] ? parseInt(digitMatch[1], 10) : NaN
        if (digit >= 1 && digit <= 9) {
          e.preventDefault()
          e.stopPropagation()
          if (isRecentSessionsShortcutActive()) {
            window.dispatchEvent(
              new CustomEvent('open-recent-session-by-index', {
                detail: { index: digit - 1 },
              })
            )
          } else if (useUIStore.getState().sessionChatModalOpen) {
            window.dispatchEvent(
              new CustomEvent('switch-session', {
                detail: { index: digit - 1 },
              })
            )
          } else {
            window.dispatchEvent(
              new CustomEvent('open-worktree-by-index', {
                detail: { index: digit - 1 },
              })
            )
          }
          return
        }
      }

      // On the project canvas, Cmd/Ctrl+ArrowUp/Down reorders the selected
      // worktree. The global chat-scroll shortcuts use the same keys and run in
      // capture phase, so handle this before they stop propagation.
      if (
        (matchedAction === 'scroll_chat_up' ||
          matchedAction === 'scroll_chat_down') &&
        !useUIStore.getState().sessionChatModalOpen &&
        document.querySelector(
          '[data-pdnd-worktree-scope="canvas-worktree-list"]'
        )
      ) {
        e.preventDefault()
        e.stopPropagation()
        window.dispatchEvent(
          new CustomEvent('move-selected-worktree', {
            detail: {
              direction: matchedAction === 'scroll_chat_up' ? 'up' : 'down',
            },
          })
        )
        return
      }

      // Plan toggling is a composer control. Elsewhere Shift+Tab keeps its
      // normal focus behavior.
      if (
        matchedAction === 'cycle_execution_mode' &&
        !isChatComposerTarget(e.target)
      ) {
        return
      }

      // Look up matching action in keybindings
      if (matchedAction) {
        const action = matchedAction
        if (
          shouldLetPlanDialogHandleAction(
            action,
            useUIStore.getState().planDialogOpen
          )
        ) {
          return
        }
        // Inbox navigation applies only while the Inbox shows rows.
        // Elsewhere the keys keep their normal behavior (text selection).
        if (
          (action === 'next_recent_session' ||
            action === 'previous_recent_session') &&
          !isRecentSessionsShortcutActive()
        ) {
          return
        }
        // Scope small-scroll arrow keys to ChatWindow context
        // so canvas/list arrow navigation still works elsewhere
        if (
          action === 'scroll_chat_up_small' ||
          action === 'scroll_chat_down_small' ||
          action === 'scroll_chat_up_medium' ||
          action === 'scroll_chat_down_medium'
        ) {
          const chatVisible =
            !!useChatStore.getState().activeWorktreeId ||
            useUIStore.getState().sessionChatModalOpen
          if (!chatVisible) return
        }
        e.preventDefault()
        e.stopPropagation()
        executeKeybindingAction(action, commandContextRef.current, queryClient)
        return
      }
    }

    // Set up native menu event listeners
    const setupMenuListeners = async () => {
      logger.debug('Setting up menu event listeners')
      const unlisteners = await Promise.all([
        listen<RunEnvironmentStartedEvent>('run-environment:started', event =>
          handleRunEnvironmentStarted(event.payload)
        ),
        listen<{ sessionId: string }>('terminal:working', event =>
          applyTerminalLifecycleEvent('working', event.payload, queryClient)
        ),

        listen<{ sessionId: string }>('terminal:idle', event =>
          applyTerminalLifecycleEvent('idle', event.payload, queryClient)
        ),

        listen<{ sessionId: string }>('terminal:attention', event =>
          applyTerminalLifecycleEvent('attention', event.payload, queryClient)
        ),

        // Review jobs have no chat run, so mirror chat:done read handling:
        // a review that finishes on screen must not show as unread.
        listen<ReviewJob>('review-job:updated', event => {
          const { status, sessionId } = event.payload
          if (status === 'running' || !sessionId) return
          if (isSessionCurrentlyViewed(sessionId)) {
            markSessionOpenedWhenSeen(sessionId)
          }
        }),

        listenLocal('menu-about', async () => {
          logger.debug('About menu event received')
          if (!isNativeApp()) return
          const { nativeInvoke } = await import('@/lib/native-bridge')
          // Show simple about dialog with dynamic version
          const appVersion = await nativeInvoke<string>('app_get_version')
          await nativeInvoke('dialog_message', {
            title: 'About Jean',
            message: `Jean\n\nVersion: ${appVersion}\n\nBuilt with Go + React + TypeScript`,
            kind: 'info',
          })
        }),

        listenLocal('menu-check-updates', async () => {
          logger.debug('Check for updates menu event received')
          if (!isNativeApp()) return
          const ui = useUIStore.getState()
          // Package already installed this session — prompt restart, don't re-offer download
          if (ui.updateReadyVersion) {
            commandContextRef.current.showToast(
              `Update ${ui.updateReadyVersion} is ready — restart to apply`,
              'success'
            )
            return
          }
          if (ui.isUpdateInstalling) {
            commandContextRef.current.showToast(
              'Update download already in progress',
              'info'
            )
            return
          }
          try {
            const { nativeInvoke } = await import('@/lib/native-bridge')
            const update = await nativeInvoke<AppUpdate | null>('updater_check')
            if (update) {
              // Pass update object to App.tsx for installation handling
              window.dispatchEvent(
                new CustomEvent('update-available', { detail: update })
              )
              // Show the update modal (same as auto-check on startup)
              useUIStore
                .getState()
                .setUpdateModalVersion(
                  update.version,
                  normalizeReleaseNotes(update.notes),
                  update.manual
                )
            } else {
              commandContextRef.current.showToast(
                'You are running the latest version',
                'success'
              )
            }
          } catch (error) {
            logger.error('Update check failed:', { error: String(error) })
            commandContextRef.current.showToast(
              `Failed to check for updates: ${String(error)}`,
              'error'
            )
          }
        }),

        listenLocal('menu-preferences', () => {
          logger.debug('Preferences menu event received')
          commandContextRef.current.openPreferences()
        }),

        listenLocal('menu-toggle-left-sidebar', () => {
          logger.debug('Toggle left sidebar menu event received')
          const { leftSidebarVisible, setLeftSidebarVisible } =
            useUIStore.getState()
          setLeftSidebarVisible(!leftSidebarVisible)
        }),

        listenLocal('menu-toggle-file-browser', () => {
          logger.debug('Toggle file browser menu event received')
          const { fileBrowserVisible, setFileBrowserVisible } =
            useUIStore.getState()
          setFileBrowserVisible(!fileBrowserVisible)
        }),

        listenLocal('menu-toggle-right-sidebar', () => {
          logger.debug('Toggle right sidebar menu event received')
          const { selectedWorktreeId } = useProjectsStore.getState()
          if (selectedWorktreeId) {
            const { rightSidebarVisible, setRightSidebarVisible } =
              useUIStore.getState()
            setRightSidebarVisible(!rightSidebarVisible)
          }
        }),

        listenLocal('menu-magic-menu', () => {
          logger.debug('Magic menu event received from native menu')
          executeKeybindingAction(
            'open_magic_modal',
            commandContextRef.current,
            queryClient
          )
        }),

        listenLocal('menu-toggle-terminal', () => {
          logger.debug('Toggle terminal menu event received from native menu')
          executeKeybindingAction(
            'toggle_terminal',
            commandContextRef.current,
            queryClient
          )
        }),

        listenLocal('menu-toggle-browser', () => {
          logger.debug('Toggle browser menu event received from native menu')
          executeKeybindingAction(
            'toggle_browser',
            commandContextRef.current,
            queryClient
          )
        }),

        listenLocal('menu-quick-menu', () => {
          logger.debug('Quick menu event received from native menu')
          executeKeybindingAction(
            'open_quick_menu',
            commandContextRef.current,
            queryClient
          )
        }),

        // Branch naming events (automatic branch renaming based on first message)
        listen<{ worktree_id: string; old_branch: string; new_branch: string }>(
          'branch-renamed',
          event => {
            logger.info('Branch renamed', {
              worktreeId: event.payload.worktree_id,
              oldBranch: event.payload.old_branch,
              newBranch: event.payload.new_branch,
            })
            // Invalidate worktrees queries to refresh the worktree name in the UI
            queryClient.invalidateQueries({
              queryKey: projectsQueryKeys.all,
            })
          }
        ),

        listen<{ worktree_id: string; error: string; stage: string }>(
          'branch-naming-failed',
          event => {
            logger.warn('Branch naming failed', {
              worktreeId: event.payload.worktree_id,
              error: event.payload.error,
              stage: event.payload.stage,
            })
            // Silent failure - don't show toast to avoid interrupting workflow
          }
        ),

        // Session naming events (automatic session renaming based on first message)
        listen<{ session_id: string; name?: string }>(
          'session-naming-started',
          event => {
            useChatStore
              .getState()
              .setSessionNaming(
                event.payload.session_id,
                true,
                event.payload.name
              )
          }
        ),

        listen<{
          session_id: string
          worktree_id: string
          old_name: string
          new_name: string
        }>('session-renamed', event => {
          useChatStore
            .getState()
            .setSessionNaming(event.payload.session_id, false)
          logger.info('Session renamed', {
            sessionId: event.payload.session_id,
            worktreeId: event.payload.worktree_id,
            oldName: event.payload.old_name,
            newName: event.payload.new_name,
          })
          // Optimistically patch all caches first so the UI renames immediately
          // (especially important for web clients and ProjectCanvas with-counts).
          applySessionRenamedToCaches(
            queryClient,
            event.payload.worktree_id,
            event.payload.session_id,
            event.payload.new_name
          )
          // Then invalidate so disk is the eventual source of truth.
          queryClient.invalidateQueries({
            queryKey: chatQueryKeys.sessions(event.payload.worktree_id),
          })
          queryClient.invalidateQueries({
            queryKey: ['all-sessions'],
          })
          refreshRecentWorktrees(queryClient)
        }),

        listen<{
          session_id: string
          worktree_id: string
          error: string
          stage: string
        }>('session-naming-failed', event => {
          useChatStore
            .getState()
            .setSessionNaming(event.payload.session_id, false)
          logger.warn('Session naming failed', {
            sessionId: event.payload.session_id,
            worktreeId: event.payload.worktree_id,
            error: event.payload.error,
            stage: event.payload.stage,
          })
          // Silent failure - don't show toast to avoid interrupting workflow
        }),

        // Queue sync between native + web clients.
        // When another client enqueues/dequeues, update local Zustand state.
        listen<{ sessionId: string; queue: QueuedMessage[] }>(
          'queue:updated',
          event => {
            const { sessionId, queue } = event.payload
            const currentQueue =
              useChatStore.getState().messageQueues[sessionId] ?? []
            // Skip if the queue already matches (this client caused the event)
            if (JSON.stringify(currentQueue) === JSON.stringify(queue)) return
            useChatStore.setState(state => ({
              messageQueues: {
                ...state.messageQueues,
                [sessionId]: queue,
              },
            }))
          }
        ),

        // The backend queue drain could not run a queued prompt. It is not in
        // history, so it comes back to the composer.
        listen<{ sessionId: string; message: QueuedMessage }>(
          'queue:returned',
          event => {
            const { sessionId, message } = event.payload
            if (restoreReturnedQueuedMessage(sessionId, message)) {
              toast.info('Queued message returned to input')
            }
          }
        ),

        // A provider rejection (usage limit, auth, API error) pauses the
        // queue instead of draining it into the same failure. Cleared as soon
        // as a turn produces output.
        listen<{ sessionId: string; reason: string }>('queue:held', event => {
          useChatStore.getState().setQueueHeld(event.payload.sessionId, true)
        }),
        listen<{ sessionId: string }>('queue:released', event => {
          useChatStore.getState().setQueueHeld(event.payload.sessionId, false)
        }),

        // Real-time cache sync between native + web clients.
        (async () => {
          const batch = createCacheInvalidationBatch(queryClient)
          const unlisten = await listen<{ keys: string[] }>(
            'cache:invalidate',
            event => batch.add(event.payload.keys)
          )
          return () => {
            batch.stop()
            unlisten()
          }
        })(),
      ])

      logger.debug(
        `Menu listeners set up successfully: ${unlisteners.length} listeners`
      )
      return unlisteners
    }

    // Use capture phase to handle keybindings before dialogs/modals can intercept
    document.addEventListener('keydown', handleKeyDown, { capture: true })

    let cleaned = false
    let menuUnlisteners: (() => void)[] = []
    setupMenuListeners()
      .then(unlisteners => {
        if (cleaned) {
          // Effect was already cleaned up while awaiting — tear down immediately
          unlisteners.forEach(fn => fn())
          return
        }
        menuUnlisteners = unlisteners
        logger.debug('Menu listeners initialized successfully')
      })
      .catch(error => {
        logger.error('Failed to setup menu listeners:', error)
      })

    return () => {
      cleaned = true
      document.removeEventListener('keydown', handleKeyDown, { capture: true })
      menuUnlisteners.forEach(unlisten => {
        if (unlisten && typeof unlisten === 'function') {
          unlisten()
        }
      })
    }
  }, [commandContextRef, queryClient])

  // Window close / quit confirmation is owned by useNativeWindowCloseGuard at
  // App root so it stays active during preloading (MainWindow unmounted).
}
