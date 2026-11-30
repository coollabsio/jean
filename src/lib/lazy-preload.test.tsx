import { Suspense } from 'react'
import { act, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { lazyWithPreload, preloadWhenIdle } from './lazy-preload'

describe('preloadWhenIdle', () => {
  beforeEach(() => {
    vi.useFakeTimers()
  })
  afterEach(() => {
    vi.useRealTimers()
  })

  it('runs loaders one at a time and continues after a failure', async () => {
    const calls: string[] = []
    const loader =
      (name: string, fail = false) =>
      () => {
        calls.push(name)
        return fail ? Promise.reject(new Error(name)) : Promise.resolve()
      }

    preloadWhenIdle([loader('a'), loader('b', true), loader('c')])
    expect(calls).toEqual([])

    await vi.advanceTimersByTimeAsync(250)
    expect(calls).toEqual(['a'])
    await vi.advanceTimersByTimeAsync(250)
    expect(calls).toEqual(['a', 'b'])
    await vi.advanceTimersByTimeAsync(250)
    expect(calls).toEqual(['a', 'b', 'c'])
  })

  it('stops loading after cancel', async () => {
    const calls: string[] = []
    const cancel = preloadWhenIdle([
      () => (calls.push('a'), Promise.resolve()),
      () => (calls.push('b'), Promise.resolve()),
    ])

    await vi.advanceTimersByTimeAsync(250)
    cancel()
    await vi.advanceTimersByTimeAsync(1000)
    expect(calls).toEqual(['a'])
  })
})

describe('lazyWithPreload', () => {
  it('shares one load between calls and retries after a failure', async () => {
    const load = vi
      .fn<() => Promise<{ default: () => null }>>()
      .mockRejectedValueOnce(new Error('offline'))
      .mockResolvedValue({ default: () => null })
    const Component = lazyWithPreload(load)

    await expect(Component.preload()).rejects.toThrow('offline')
    const first = Component.preload()
    expect(Component.preload()).toBe(first)
    await first
    expect(load).toHaveBeenCalledTimes(2)
  })

  it('renders a preloaded component without suspending', async () => {
    const Component = lazyWithPreload(async () => ({
      default: () => <p>loaded</p>,
    }))
    await Component.preload()

    render(
      <Suspense fallback={<p>fallback</p>}>
        <Component />
      </Suspense>
    )

    expect(screen.getByText('loaded')).toBeInTheDocument()
    expect(screen.queryByText('fallback')).not.toBeInTheDocument()
  })

  it('keeps its instance when the chunk finishes after the first render', async () => {
    interface Mod {
      default: () => React.ReactNode
    }
    let resolveChunk: ((mod: Mod) => void) | undefined
    const Component = lazyWithPreload(
      () => new Promise<Mod>(resolve => (resolveChunk = resolve))
    )

    const view = render(
      <Suspense fallback={<p>fallback</p>}>
        <Component />
      </Suspense>
    )
    expect(screen.getByText('fallback')).toBeInTheDocument()

    await act(async () => resolveChunk?.({ default: () => <p>loaded</p> }))
    expect(await screen.findByText('loaded')).toBeInTheDocument()
    const node = screen.getByText('loaded')
    view.rerender(
      <Suspense fallback={<p>fallback</p>}>
        <Component />
      </Suspense>
    )
    expect(screen.getByText('loaded')).toBe(node)
  })
})
