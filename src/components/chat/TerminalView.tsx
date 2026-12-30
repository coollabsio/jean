import { useEffect, useRef, useCallback, useMemo, memo, useState } from 'react'
import { Plus, X, Minus, Terminal, ChevronUp } from '@/components/icons/reicon'
import { invoke } from '@/lib/transport'
import { middleClickClose } from '@/lib/middle-click'
import { useTerminal } from '@/hooks/useTerminal'
import { useTerminalBackgroundColor } from '@/hooks/useTerminalThemeSync'
import { useIsMobile } from '@/hooks/use-mobile'
import { useVisualViewportBottomInset } from '@/hooks/useVisualViewportBottomInset'
import { isNativeApp } from '@/lib/environment'
import {
  isPanelTerminal,
  useTerminalStore,
  type TerminalInstance,
} from '@/store/terminal-store'
import { useUIStore } from '@/store/ui-store'
import {
  disposeTerminal,
  disposePanelWorktreeTerminals,
  hasInstance,
} from '@/lib/terminal-instances'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog'
import { Kbd } from '@/components/ui/kbd'
import { formatShortcutDisplay } from '@/types/keybindings'
import { cn } from '@/lib/utils'
import { useTerminalImageDrop } from './hooks/useTerminalImageDrop'
import { MODAL_TERMINAL_SECONDARY_ROW_CLASS } from './modal-terminal-layout'
import { TerminalExtraKeysBar } from './TerminalExtraKeysBar'
import { TerminalArrowGesture } from './TerminalArrowGesture'
import '@xterm/xterm/css/xterm.css'

const EMPTY_TERMINALS: TerminalInstance[] = []

interface TerminalViewProps {
  worktreeId: string
  worktreePath: string
  isCollapsed?: boolean
  isWorktreeActive?: boolean
  onExpand?: () => void
  /**
   * `panel`: secondary tab bar under the right panel tabs (compact underline
   * tabs, no top gap, no minimize/close-all buttons).
   */
  variant?: 'default' | 'panel'
}

