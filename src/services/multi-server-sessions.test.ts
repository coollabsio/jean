import { describe, expect, it, vi } from 'vitest'
import type { AllSessionsResponse, SessionSearchHit } from '@/types/chat'
import {
  loadAllSessionsForServers,
  loadUnreadSessionCountForServers,
  searchSessionMessagesOnServers,
} from './multi-server-sessions'

function response(project: string): AllSessionsResponse {
  return {
    entries: [
      {
        project_id: `${project}-project`,
        project_name: project,
        worktree_id: `${project}-worktree`,
        worktree_name: 'main',
        worktree_path: `/${project}`,
        sessions: [],
      },
    ],
  }
}

describe('loadAllSessionsForServers', () => {
  it('combines local and online remote sessions and keeps their owners', async () => {
    const invoke = vi.fn(async (serverId: string) => response(serverId))

    const result = await loadAllSessionsForServers(
      [
        { serverId: 'local', name: 'Local', online: true },
        { serverId: 'remote-1', name: 'Build box', online: true },
        { serverId: 'remote-2', name: 'Offline box', online: false },
      ],
      invoke
    )

    expect(invoke).toHaveBeenCalledTimes(2)
    expect(result.entries).toEqual([
      expect.objectContaining({
        project_name: 'local',
        serverId: 'local',
        serverName: 'Local',
      }),
      expect.objectContaining({
        project_name: 'remote-1',
        serverId: 'remote-1',
        serverName: 'Build box',
      }),
    ])
  })

  it('loads only unread sessions when asked', async () => {
    const invoke = vi.fn(async (serverId: string) => response(serverId))

    await loadAllSessionsForServers(
      [
        { serverId: 'local', name: 'Local', online: true },
        { serverId: 'remote-1', name: 'Build box', online: true },
      ],
      invoke,
      'list_unread_sessions'
    )

    expect(invoke).toHaveBeenCalledWith('local', 'list_unread_sessions')
    expect(invoke).toHaveBeenCalledWith('remote-1', 'list_unread_sessions')
  })

  it('keeps available servers when one request fails', async () => {
    const invoke = vi.fn(async (serverId: string) => {
      if (serverId === 'remote-1') throw new Error('disconnected')
      return response(serverId)
    })

    const result = await loadAllSessionsForServers(
      [
        { serverId: 'local', name: 'Local', online: true },
        { serverId: 'remote-1', name: 'Build box', online: true },
      ],
      invoke
    )

    expect(result.entries.map(entry => entry.project_name)).toEqual(['local'])
  })
})

describe('loadUnreadSessionCountForServers', () => {
  it('loads only scalar counts from online servers and sums them', async () => {
    const invoke = vi.fn(async (serverId: string, command: string) => {
      expect(command).toBe('get_unread_session_count')
      return serverId === 'local' ? 2 : 3
    })

    const result = await loadUnreadSessionCountForServers(
      [
        { serverId: 'local', name: 'Local', online: true },
        { serverId: 'remote', name: 'Remote', online: true },
        { serverId: 'offline', name: 'Offline', online: false },
      ],
      invoke
    )

    expect(result).toBe(5)
    expect(invoke).toHaveBeenCalledTimes(2)
  })
})

describe('searchSessionMessagesOnServers', () => {
  const hit = (session_id: string, updated_at: number) =>
    ({ session_id, updated_at }) as SessionSearchHit
  const sources = [
    { serverId: 'local', name: 'Local', online: true },
    { serverId: 'r1', name: 'Remote', online: true },
    { serverId: 'r2', name: 'Off', online: false },
  ]

  it('merges the hits of online servers, newest first', async () => {
    const invokeServer = vi.fn(async (serverId: string) =>
      serverId === 'local'
        ? { hits: [hit('a', 1), hit('b', 3)], truncated: false }
        : { hits: [hit('r1:c', 2)], truncated: true }
    )

    const result = await searchSessionMessagesOnServers(sources, invokeServer)

    expect(invokeServer).not.toHaveBeenCalledWith('r2')
    expect(result.hits.map(h => h.session_id)).toEqual(['b', 'r1:c', 'a'])
    expect(result.truncated).toBe(true)
  })

  it('keeps the hits of other servers when one server fails', async () => {
    const result = await searchSessionMessagesOnServers(
      sources,
      async serverId => {
        if (serverId === 'r1') throw new Error('offline')
        return { hits: [hit('a', 1)], truncated: false }
      }
    )

    expect(result.hits.map(h => h.session_id)).toEqual(['a'])
  })

  it('fails when every server fails', async () => {
    await expect(
      searchSessionMessagesOnServers(sources, async () => {
        throw new Error('down')
      })
    ).rejects.toThrow('down')
  })
})
