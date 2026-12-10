/**
 * Module-level storage for embedded terminal instances.
 *
 * This decouples terminal lifecycle from React component lifecycle.
 * Terminals persist across component mount/unmount cycles, preserving
 * buffer content, cursor position, and running processes.
 *
 * Normally disposed when user explicitly closes the terminal. Detached,
 * non-running renderers may also be evicted by the bounded memory policy.
 */

// Renderer libraries are type-only here and loaded on first terminal creation,
// so importing this module (dispose/registry helpers) keeps xterm and
// ghostty-web out of the boot bundle.
import type { Terminal as XtermTerminal } from '@xterm/xterm'
import type { FitAddon as XtermFitAddon } from '@xterm/addon-fit'
import type {
  Terminal as GhosttyWebTerminal,
  FitAddon as GhosttyWebFitAddon,
} from 'ghostty-web'
import type * as XtermModule from '@xterm/xterm'
import type * as XtermFitModule from '@xterm/addon-fit'
import type * as XtermWebLinksModule from '@xterm/addon-web-links'
import type * as GhosttyWebModule from 'ghostty-web'
import { openExternal } from '@/lib/platform'
import { attachOrphanCompositionEndGuard } from '@/lib/terminal-composition-guard'
import { LocalTerminalLinkProvider } from '@/lib/terminal-local-links'
import { hasLocalMachine } from '@/lib/mobile-shell'
import { registerOsc52ClipboardHandler } from '@/lib/terminal-osc52'
import { ensureTerminalFontLoaded } from '@/lib/terminal-font-loading'
import { resolveCustomTerminalFont } from '@/lib/terminal-font-family'
import {
  invoke,
  isTransportConnected,
  requestTerminalReplay,
} from '@/lib/transport'
import { listen } from '@/lib/transport'
import { queryClient } from '@/lib/query-client'
import { preferencesQueryKeys } from '@/services/preferences'
import { isPanelTerminal, useTerminalStore } from '@/store/terminal-store'
import { isModKeyEvent } from '@/types/keybindings'
import {
  defaultPreferences,
  type AppPreferences,
  type TerminalFont,
} from '@/types/preferences'
import type {
  TerminalOutputEvent,
  TerminalStartedEvent,
  TerminalStoppedEvent,
} from '@/types/terminal'
import {
  resolveTerminalTheme,
  type ResolvedTerminalTheme,
} from '@/lib/terminal-theme'
import { isArrowGestureActive } from '@/lib/terminal-arrow-gesture'
import { resolveSafeTerminalDimensions } from '@/lib/terminal-dimensions'
import { shouldAutoCloseTerminal } from '@/lib/terminal-lifecycle'

type TerminalRenderer = 'xterm' | 'ghostty-web'
type EmbeddedTerminal = XtermTerminal | GhosttyWebTerminal
type EmbeddedFitAddon = XtermFitAddon | GhosttyWebFitAddon

interface TerminalAppearance {
  fontFamily: string
  fontSize: number
  theme: ReturnType<typeof getTerminalTheme>
}

interface PersistentTerminal {
  terminalId: string
  terminal: EmbeddedTerminal | null
  fitAddon: EmbeddedFitAddon | null
  renderer: TerminalRenderer
  hostElement: HTMLDivElement | null
  worktreeId: string
  worktreePath: string
  command: string | null
  commandArgs: string[] | null
  sessionId: string | null
  initialized: boolean // PTY has been started
  replayRequested: boolean // Buffered web replay has been requested for an existing PTY
  opened: boolean // Terminal UI has been opened into hostElement
  readyForOutput: boolean // Ghostty Web needs one settled paint before writes
  outputReadyPromise: Promise<void> | null
  pendingOutput: string[]
  /** Renderer was evicted while its PTY continued running. */
  rendererEvicted: boolean
  /** Bounded output received while an evicted renderer is being rehydrated. */
  detachedOutput: string
  detachedOutputTruncated: boolean
  lastAppearance: TerminalAppearance | null
  appearanceLoadVersion: number
  appearanceResizeTimer: ReturnType<typeof setTimeout> | null
  touchScrollCleanup: (() => void) | null
  compositionGuardCleanup: (() => void) | null
  onStopped?: (exitCode: number | null, signal: string | null) => void
  /** Last time the renderer was detached; used for the detached LRU. */
  lastDetachedAt: number
}

// Module-level Map - persists across React mount/unmount cycles
const instances = new Map<string, PersistentTerminal>()
const inputBuffers = new Map<
  string,
  { data: string; timer: ReturnType<typeof setTimeout> | null }
>()
const outputBuffers = new Map<string, { data: string; scheduled: boolean }>()
// Pending onStopped callbacks for terminals not yet created
const pendingOnStopped = new Map<
  string,
  (exitCode: number | null, signal: string | null) => void
>()

let ghosttyWebReady: Promise<typeof GhosttyWebModule> | null = null
let xtermModules: Promise<
  [typeof XtermModule, typeof XtermFitModule, typeof XtermWebLinksModule]
> | null = null
let preferencesSubscriptionRegistered = false
let detachedRendererTrimTimer: ReturnType<typeof setTimeout> | null = null

const terminalFontFamilyMap: Record<TerminalFont, string> = {
  'jetbrains-mono':
    '"JetBrains Mono", ui-monospace, "SF Mono", Menlo, Monaco, Consolas, monospace',
  'fira-code':
    '"Fira Code", "JetBrains Mono", ui-monospace, "SF Mono", Menlo, Monaco, Consolas, monospace',
  'source-code-pro':
    '"Source Code Pro", ui-monospace, "SF Mono", Menlo, Monaco, Consolas, monospace',
  'sf-mono': '"SF Mono", Menlo, Monaco, Consolas, monospace',
  system: 'ui-monospace, "SF Mono", Menlo, Monaco, Consolas, monospace',
  // Used only when the custom value is blank; see getTerminalFontFamily.
  custom: 'ui-monospace, "SF Mono", Menlo, Monaco, Consolas, monospace',
}

function getConfiguredRenderer(): TerminalRenderer {
  const preferences = queryClient.getQueryData<AppPreferences>(
    preferencesQueryKeys.preferences()
  )
  const renderer =
    preferences?.terminal_renderer ?? defaultPreferences.terminal_renderer
  return renderer === 'ghostty-web' ? 'ghostty-web' : 'xterm'
}

function ensureGhosttyWebReady(): Promise<typeof GhosttyWebModule> {
  if (!ghosttyWebReady) {
    ghosttyWebReady = import('ghostty-web').then(async mod => {
      await mod.init()
      return mod
    })
  }
  return ghosttyWebReady
}

function loadXtermModules() {
  if (!xtermModules) {
    xtermModules = Promise.all([
      import('@xterm/xterm'),
      import('@xterm/addon-fit'),
      import('@xterm/addon-web-links'),
    ])
    // Allow a retry after a transient chunk-load failure.
    xtermModules.catch(() => {
      xtermModules = null
    })
  }
  return xtermModules
}

function getTerminalFontFamily(): string {
  const preferences = queryClient.getQueryData<AppPreferences>(
    preferencesQueryKeys.preferences()
  )
  const font = preferences?.terminal_font ?? defaultPreferences.terminal_font
  if (font === 'custom') {
    return (
      resolveCustomTerminalFont(preferences?.terminal_font_custom) ??
      terminalFontFamilyMap.system
    )
  }
  return (
    terminalFontFamilyMap[
      font ?? defaultPreferences.terminal_font ?? 'system'
    ] ?? terminalFontFamilyMap.system
  )
}

function getTerminalFontSize(): number {
  const preferences = queryClient.getQueryData<AppPreferences>(
    preferencesQueryKeys.preferences()
  )
  const size =
    preferences?.terminal_font_size ?? defaultPreferences.terminal_font_size
  return typeof size === 'number' && Number.isFinite(size)
    ? Math.min(24, Math.max(10, size))
    : 13
}

function getTerminalAppearance(): TerminalAppearance {
  return {
    fontFamily: getTerminalFontFamily(),
    fontSize: getTerminalFontSize(),
    theme: getTerminalTheme(),
  }
}