/** Individual terminal tab content */
const TerminalTabContent = memo(function TerminalTabContent({
  terminal,
  worktreeId,
  worktreePath,
  isActive,
  isCollapsed = false,
  isWorktreeActive = true,
  focusExistingOnMount = true,
}: {
  terminal: TerminalInstance
  worktreeId: string
  worktreePath: string
  isActive: boolean
  isCollapsed?: boolean
  isWorktreeActive?: boolean
  /** False: a remount that re-attaches an existing terminal (e.g. a worktree
   * or project switch) does not take focus from the main view. */
  focusExistingOnMount?: boolean
}) {
  const rootRef = useRef<HTMLDivElement>(null)
  const containerRef = useRef<HTMLDivElement>(null)
  const surfaceRef = useRef<HTMLDivElement>(null)
  const terminalBg = useTerminalBackgroundColor()
  const isMobile = useIsMobile()
  // Soft-keyboard special keys + arrow gesture: web access always, plus narrow viewports.
  const showExtraKeys = !isNativeApp() || isMobile
  const keyboardInset = useVisualViewportBottomInset(
    rootRef,
    showExtraKeys && isActive
  )
  const { isDraggingImage, dropHandlers } = useTerminalImageDrop(terminal.id)
  const { initTerminal, fit, focus } = useTerminal({
    terminalId: terminal.id,
    worktreeId,
    worktreePath,
    command: terminal.command,
    commandArgs: terminal.commandArgs,
    sessionId: terminal.sessionId,
  })
  const initialized = useRef(false)
  const canAttach = isActive && !isCollapsed && isWorktreeActive
  const [isNewTerminal] = useState(() => !hasInstance(terminal.id))
  const isMounted = useRef(false)

  useEffect(() => {
    if (containerRef.current && !initialized.current && canAttach) {
      initialized.current = true
      initTerminal(containerRef.current)
    }
  }, [initTerminal, canAttach])

  // Handle resize with debouncing
  useEffect(() => {
    if (!canAttach) return

    let timeoutId: ReturnType<typeof setTimeout> | null = null

    const observer = new ResizeObserver(() => {
      // Debounce fit calls to ensure container has settled
      if (timeoutId) clearTimeout(timeoutId)
      timeoutId = setTimeout(() => {
        if (canAttach) fit()
      }, 50)
    })

    if (containerRef.current) {
      observer.observe(containerRef.current)
    }

    return () => {
      if (timeoutId) clearTimeout(timeoutId)
      observer.disconnect()
    }
  }, [fit, canAttach])

  // Fit when attached. Focus on user actions (new terminal, tab switch,
  // expand), but not when a mount only re-attaches an existing terminal.
  useEffect(() => {
    if (canAttach && initialized.current) {
      const shouldFocus =
        isMounted.current || isNewTerminal || focusExistingOnMount
      // Use requestAnimationFrame to ensure container has proper dimensions after expanding
      requestAnimationFrame(() => {
        fit()
        if (shouldFocus) focus()
      })
    }
  }, [canAttach, fit, focus, isNewTerminal, focusExistingOnMount])

  // Declared after the focus effect so its mount run still sees false.
  useEffect(() => {
    isMounted.current = true
    return () => {
      isMounted.current = false
    }
  }, [])

  // Soft keyboard open/close changes our padding → re-fit the emulator.
  useEffect(() => {
    if (!canAttach || !initialized.current) return
    const timeoutId = setTimeout(() => fit(), 50)
    return () => clearTimeout(timeoutId)
  }, [keyboardInset, canAttach, fit])

  return (
    <div
      ref={rootRef}
      data-terminal-id={terminal.id}
      data-keyboard-inset={keyboardInset > 0 ? keyboardInset : undefined}
      className={cn(
        'relative flex h-full w-full flex-col',
        !isActive && 'hidden'
      )}
      style={{
        backgroundColor: terminalBg,
        // Lift the extra-keys bar (and shrink the emulator) above the soft keyboard.
        // box-sizing:border-box is global — padding reduces content box, not outer size.
        paddingBottom: keyboardInset > 0 ? keyboardInset : undefined,
      }}
      onDragOver={dropHandlers.onDragOver}
      onDragLeave={dropHandlers.onDragLeave}
      onDrop={dropHandlers.onDrop}
    >
      {/* Pad chrome sits above the emulator so long-press arrows never cover text. */}
      {showExtraKeys && isActive && (
        <TerminalArrowGesture
          terminalId={terminal.id}
          surfaceRef={surfaceRef}
          enabled={canAttach}
        />
      )}
      <div
        ref={surfaceRef}
        className={cn(
          'relative min-h-0 flex-1 touch-manipulation p-2',
          // Avoid iOS callout / accidental selection while using the long-press pad.
          isMobile && 'select-none [-webkit-touch-callout:none]'
        )}
      >
        <div ref={containerRef} className="h-full w-full overflow-hidden" />
        {isDraggingImage && (
          <div className="pointer-events-none absolute inset-2 z-10 flex flex-col items-center justify-center gap-2 rounded-md border-2 border-dashed border-primary bg-background/80 text-sm font-medium text-foreground">
            <Terminal className="h-5 w-5" aria-hidden />
            <span>Drop image to insert its path</span>
          </div>
        )}
      </div>
      {showExtraKeys && isActive && (
        <TerminalExtraKeysBar
          key={terminal.id}
          terminalId={terminal.id}
          keyboardOpen={keyboardInset > 0}
        />
      )}
    </div>
  )
})

export const SingleTerminalView = memo(function SingleTerminalView({
  terminalId,
  worktreeId,
  worktreePath,
  isActive = true,
  isWorktreeActive = true,
}: {
  terminalId: string
  worktreeId: string
  worktreePath: string
  isActive?: boolean
  isWorktreeActive?: boolean
}) {
  const terminal = useTerminalStore(state =>
    (state.terminals[worktreeId] ?? EMPTY_TERMINALS).find(
      item => item.id === terminalId
    )
  )

  if (!terminal) {
    return (
      <div className="flex h-full items-center justify-center text-sm text-muted-foreground">
        Terminal session not found
      </div>
    )
  }

  return (
    <div className="h-full min-h-0 w-full overflow-hidden bg-background">
      <TerminalTabContent
        key={terminal.id}
        terminal={terminal}
        worktreeId={worktreeId}
        worktreePath={worktreePath}
        isActive={isActive}
        isWorktreeActive={isWorktreeActive}
      />
    </div>
  )
})

