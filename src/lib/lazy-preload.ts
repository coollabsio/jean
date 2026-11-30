import {
  createElement,
  lazy,
  useState,
  type ComponentProps,
  type ComponentType,
} from 'react'
import { scheduleIdleWork } from './idle'

type Loader = () => Promise<unknown>

/**
 * React.lazy with a `preload()` that fetches the chunk before first render.
 * Preload and render share one import promise; a failed load is retried.
 *
 * Once the chunk is loaded, new instances render it directly. React.lazy
 * suspends on its first render even for a resolved import, and React then
 * holds the reveal for about 300 ms, so every first open of a preloaded
 * dialog waited for nothing.
 */
// eslint-disable-next-line @typescript-eslint/no-explicit-any
export function lazyWithPreload<T extends ComponentType<any>>(
  load: () => Promise<{ default: T }>
) {
  let loaded: T | undefined
  let pending: Promise<{ default: T }> | undefined
  const preload = () =>
    (pending ??= load().then(
      mod => {
        loaded = mod.default
        return mod
      },
      (error: unknown) => {
        pending = undefined
        throw error
      }
    ))
  const Lazy = lazy(preload)
  function Preloaded(props: ComponentProps<T>) {
    // Fixed per instance: switching type after mount would remount the tree.
    const [{ Component }] = useState(() => ({ Component: loaded ?? Lazy }))
    return createElement(Component as ComponentType<ComponentProps<T>>, props)
  }
  return Object.assign(Preloaded, { preload })
}

/**
 * Run loaders one at a time, each in its own idle slot, so preloading does
 * not compete with startup work. Returns a cancel function.
 */
export function preloadWhenIdle(loaders: Loader[], timeout = 3000) {
  let index = 0
  let cancelIdle = () => {
    /* noop */
  }
  const next = () => {
    const loader = loaders[index++]
    if (!loader) return
    cancelIdle = scheduleIdleWork(() => {
      // A failed preload is not fatal: React.lazy loads again on first render.
      void loader()
        .catch(() => undefined)
        .finally(next)
    }, timeout)
  }
  next()
  return () => {
    index = loaders.length
    cancelIdle()
  }
}