function hasSameFont(
  first: TerminalAppearance,
  second: TerminalAppearance
): boolean {
  return (
    first.fontFamily === second.fontFamily && first.fontSize === second.fontSize
  )
}

async function getLoadedTerminalAppearance(): Promise<TerminalAppearance> {
  let appearance = getTerminalAppearance()

  while (true) {
    await ensureTerminalFontLoaded(appearance.fontFamily, appearance.fontSize)
    const current = getTerminalAppearance()
    if (hasSameFont(appearance, current)) return current
    appearance = current
  }
}

function hasThemeChanged(
  previous: TerminalAppearance | null,
  next: TerminalAppearance
): boolean {
  if (!previous) return true
  return (
    previous.theme.background !== next.theme.background ||
    previous.theme.foreground !== next.theme.foreground ||
    previous.theme.cursor !== next.theme.cursor ||
    previous.theme.selectionBackground !== next.theme.selectionBackground ||
    previous.theme.selectionForeground !== next.theme.selectionForeground
  )
}

function scheduleAppearanceResize(instance: PersistentTerminal): void {
  if (!instance.terminal || !instance.fitAddon) return
  if (instance.appearanceResizeTimer) {
    clearTimeout(instance.appearanceResizeTimer)
  }

  instance.appearanceResizeTimer = setTimeout(() => {
    instance.appearanceResizeTimer = null
    if (!instance.terminal || !instance.fitAddon) return
    instance.fitAddon.fit()
    const forCommand = instance.command != null && instance.command.length > 0
    const { cols, rows } = getSafeTerminalDimensions(instance.terminal, {
      forCommand,
    })
    if (!instance.initialized) return
    invoke('terminal_resize', {
      terminalId: instance.terminalId,
      cols,
      rows,
    }).catch(console.error)
  }, 120)
}

function getSafeTerminalDimensions(
  terminal: EmbeddedTerminal,
  options?: { forCommand?: boolean }
): {
  cols: number
  rows: number
} {
  return resolveSafeTerminalDimensions(terminal.cols, terminal.rows, options)
}

function disableGhosttyScrollbar(instance: PersistentTerminal): void {
  if (instance.renderer !== 'ghostty-web' || !instance.terminal) return

  const renderer = (instance.terminal as GhosttyWebTerminal).renderer as
    | { renderScrollbar?: (...args: unknown[]) => void }
    | undefined

  if (renderer?.renderScrollbar) {
    renderer.renderScrollbar = () => undefined
  }
}

/** Translate vertical touch drags into terminal scrollback movement.
 *  xterm.js v6 has no touch handling — the `.xterm-screen` layer paints over
 *  the scrollable `.xterm-viewport`, so native touch-drag never scrolls it.
 *  Returns a cleanup fn that removes the listeners (null if unsupported). */
function attachTouchScroll(instance: PersistentTerminal): (() => void) | null {
  const terminal = instance.terminal
  const host = instance.hostElement
  if (!terminal || !host) return null

  const scrollLines = (terminal as { scrollLines?: (amount: number) => void })
    .scrollLines
  if (typeof scrollLines !== 'function') return null

  let lastY: number | null = null
  let remainder = 0

  const cellHeight = (): number => {
    const rows = terminal.rows
    const height = host.clientHeight
    if (rows >= 1 && Number.isFinite(height) && height > 0) {
      return height / rows
    }
    // Fallback: font size with typical line-height when dimensions are absent.
    return Math.max(8, getTerminalFontSize() * 1.2)
  }

  const onTouchStart = (event: TouchEvent): void => {
    if (event.touches.length !== 1) {
      lastY = null
      return
    }
    lastY = event.touches[0]?.clientY ?? null
    remainder = 0
  }

  const onTouchMove = (event: TouchEvent): void => {
    // Yield to the Termius-style long-press arrow gesture when active.
    if (isArrowGestureActive(instance.terminalId)) {
      lastY = null
      remainder = 0
      return
    }
    if (lastY === null || event.touches.length !== 1) return
    const y = event.touches[0]?.clientY
    if (y === undefined) return

    // Finger moving down (y increases) reveals older scrollback → scroll up.
    remainder += lastY - y
    lastY = y

    const unit = cellHeight()
    const lines = Math.trunc(remainder / unit)
    if (lines !== 0) {
      remainder -= lines * unit
      scrollLines.call(terminal, lines)
    }
    // Suppress page scroll / pull-to-refresh while dragging in the terminal.
    event.preventDefault()
  }

  const onTouchEnd = (): void => {
    lastY = null
    remainder = 0
  }

  host.addEventListener('touchstart', onTouchStart, { passive: true })
  host.addEventListener('touchmove', onTouchMove, { passive: false })
  host.addEventListener('touchend', onTouchEnd, { passive: true })
  host.addEventListener('touchcancel', onTouchEnd, { passive: true })

  return () => {
    host.removeEventListener('touchstart', onTouchStart)
    host.removeEventListener('touchmove', onTouchMove)
    host.removeEventListener('touchend', onTouchEnd)
    host.removeEventListener('touchcancel', onTouchEnd)
  }
}

function clearFreshTerminalDisplay(instance: PersistentTerminal): void {
  if (!instance.terminal) return

  try {
    instance.terminal.clear()
  } catch {
    // ignore — some renderers may not be fully drawable until the next frame
  }
}

function scheduleAnimationFrame(callback: () => void): void {
  // requestAnimationFrame is paused when the document is hidden, and macOS
  // App Nap / window minimization can suspend the webview for minutes at a
  // time. Fall back to setTimeout while hidden so PTY output and echo keep
  // flowing — otherwise terminals appear frozen after a few minutes idle.
  const hidden =
    typeof document !== 'undefined' && document.visibilityState === 'hidden'
  if (!hidden && typeof requestAnimationFrame === 'function') {
    requestAnimationFrame(callback)
    return
  }
  setTimeout(callback, 16)
}

function scheduleGhosttyOutputReady(
  instance: PersistentTerminal
): Promise<void> {
  if (instance.renderer !== 'ghostty-web') {
    instance.readyForOutput = true
    instance.outputReadyPromise = Promise.resolve()
    return instance.outputReadyPromise
  }

  instance.readyForOutput = false
  instance.outputReadyPromise = new Promise(resolve => {
    scheduleAnimationFrame(() => {
      scheduleAnimationFrame(() => {
        window.setTimeout(() => {
          if (!instances.has(instance.terminalId) || !instance.terminal) {
            resolve()
            return
          }

          instance.readyForOutput = true
          if (instance.pendingOutput.length > 0) {
            const bufferedOutput = instance.pendingOutput.join('')
            instance.pendingOutput = []
            queueTerminalOutput(instance, bufferedOutput)
          }
          resolve()
        }, 50)
      })
    })
  })
  return instance.outputReadyPromise
}

async function applyTerminalAppearance(
  instance: PersistentTerminal
): Promise<void> {
  if (!instance.terminal) return

  const loadVersion = ++instance.appearanceLoadVersion
  const next = getTerminalAppearance()
  const previous = instance.lastAppearance
  const fontChanged =
    !previous ||
    previous.fontFamily !== next.fontFamily ||
    previous.fontSize !== next.fontSize
  const themeChanged = hasThemeChanged(previous, next)

  if (!fontChanged && !themeChanged) return

  if (fontChanged) {
    await ensureTerminalFontLoaded(next.fontFamily, next.fontSize)
    if (
      loadVersion !== instance.appearanceLoadVersion ||
      !isCurrentInstance(instance.terminalId, instance) ||
      !instance.terminal ||
      !hasSameFont(next, getTerminalAppearance())
    ) {
      return
    }
  }

  const current = getTerminalAppearance()
  const currentThemeChanged = hasThemeChanged(previous, current)

  if (currentThemeChanged) {
    instance.terminal.options.theme = current.theme
  }
  if (fontChanged) {
    instance.terminal.options.fontFamily = current.fontFamily
    instance.terminal.options.fontSize = current.fontSize
    scheduleAppearanceResize(instance)
  }

  instance.lastAppearance = current
}