export function TerminalView({
  worktreeId,
  worktreePath,
  isCollapsed = false,
  isWorktreeActive = true,
  onExpand,
  variant = 'default',
}: TerminalViewProps) {
  const isPanel = variant === 'panel'
  const allTerminals = useTerminalStore(
    state => state.terminals[worktreeId] ?? EMPTY_TERMINALS
  )
  const terminals = useMemo(
    () => allTerminals.filter(isPanelTerminal),
    [allTerminals]
  )
  const activeTerminalId = useTerminalStore(
    state => state.activeTerminalIds[worktreeId]
  )
  const runningTerminals = useTerminalStore(state => state.runningTerminals)
  const hasRunningPanelTerminal = terminals.some(terminal =>
    runningTerminals.has(terminal.id)
  )

  const {
    addTerminal,
    removeTerminal,
    reorderPanelTerminals,
    setActiveTerminal,
    setTerminalVisibleForWorktree,
    setTerminalPanelOpen,
  } = useTerminalStore.getState()
  const uiStateInitialized = useUIStore(state => state.uiStateInitialized)
  const [draggedTerminalId, setDraggedTerminalId] = useState<string | null>(
    null
  )
  // Pending close when the tab still has a live PTY (issue #56: no silent kill).
  const [pendingClose, setPendingClose] = useState<
    { type: 'one'; terminalId: string } | { type: 'all' } | null
  >(null)

  // Auto-create a default shell when this worktree has no panel terminals AND
  // UI state hydration has finished. Waiting on `uiStateInitialized` is
  // critical: on a web refresh the persisted `terminal_instances` arrive
  // asynchronously via `get_active_terminals`. If we auto-create before that
  // resolves, the phantom terminal spawns a real PTY on the backend and then
  // gets overwritten when restore completes — leaving an orphan PTY in
  // TERMINAL_SESSIONS and a visible flash that looks like "my terminal
  // disappeared". The effect does not re-fire for tab-close → store-empty
  // transitions because the dependency set is stable.
  useEffect(() => {
    if (!uiStateInitialized) return
    const existing = (
      useTerminalStore.getState().terminals[worktreeId] ?? []
    ).filter(isPanelTerminal)
    if (existing.length === 0) {
      addTerminal(worktreeId)
    }
  }, [worktreeId, addTerminal, uiStateInitialized])

  const handleAddTerminal = useCallback(() => {
    addTerminal(worktreeId)
  }, [worktreeId, addTerminal])

  const closeTerminalById = useCallback(
    async (terminalId: string) => {
      // Stop the PTY process
      try {
        await invoke('stop_terminal', { terminalId })
      } catch {
        // Terminal may already be stopped
      }
      // Dispose xterm instance (cleanup listeners, clear buffer)
      disposeTerminal(terminalId)
      // Remove from store
      removeTerminal(worktreeId, terminalId)
      const remaining = (
        useTerminalStore.getState().terminals[worktreeId] ?? []
      ).filter(isPanelTerminal)
      if (remaining.length === 0) {
        setTerminalPanelOpen(worktreeId, false)
        setTerminalVisibleForWorktree(worktreeId, false)
        useTerminalStore.getState().setModalTerminalOpen(worktreeId, false)
      }
    },
    [
      worktreeId,
      removeTerminal,
      setTerminalPanelOpen,
      setTerminalVisibleForWorktree,
    ]
  )

  const handleCloseTerminal = useCallback(
    (e: React.MouseEvent, terminalId: string) => {
      e.stopPropagation()
      // Running PTYs need an explicit confirm so a held/mis-clicked close
      // cannot silently kill work in progress (issue #56).
      if (useTerminalStore.getState().runningTerminals.has(terminalId)) {
        setPendingClose({ type: 'one', terminalId })
        return
      }
      void closeTerminalById(terminalId)
    },
    [closeTerminalById]
  )

  const handleSelectTerminal = useCallback(
    (terminalId: string) => {
      setActiveTerminal(worktreeId, terminalId)
    },
    [worktreeId, setActiveTerminal]
  )

  const handleTerminalDragStart = useCallback(
    (e: React.DragEvent<HTMLElement>, terminalId: string) => {
      setDraggedTerminalId(terminalId)
      e.dataTransfer.effectAllowed = 'move'
      e.dataTransfer.setData('text/plain', terminalId)
    },
    []
  )

  const handleTerminalDragOver = useCallback(
    (e: React.DragEvent<HTMLElement>) => {
      if (!draggedTerminalId) return
      e.preventDefault()
      e.dataTransfer.dropEffect = 'move'
    },
    [draggedTerminalId]
  )

  const handleTerminalDrop = useCallback(
    (e: React.DragEvent<HTMLElement>, targetTerminalId: string) => {
      e.preventDefault()
      const sourceId =
        draggedTerminalId || e.dataTransfer.getData('text/plain') || null
      setDraggedTerminalId(null)
      if (!sourceId || sourceId === targetTerminalId) return

      const panelIds = terminals.map(terminal => terminal.id)
      const fromIndex = panelIds.indexOf(sourceId)
      const toIndex = panelIds.indexOf(targetTerminalId)
      if (fromIndex === -1 || toIndex === -1) return

      panelIds.splice(fromIndex, 1)
      panelIds.splice(toIndex, 0, sourceId)
      reorderPanelTerminals(worktreeId, panelIds)
    },
    [draggedTerminalId, reorderPanelTerminals, terminals, worktreeId]
  )

  const handleMinimize = useCallback(() => {
    setTerminalVisibleForWorktree(worktreeId, false)
  }, [setTerminalVisibleForWorktree, worktreeId])

  const handleCloseAll = useCallback(() => {
    const panelTerminals = (
      useTerminalStore.getState().terminals[worktreeId] ?? []
    ).filter(isPanelTerminal)
    const hasRunning = panelTerminals.some(t =>
      useTerminalStore.getState().runningTerminals.has(t.id)
    )
    if (hasRunning) {
      setPendingClose({ type: 'all' })
      return
    }
    // Dispose side/drawer terminal tabs only; session terminals are independent.
    disposePanelWorktreeTerminals(worktreeId)
  }, [worktreeId])

  const confirmPendingClose = useCallback(() => {
    if (!pendingClose) return
    if (pendingClose.type === 'all') {
      disposePanelWorktreeTerminals(worktreeId)
    } else {
      void closeTerminalById(pendingClose.terminalId)
    }
    setPendingClose(null)
  }, [pendingClose, worktreeId, closeTerminalById])

  // Keyboard close path (Ctrl/Cmd+W) dispatches this when the active tab is
  // still running so we can show the same confirm dialog as the tab X button.
  useEffect(() => {
    const handler = (e: Event) => {
      const detail = (
        e as CustomEvent<{ worktreeId: string; terminalId: string }>
      ).detail
      if (!detail || detail.worktreeId !== worktreeId) return
      setPendingClose({ type: 'one', terminalId: detail.terminalId })
    }
    window.addEventListener('confirm-close-terminal', handler)
    return () => window.removeEventListener('confirm-close-terminal', handler)
  }, [worktreeId])

  const closeConfirmDialog = (
    <AlertDialog
      open={pendingClose !== null}
      onOpenChange={open => {
        if (!open) setPendingClose(null)
      }}
    >
      <AlertDialogContent
        onKeyDown={e => {
          if (e.key === 'Enter') {
            e.preventDefault()
            e.stopPropagation()
            confirmPendingClose()
          }
        }}
      >
        <AlertDialogHeader>
          <AlertDialogTitle>
            {pendingClose?.type === 'all'
              ? 'Close all terminals?'
              : 'Close running terminal?'}
          </AlertDialogTitle>
          <AlertDialogDescription>
            {pendingClose?.type === 'all'
              ? 'One or more terminals still have a running process. Closing them will terminate those processes.'
              : 'This terminal still has a running process. Closing it will terminate that process.'}
          </AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel>Cancel</AlertDialogCancel>
          <AlertDialogAction onClick={confirmPendingClose}>
            Close
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )

  // When collapsed, show collapsed bar but keep terminals mounted (hidden) to preserve state
  if (isCollapsed) {
    return (
      <>
        <div className="flex h-full flex-col bg-background">
          {/* Collapsed bar */}
          <button
            type="button"
            onClick={onExpand}
            className="flex h-full w-full items-center gap-2 px-3 text-xs text-muted-foreground transition-colors hover:bg-muted/50 hover:text-foreground"
          >
            <Terminal className="h-3.5 w-3.5" />
            <span>Terminal</span>
            {hasRunningPanelTerminal && (
              <span className="h-1.5 w-1.5 rounded-full bg-success" />
            )}
            <div className="flex-1" />
            <ChevronUp className="h-3.5 w-3.5" />
          </button>
          {/* Keep terminals mounted but hidden to preserve state */}
          <div className="hidden">
            {terminals.map(terminal => (
              <TerminalTabContent
                key={terminal.id}
                terminal={terminal}
                worktreeId={worktreeId}
                worktreePath={worktreePath}
                isActive={terminal.id === activeTerminalId}
                isCollapsed
                isWorktreeActive={isWorktreeActive}
              />
            ))}
          </div>
        </div>
        {closeConfirmDialog}
      </>
    )
  }

  return (
    <>
      <div data-terminal-tabs className="flex h-full flex-col bg-background">
        {/* Tab bar - fixed height for consistency */}
        <div
          className={cn(
            'flex items-stretch border-b border-border/20',
            isPanel ? 'h-8 px-1' : MODAL_TERMINAL_SECONDARY_ROW_CLASS
          )}
        >
          <div
            role="tablist"
            aria-label="Terminals"
            // Hidden scrollbars: the ⌘ hints make tabs larger while the key
            // is held, which would otherwise flash scrollbars.
            className="flex min-w-0 items-center overflow-x-auto overflow-y-hidden [scrollbar-width:none] [&::-webkit-scrollbar]:hidden"
          >
            {terminals.map((terminal, index) => {
              const isActive = terminal.id === activeTerminalId
              const isRunning = runningTerminals.has(terminal.id)
              const shortcutLabel =
                index < 9 ? formatShortcutDisplay(`mod+${index + 1}`) : null

              return (
                // Mouse handlers catch events from the tab button and the
                // empty space around it.
                <div
                  key={terminal.id}
                  role="presentation"
                  draggable
                  onDragStart={e => handleTerminalDragStart(e, terminal.id)}
                  onDragOver={handleTerminalDragOver}
                  onDrop={e => handleTerminalDrop(e, terminal.id)}
                  onDragEnd={() => setDraggedTerminalId(null)}
                  onClick={() => handleSelectTerminal(terminal.id)}
                  {...middleClickClose(
                    e => void handleCloseTerminal(e, terminal.id)
                  )}
                  className={cn(
                    'group flex shrink-0 items-center gap-1.5 text-xs transition-colors cursor-pointer',
                    isPanel
                      ? // Underline tab: the active tab's 2px border meets the row's bottom border
                        cn(
                          'h-full border-b-2 px-2',
                          isActive
                            ? 'border-foreground/70 text-foreground'
                            : 'border-transparent text-muted-foreground hover:text-foreground'
                        )
                      : cn(
                          'border-r border-border/20 px-3 py-1.5',
                          isActive
                            ? 'bg-muted text-foreground'
                            : 'text-muted-foreground hover:bg-muted/50 hover:text-foreground'
                        ),
                    draggedTerminalId === terminal.id && 'opacity-60'
                  )}
                >
                  {/* Running indicator */}
                  {isRunning && (
                    <span className="h-1.5 w-1.5 rounded-full bg-success" />
                  )}
                  <button
                    type="button"
                    role="tab"
                    aria-selected={isActive}
                    className="max-w-[100px] truncate rounded-sm focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring"
                  >
                    {terminal.label}
                  </button>
                  {shortcutLabel && (
                    <Kbd modHint solid data-terminal-tab-hint>
                      {shortcutLabel}
                    </Kbd>
                  )}
                  {/* Close button: revealed on hover, dimmed on the active tab */}
                  <button
                    type="button"
                    aria-label="Close terminal"
                    onClick={e => handleCloseTerminal(e, terminal.id)}
                    className={cn(
                      'rounded p-0.5 opacity-0 transition-opacity hover:bg-muted group-hover:opacity-100 focus-visible:opacity-100',
                      isActive && 'opacity-50'
                    )}
                  >
                    <X className="h-3 w-3" />
                  </button>
                </div>
              )
            })}
          </div>

          {/* Add terminal button - outside scroll container for full height */}
          <button
            type="button"
            onClick={handleAddTerminal}
            className={cn(
              'flex shrink-0 items-center px-2 text-muted-foreground transition-colors hover:text-foreground',
              !isPanel && 'hover:bg-muted/50'
            )}
            aria-label="New terminal"
          >
            <Plus className="h-3.5 w-3.5" />
          </button>

          {/* Spacer */}
          <div className="flex-1" />

          {!isPanel && (
            <>
              {/* Minimize button */}
              <button
                type="button"
                onClick={handleMinimize}
                className="flex h-full shrink-0 items-center px-2 text-muted-foreground transition-colors hover:bg-muted/50 hover:text-foreground"
                aria-label="Minimize terminal"
              >
                <Minus className="h-3.5 w-3.5" />
              </button>

              {/* Close all button */}
              <button
                type="button"
                onClick={handleCloseAll}
                className="flex h-full shrink-0 items-center px-2 text-muted-foreground transition-colors hover:bg-muted/50 hover:text-destructive"
                aria-label="Close all terminals"
              >
                <X className="h-3.5 w-3.5" />
              </button>
            </>
          )}
        </div>

        {/* Terminal content area */}
        <div className="relative min-h-0 flex-1 overflow-hidden">
          {terminals.map(terminal => (
            <TerminalTabContent
              key={terminal.id}
              terminal={terminal}
              worktreeId={worktreeId}
              worktreePath={worktreePath}
              isActive={terminal.id === activeTerminalId}
              isWorktreeActive={isWorktreeActive}
              focusExistingOnMount={false}
            />
          ))}
        </div>
      </div>
      {closeConfirmDialog}
    </>
  )
}
