import { beforeEach, describe, expect, it, vi } from 'vitest'
import { QueryClient } from '@tanstack/react-query'

const prefetchSession = vi.fn().mockResolvedValue(undefined)
const prefetchProjectCanvas = vi.fn().mockResolvedValue(undefined)
vi.mock('@/services/chat', () => ({
  prefetchSession: (...args: unknown[]) => prefetchSession(...args),
}))
vi.mock('@/services/projects', () => ({
  prefetchProjectCanvas: (...args: unknown[]) => prefetchProjectCanvas(...args),
  CANVAS_GC_TIME: 1800000,
  useProjects: () => ({ data: [] }),
  projectsQueryKeys: {
    worktrees: (id: string) => ['projects', 'worktrees', id],
  },
}))

const { prefetchProjectOpen, prefetchRecentProjectSessions } =
  await import('./project-preload')
const { useProjectsStore } = await import('@/store/projects-store')
const { useChatStore } = await import('@/store/chat-store')

describe('prefetchProjectOpen', () => {
  let queryClient: QueryClient
  beforeEach(() => {
    vi.clearAllMocks()
    queryClient = new QueryClient()
    useChatStore.setState({ lastOpenedPerProject: {}, activeSessionIds: {} })
  })

  it('loads only canvas data when the project has no reopened session', async () => {
    await prefetchProjectOpen(queryClient, 'p1')
    expect(prefetchProjectCanvas).toHaveBeenCalledWith(queryClient, 'p1')
    expect(prefetchSession).not.toHaveBeenCalled()
  })

  it('warms the session the canvas reopens, preferring the active tab', async () => {
    queryClient.setQueryData(
      ['projects', 'worktrees', 'p1'],
      [{ id: 'w1', path: '/repo/w1' }]
    )
    useChatStore.setState({
      lastOpenedPerProject: { p1: { worktreeId: 'w1', sessionId: 's-old' } },
      activeSessionIds: { w1: 's-active' },
    })
    await prefetchProjectOpen(queryClient, 'p1')
    expect(prefetchSession).toHaveBeenCalledWith(
      queryClient,
      's-active',
      'w1',
      '/repo/w1',
      undefined
    )
  })

  it('skips the session when its worktree is gone', async () => {
    queryClient.setQueryData(['projects', 'worktrees', 'p1'], [])
    useChatStore.setState({
      lastOpenedPerProject: { p1: { worktreeId: 'w1', sessionId: 's1' } },
    })
    await prefetchProjectOpen(queryClient, 'p1')
    expect(prefetchSession).not.toHaveBeenCalled()
  })
})

describe('prefetchRecentProjectSessions', () => {
  it('warms the reopened sessions of the 3 most recent other projects', async () => {
    vi.clearAllMocks()
    const queryClient = new QueryClient()
    const lastOpened: Record<
      string,
      { worktreeId: string; sessionId: string }
    > = {}
    for (const [i, openedAt] of [10, 50, 40, 30, 20].entries()) {
      const id = `p${i}`
      queryClient.setQueryData(
        ['projects', 'worktrees', id],
        [{ id: `w${i}`, path: `/repo/w${i}`, last_opened_at: openedAt }]
      )
      lastOpened[id] = { worktreeId: `w${i}`, sessionId: `s${i}` }
    }
    useChatStore.setState({
      lastOpenedPerProject: lastOpened,
      activeSessionIds: {},
    })
    // The open project is excluded: its session is loaded already.
    useProjectsStore.setState({ selectedProjectId: 'p1' })
    await prefetchRecentProjectSessions(queryClient, [
      'p0',
      'p1',
      'p2',
      'p3',
      'p4',
    ])
    expect(prefetchSession.mock.calls.map(call => call[1])).toEqual([
      's2',
      's3',
      's4',
    ])
    expect(prefetchSession.mock.calls[0]?.[4]).toBe(1800000)
  })
})