function ensurePreferencesSubscription(): void {
  if (preferencesSubscriptionRegistered) return
  preferencesSubscriptionRegistered = true
  queryClient.getQueryCache().subscribe(event => {
    if (event.query.queryHash !== '["preferences"]') return
    if (event.type !== 'updated') return
    for (const instance of instances.values()) {
      void applyTerminalAppearance(instance)
    }
  })
}

/** Register one document/window wake handler that forces all xterm instances
 *  to repaint when the webview resumes from idle/sleep (issue #320).
 *  RAF-based DOM renderer can stall after macOS App Nap or DPMS sleep;
 *  terminal.refresh() kicks the render queue without needing a new frame. */
let wakeHandlerRegistered = false
function ensureWakeHandler(): void {
  if (wakeHandlerRegistered) return
  wakeHandlerRegistered = true
  const wake = () => {
    if (document.visibilityState !== 'visible') return

    // Drain any output buffered while we were hidden: the scheduled flush
    // (rAF or setTimeout) may not have fired yet, and we want the user to
    // see current PTY state immediately on resume rather than after the
    // next event arrives.
    for (const [terminalId, buffer] of [...outputBuffers]) {
      if (!buffer.data) {
        outputBuffers.delete(terminalId)
        continue
      }
      const inst = instances.get(terminalId)
      if (!inst?.terminal) {
        if (inst?.rendererEvicted) {
          appendDetachedOutput(inst, buffer.data)
        }
        outputBuffers.delete(terminalId)
        continue
      }
      if (inst.renderer === 'ghostty-web' && !inst.readyForOutput) {
        inst.pendingOutput.push(buffer.data)
      } else {
        try {
          inst.terminal.write(buffer.data)
        } catch {
          // ignore — terminal may be in mid-dispose
        }
      }
      outputBuffers.delete(terminalId)
    }

    // Flush any input still sitting in the debounce window — characters
    // typed (or queued) while hidden should land now so the prompt advances.
    for (const terminalId of [...inputBuffers.keys()]) {
      flushTerminalInput(terminalId)
    }
    // Also deliver sticky Ctrl-C/D/Z held across a remote WS blip (issue #635).
    flushPendingCriticalInput()

    for (const inst of instances.values()) {
      if (!inst.terminal || inst.renderer !== 'xterm') continue
      try {
        ;(inst.terminal as XtermTerminal).refresh(
          0,
          Math.max(0, inst.terminal.rows - 1)
        )
      } catch {
        // ignore — terminal may be in mid-dispose
      }
    }
  }
  document.addEventListener('visibilitychange', wake)
  window.addEventListener('focus', wake)
}

const FALLBACK_TERMINAL_BACKGROUND = '#101010'
const FALLBACK_TERMINAL_FOREGROUND = '#fafafa'

let cachedPrefs: Pick<
  AppPreferences,
  'terminal_background' | 'terminal_background_custom'
> = {
  terminal_background: 'auto',
  terminal_background_custom: null,
}

export function setTerminalPreferences(
  prefs: Pick<
    AppPreferences,
    'terminal_background' | 'terminal_background_custom'
  >
): void {
  cachedPrefs = {
    terminal_background: prefs.terminal_background,
    terminal_background_custom: prefs.terminal_background_custom,
  }
}

function getRootColorVariable(name: string, fallback: string): string {
  if (typeof window === 'undefined' || typeof document === 'undefined') {
    return fallback
  }

  const value = getComputedStyle(document.documentElement)
    .getPropertyValue(name)
    .trim()

  return value || fallback
}

function getThemeFromCss(): ResolvedTerminalTheme {
  const foreground = getRootColorVariable(
    '--card-foreground',
    FALLBACK_TERMINAL_FOREGROUND
  )

  return {
    background: getRootColorVariable(
      '--background',
      FALLBACK_TERMINAL_BACKGROUND
    ),
    foreground,
    cursor: foreground,
    selectionBackground: 'rgba(96, 165, 250, 0.35)',
    selectionForeground: foreground,
  }
}

function shouldLetAppHandleShortcut(event: KeyboardEvent): boolean {
  // Mod+Shift+Escape: unfocus terminal (platform mod, or either key as escape hatch)
  if (
    (event.metaKey || event.ctrlKey) &&
    event.shiftKey &&
    !event.altKey &&
    event.code === 'Escape'
  ) {
    return true
  }

  const target = event.target
  if (
    target instanceof HTMLElement &&
    target.closest('[data-terminal-surface="session"]')
  ) {
    return false
  }

  // Only the platform primary mod (Cmd on macOS native, Ctrl elsewhere) is
  // reserved for app shortcuts. Control on macOS native must reach the PTY
  // (issue #615: Ctrl+T must not open a new terminal tab).
  if (!isModKeyEvent(event)) return false
  const code = event.code
  // Mod+` → toggle terminal panel
  if (code === 'Backquote') return true
  // Mod+T → new terminal tab
  if (!event.shiftKey && !event.altKey && code === 'KeyT') return true
  // Mod+W → close terminal tab
  if (!event.shiftKey && !event.altKey && code === 'KeyW') return true
  // Mod+1..9 → switch terminal tab
  if (!event.shiftKey && !event.altKey && /^Digit[1-9]$/.test(code)) {
    return true
  }
  // Mod+Alt+Backspace → cancel prompt
  return event.altKey && (code === 'Backspace' || code === 'Delete')
}

/**
 * Terminals send the same carriage return for Enter and Shift+Enter, so a CLI
 * that submits on Enter (Claude Code, Codex, …) sends the message instead of
 * inserting a newline. Terminals that can tell them apart encode the modifier
 * with CSI u (kitty keyboard protocol): `CSI 13 ; 2 u` is Enter with Shift.
 * xterm.js does not implement that protocol, so the sequence is injected here.
 * https://code.claude.com/docs/en/terminal-config
 */
export const SHIFT_ENTER_SEQUENCE = '\x1b[13;2u'

/**
 * True for every event of a Shift+Enter press. The renderer calls its key
 * handler for keydown, keypress and keyup, so all three must be suppressed —
 * letting keypress through makes the terminal send its own carriage return in
 * addition to the sequence, which the CLI reads as submit.
 */
export function isShiftEnterEvent(event: KeyboardEvent): boolean {
  return (
    event.key === 'Enter' &&
    event.shiftKey &&
    !event.ctrlKey &&
    !event.altKey &&
    !event.metaKey &&
    // An Enter that confirms IME composition belongs to the composition, not
    // to the terminal (issue #584; WKWebView reports keyCode 229 instead).
    !event.isComposing &&
    event.keyCode !== 229
  )
}

/**
 * Handle one key event of a possible Shift+Enter press for a terminal.
 *
 * Returns true when the renderer must not process the event itself: emitting
 * the sequence AND letting the renderer run would send a carriage return too,
 * which the CLI reads as submit. Callers map that to their own convention.
 */
export function handleShiftEnterKey(
  terminalId: string,
  event: KeyboardEvent
): boolean {
  if (!isShiftEnterEvent(event)) return false
  if (!acceptsModifierEncodedKeys(terminalId)) return false
  if (shouldSendShiftEnterSequence(event)) {
    queueTerminalInput(terminalId, SHIFT_ENTER_SEQUENCE)
  }
  return true
}

/** Only the keydown of that press may emit the sequence, or it repeats. */
export function shouldSendShiftEnterSequence(event: KeyboardEvent): boolean {
  return event.type === 'keydown' && isShiftEnterEvent(event)
}

/**
 * Whether the foreground program can read modifier-encoded keys, tracked from
 * its own output. Two signals:
 *
 * - The kitty keyboard protocol: a program pushes flags with `CSI > flags u`,
 *   restores them with `CSI < number u`, or sets them with `CSI = flags ; n u`.
 *   This is the only signal a real terminal acts on.
 * - Focus reporting (`CSI ? 1004 h`). Claude Code negotiates no keyboard
 *   protocol at all, yet parses CSI u input; focus reporting is the narrowest
 *   mode it does enable. Trusting it is deliberately more aggressive than any
 *   terminal emulator, so keep it as tight as possible: the alternate screen
 *   buffer is NOT trusted, because `less`, `htop`, `fzf` and classic `vim` use
 *   it without reading CSI u — and in vim's insert mode a stray `\x1b[13;2u`
 *   leaves insert, repeats a search and then undoes two changes.
 *
 * A plain shell prompt enables neither, which is what keeps Shift+Enter from
 * spraying `;2u` into a command line that cannot read it.
 *
 * ponytail: a program killed before it restores the mode leaves the verdict
 * stuck on until the terminal is closed. Track the foreground process if that
 * ever matters.
 */
