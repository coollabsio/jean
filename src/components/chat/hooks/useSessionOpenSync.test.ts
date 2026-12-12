import { act, renderHook } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { useSessionOpenSync } from './useSessionOpenSync'

interface Props {
  id: string | null
  fetching: boolean
}

function setup(initialProps: Props) {
  return renderHook(
    ({ id, fetching }: Props) => useSessionOpenSync(id, fetching, 400),
    { initialProps }
  )
}

describe('useSessionOpenSync', () => {
  beforeEach(() => vi.useFakeTimers())
  afterEach(() => vi.useRealTimers())

  it('shows after the delay for the opening refetch and hides when it ends', () => {
    const { result, rerender } = setup({ id: 'a', fetching: true })
    expect(result.current).toBe(false)
    act(() => vi.advanceTimersByTime(400))
    expect(result.current).toBe(true)
    rerender({ id: 'a', fetching: false })
    expect(result.current).toBe(false)
  })

  it('never shows for a fast opening refetch', () => {
    const { result, rerender } = setup({ id: 'a', fetching: true })
    act(() => vi.advanceTimersByTime(200))
    rerender({ id: 'a', fetching: false })
    act(() => vi.advanceTimersByTime(500))
    expect(result.current).toBe(false)
  })

  it('ignores background refetches after the session opened', () => {
    const { result, rerender } = setup({ id: 'a', fetching: false })
    rerender({ id: 'a', fetching: true })
    act(() => vi.advanceTimersByTime(1000))
    expect(result.current).toBe(false)

    const opened = setup({ id: 'b', fetching: true })
    opened.rerender({ id: 'b', fetching: false })
    opened.rerender({ id: 'b', fetching: true })
    act(() => vi.advanceTimersByTime(1000))
    expect(opened.result.current).toBe(false)
  })

  it('starts a new delay when switching sessions during a slow refetch', () => {
    const { result, rerender } = setup({ id: 'a', fetching: true })
    act(() => vi.advanceTimersByTime(400))
    expect(result.current).toBe(true)
    rerender({ id: 'b', fetching: true })
    expect(result.current).toBe(false)
    act(() => vi.advanceTimersByTime(399))
    expect(result.current).toBe(false)
    act(() => vi.advanceTimersByTime(1))
    expect(result.current).toBe(true)
  })

  it('hides at once when switching to a session with fresh cache', () => {
    const { result, rerender } = setup({ id: 'a', fetching: true })
    act(() => vi.advanceTimersByTime(400))
    rerender({ id: 'b', fetching: false })
    expect(result.current).toBe(false)
  })
})
