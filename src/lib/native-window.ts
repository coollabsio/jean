/**
 * The desktop window, for the call sites that used Tauri's window and webview
 * APIs. Title-bar controls come from MyGo's page runtime
 * (`globalThis.mygo.window`); zoom, destroy and the close guard are Jean's
 * window commands, and window events arrive on the native bridge
 * (internal/desktop/window).
 */

import { nativeInvoke, nativeListen, type UnlistenFn } from './native-bridge'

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

/** Close the window without asking the close guard (Tauri's `destroy()`). */
export async function destroyWindow(): Promise<void> {
  await nativeInvoke('window_destroy')
}

/** Page zoom of the webview, 1 = 100% (Tauri's `webview.setZoom`). */
export async function setWindowZoom(factor: number): Promise<void> {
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

/** The window moved to a display of another scale (Tauri's `onScaleChanged`). */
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

/**
 * Take over closing the window: while registered, a close (title bar button,
 * Cmd+Q, menu) calls `handler` instead, which decides and then calls
 * `destroyWindow()` to really close.
 */
export async function onWindowCloseRequested(
  handler: () => void
): Promise<UnlistenFn> {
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
