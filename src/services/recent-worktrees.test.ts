import { createElement, type ReactNode } from 'react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, renderHook, waitFor } from '@testing-library/react'
import { refreshRecentWorktrees } from '@/lib/recent-worktree-cache'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { Project, RecentWorktreesResponse } from '@/types/projects'
import {
  fetchRecentPage,
  mergeRecentPages,
  recentRequestsByServer,
  useRecentWorktrees,
} from './recent-worktrees'

const invokeForServer = vi.hoisted(() => vi.fn())
vi.mock('@/lib/transport', async importOriginal => ({
  ...(await importOriginal()),
  invokeForServer,
}))

const project = (id: string, serverId?: string): Project =>
  ({
    id: serverId ? `${serverId}:${id}` : id,
    resourceId: serverId ? id : undefined,
    serverId,
    name: id,
    path: `/${id}`,
    default_branch: 'main',
    added_at: 1,
    order: 0,
  }) as Project

const response = (
  serverId: string,
  id: string,
  activity: number,
  total = 1
): RecentWorktreesResponse => ({
  total,
  failedWorktreeIds: [],
  items: [
    {
      projectId: `${serverId}:${id}`,
      projectName: id,
      lastActivityAt: activity,
      added: 1,
      removed: 2,
      worktree: {
        id: `${serverId}:wt-${id}`,
        project_id: `${serverId}:${id}`,
        name: `wt-${id}`,
        path: `/wt-${id}`,
        branch: id,
        created_at: activity,
        order: 0,
      },
      session: {
        id: `${serverId}:session-${id}`,
        name: id,
        order: 0,
        created_at: activity,
        updated_at: activity,
        messages: [],
      },
    },
  ],
})

/** Load every server page, then merge them as the hook does. */
async function loadRecent(
  projects: Project[],
  limit: number,
  pinned: string[],
  activeSince = 0
) {
  const pages = await Promise.all(
    recentRequestsByServer(projects, pinned).map(request =>
      fetchRecentPage(request, limit, activeSince)
    )
  )
  return mergeRecentPages(pages, limit, pinned)
}

describe('recent worktree pages', () => {
  beforeEach(() => {
    invokeForServer.mockReset()
  })

  it('does not mix automation sessions into Recent, even from older servers or pinned rows', async () => {
    const normal = response('local', 'normal', 10)
    const robot = response('local', 'robot', 20)
    const robotItem = robot.items[0]
    if (!robotItem) throw new Error('Missing robot fixture')
    robotItem.worktree.origin = 'auto_fix'
    invokeForServer.mockResolvedValue({
      items: [...robot.items, ...normal.items],
      total: 2,
      failedWorktreeIds: [],
    })
    const result = await loadRecent([project('normal')], 10, [
      robotItem.session.id,
    ])
    expect(result.items.map(item => item.projectName)).toEqual(['normal'])
  })

  it('grows the page to hold every session active after activeSince', async () => {
    const data = response('local', 'project', 30, 4)
    const base = data.items[0]
    if (!base) throw new Error('missing worktree fixture')
    data.items = [30, 20, 10, 5].map(activity => ({
      ...base,
      lastActivityAt: activity,
      session: { ...base.session, id: `local:s-${activity}` },
    }))
    invokeForServer.mockResolvedValue(data)

    const result = await loadRecent([project('project')], 1, [], 10)

    expect(invokeForServer.mock.calls[0]?.[2].activeSince).toBe(10)
    expect(result.pageSize).toBe(2)
    expect(result.items.map(item => item.lastActivityAt)).toEqual([30, 20])
  })

  it('queries once per server and merges rows by activity', async () => {
    invokeForServer.mockImplementation((serverId: string) =>
      Promise.resolve(
        serverId === 'remote'
          ? response('remote', 'remote-project', 20)
          : response('local', 'local-project', 10)
      )
    )

    const result = await loadRecent(
      [project('local-project'), project('remote-project', 'remote')],
      10,
      []
    )

    expect(invokeForServer).toHaveBeenCalledTimes(2)
    expect(result.items.map(item => item.projectName)).toEqual([
      'remote-project',
      'local-project',
    ])
  })

  it('keeps separate recent sessions from the same worktree', async () => {
    const data = response('local', 'project', 20, 2)
    const first = data.items[0]
    expect(first).toBeDefined()
    if (!first) return
    data.items.push({
      ...first,
      lastActivityAt: 10,
      session: { ...first.session, id: 'session-older', name: 'Older session' },
    })
    invokeForServer.mockResolvedValue(data)

    const result = await loadRecent([project('project')], 10, [])

    expect(result.items.map(item => item.session.name)).toEqual([
      'project',
      'Older session',
    ])
  })

  it('keeps pinned sessions beyond the recent page without duplicates', async () => {
    const data = response('local', 'project', 30, 12)
    const newest = data.items[0]
    expect(newest).toBeDefined()
    if (!newest) return
    data.items = [
      newest,
      {
        ...newest,
        lastActivityAt: 20,
        session: { ...newest.session, id: 'local:pinned-old' },
      },
      {
        ...newest,
        lastActivityAt: 10,
        session: { ...newest.session, id: 'local:pinned-older' },
      },
    ]
    invokeForServer.mockResolvedValue(data)

    const result = await loadRecent(
      [project('project')],
      1,
      ['local:session-project', 'local:pinned-old', 'local:pinned-older'],
      100
    )

    expect(invokeForServer).toHaveBeenCalledWith(
      'local',
      'get_recent_worktrees',
      expect.objectContaining({
        limit: 1,
        includeSessionIds: ['pinned-old', 'pinned-older', 'session-project'],
      })
    )
    expect(result.items.map(item => item.session.id)).toEqual([
      'local:session-project',
      'local:pinned-old',
      'local:pinned-older',
    ])
    expect(result.total).toBe(12)
  })

  it('sends pinned IDs only to their owning server', async () => {
    invokeForServer.mockImplementation((serverId: string) =>
      Promise.resolve(response(serverId, serverId, 10))
    )

    await loadRecent([project('local'), project('remote', 'remote')], 10, [
      'local:local-pin',
      'remote:remote-pin',
    ])

    expect(invokeForServer).toHaveBeenCalledWith(
      'local',
      'get_recent_worktrees',
      expect.objectContaining({ includeSessionIds: ['local-pin'] })
    )
    expect(invokeForServer).toHaveBeenCalledWith(
      'remote',
      'get_recent_worktrees',
      expect.objectContaining({ includeSessionIds: ['remote-pin'] })
    )
  })
})

