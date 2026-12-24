import { describe, expect, it, vi } from 'vitest'
import { renderHook, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { ReactNode } from 'react'
import { orbitTaskLinkKey } from '@/types/orbit'
import {
  contextLinkMatchLabel,
  useContextLinkUsage,
} from './useContextLinkUsage'

const mockInvoke = vi.hoisted(() => vi.fn())
const mockData = vi.hoisted(() => ({
  worktrees: undefined as unknown[] | undefined,
  sessions: undefined as unknown[] | undefined,
}))

vi.mock('@/lib/transport', () => ({ invoke: mockInvoke }))

vi.mock('@/services/projects', () => ({
  useWorktrees: () => ({
    data: mockData.worktrees ?? [
      { id: 'wt-a', name: 'fix-login', path: '/wt/a', issue_number: 12 },
      { id: 'wt-b', name: 'feature', path: '/wt/b' },
      {
        id: 'wt-old',
        name: 'old',
        path: '/wt/old',
        archived_at: 1,
        issue_number: 12,
      },
    ],
  }),
}))

vi.mock('@/services/chat', () => ({
  useAllSessions: () => ({
    data: {
      entries: mockData.sessions ?? [
        {
          project_id: 'p1',
          worktree_id: 'wt-a',
          sessions: [{ id: 's-a1', name: 'Investigate #12' }],
        },
        {
          project_id: 'p1',
          worktree_id: 'wt-b',
          sessions: [
            { id: 's-b1', name: 'Chat' },
            { id: 's-b2', name: 'Deleted', archived_at: 1 },
            { id: 's-b3', name: 'Current' },
          ],
        },
      ],
    },
  }),
}))

function wrapper({ children }: { children: ReactNode }) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  return <QueryClientProvider client={client}>{children}</QueryClientProvider>
}

