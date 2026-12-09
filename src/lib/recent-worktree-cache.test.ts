import { QueryClient, QueryObserver } from '@tanstack/react-query'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import {
  keepRecentWorktreesFresh,
  removeWorktreeFromRecentCaches,
} from './recent-worktree-cache'

describe('removeWorktreeFromRecentCaches', () => {
  it('removes the deleted worktree from every recent page', () => {
    const queryClient = new QueryClient()
    const firstKey = ['recent-worktrees', 'projects', 10]
    const secondKey = ['recent-worktrees', 'projects', 25]
    const item = (worktreeId: string) => ({
      worktree: { id: worktreeId },
      session: { id: `session-${worktreeId}` },
    })
    queryClient.setQueryData(firstKey, {
      items: [item('deleted'), item('kept')],
      total: 2,
    })
    queryClient.setQueryData(secondKey, {
      items: [item('deleted')],
      total: 1,
    })

    removeWorktreeFromRecentCaches(queryClient, 'deleted')

    expect(
      queryClient.getQueryData<{
        items: ReturnType<typeof item>[]
        total: number
      }>(firstKey)
    ).toEqual({ items: [item('kept')], total: 1 })
    expect(queryClient.getQueryData(secondKey)).toEqual({ items: [], total: 0 })
  })

  it('preserves an unchanged cache value', () => {
    const queryClient = new QueryClient()
    const key = ['recent-worktrees', 'projects', 10]
    const cached = { items: [], total: 0 }
    queryClient.setQueryData(key, cached)

    removeWorktreeFromRecentCaches(queryClient, 'missing')

    expect(queryClient.getQueryData(key)).toBe(cached)
  })
})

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