describe('useRecentWorktrees', () => {
  const projects = [project('here'), project('there', 'remote')]
  const noPins: string[] = []
  const render = () => {
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    const wrapper = ({ children }: { children: ReactNode }) =>
      createElement(QueryClientProvider, { client: queryClient }, children)
    const hook = renderHook(
      ({ limit }) => useRecentWorktrees(projects, limit, noPins),
      { wrapper, initialProps: { limit: 10 } }
    )
    const names = () => hook.result.current.items.map(item => item.projectName)
    return { queryClient, hook, names }
  }

  beforeEach(() => {
    invokeForServer.mockReset()
  })

  it('shows the rows of a fast server while another server still loads', async () => {
    invokeForServer.mockImplementation((serverId: string) =>
      serverId === 'remote'
        ? new Promise(() => undefined)
        : Promise.resolve(response('local', 'here', 10))
    )
    const { names } = render()
    await waitFor(() => expect(names()).toEqual(['here']))
  })

  it('keeps the last rows of a server whose refresh fails', async () => {
    let remoteFails = false
    invokeForServer.mockImplementation((serverId: string) => {
      if (serverId !== 'remote')
        return Promise.resolve(response('local', 'here', 10))
      return remoteFails
        ? Promise.reject(new Error('timeout'))
        : Promise.resolve(response('remote', 'there', 20))
    })
    const { queryClient, hook, names } = render()
    await waitFor(() => expect(names()).toEqual(['there', 'here']))

    remoteFails = true
    act(() => refreshRecentWorktrees(queryClient))
    await waitFor(() => expect(hook.result.current.failedServerCount).toBe(1))
    expect(names()).toEqual(['there', 'here'])
  })

  it('keeps the rows on screen while a larger page loads', async () => {
    invokeForServer.mockImplementation((serverId: string) =>
      Promise.resolve(response(serverId, serverId, 10))
    )
    const { hook, names } = render()
    await waitFor(() => expect(names()).toHaveLength(2))
    invokeForServer.mockImplementation(() => new Promise(() => undefined))
    hook.rerender({ limit: 35 })
    expect(names()).toHaveLength(2)
  })
})