describe('useContextLinkUsage', () => {
  it('merges worktree links and session refs, one match per worktree', async () => {
    mockInvoke.mockResolvedValue({
      issues: { '12': ['s-a1', 'stale-session'], '30': ['s-b2'] },
      prs: { '7': ['wt-b', 's-b1'] },
      security: {},
      advisories: {},
      linear: { 'ENG-1': ['s-b1'] },
    })

    const { result } = renderHook(
      () =>
        useContextLinkUsage({
          enabled: true,
          projectId: 'p1',
          projectPath: '/repo',
        }),
      { wrapper }
    )

    await waitFor(() =>
      expect(result.current.getMatches({ type: 'pr', id: 7 })).toHaveLength(1)
    )
    // Worktree link + session ref collapse into the session match
    expect(result.current.getMatches({ type: 'issue', id: 12 })).toEqual([
      {
        worktreeId: 'wt-a',
        worktreeName: 'fix-login',
        worktreePath: '/wt/a',
        sessionId: 's-a1',
        sessionName: 'Investigate #12',
      },
    ])
    expect(result.current.getMatches({ type: 'pr', id: 7 })[0]?.sessionId).toBe(
      's-b1'
    )
    // Deleted sessions do not count
    expect(result.current.getMatches({ type: 'issue', id: 30 })).toEqual([])
    // Linear identifiers match case-insensitively
    expect(
      result.current.getMatches({ type: 'linear', id: 'eng-1' })
    ).toHaveLength(1)
  })

  it('ignores the current session and its worktree link', async () => {
    mockInvoke.mockResolvedValue({
      issues: { '12': ['s-a1'] },
      prs: {},
      security: {},
      advisories: {},
      linear: {},
    })

    const { result } = renderHook(
      () =>
        useContextLinkUsage({
          enabled: true,
          projectId: 'p1',
          projectPath: '/repo',
          currentSessionId: 's-a1',
        }),
      { wrapper }
    )

    await waitFor(() => expect(mockInvoke).toHaveBeenCalled())
    expect(result.current.getMatches({ type: 'issue', id: 12 })).toEqual([])
  })

  it('shows other sessions of the current worktree by session name', async () => {
    mockInvoke.mockResolvedValue({
      issues: { '40': ['s-b2', 's-b1'] },
      prs: {},
      security: {},
      advisories: {},
      linear: {},
    })

    const { result } = renderHook(
      () =>
        useContextLinkUsage({
          enabled: true,
          projectId: 'p1',
          projectPath: '/repo',
          currentSessionId: 's-b3',
        }),
      { wrapper }
    )

    await waitFor(() =>
      expect(result.current.getMatches({ type: 'issue', id: 40 })).toHaveLength(
        1
      )
    )
    const [match] = result.current.getMatches({ type: 'issue', id: 40 })
    if (!match) throw new Error('Expected a context link match')
    expect(result.current.currentWorktreeId).toBe('wt-b')
    expect(contextLinkMatchLabel(match, result.current.currentWorktreeId)).toBe(
      'Chat'
    )
    expect(contextLinkMatchLabel(match)).toBe('feature › Chat')
  })

  it('finds sessions of a remote-server project with scoped ids', async () => {
    // Remote worktrees are scoped; session lists and usage refs stay raw
    mockData.worktrees = [{ id: 'srv:wt-r', name: 'main', path: '/wt/r' }]
    mockData.sessions = [
      {
        serverId: 'srv',
        project_id: 'p1',
        worktree_id: 'wt-r',
        sessions: [{ id: 's-r1', name: 'Investigate #50' }],
      },
      {
        project_id: 'p1',
        worktree_id: 'wt-r',
        sessions: [{ id: 's-local', name: 'Other server' }],
      },
    ]
    mockInvoke.mockResolvedValue({
      issues: { '50': ['s-r1'], '51': ['s-local'] },
      prs: {},
      security: {},
      advisories: {},
      linear: {},
    })

    const { result } = renderHook(
      () =>
        useContextLinkUsage({
          enabled: true,
          projectId: 'srv:p1',
          projectPath: '/repo',
        }),
      { wrapper }
    )

    await waitFor(() =>
      expect(result.current.getMatches({ type: 'issue', id: 50 })).toEqual([
        {
          worktreeId: 'srv:wt-r',
          worktreeName: 'main',
          worktreePath: '/wt/r',
          sessionId: 'srv:s-r1',
          sessionName: 'Investigate #50',
        },
      ])
    )
    // Sessions of another server with the same raw ids do not match
    expect(result.current.getMatches({ type: 'issue', id: 51 })).toEqual([])
    mockData.worktrees = undefined
    mockData.sessions = undefined
  })

  it('matches Orbit tasks by instance, workspace, and task', async () => {
    mockData.worktrees = [
      {
        id: 'wt-o',
        name: 'orbit-eng-12-login',
        path: '/wt/o',
        orbit_task: {
          instance_url: 'https://app.orbit.so',
          workspace_id: 'ws-1',
          task_id: 'task-1',
          identifier: 'ENG-12',
          url: 'https://app.orbit.so/t/ENG-12',
        },
      },
    ]
    mockData.sessions = []
    mockInvoke.mockResolvedValue({
      issues: {},
      prs: {},
      discussions: {},
      security: {},
      advisories: {},
      linear: {},
    })

    const { result } = renderHook(
      () =>
        useContextLinkUsage({
          enabled: true,
          projectId: 'p1',
          projectPath: '/repo',
        }),
      { wrapper }
    )
    const ref = (workspaceId: string, taskId: string) => ({
      type: 'orbit' as const,
      id: orbitTaskLinkKey({
        instanceUrl: 'https://app.orbit.so',
        workspaceId,
        taskId,
      }),
    })

    await waitFor(() => expect(mockInvoke).toHaveBeenCalled())
    expect(result.current.getMatches(ref('ws-1', 'task-1'))).toEqual([
      {
        worktreeId: 'wt-o',
        worktreeName: 'orbit-eng-12-login',
        worktreePath: '/wt/o',
      },
    ])
    // Same identifier in another workspace is another task
    expect(result.current.getMatches(ref('ws-2', 'task-9'))).toEqual([])
    expect(result.current.getMatches({ type: 'orbit', id: 'ENG-12' })).toEqual(
      []
    )
    mockData.worktrees = undefined
    mockData.sessions = undefined
  })
})
