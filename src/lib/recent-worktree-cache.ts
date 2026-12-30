import type { Query, QueryClient } from '@tanstack/react-query'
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
 * so a refresh must follow (refreshRecentWorktrees, or the backend's
 * cache:invalidate).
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

/**
 * Wait after a run ends before the list is read again: some backends report
 * the end before the final status is on disk.
 */
export const RUN_END_REFRESH_DELAY_MS = 300

const pendingRefresh = new WeakSet<QueryClient>()
const rerunAfterLoad = new WeakSet<Query>()

function refreshQuery(queryClient: QueryClient, query: Query): void {
  if (query.state.fetchStatus === 'idle') {
    void queryClient.invalidateQueries({
      queryKey: query.queryKey,
      exact: true,
    })
    return
  }
  if (rerunAfterLoad.has(query)) return
  rerunAfterLoad.add(query)
  const settled = () => {
    rerunAfterLoad.delete(query)
    refreshQuery(queryClient, query)
  }
  void (query.promise ?? Promise.resolve()).then(settled, settled)
}

/**
 * Read the Inbox lists again. A plain invalidation restarts a load that is in
 * flight, so frequent events on a slow server would never let one finish.
 * Here the load ends, shows its rows, and runs once more.
 */
export function refreshRecentWorktrees(
  queryClient: QueryClient,
  delayMs = 0
): void {
  const refresh = () => {
    for (const query of queryClient
      .getQueryCache()
      .findAll({ queryKey: ['recent-worktrees'] })) {
      refreshQuery(queryClient, query)
    }
  }
  if (delayMs === 0) {
    refresh()
    return
  }
  void queryClient.invalidateQueries({
    queryKey: ['recent-worktrees'],
    refetchType: 'none',
  })
  if (pendingRefresh.has(queryClient)) return
  pendingRefresh.add(queryClient)
  setTimeout(() => {
    pendingRefresh.delete(queryClient)
    refresh()
  }, delayMs)
}

const RECENT_REFRESH_DELAY_MS = 1500

/**
 * Keep the Inbox data fresh while the sidebar is closed. The sidebar unmounts
 * when it is hidden, so an invalidation only marks its query stale and the
 * next open shows old rows. Refetch the latest list of each server in the
 * background after a short delay, and drop the older list variants.
 */
export function keepRecentWorktreesFresh(queryClient: QueryClient): () => void {
  const cache = queryClient.getQueryCache()
  let timer: ReturnType<typeof setTimeout> | undefined

  const refresh = () => {
    timer = undefined
    const queries = cache.findAll({ queryKey: ['recent-worktrees'] })
    // The sidebar is open: React Query refetches the active lists itself.
    if (queries.some(query => query.getObserversCount() > 0)) return
    const latestByServer = new Map<unknown, Query>()
    for (const query of queries) {
      const best = latestByServer.get(query.queryKey[1])
      if (!best || query.state.dataUpdatedAt > best.state.dataUpdatedAt) {
        latestByServer.set(query.queryKey[1], query)
      }
    }
    const latest = new Set(latestByServer.values())
    for (const query of queries) {
      if (!latest.has(query)) cache.remove(query)
      else if (query.state.isInvalidated) {
        void query
          .fetch(undefined, { cancelRefetch: true })
          .catch(() => undefined)
      }
    }
  }

  const unsubscribe = cache.subscribe(event => {
    if (event.type !== 'updated' || event.action.type !== 'invalidate') return
    if (event.query.queryKey[0] !== 'recent-worktrees') return
    if (event.query.getObserversCount() > 0) return
    // Do not restart the timer: constant events would delay it forever.
    timer ??= setTimeout(refresh, RECENT_REFRESH_DELAY_MS)
  })

  return () => {
    if (timer) clearTimeout(timer)
    unsubscribe()
  }
}
