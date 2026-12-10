/**
 * The desktop window. Title-bar controls come from MyGo's page runtime
 * (`globalThis.mygo.window`); zoom, destroy and the close guard are Jean's
 * window commands, and window events arrive on the native bridge
 * (internal/desktop/window).
 */

import { nativeInvoke, nativeListen, type UnlistenFn } from './native-bridge'
import { isJeanMobileShell } from './mobile-shell'

interface MyGoWindowRuntime {
  window: {
    minimize(): Promise<void>
    toggleMaximize(): Promise<void>
    isMaximized(): Promise<boolean>
    setFullScreen(on: boolean): Promise<void>
  }
  on<T>(event: string, listener: (payload: T) => void): () => void
}

function mygo(): MyGoWindowRuntime {
  const rt = (globalThis as { mygo?: Partial<MyGoWindowRuntime> }).mygo
  if (!rt?.window || typeof rt.on !== 'function') {
    throw new Error('MyGo window runtime unavailable')
  }
  return rt as MyGoWindowRuntime
}

export const minimizeWindow = (): Promise<void> => mygo().window.minimize()

export const toggleMaximizeWindow = (): Promise<void> =>
  mygo().window.toggleMaximize()

export const isWindowMaximized = (): Promise<boolean> =>
  mygo().window.isMaximized()

export const setWindowFullScreen = (on: boolean): Promise<void> =>
  mygo().window.setFullScreen(on)

/** Close the window without asking the close guard. */
export async function destroyWindow(): Promise<void> {
  await nativeInvoke('window_destroy')
}

/** Page zoom of the webview, 1 = 100%. */
export async function setWindowZoom(factor: number): Promise<void> {
  // Phones zoom with the system's text size.
  if (isJeanMobileShell()) return
  await nativeInvoke('window_set_zoom', { factor })
}

export function onWindowMaximizedChanged(
  handler: (maximized: boolean) => void
): Promise<UnlistenFn> {
  return nativeListen<{ maximized: boolean }>(
    'window:maximized-changed',
    event => handler(event.payload.maximized)
  )
}

/** The window moved to a display of another scale. */
export function onDisplayScaleChanged(
  handler: (scaleFactor: number) => void
): Promise<UnlistenFn> {
  return nativeListen<{ scaleFactor: number }>('window:scale-changed', event =>
    handler(event.payload.scaleFactor)
  )
}

/** The window became active (has the keyboard) or inactive. */
export async function onWindowFocusChanged(
  handler: (focused: boolean) => void
): Promise<UnlistenFn> {
  return mygo().on<boolean>('mygo:window-active', handler)
}

function myGoWindowActive(): boolean | undefined {
  const active = (globalThis as { mygo?: { windowActive?: unknown } }).mygo
    ?.windowActive
  return typeof active === 'boolean' ? active : undefined
}

/**
 * Whether the user's input goes to this window. In the desktop app this is
 * MyGo's native window state, not DOM focus: a native view in the window
 * (the browser pane) takes DOM focus while the window stays in front, and
 * then no DOM `focus` event comes back. Web access uses DOM focus.
 */
export function isWindowActive(): boolean {
  return myGoWindowActive() ?? document.hasFocus()
}

/** Call `handler` each time the window becomes active. Returns unsubscribe. */
export function onWindowActivated(handler: () => void): () => void {
  window.addEventListener('focus', handler)
  const rt = (globalThis as { mygo?: Partial<MyGoWindowRuntime> }).mygo
  const offNative =
    myGoWindowActive() !== undefined && typeof rt?.on === 'function'
      ? rt.on<boolean>('mygo:window-active', active => {
          if (active) handler()
        })
      : undefined
  return () => {
    window.removeEventListener('focus', handler)
    offNative?.()
  }
}

/**
 * Take over closing the window: while registered, a close (title bar button,
 * Cmd+Q, menu) calls `handler` instead, which decides and then calls
 * `destroyWindow()` to really close.
 */
export async function onWindowCloseRequested(
  handler: () => void
): Promise<UnlistenFn> {
  // Phone apps are never closed from inside: the system ends them.
  if (isJeanMobileShell()) return () => undefined
  const unlisten = await nativeListen('window:close-requested', () => handler())
  try {
    await nativeInvoke('window_set_close_guard', { enabled: true })
  } catch (error) {
    unlisten()
    throw error
  }
  return () => {
    unlisten()
    void nativeInvoke('window_set_close_guard', { enabled: false }).catch(
      () => undefined
    )
  }
}
