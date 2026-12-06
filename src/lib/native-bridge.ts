/**
 * Bridge to the Go core inside the MyGo desktop window.
 *
 * The Go side (cmd/jean/main.go) binds one service, `Jean.Invoke(command,
 * args)`, which runs the same command registry as the WebSocket server, and
 * broadcasts every core event as `jean:event` with `{ event, payload }`.
 * This module keeps the call shapes the app used with Tauri: `invoke` rejects
 * with the error string, and listeners receive `{ event, payload }`.
 */

interface MyGoRuntime {
  call<T>(method: string, ...args: unknown[]): Promise<T>
  on<T>(name: string, listener: (payload: T) => void): () => void
}

interface CoreEvent {
  event: string
  payload: unknown
}

export interface NativeEvent<T> {
  event: string
  payload: T
}

export type UnlistenFn = () => void

function runtime(): MyGoRuntime | undefined {
  const rt = (globalThis as { mygo?: Partial<MyGoRuntime> }).mygo
  return typeof rt?.call === 'function' ? (rt as MyGoRuntime) : undefined
}

/** True inside the MyGo desktop window. */
export function hasNativeBridge(): boolean {
  return runtime() !== undefined
}

/** Run a core command in-process. Rejects with the command's error string. */
export async function nativeInvoke<T>(
  command: string,
  args?: Record<string, unknown>
): Promise<T> {
  const rt = runtime()
  if (!rt) throw new Error(`Native bridge unavailable for ${command}`)
  try {
    return await rt.call<T>('Jean.Invoke', command, args ?? {})
  } catch (error) {
    throw error instanceof Error ? error.message : String(error)
  }
}

type Handler = (event: NativeEvent<unknown>) => void
const handlers = new Map<string, Set<Handler>>()
let unsubscribeCore: (() => void) | null = null

function dispatch({ event, payload }: CoreEvent): void {
  for (const handler of handlers.get(event) ?? []) handler({ event, payload })
}

/** Listen to one core event. The first listener subscribes to `jean:event`. */
export async function nativeListen<T>(
  event: string,
  handler: (event: NativeEvent<T>) => void
): Promise<UnlistenFn> {
  const rt = runtime()
  if (!rt) throw new Error(`Native bridge unavailable for ${event}`)
  unsubscribeCore ??= rt.on<CoreEvent>('jean:event', dispatch)
  // One entry per registration, so registering the same function twice
  // needs two unlistens, as with Tauri's listener ids.
  const entry: Handler = e => handler(e as NativeEvent<T>)
  const set = handlers.get(event) ?? new Set<Handler>()
  set.add(entry)
  handlers.set(event, set)
  return () => {
    set.delete(entry)
    if (set.size === 0) handlers.delete(event)
  }
}
