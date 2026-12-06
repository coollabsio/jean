import { onTestFinished, vi, type Mock } from 'vitest'

type NativeCall = (method: string, ...args: unknown[]) => Promise<unknown>
type RuntimeListener = (payload: unknown) => void

export interface FakeWindowControls {
  minimize: Mock<() => Promise<void>>
  toggleMaximize: Mock<() => Promise<void>>
  isMaximized: Mock<() => Promise<boolean>>
  setFullScreen: Mock<(on: boolean) => Promise<void>>
}

export interface FakeNativeBridge {
  /** `mygo.call(method, ...args)`. Commands arrive as ('Jean.Invoke', command, args). */
  call: Mock<NativeCall>
  /** `mygo.window`: the page's window controls. */
  window: FakeWindowControls
  /** Answer `Jean.Invoke` calls by command; any other method rejects. */
  onInvoke(
    handler: (command: string, args: Record<string, unknown>) => unknown
  ): void
  /** Broadcast a core event to `jean:event` listeners, as the Go side does. */
  emit(event: string, payload: unknown): void
  /** Send one of MyGo's own page events, e.g. `mygo:window-active`. */
  emitRuntime(name: string, payload: unknown): void
}

/**
 * Simulate the MyGo desktop window: installs `globalThis.mygo` until the
 * current test finishes. `call` resolves undefined unless the test stubs it.
 *
 * native-bridge.ts subscribes to `jean:event` once per module instance, so a
 * test that emits events must import it fresh (vi.resetModules) after install.
 */
export function installNativeBridge(): FakeNativeBridge {
  const listeners = new Map<string, Set<RuntimeListener>>()
  const call = vi.fn<NativeCall>(async () => undefined)
  const window: FakeWindowControls = {
    minimize: vi.fn(async () => undefined),
    toggleMaximize: vi.fn(async () => undefined),
    isMaximized: vi.fn(async () => false),
    setFullScreen: vi.fn(async () => undefined),
  }
  const send = (name: string, payload: unknown) => {
    for (const listener of [...(listeners.get(name) ?? [])]) listener(payload)
  }
  const runtime = {
    call,
    window,
    on(name: string, listener: RuntimeListener) {
      const set = listeners.get(name) ?? new Set<RuntimeListener>()
      set.add(listener)
      listeners.set(name, set)
      return () => set.delete(listener)
    },
  }
  const global = globalThis as { mygo?: unknown }
  global.mygo = runtime
  onTestFinished(() => {
    if (global.mygo === runtime) delete global.mygo
  })
  return {
    call,
    window,
    onInvoke(handler) {
      call.mockImplementation(async (method, command, args) => {
        if (method !== 'Jean.Invoke') {
          throw new Error(`Unexpected MyGo method ${method}`)
        }
        return handler(command as string, args as Record<string, unknown>)
      })
    },
    emit(event, payload) {
      send('jean:event', { event, payload })
    },
    emitRuntime: send,
  }
}
