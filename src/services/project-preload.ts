import { useEffect } from 'react'
import { useQueryClient, type QueryClient } from '@tanstack/react-query'
import { preloadWhenIdle } from '@/lib/lazy-preload'
import { prefetchSession } from '@/services/chat'
import {
  CANVAS_GC_TIME,
  prefetchProjectCanvas,
  projectsQueryKeys,
  useProjects,
} from '@/services/projects'
import { useChatStore } from '@/store/chat-store'
import { useProjectsStore } from '@/store/projects-store'
import { isFolder, type Worktree } from '@/types/projects'

/** Projects whose reopened session messages stay warm in the background. */
const WARM_SESSION_PROJECTS = 3
/** Refresh before the canvas cache (CANVAS_GC_TIME, 30 min) drops the data. */
const REFRESH_INTERVAL_MS = 1000 * 60 * 20

interface ReopenTarget {
  sessionId: string
  worktree: Worktree
}

/** The session the canvas reopens for a project, from cached canvas data. */
function reopenTarget(
  queryClient: QueryClient,
  projectId: string
): ReopenTarget | null {
  const { lastOpenedPerProject, activeSessionIds } = useChatStore.getState()
  const last = lastOpenedPerProject[projectId]
  if (!last) return null
  const worktree = queryClient
    .getQueryData<Worktree[]>(projectsQueryKeys.worktrees(projectId))
    ?.find(wt => wt.id === last.worktreeId)
  if (!worktree?.path) return null
  const sessionId = activeSessionIds[worktree.id] ?? last.sessionId
  return { sessionId, worktree }
}

function prefetchTarget(
  queryClient: QueryClient,
  { sessionId, worktree }: ReopenTarget,
  gcTime?: number
) {
  return prefetchSession(
    queryClient,
    sessionId,
    worktree.id,
    worktree.path,
    gcTime
  )
}

/**
 * Warm everything a switch to one project waits for: the canvas data, then
 * the messages of the session the canvas reopens (desktop hover intent).
 */
export async function prefetchProjectOpen(
  queryClient: QueryClient,
  projectId: string
): Promise<void> {
  await prefetchProjectCanvas(queryClient, projectId)
  const target = reopenTarget(queryClient, projectId)
  if (target) await prefetchTarget(queryClient, target)
}

/**
 * Warm the reopened session of the most recently used projects, so switching
 * to them needs no hover (mobile, iOS) and shows no loader. Only a few
 * sessions are kept, because messages can be large.
 */
export async function prefetchRecentProjectSessions(
  queryClient: QueryClient,
  projectIds: readonly string[]
): Promise<void> {
  const selectedProjectId = useProjectsStore.getState().selectedProjectId
  const targets = projectIds
    .filter(id => id !== selectedProjectId)
    .map(id => reopenTarget(queryClient, id))
    .filter((target): target is ReopenTarget => target !== null)
    .sort(
      (a, b) =>
        (b.worktree.last_opened_at ?? 0) - (a.worktree.last_opened_at ?? 0)
    )
    .slice(0, WARM_SESSION_PROJECTS)
  for (const target of targets) {
    await prefetchTarget(queryClient, target, CANVAS_GC_TIME)
  }
}

/**
 * Keep project switches instant on all platforms. When the app is idle, load
 * the canvas data (worktrees and session lists, no messages) of all projects
 * one at a time, then the reopened session of the most recent projects.
 */
export function useProjectCanvasPreload() {
  const queryClient = useQueryClient()
  const { data: projects } = useProjects()
  const idsKey = (projects ?? [])
    .filter(project => !isFolder(project))
    .map(project => project.id)
    .join(',')

  useEffect(() => {
    if (!idsKey) return
    const ids = idsKey.split(',')
    const run = () =>
      preloadWhenIdle([
        ...ids.map(id => () => prefetchProjectCanvas(queryClient, id)),
        () => prefetchRecentProjectSessions(queryClient, ids),
      ])
    let cancel = run()
    const timer = setInterval(() => {
      cancel()
      cancel = run()
    }, REFRESH_INTERVAL_MS)
    return () => {
      clearInterval(timer)
      cancel()
    }
  }, [idsKey, queryClient])
}
