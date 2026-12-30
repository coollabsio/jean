import { useMemo } from 'react'
import {
  useQueries,
  useQueryClient,
  type QueryClient,
  type UseQueryResult,
} from '@tanstack/react-query'
import { SNOOZE_AFTER_SECONDS } from '@/components/projects/recent-activity'
import { projectServerId } from '@/components/projects/server-filter'
import { refreshRecentWorktrees } from '@/lib/recent-worktree-cache'
import { parseServerResourceKey } from '@/lib/server-resource'
import { invokeForServer } from '@/lib/transport'
import {
  isFolder,
  type Project,
  type RecentWorktreeItem,
  type RecentWorktreesResponse,
} from '@/types/projects'
import { LOCAL_SERVER_ID } from '@/types/server-resource'

/** One server's page of recent sessions. */
export interface RecentServerPage extends RecentWorktreesResponse {
  /** Unix seconds. The page holds every session active after it. */
  activeSince: number
}

export interface RecentWorktreesData {
  items: RecentWorktreeItem[]
  /** Rows in the activity-ordered page, before pinned extras. */
  pageSize: number
  total: number
  failedWorktreeIds: string[]
}

export interface RecentServerRequest {
  serverId: string
  /** Project ids as the server knows them. */
  projectIds: string[]
  /** Pinned session ids as the server knows them. */
  includeSessionIds: string[]
}

/** Split the listed projects and pins into one request per online server. */
export function recentRequestsByServer(
  projects: Project[],
  pinnedSessionIds: string[]
): RecentServerRequest[] {
  const byServer = new Map<string, RecentServerRequest>()
  for (const project of projects) {
    if (isFolder(project) || project.offline) continue
    const serverId = projectServerId(project)
    let request = byServer.get(serverId)
    if (!request) {
      request = {
        serverId,
        projectIds: [],
        includeSessionIds: pinnedSessionIds.flatMap(sessionId => {
          const ref = parseServerResourceKey(sessionId)
          if (ref) return ref.serverId === serverId ? [ref.resourceId] : []
          return serverId === LOCAL_SERVER_ID ? [sessionId] : []
        }),
      }
      byServer.set(serverId, request)
    }
    request.projectIds.push(project.resourceId ?? project.id)
  }
  for (const request of byServer.values()) {
    request.projectIds.sort()
    request.includeSessionIds.sort()
  }
  return [...byServer.values()]
}

export async function fetchRecentPage(
  { serverId, projectIds, includeSessionIds }: RecentServerRequest,
  limit: number,
  activeSince: number
): Promise<RecentServerPage> {
  const response = await invokeForServer<RecentWorktreesResponse>(
    serverId,
    'get_recent_worktrees',
    { projectIds, offset: 0, limit, includeSessionIds, activeSince }
  )
  return { ...response, activeSince }
}

/** Merge the loaded server pages into one list, newest activity first. */
export function mergeRecentPages(
  pages: RecentServerPage[],
  limit: number,
  pinnedSessionIds: string[]
): RecentWorktreesData {
  const items = pages
    .flatMap(page => page.items)
    .filter(item => item.worktree.origin !== 'auto_fix')
    .sort(
      (a, b) =>
        b.lastActivityAt - a.lastActivityAt ||
        b.worktree.created_at - a.worktree.created_at ||
        a.worktree.id.localeCompare(b.worktree.id)
    )
  const activeSince = Math.min(...pages.map(page => page.activeSince))
  const firstInactive = items.findIndex(
    item => item.lastActivityAt <= activeSince
  )
  const pageSize = Math.max(
    limit,
    firstInactive === -1 ? items.length : firstInactive
  )
  const pinned = new Set(pinnedSessionIds)
  return {
    items: items.filter(
      (item, index) => index < pageSize || pinned.has(item.session.id)
    ),
    pageSize,
    total: pages.reduce((sum, page) => sum + page.total, 0),
    failedWorktreeIds: pages.flatMap(page => page.failedWorktreeIds),
  }
}

/** The last loaded page of a server, shown while a new variant loads. */
function latestPage(
  queryClient: QueryClient,
  serverId: string
): RecentServerPage | undefined {
  return queryClient
    .getQueryCache()
    .findAll({ queryKey: ['recent-worktrees', serverId] })
    .sort((a, b) => b.state.dataUpdatedAt - a.state.dataUpdatedAt)[0]?.state
    .data as RecentServerPage | undefined
}

// Stable reference so useQueries memoizes the combined result.
const combinePages = (results: UseQueryResult<RecentServerPage>[]) => ({
  pages: results.flatMap(result => (result.data ? [result.data] : [])),
  failedServerCount: results.filter(result => result.isError).length,
})

/**
 * Recent sessions of the listed projects. Each server has its own query: a
 * slow server does not hold back the rows of the others, and a server that
 * fails to refresh keeps its last rows.
 */
export function useRecentWorktrees(
  projects: Project[],
  limit: number,
  pinnedSessionIds: string[]
) {
  const queryClient = useQueryClient()
  const requests = useMemo(
    () => recentRequestsByServer(projects, pinnedSessionIds),
    [projects, pinnedSessionIds]
  )
  const { pages, failedServerCount } = useQueries({
    queries: requests.map(request => ({
      queryKey: [
        'recent-worktrees',
        request.serverId,
        request.projectIds,
        limit,
        request.includeSessionIds,
      ],
      // Every non-snoozed session loads at once; only snoozed ones page.
      queryFn: () =>
        fetchRecentPage(
          request,
          limit,
          Math.floor(Date.now() / 1000) - SNOOZE_AFTER_SECONDS
        ),
      placeholderData: () => latestPage(queryClient, request.serverId),
      staleTime: 30_000,
    })),
    combine: combinePages,
  })
  const data = useMemo(
    () => mergeRecentPages(pages, limit, pinnedSessionIds),
    [pages, limit, pinnedSessionIds]
  )
  return {
    ...data,
    failedServerCount,
    refetch: () => refreshRecentWorktrees(queryClient),
  }
}
