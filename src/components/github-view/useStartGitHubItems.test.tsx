import type { ReactNode } from 'react'
import { act, renderHook } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { toast } from 'sonner'
import { invoke, listen } from '@/lib/transport'
import { useChatStore } from '@/store/chat-store'
import { useProjectsStore } from '@/store/projects-store'
import { useUIStore } from '@/store/ui-store'
import type { LinearIssue } from '@/types/linear'
import type { Project } from '@/types/projects'
import type { GitHubViewEntry } from './github-view-items'
import { useStartGitHubItems } from './useStartGitHubItems'

vi.mock('@/lib/transport', async importOriginal => ({
  ...(await importOriginal<object>()),
  invoke: vi.fn(),
  listen: vi.fn(),
}))
vi.mock('@/services/projects', async importOriginal => ({
  ...(await importOriginal<object>()),
  useCreateWorktree: () => ({
    mutateAsync: ({ background, ...args }: { background: boolean }) =>
      invoke('create_worktree', { ...args, autoOpenInJean: !background }),
  }),
}))
vi.mock('sonner', () => ({
  toast: Object.assign(vi.fn(), {
    info: vi.fn(),
    error: vi.fn(),
    warning: vi.fn(),
    loading: vi.fn(() => 'toast-1'),
    success: vi.fn(),
    dismiss: vi.fn(),
  }),
}))

const entry = (
  projectId: string,
  number: number,
  matches: GitHubViewEntry['matches'] = []
): GitHubViewEntry => ({
  key: `${projectId}:issue:#${number}`,
  project: {
    id: projectId,
    name: projectId,
    path: `/repo/${projectId}`,
  } as Project,
  provider: 'github',
  item: {
    kind: 'issue',
    data: {
      number,
      title: 'Bug',
      state: 'OPEN',
      labels: [],
      createdAt: '2026-01-01T00:00:00Z',
      author: { login: 'maya' },
    },
  },
  matches,
})

const created = () =>
  vi
    .mocked(invoke)
    .mock.calls.filter(([command]) => command === 'create_worktree')
    .map(([, args]) => args)

function setup() {
  const client = new QueryClient()
  return renderHook(() => useStartGitHubItems(undefined), {
    wrapper: ({ children }: { children: ReactNode }) => (
      <QueryClientProvider client={client}>{children}</QueryClientProvider>
    ),
  }).result
}

describe('useStartGitHubItems', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    const handlers = new Map<string, (event: { payload: unknown }) => void>()
    vi.mocked(listen).mockImplementation((async (
      name: string,
      handler: (event: { payload: unknown }) => void
    ) => {
      handlers.set(name, handler)
      return () => undefined
    }) as never)
    vi.mocked(invoke).mockImplementation((async (
      command: string,
      args: Record<string, unknown>
    ) => {
      if (command === 'get_github_issue')
        return { number: args.issueNumber, title: 'Bug', comments: [] }
      if (command === 'get_linear_issue')
        return { id: args.issueId, identifier: 'ENG-12', title: 'Bug' }
      if (command !== 'create_worktree') return undefined
      const worktree = { id: `wt-${args.projectId}`, path: '/wt' }
      queueMicrotask(() =>
        handlers.get('worktree:created')?.({ payload: { worktree } })
      )
      return worktree
    }) as never)
    useUIStore.setState({
      githubViewOpen: true,
      autoInvestigateWorktreeIds: new Set(),
      autoInvestigateLinearIssueWorktreeIds: new Set(),
    })
    useProjectsStore.setState({ selectedProjectId: 'web' })
    useChatStore.setState({ activeWorktreePath: null })
  })

  it('starts in the project of the row and keeps the view open', async () => {
    const result = setup()
    await act(() => result.current.start(entry('api', 7), 'start', true))

    expect(created()).toEqual([
      expect.objectContaining({
        projectId: 'api',
        autoOpenInJean: false,
        issueContext: expect.objectContaining({ number: 7 }),
      }),
    ])
    expect(useUIStore.getState().githubViewOpen).toBe(true)
    expect(useUIStore.getState().autoInvestigateWorktreeIds.size).toBe(0)
    expect(useProjectsStore.getState().selectedProjectId).toBe('web')
    expect(result.current.startingKeys.size).toBe(0)
  })

  it('closes the view when the session must open', async () => {
    const result = setup()
    await act(() => result.current.start(entry('api', 7), 'start', false))
    expect(created()).toEqual([
      expect.objectContaining({ autoOpenInJean: true }),
    ])
    expect(useUIStore.getState().githubViewOpen).toBe(false)
  })

  it('does not create a second worktree for an item that has one', async () => {
    const result = setup()
    const match = {
      worktreeId: 'wt-old',
      worktreeName: 'old',
      worktreePath: '/old',
    }
    await act(() =>
      result.current.start(entry('api', 7, [match]), 'start', true)
    )
    expect(created()).toEqual([])
    expect(useUIStore.getState().githubViewOpen).toBe(true)

    await act(() =>
      result.current.start(entry('api', 7, [match]), 'start', false)
    )
    expect(useProjectsStore.getState().selectedProjectId).toBe('api')
    expect(useUIStore.getState().githubViewOpen).toBe(false)
  })

  it('opens a worktree on another server in the project of that server', async () => {
    const result = setup()
    const match = {
      worktreeId: 'dev:wt-old',
      worktreeName: 'old',
      worktreePath: '/old',
      projectId: 'dev:api',
      serverName: 'Dev server',
    }
    await act(() =>
      result.current.start(entry('api', 7, [match]), 'start', true)
    )
    expect(toast.info).toHaveBeenCalledWith(
      expect.stringContaining('already in Dev server › old'),
      expect.anything()
    )
    await act(() =>
      result.current.start(entry('api', 7, [match]), 'start', false)
    )
    expect(created()).toEqual([])
    expect(useProjectsStore.getState().selectedProjectId).toBe('dev:api')
  })

  it('investigates a Linear issue with its own prompt', async () => {
    const result = setup()
    const linear: GitHubViewEntry = {
      ...entry('api', 0),
      item: {
        kind: 'linear',
        data: { id: 'uuid', identifier: 'ENG-12' } as LinearIssue,
      },
    }
    await act(() => result.current.start(linear, 'investigate', true))
    expect(created()).toEqual([
      expect.objectContaining({
        projectId: 'api',
        linearContext: expect.objectContaining({
          identifier: 'ENG-12',
          comments: [],
        }),
      }),
    ])
    expect([
      ...useUIStore.getState().autoInvestigateLinearIssueWorktreeIds,
    ]).toEqual(['wt-api'])
  })

  it('ignores a second click while the first one is in progress', async () => {
    const result = setup()
    await act(() =>
      Promise.all([
        result.current.start(entry('api', 7), 'start', true),
        result.current.start(entry('api', 7), 'start', true),
      ])
    )
    expect(created()).toHaveLength(1)
  })

  it('investigates each item in its own project', async () => {
    const result = setup()
    await act(() =>
      result.current.investigateAll([entry('api', 7), entry('web', 7)])
    )
    expect(created().map(args => args?.projectId)).toEqual(['api', 'web'])
    expect([...useUIStore.getState().autoInvestigateWorktreeIds]).toEqual([
      'wt-api',
      'wt-web',
    ])
    expect(toast.success).toHaveBeenCalled()
  })
})
