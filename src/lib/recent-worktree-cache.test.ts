import { QueryClient, QueryObserver } from '@tanstack/react-query'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { keepRecentWorktreesFresh } from './recent-worktree-cache'

describe('keepRecentWorktreesFresh', () => {
  let queryClient: QueryClient
  let stop: () => void

  beforeEach(() => {
    vi.useFakeTimers()
    queryClient = new QueryClient({
      defaultOptions: { queries: { gcTime: Infinity, retry: false } },
    })
    stop = keepRecentWorktreesFresh(queryClient)
  })

  afterEach(() => {
    stop()
    queryClient.clear()
    vi.useRealTimers()
  })

  it('refetches the latest closed-sidebar list and drops older variants', async () => {
    const oldFn = vi.fn().mockResolvedValue('old')
    const latestFn = vi.fn().mockResolvedValue('fresh')
    await queryClient.fetchQuery({
      queryKey: ['recent-worktrees', 'a'],
      queryFn: oldFn,
    })
    vi.advanceTimersByTime(10)
    await queryClient.fetchQuery({
      queryKey: ['recent-worktrees', 'b'],
      queryFn: latestFn,
    })

    await queryClient.invalidateQueries({ queryKey: ['recent-worktrees'] })
    expect(latestFn).toHaveBeenCalledTimes(1)
    await vi.advanceTimersByTimeAsync(2000)

    expect(latestFn).toHaveBeenCalledTimes(2)
    expect(oldFn).toHaveBeenCalledTimes(1)
    expect(queryClient.getQueryData(['recent-worktrees', 'a'])).toBeUndefined()
    const latest = queryClient
      .getQueryCache()
      .find({ queryKey: ['recent-worktrees', 'b'] })
    expect(latest?.state.isInvalidated).toBe(false)
  })

  it('leaves refetching to React Query while the sidebar is open', async () => {
    const queryFn = vi.fn().mockResolvedValue('rows')
    const observer = new QueryObserver(queryClient, {
      queryKey: ['recent-worktrees', 'b'],
      queryFn,
    })
    const unsubscribe = observer.subscribe(() => undefined)
    await vi.advanceTimersByTimeAsync(0)
    expect(queryFn).toHaveBeenCalledTimes(1)

    await queryClient.invalidateQueries({ queryKey: ['recent-worktrees'] })
    await vi.advanceTimersByTimeAsync(2000)

    // One refetch from React Query itself, none extra from the background job.
    expect(queryFn).toHaveBeenCalledTimes(2)
    unsubscribe()
  })
})
