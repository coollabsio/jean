import type { QueryClient } from '@tanstack/react-query'
import type { Session } from '@/types/chat'
import type { RecentWorktreeItem } from '@/types/projects'

interface RecentWorktreesCache {
  items: RecentWorktreeItem[]
  total: number
}

/** Remove a worktree from every cached recent-session page immediately. */
export function removeWorktreeFromRecentCaches(
  queryClient: QueryClient,
  worktreeId: string
): void {
  queryClient.setQueriesData<RecentWorktreesCache>(
    { queryKey: ['recent-worktrees'] },
    old => {
      if (!old) return old
      const items = old.items.filter(item => item.worktree.id !== worktreeId)
      const removedCount = old.items.length - items.length
      if (removedCount === 0) return old
      return {
        ...old,
        items,
        total: Math.max(0, old.total - removedCount),
      }
    }
  )
}

/**
 * Show a run-state change in the sidebar Inbox at once. A list refetch reads
 * every session on every server, so rows would keep the old status until it
 * ends. A refetch already in flight can hold the old status: it is cancelled,
 * so the caller must invalidate `recent-worktrees` afterwards.
 */
export function patchRecentSession(
  queryClient: QueryClient,
  sessionId: string,
  patch: Partial<
    Pick<
      Session,
      | 'last_run_status'
      | 'waiting_for_input'
      | 'is_reviewing'
      | 'last_opened_at'
    >
  >
): void {
  void queryClient.cancelQueries({
    queryKey: ['recent-worktrees'],
    predicate: query => query.state.data !== undefined,
  })
  queryClient.setQueriesData<RecentWorktreesCache>(
    { queryKey: ['recent-worktrees'] },
    old => {
      if (!old?.items.some(item => item.session.id === sessionId)) return old
      return {
        ...old,
        items: old.items.map(item =>
          item.session.id === sessionId
            ? { ...item, session: { ...item.session, ...patch } }
            : item
        ),
      }
    }
  )
}

const RECENT_REFRESH_DELAY_MS = 1500

/**
 * Keep the Inbox data fresh while the sidebar is closed. The sidebar unmounts
 * when it is hidden, so an invalidation only marks its query stale and the
 * next open shows old rows. Refetch the latest list in the background after a
 * short quiet period, and drop the older list variants.
 */
export function keepRecentWorktreesFresh(queryClient: QueryClient): () => void {
  const cache = queryClient.getQueryCache()
  let timer: ReturnType<typeof setTimeout> | undefined

  const refresh = () => {
    timer = undefined
    const queries = cache.findAll({ queryKey: ['recent-worktrees'] })
    // The sidebar is open: React Query refetches the active list itself.
    if (queries.some(query => query.getObserversCount() > 0)) return
    const latest = queries.reduce<(typeof queries)[number] | undefined>(
      (best, query) =>
        !best || query.state.dataUpdatedAt > best.state.dataUpdatedAt
          ? query
          : best,
      undefined
    )
    if (!latest?.state.isInvalidated) return
    for (const query of queries) {
      if (query !== latest) cache.remove(query)
    }
    void latest.fetch(undefined, { cancelRefetch: true }).catch(() => undefined)
  }

  const unsubscribe = cache.subscribe(event => {
    if (event.type !== 'updated' || event.action.type !== 'invalidate') return
    if (event.query.queryKey[0] !== 'recent-worktrees') return
    if (event.query.getObserversCount() > 0) return
    if (timer) clearTimeout(timer)
    timer = setTimeout(refresh, RECENT_REFRESH_DELAY_MS)
  })

  return () => {
    if (timer) clearTimeout(timer)
    unsubscribe()
  }
}