interface TerminalKeyboardState {
  kittyFlags: number
  /** Saved flag values from kitty keyboard protocol pushes. */
  kittyStack: number[]
  focusReporting: boolean
  /** DECSET 2004. The program asked to receive pastes wrapped in CSI 200~/201~. */
  bracketedPaste: boolean
  /** Trailing partial escape sequence carried over between output chunks. */
  tail: string
}

const keyboardStates = new Map<string, TerminalKeyboardState>()
// eslint-disable-next-line no-control-regex -- ESC starts every CSI sequence
const KITTY_KEYBOARD_SEQUENCE = /\x1b\[([<>=])([0-9;]*)u/g
// eslint-disable-next-line no-control-regex -- ESC starts every CSI sequence
const PRIVATE_MODE_SEQUENCE = /\x1b\[\?([0-9;]+)([hl])/g
// eslint-disable-next-line no-control-regex -- ESC starts every CSI sequence
const PARTIAL_TAIL = /\x1b\[?[<>=?]?[0-9;]*$/
/** A CSI introducer is a handful of bytes; never carry more than this. */
const MAX_TAIL_LENGTH = 32
/** Match kitty's requirement that terminals use a bounded flag stack. */
const MAX_KITTY_STACK_DEPTH = 64

function getKeyboardState(terminalId: string): TerminalKeyboardState {
  const existing = keyboardStates.get(terminalId)
  if (existing) return existing
  const created = {
    kittyFlags: 0,
    kittyStack: [],
    focusReporting: false,
    bracketedPaste: false,
    tail: '',
  }
  keyboardStates.set(terminalId, created)
  return created
}

export function trackTerminalKeyboardMode(
  terminalId: string,
  data: string
): void {
  const existing = keyboardStates.get(terminalId)
  if (!existing?.tail && !data.includes('\x1b')) return

  const state = getKeyboardState(terminalId)
  const text = state.tail + data

  for (const [, kind, params] of text.matchAll(KITTY_KEYBOARD_SEQUENCE)) {
    if (kind === '>') {
      state.kittyStack.push(state.kittyFlags)
      if (state.kittyStack.length > MAX_KITTY_STACK_DEPTH) {
        state.kittyStack.shift()
      }
      state.kittyFlags = Number(params) || 0
    } else if (kind === '<') {
      const count = Number(params) || 1
      const restoreCount = Math.min(count, state.kittyStack.length)
      for (let index = 0; index < restoreCount; index += 1) {
        state.kittyFlags = state.kittyStack.pop() ?? 0
      }
      if (count > restoreCount) state.kittyFlags = 0
    } else {
      const [flagsParam, modeParam] = (params ?? '').split(';')
      const flags = Number(flagsParam) || 0
      const mode = Number(modeParam) || 1
      if (mode === 2) state.kittyFlags |= flags
      else if (mode === 3) state.kittyFlags &= ~flags
      else state.kittyFlags = flags
    }
  }

  for (const [, params, action] of text.matchAll(PRIVATE_MODE_SEQUENCE)) {
    const enabled = action === 'h'
    for (const mode of (params ?? '').split(';')) {
      if (mode === '1004') state.focusReporting = enabled
      else if (mode === '2004') state.bracketedPaste = enabled
    }
  }

  state.tail = (text.match(PARTIAL_TAIL)?.[0] ?? '').slice(-MAX_TAIL_LENGTH)
}

/** True after the PTY enables bracketed paste (CSI ? 2004 h) and before it disables it. */
export function terminalAcceptsBracketedPaste(terminalId: string): boolean {
  return keyboardStates.get(terminalId)?.bracketedPaste ?? false
}

export function acceptsModifierEncodedKeys(terminalId: string): boolean {
  const state = keyboardStates.get(terminalId)
  if (!state) return false
  // Disambiguation (bit 1) and report-all-keys (bit 8) encode Shift+Enter.
  return Boolean(state.kittyFlags & 0b1001) || state.focusReporting
}

function forgetTerminalKeyboardMode(terminalId: string): void {
  keyboardStates.delete(terminalId)
}

const INPUT_FLUSH_DELAY_MS = 5

/** Control chars that must never be silently dropped on a brief WS disconnect
 *  (issue #635). Typing general keys while offline is discarded on purpose;
 *  interrupt/EOF/suspend are sticky until the transport is back. */
const CRITICAL_TERMINAL_CONTROL_CHARS = new Set(['\u0003', '\u0004', '\u001a'])

/** Pending critical control input held while the WebSocket is down, keyed by
 *  terminal id. Flushed on reconnect / wake. */
const pendingCriticalInput = new Map<string, string>()

function extractCriticalControlChars(data: string): string {
  let out = ''
  for (const ch of data) {
    if (CRITICAL_TERMINAL_CONTROL_CHARS.has(ch)) out += ch
  }
  return out
}

function shouldFlushTerminalInputNow(data: string): boolean {
  return (
    data.includes('\r') ||
    data.includes('\n') ||
    data.includes('\u0003') || // Ctrl-C
    data.includes('\u0004') || // Ctrl-D
    data.includes('\u001a') // Ctrl-Z
  )
}

function sendTerminalWrite(terminalId: string, data: string): void {
  if (!data) return
  invoke('terminal_write', { terminalId, data }).catch(error => {
    console.error('[terminal-instances] terminal_write failed:', error)
    // Re-queue only critical control bytes so a flaky remote link cannot
    // swallow Ctrl-C while the process keeps holding the port.
    const critical = extractCriticalControlChars(data)
    if (!critical) return
    const existing = pendingCriticalInput.get(terminalId) ?? ''
    pendingCriticalInput.set(terminalId, existing + critical)
  })
}

function flushPendingCriticalInput(terminalId?: string): void {
  if (!isTransportConnected()) return
  const ids = terminalId ? [terminalId] : [...pendingCriticalInput.keys()]
  for (const id of ids) {
    const data = pendingCriticalInput.get(id)
    if (!data) continue
    pendingCriticalInput.delete(id)
    sendTerminalWrite(id, data)
  }
}

function flushTerminalInput(terminalId: string): void {
  const buffer = inputBuffers.get(terminalId)
  if (!buffer) return
  if (buffer.timer) clearTimeout(buffer.timer)
  inputBuffers.delete(terminalId)
  if (!buffer.data) return

  if (!isTransportConnected()) {
    // Hold interrupt/EOF/suspend until reconnect; drop everything else.
    const critical = extractCriticalControlChars(buffer.data)
    if (critical) {
      const existing = pendingCriticalInput.get(terminalId) ?? ''
      pendingCriticalInput.set(terminalId, existing + critical)
    }
    return
  }

  sendTerminalWrite(terminalId, buffer.data)
}

function discardTerminalInput(terminalId: string): void {
  const buffer = inputBuffers.get(terminalId)
  if (buffer?.timer) clearTimeout(buffer.timer)
  inputBuffers.delete(terminalId)
  pendingCriticalInput.delete(terminalId)
}

function queueTerminalInput(terminalId: string, data: string): void {
  if (!isTransportConnected()) {
    // Do not buffer normal keystrokes while offline (dump-on-reconnect is a
    // footgun). Critical control sequences are the exception — losing Ctrl-C
    // leaves remote processes running and injects their logs into typing.
    const critical = extractCriticalControlChars(data)
    if (critical) {
      const existing = pendingCriticalInput.get(terminalId) ?? ''
      pendingCriticalInput.set(terminalId, existing + critical)
    }
    return
  }

  // Deliver any sticky interrupts from a prior disconnect first so they land
  // before newly typed characters.
  flushPendingCriticalInput(terminalId)

  const buffer = inputBuffers.get(terminalId) ?? {
    data: '',
    timer: null,
  }
  buffer.data += data
  if (buffer.timer) clearTimeout(buffer.timer)

  if (shouldFlushTerminalInputNow(data)) {
    inputBuffers.set(terminalId, buffer)
    flushTerminalInput(terminalId)
    return
  }

  buffer.timer = setTimeout(
    () => flushTerminalInput(terminalId),
    INPUT_FLUSH_DELAY_MS
  )
  inputBuffers.set(terminalId, buffer)
}

/**
 * Inject input into a terminal PTY (extra-keys bar, image drop, tests).
 * Uses the same coalescing path as xterm onData.
 */
export function writeTerminalInput(terminalId: string, data: string): void {
  if (!data) return
  queueTerminalInput(terminalId, data)
}

function queueTerminalOutput(instance: PersistentTerminal, data: string): void {
  if (!data) return
  if (!instance.terminal) {
    if (instance.rendererEvicted) {
      appendDetachedOutput(instance, data)
    }
    return
  }
  if (instance.renderer === 'ghostty-web' && !instance.readyForOutput) {
    instance.pendingOutput.push(data)
    return
  }

  const terminalId = instance.terminalId
  const buffer = outputBuffers.get(terminalId) ?? {
    data: '',
    scheduled: false,
  }
  buffer.data += data
  outputBuffers.set(terminalId, buffer)

  if (buffer.scheduled) return
  buffer.scheduled = true

  scheduleAnimationFrame(() => {
    const latest = outputBuffers.get(terminalId)
    if (!latest) return
    outputBuffers.delete(terminalId)

    const current = instances.get(terminalId)
    if (!current?.terminal || !latest.data) return
    if (current.renderer === 'ghostty-web' && !current.readyForOutput) {
      current.pendingOutput.push(latest.data)
      return
    }
    try {
      current.terminal.write(latest.data)
    } catch {
      // ignore — terminal may be in mid-dispose
    }
  })
}

async function createTerminalForRenderer(
  renderer: TerminalRenderer,
  worktreePath: string,
  terminalId: string
): Promise<{
  terminal: EmbeddedTerminal
  fitAddon: EmbeddedFitAddon
  appearance: TerminalAppearance
}> {
  const appearance = await getLoadedTerminalAppearance()
  const terminalOptions = {
    cursorBlink: true,
    scrollback: TERMINAL_SCROLLBACK_LINES,
    fontSize: appearance.fontSize,
    fontFamily: appearance.fontFamily,
    fontWeight: 400,
    fontWeightBold: 500,
    theme: appearance.theme,
  }

  if (renderer === 'ghostty-web') {
    const { Terminal: GhosttyWebTerminal, FitAddon: GhosttyWebFitAddon } =
      await ensureGhosttyWebReady()
    const terminal = new GhosttyWebTerminal(terminalOptions)
    terminal.attachCustomKeyEventHandler(event => {
      // ghostty-web uses the inverse convention from xterm.js:
      // true means "custom handler consumed/prevented default".
      if (handleShiftEnterKey(terminalId, event)) return true
      return shouldLetAppHandleShortcut(event)
    })
    const fitAddon = new GhosttyWebFitAddon()
    terminal.loadAddon(fitAddon)
    return { terminal, fitAddon, appearance }
  }

  const [
    { Terminal: XtermTerminal },
    { FitAddon: XtermFitAddon },
    { WebLinksAddon },
  ] = await loadXtermModules()
  const terminal = new XtermTerminal({
    ...terminalOptions,
    allowProposedApi: true,
    // OSC 8 hyperlinks: xterm's default handler calls window.confirm(); open
    // the link directly instead.
    linkHandler: {
      activate: (_event, uri) => {
        openExternal(uri)
      },
    },
  })
  terminal.attachCustomKeyEventHandler(event => {
    // Returning false keeps xterm from also sending its own carriage return.
    // xterm skips its own cancel() on that path, so prevent the default here.
    if (handleShiftEnterKey(terminalId, event)) {
      event.preventDefault()
      return false
    }
    if (shouldLetAppHandleShortcut(event)) return false
    // All other CMD shortcuts: xterm consumes them (prevents app actions)
    return true
  })

  const fitAddon = new XtermFitAddon()
  terminal.loadAddon(fitAddon)
  terminal.loadAddon(
    new WebLinksAddon((_event, uri) => {
      openExternal(uri)
    })
  )
  // File links open in a local editor; the phone app has none.
  if (hasLocalMachine())
    terminal.registerLinkProvider(
      new LocalTerminalLinkProvider(terminal, worktreePath, () => {
        const preferences = queryClient.getQueryData<AppPreferences>(
          preferencesQueryKeys.preferences()
        )
        return preferences?.editor
      })
    )
  registerOsc52ClipboardHandler(terminal)
  return { terminal, fitAddon, appearance }
}

async function ensureTerminalCreated(
  terminalId: string,
  instance: PersistentTerminal
): Promise<EmbeddedTerminal | null> {
  if (instance.terminal) {
    instance.terminal.options.theme = getTerminalTheme()
    return instance.terminal
  }

  try {
    const { terminal, fitAddon, appearance } = await createTerminalForRenderer(
      instance.renderer,
      instance.worktreePath,
      terminalId
    )

    if (!isCurrentInstance(terminalId, instance)) {
      terminal.dispose()
      return null
    }

    instance.terminal = terminal
    instance.fitAddon = fitAddon
    instance.lastAppearance = appearance
    registerTerminalInputHandlers(terminalId, terminal)
    return terminal
  } catch (error) {
    console.error('[terminal-instances] failed to create terminal:', error)
    return null
  }
}

function registerTerminalInputHandlers(
  terminalId: string,
  terminal: EmbeddedTerminal
): void {
  // Handle user input - forward to PTY.
  // Drop input while transport is disconnected: queueing 30s+ of keystrokes
  // and dumping them into the shell on reattach = footgun (e.g. dangerous
  // partial commands executed). Banner makes the dropped state visible.
  terminal.onData(data => {
    queueTerminalInput(terminalId, data)
  })
}

let terminalBackendListenersReady: Promise<void> | null = null

function ensureTerminalBackendListeners(): Promise<void> {
  if (terminalBackendListenersReady) return terminalBackendListenersReady

  terminalBackendListenersReady = Promise.all(
    [
      listen<TerminalOutputEvent>('terminal:output', event => {
        const terminalId = event.payload.terminal_id
        const inst = instances.get(terminalId)
        if (!inst) return
        // Track here, not in queueTerminalOutput: buffered output re-enters
        // that function, which would count a kitty push twice and leave the
        // stack permanently non-empty.
        trackTerminalKeyboardMode(terminalId, event.payload.data)
        queueTerminalOutput(inst, event.payload.data)
      }),
      listen<TerminalStartedEvent>('terminal:started', event => {
        useTerminalStore
          .getState()
          .setTerminalRunning(event.payload.terminal_id, true)
        trimDetachedTerminalRenderers()
      }),
      listen<TerminalStoppedEvent>('terminal:stopped', event => {
        handleTerminalStopped(event.payload)
      }),
    ].map(listener =>
      listener.catch(error => {
        console.error(
          '[terminal-instances] failed to register listener:',
          error
        )
        return () => undefined
      })
    )
  ).then(() => undefined)

  return terminalBackendListenersReady
}

function isCurrentInstance(
  terminalId: string,
  instance: PersistentTerminal
): boolean {
  return instances.get(terminalId) === instance
}

async function waitForTerminalReady(
  terminalId: string,
  instance: PersistentTerminal
): Promise<boolean> {
  await ensureTerminalBackendListeners()
  if (!isCurrentInstance(terminalId, instance)) return false

  if (instance.outputReadyPromise) {
    await instance.outputReadyPromise
  }

  return isCurrentInstance(terminalId, instance)
}

function handleTerminalStopped(event: TerminalStoppedEvent): void {
  const terminalId = event.terminal_id
  useTerminalStore.getState().setTerminalRunning(terminalId, false)

  const inst = instances.get(terminalId)
  const exitCode = event.exit_code
  const signal = event.signal
  const exitLabel =
    signal != null ? `signal ${signal}` : `code ${exitCode ?? 'unknown'}`
  if (inst) {
    queueTerminalOutput(
      inst,
      `\r\n\x1b[90m[Process exited with ${exitLabel}]\x1b[0m\r\n`
    )
    inst.onStopped?.(exitCode, signal)
  }

  // Keep run-command output visible after exit so errors and logs remain
  // available for inspection. Normal shell tabs still close on a clean exit.
  const storeTerminal =
    inst &&
    (useTerminalStore.getState().terminals[inst.worktreeId] ?? []).find(
      terminal => terminal.id === terminalId
    )
  const isPanel = storeTerminal ? isPanelTerminal(storeTerminal) : true
  const isRunTerminal = inst?.command != null && isPanel
  const shouldAutoClose = shouldAutoCloseTerminal({
    exitCode,
    signal,
    isPanel,
    isRunTerminal,
  })

  if (shouldAutoClose && inst) {
    const wId = inst.worktreeId
    setTimeout(() => {
      if (!instances.has(terminalId)) return // Already disposed
      // eslint-disable-next-line @typescript-eslint/no-empty-function
      invoke('stop_terminal', { terminalId }).catch(() => {})
      disposeTerminal(terminalId)
      const { removeTerminal, setTerminalPanelOpen } =
        useTerminalStore.getState()
      removeTerminal(wId, terminalId)
      const remaining = (
        useTerminalStore.getState().terminals[wId] ?? []
      ).filter(isPanelTerminal)
      if (remaining.length === 0) {
        setTerminalPanelOpen(wId, false)
        useTerminalStore.getState().setTerminalVisibleForWorktree(wId, false)
        useTerminalStore.getState().setModalTerminalOpen(wId, false)
      }
    }, 0)
  } else if (isRunTerminal) {
    // Non-zero exit on a run terminal → mark as failed (red indicator in sidebar)
    useTerminalStore.getState().setTerminalFailed(terminalId, true)
  }
}

function getTerminalTheme(): ResolvedTerminalTheme {
  return resolveTerminalTheme(cachedPrefs, getThemeFromCss)
}

export function applyThemeToAllTerminals(): void {
  const theme = getTerminalTheme()
  for (const inst of instances.values()) {
    if (!inst.terminal) continue
    inst.terminal.options.theme = theme
    try {
      inst.terminal.refresh(0, Math.max(0, inst.terminal.rows - 1))
    } catch {
      // ignore — terminal may be in mid-dispose
    }
  }
}

/** Maximum detached, non-running renderer instances retained in memory. */
export const MAX_DETACHED_TERMINAL_INSTANCES = 20
/** Bound per-terminal renderer history so long-running shells stay compact. */
export const TERMINAL_SCROLLBACK_LINES = 2_000
/** Evict a detached running renderer after this idle period. */
export const RUNNING_RENDERER_IDLE_MS = 5 * 60 * 1000
/** Bound output retained while an evicted renderer is rehydrated. */
export const DETACHED_OUTPUT_BUFFER_CHARS = 512 * 1024

function appendDetachedOutput(
  instance: PersistentTerminal,
  data: string
): void {
  if (!data) return

  if (data.length >= DETACHED_OUTPUT_BUFFER_CHARS) {
    instance.detachedOutput = data.slice(-DETACHED_OUTPUT_BUFFER_CHARS)
    instance.detachedOutputTruncated = true
    return
  }

  const availableChars = DETACHED_OUTPUT_BUFFER_CHARS - data.length
  if (instance.detachedOutput.length > availableChars) {
    instance.detachedOutput = instance.detachedOutput.slice(-availableChars)
    instance.detachedOutputTruncated = true
  }
  instance.detachedOutput += data
}

function clearDetachedOutput(instance: PersistentTerminal): void {
  instance.detachedOutput = ''
  instance.detachedOutputTruncated = false
}

function snapshotTerminalBuffer(instance: PersistentTerminal): string {
  const terminal = instance.terminal
  if (!terminal) return ''

  try {
    // Both renderers expose the xterm-compatible buffer API at runtime, but
    // their published TypeScript declarations do not share that interface.
    const snapshotTerminal = terminal as unknown as {
      rows: number
      buffer: {
        active: {
          viewportY: number
          length: number
          getLine(
            row: number
          ): { translateToString(trimRight?: boolean): string } | undefined
        }
      }
    }
    const buffer = snapshotTerminal.buffer.active
    const firstVisibleRow = Math.max(0, buffer.viewportY)
    const lastVisibleRow = Math.min(
      buffer.length,
      firstVisibleRow + snapshotTerminal.rows
    )
    const lines: string[] = []

    for (let row = firstVisibleRow; row < lastVisibleRow; row += 1) {
      lines.push(buffer.getLine(row)?.translateToString(true) ?? '')
    }

    return lines.join('\r\n')
  } catch {
    // Renderer-specific buffer APIs should never prevent PTY cleanup.
    return ''
  }
}

function restoreDetachedOutput(instance: PersistentTerminal): void {
  if (!instance.rendererEvicted) return

  const bufferedOutput = instance.detachedOutput
  const wasTruncated = instance.detachedOutputTruncated
  clearDetachedOutput(instance)
  instance.rendererEvicted = false

  if (!bufferedOutput && !wasTruncated) return

  const truncationMarker = wasTruncated
    ? '\r\n\x1b[90m[Earlier terminal output was truncated while idle]\x1b[0m\r\n'
    : ''
  queueTerminalOutput(
    instance,
    `\x1b[2J\x1b[H${truncationMarker}${bufferedOutput}`
  )
}

function scheduleDetachedRendererTrim(): void {
  if (detachedRendererTrimTimer) return

  const runningTerminals = useTerminalStore.getState().runningTerminals
  const nextExpiry = [...instances.values()]
    .filter(instance => instance.terminal)
    .filter(instance => !instance.hostElement?.isConnected)
    .filter(instance => runningTerminals.has(instance.terminalId))
    .filter(instance => instance.lastDetachedAt > 0)
    .map(instance => instance.lastDetachedAt + RUNNING_RENDERER_IDLE_MS)
    .sort((left, right) => left - right)[0]

  if (nextExpiry == null) return

  detachedRendererTrimTimer = setTimeout(
    () => {
      detachedRendererTrimTimer = null
      trimDetachedTerminalRenderers()
    },
    Math.max(1_000, nextExpiry - Date.now())
  )
}

function disposeDetachedRenderer(
  instance: PersistentTerminal,
  preserveRunningPty = false
): void {
  const keepPty = preserveRunningPty && instance.initialized
  const bufferedFrame = outputBuffers.get(instance.terminalId)?.data
  if (keepPty) {
    clearDetachedOutput(instance)
    appendDetachedOutput(instance, snapshotTerminalBuffer(instance))
    if (bufferedFrame) appendDetachedOutput(instance, bufferedFrame)
    for (const pendingOutput of instance.pendingOutput) {
      appendDetachedOutput(instance, pendingOutput)
    }
  } else {
    clearDetachedOutput(instance)
  }

  discardTerminalInput(instance.terminalId)
  outputBuffers.delete(instance.terminalId)
  instance.pendingOutput = []
  instance.readyForOutput = false
  instance.outputReadyPromise = null
  instance.appearanceLoadVersion += 1
  if (instance.appearanceResizeTimer) {
    clearTimeout(instance.appearanceResizeTimer)
    instance.appearanceResizeTimer = null
  }
  instance.touchScrollCleanup?.()
  instance.touchScrollCleanup = null
  instance.compositionGuardCleanup?.()
  instance.compositionGuardCleanup = null
  instance.terminal?.dispose()
  instance.hostElement?.remove()

  // Keep the logical terminal entry so the store can reattach it later. A
  // running PTY stays initialized; a stopped terminal follows the existing
  // replay/start path on its next attach.
  instance.terminal = null
  instance.fitAddon = null
  instance.hostElement = null
  instance.opened = false
  instance.initialized = keepPty
  instance.replayRequested = false
  instance.rendererEvicted = keepPty
  instance.lastAppearance = null
  instance.lastDetachedAt = 0
}

function trimDetachedTerminalRenderers(protectedTerminalId?: string): void {
  const now = Date.now()
  const runningTerminals = useTerminalStore.getState().runningTerminals
  const candidates = [...instances.values()]
    .filter(instance => instance.terminal)
    .filter(instance => instance.terminalId !== protectedTerminalId)
    .filter(instance => !runningTerminals.has(instance.terminalId))
    .filter(instance => !instance.hostElement?.isConnected)
    .sort((left, right) => left.lastDetachedAt - right.lastDetachedAt)

  const excess = candidates.length - MAX_DETACHED_TERMINAL_INSTANCES
  for (const instance of excess > 0 ? candidates.slice(0, excess) : []) {
    disposeDetachedRenderer(instance)
  }

  const idleRunningCandidates = [...instances.values()]
    .filter(instance => instance.terminal)
    .filter(instance => instance.terminalId !== protectedTerminalId)
    .filter(instance => runningTerminals.has(instance.terminalId))
    .filter(instance => !instance.hostElement?.isConnected)
    .filter(
      instance =>
        instance.lastDetachedAt > 0 &&
        now - instance.lastDetachedAt >= RUNNING_RENDERER_IDLE_MS
    )
    .sort((left, right) => left.lastDetachedAt - right.lastDetachedAt)

  for (const instance of idleRunningCandidates) {
    disposeDetachedRenderer(instance, true)
  }

  scheduleDetachedRendererTrim()
}

/**
 * Get existing terminal instance or create a new one.
 * Records which renderer this tab should use. The renderer instance and event
 * listeners are created lazily because ghostty-web requires async WASM init.
 * Does NOT start PTY - that happens in attachToContainer when first attached.
 */
export function getOrCreateTerminal(
  terminalId: string,
  options: {
    worktreeId: string
    worktreePath: string
    command?: string | null
    commandArgs?: string[] | null
    sessionId?: string | null
  }
): PersistentTerminal {
  const existing = instances.get(terminalId)
  if (existing) {
    if (existing.terminal) {
      existing.terminal.options.theme = getTerminalTheme()
    }
    return existing
  }

  const {
    worktreeId,
    worktreePath,
    command = null,
    commandArgs = null,
    sessionId = null,
  } = options

  // Ensure the visibility/focus wake handler is running.
  ensureWakeHandler()
  // Keep existing terminal renderers in sync when font settings change.
  ensurePreferencesSubscription()
  // One backend listener per terminal event type, not per terminal instance.
  void ensureTerminalBackendListeners()

  const renderer = getConfiguredRenderer()
  const instance: PersistentTerminal = {
    terminalId,
    terminal: null,
    fitAddon: null,
    renderer,
    hostElement: null,
    worktreeId,
    worktreePath,
    command,
    commandArgs,
    sessionId,
    initialized: false,
    replayRequested: false,
    opened: false,
    readyForOutput: renderer !== 'ghostty-web',
    outputReadyPromise: renderer === 'ghostty-web' ? null : Promise.resolve(),
    pendingOutput: [],
    rendererEvicted: false,
    detachedOutput: '',
    detachedOutputTruncated: false,
    lastAppearance: null,
    appearanceLoadVersion: 0,
    appearanceResizeTimer: null,
    touchScrollCleanup: null,
    compositionGuardCleanup: null,
    lastDetachedAt: Date.now(),
  }

  // Apply any pending onStopped callback registered before creation
  const pendingCb = pendingOnStopped.get(terminalId)
  if (pendingCb) {
    instance.onStopped = pendingCb
    pendingOnStopped.delete(terminalId)
  }

  instances.set(terminalId, instance)
  trimDetachedTerminalRenderers(terminalId)
  return instance
}

/**
 * Get terminal instance by ID.
 */
export function getInstance(
  terminalId: string
): PersistentTerminal | undefined {
  return instances.get(terminalId)
}

/**
 * Attach terminal to a DOM container.
 * If first attach, calls terminal.open(). Otherwise moves DOM element.
 * Starts PTY if not already initialized.
 */
export async function attachToContainer(
  terminalId: string,
  container: HTMLDivElement
): Promise<void> {
  const instance = instances.get(terminalId)
  if (!instance) {
    console.error(
      '[terminal-instances] attachToContainer: instance not found:',
      terminalId
    )
    return
  }

  const terminal = await ensureTerminalCreated(terminalId, instance)
  const fitAddon = instance.fitAddon
  if (!terminal || !fitAddon) {
    return
  }

  const { worktreePath, command, commandArgs, sessionId } = instance

  terminal.options.theme = getTerminalTheme()

  if (!instance.hostElement) {
    instance.hostElement = document.createElement('div')
    instance.hostElement.className = 'h-full w-full overflow-hidden'
    instance.hostElement.dataset.terminalEmulator = instance.renderer
  }

  const hostElement = instance.hostElement
  if (hostElement.parentNode !== container) {
    if (hostElement.parentNode) {
      hostElement.parentNode.removeChild(hostElement)
    }
    container.replaceChildren(hostElement)
  }
  instance.lastDetachedAt = 0

  const wasOpened = instance.opened
  if (!wasOpened) {
    terminal.open(hostElement)
    disableGhosttyScrollbar(instance)
    instance.touchScrollCleanup = attachTouchScroll(instance)
    // Re-run-safe: drop any prior guard before (re)attaching so a reattach
    // can never leak listeners on a stale host or register duplicates.
    instance.compositionGuardCleanup?.()
    instance.compositionGuardCleanup = null
    if (instance.renderer === 'xterm') {
      // WebKitGTK+ibus commits composed chars (é, ç…) without
      // compositionstart, which breaks xterm.js's composition handling and
      // duplicates input — see terminal-composition-guard.ts. The guard
      // swallows the orphan compositionend and delivers the committed char
      // itself, bypassing xterm's racy keydown-diff path.
      const xterm = terminal as XtermTerminal
      instance.compositionGuardCleanup = attachOrphanCompositionEndGuard(
        hostElement,
        data => xterm.input(data, true)
      )
    }
    if (!instance.initialized || instance.rendererEvicted) {
      // A brand-new visible terminal should never show stale renderer/DOM
      // contents from a previously attached terminal. An evicted renderer
      // also needs a clean surface before its bounded output is restored.
      // Do not clear when a PTY was started headlessly: its buffered output
      // is real session output.
      clearFreshTerminalDisplay(instance)
    }
    void scheduleGhosttyOutputReady(instance)
    instance.opened = true
  }

  // Fit terminal to container and start/reattach PTY
  scheduleAnimationFrame(async () => {
    if (!isCurrentInstance(terminalId, instance)) return

    fitAddon.fit()
    // Enforce minimum dimensions — degenerate sizes (e.g. rows=0 during dialog
    // animation) cause portable_pty to crash with an internal assertion failure.
    // Command PTYs (CLI login) also floor at 80×24 so TUI prompts like
    // `opencode auth login` are not started mid-zoom with a handful of cols
    // (issue #624).
    const forCommand = command != null && command.length > 0
    const rawCols = terminal.cols
    const rawRows = terminal.rows
    const { cols, rows } = getSafeTerminalDimensions(terminal, { forCommand })
    console.log(
      `[terminal-instances] attachToContainer ${terminalId}: fit=${rawCols}x${rawRows} → used=${cols}x${rows}, initialized=${instance.initialized}, container=${container.clientWidth}x${container.clientHeight}, forCommand=${forCommand}`
    )

    if (!(await waitForTerminalReady(terminalId, instance))) return

    // A long-idle running PTY may have had its renderer evicted to release
    // xterm/Ghostty memory. Restore the bounded live output before resizing.
    restoreDetachedOutput(instance)

    if (!instance.initialized) {
      // First time - check if PTY already exists (reattaching after app restart)
      const ptyExists = await invoke<boolean>('has_active_terminal', {
        terminalId,
      })
      if (!isCurrentInstance(terminalId, instance)) return

      if (ptyExists) {
        // PTY exists - replay buffered output, then resize and mark as running.
        // This is the web-refresh reattach path: the Rust PTY survived, but
        // the browser lost its in-memory xterm instance and seq tracking.
        if (!instance.replayRequested) {
          instance.replayRequested = true
          requestTerminalReplay(terminalId, 0)
        }
        useTerminalStore.getState().setTerminalRunning(terminalId, true)
        await invoke('terminal_resize', { terminalId, cols, rows }).catch(
          console.error
        )
      } else {
        // Start new PTY process
        await invoke('start_terminal', {
          terminalId,
          worktreePath,
          cols,
          rows,
          command,
          commandArgs,
          sessionId,
        }).catch(error => {
          console.error('[terminal-instances] start_terminal failed:', error)
          terminal.writeln(`\x1b[31mFailed to start terminal: ${error}\x1b[0m`)
        })
      }
      if (!isCurrentInstance(terminalId, instance)) return

      instance.initialized = true

      // Dialog zoom / flex layout often settles a frame after first attach.
      // Re-fit and SIGWINCH so interactive TUI CLIs pick up the final size.
      if (forCommand) {
        scheduleCommandTerminalSettleResize(terminalId, instance)
      }
    } else {
      // Already initialized - just resize
      await invoke('terminal_resize', { terminalId, cols, rows }).catch(
        console.error
      )
    }

    terminal.focus()
  })
}

/**
 * After a command PTY starts, re-measure once layout has settled and push a
 * resize to the backend. Fixes OpenCode/clack prompts that read TTY size at
 * startup when the first fit ran during dialog animation (issue #624).
 */
function scheduleCommandTerminalSettleResize(
  terminalId: string,
  instance: PersistentTerminal
): void {
  const run = () => {
    if (!isCurrentInstance(terminalId, instance)) return
    if (!instance.terminal || !instance.fitAddon) return
    instance.fitAddon.fit()
    const { cols, rows } = getSafeTerminalDimensions(instance.terminal, {
      forCommand: true,
    })
    invoke('terminal_resize', { terminalId, cols, rows }).catch(console.error)
    try {
      instance.terminal.focus()
    } catch {
      // ignore — terminal may be mid-dispose
    }
  }

  // Two rAFs + short timeout covers dialog zoom-in and flex reflow.
  scheduleAnimationFrame(() => {
    scheduleAnimationFrame(() => {
      setTimeout(run, 50)
      setTimeout(run, 250)
    })
  })
}

/**
 * Start a terminal PTY without attaching to DOM.
 * Creates the embedded terminal instance (for event listeners + output
 * buffering) and spawns the PTY immediately. When the user later opens the
 * session, attachToContainer detects and reattaches to the running PTY.
 */
export function startHeadless(
  terminalId: string,
  options: {
    worktreeId: string
    worktreePath: string
    command: string
    commandArgs?: string[] | null
    sessionId?: string | null
  }
): void {
  const instance = getOrCreateTerminal(terminalId, options)
  if (instance.initialized) return // Already started

  ensureTerminalCreated(terminalId, instance)
    .then(async terminal => {
      if (!terminal) return
      if (!(await waitForTerminalReady(terminalId, instance))) return
      instance.initialized = true
      return invoke('start_terminal', {
        terminalId,
        worktreePath: options.worktreePath,
        cols: 80,
        rows: 24,
        command: options.command,
        commandArgs: options.commandArgs ?? null,
        sessionId: options.sessionId ?? null,
      })
    })
    .catch(error => {
      console.error(
        '[terminal-instances] headless start_terminal failed:',
        error
      )
    })
}

/**
 * Detach terminal from DOM container.
 * Terminal stays in memory with preserved buffer.
 */
export function detachFromContainer(terminalId: string): void {
  const instance = instances.get(terminalId)
  if (!instance) return

  const hostElement = instance.hostElement
  if (hostElement?.parentNode) {
    hostElement.parentNode.removeChild(hostElement)
  }
  instance.lastDetachedAt = Date.now()
  trimDetachedTerminalRenderers()
}

/**
 * Fit terminal to its container dimensions.
 */
export function fitTerminal(terminalId: string): void {
  const instance = instances.get(terminalId)
  if (!instance || !instance.fitAddon || !instance.terminal) return

  instance.fitAddon.fit()
  const forCommand = instance.command != null && instance.command.length > 0
  const { cols, rows } = getSafeTerminalDimensions(instance.terminal, {
    forCommand,
  })
  invoke('terminal_resize', { terminalId, cols, rows }).catch(console.error)
}

/**
 * Focus terminal for keyboard input.
 */
export function focusTerminal(terminalId: string): void {
  const instance = instances.get(terminalId)
  if (!instance || !instance.terminal) return

  instance.terminal.focus()
}

/**
 * Return currently selected terminal text, or empty string if none.
 */
export function getTerminalSelection(terminalId: string): string {
  const instance = instances.get(terminalId)
  if (!instance?.terminal) return ''
  try {
    return instance.terminal.getSelection() ?? ''
  } catch {
    return ''
  }
}

/**
 * Dispose a single terminal instance.
 * Cleans up event listeners, disposes xterm, removes from Map.
 * Does NOT stop PTY - caller should do that separately.
 */
export async function disposeTerminal(terminalId: string): Promise<void> {
  const instance = instances.get(terminalId)
  if (!instance) return

  // Remove from Map first so new lookups don't find a half-disposed instance
  instances.delete(terminalId)
  discardTerminalInput(terminalId)
  outputBuffers.delete(terminalId)
  forgetTerminalKeyboardMode(terminalId)
  instance.pendingOutput = []
  clearDetachedOutput(instance)
  instance.rendererEvicted = false
  instance.readyForOutput = false
  instance.outputReadyPromise = null
  pendingOnStopped.delete(terminalId)
  instance.appearanceLoadVersion += 1
  if (instance.appearanceResizeTimer) {
    clearTimeout(instance.appearanceResizeTimer)
    instance.appearanceResizeTimer = null
  }
  instance.touchScrollCleanup?.()
  instance.touchScrollCleanup = null
  instance.compositionGuardCleanup?.()
  instance.compositionGuardCleanup = null

  // Dispose terminal renderer (clears buffer, removes DOM)
  instance.terminal?.dispose()
  instance.hostElement?.remove()
}

/**
 * Dispose all terminals for a worktree.
 * Used when worktree is deleted/closed.
 * Stops PTY processes and cleans up embedded terminal instances.
 */
export function disposeAllWorktreeTerminals(worktreeId: string): void {
  // Get terminal IDs from store and clear store state
  const terminalIds = useTerminalStore.getState().closeAllTerminals(worktreeId)

  // Dispose each terminal instance and stop PTY
  for (const terminalId of terminalIds) {
    // Stop PTY process
    invoke('stop_terminal', { terminalId }).catch(() => {
      // Terminal may already be stopped
    })

    // Dispose xterm instance
    disposeTerminal(terminalId)
  }
}

/**
 * Dispose only side/drawer panel terminals for a worktree.
 * Session-owned full-screen terminals are intentionally preserved.
 */
export function disposePanelWorktreeTerminals(worktreeId: string): void {
  const terminalIds = useTerminalStore
    .getState()
    .closePanelTerminals(worktreeId)

  for (const terminalId of terminalIds) {
    invoke('stop_terminal', { terminalId }).catch(() => {
      // Terminal may already be stopped
    })

    disposeTerminal(terminalId)
  }
}

/**
 * Check if a terminal instance exists.
 */
export function hasInstance(terminalId: string): boolean {
  return instances.has(terminalId)
}

/**
 * Register a callback for when a terminal's process exits.
 * Can be called before or after terminal creation.
 */
export function setOnStopped(
  terminalId: string,
  cb: ((exitCode: number | null, signal: string | null) => void) | undefined
): void {
  const instance = instances.get(terminalId)
  if (instance) {
    instance.onStopped = cb
  }
  if (cb) {
    pendingOnStopped.set(terminalId, cb)
  } else {
    pendingOnStopped.delete(terminalId)
  }
}
