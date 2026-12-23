import { act, renderHook } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { invoke, listen } from '@/lib/transport'
import { useUIStore } from '@/store/ui-store'
import { useProjectsStore } from '@/store/projects-store'
import { useChatStore } from '@/store/chat-store'
import type { GitHubIssue } from '@/types/github'
import { orbitTaskLinkKey, type OrbitTask } from '@/types/orbit'
import { useNewWorktreeHandlers } from './useNewWorktreeHandlers'
import { openContextLinkMatch } from '@/hooks/useContextLinkUsage'
import { toast } from 'sonner'

vi.mock('@/lib/transport', () => ({
  invoke: vi.fn(),
  listen: vi.fn(async () => () => undefined),
}))
vi.mock('@/hooks/useContextLinkUsage', () => ({
  openContextLinkMatch: vi.fn(),
  contextLinkMatchLabel: (match: { worktreeName: string }) =>
    match.worktreeName,
}))
vi.mock('sonner', () => ({
  toast: Object.assign(vi.fn(), {
    info: vi.fn(),
    error: vi.fn(),
    loading: vi.fn(),
    success: vi.fn(),
  }),
}))

describe('useNewWorktreeHandlers duplicate guard', () => {
  const match = {
    worktreeId: 'wt-existing',
    worktreeName: 'fix-login',
    worktreePath: '/repo/fix-login',
  }

  function setup(
    getMatches: (ref: {
      type: string
      id: number | string
    }) => (typeof match)[],
    extra: Record<string, unknown> = {}
  ) {
    const createWorktree = { mutate: vi.fn(), mutateAsync: vi.fn() }
    const data = {
      selectedProjectId: 'project-1',
      selectedProject: { path: '/repo' },
      worktrees: [],
      baseSession: null,
      createWorktree,
      queryClient: { invalidateQueries: vi.fn() },
      ...extra,
    } as unknown as Parameters<typeof useNewWorktreeHandlers>[0]
    const setters = {
      setActiveTab: vi.fn(),
      setSearchQuery: vi.fn(),
      setSelectedItemIndex: vi.fn(),
      setIncludeClosed: vi.fn(),
    }
    const { result } = renderHook(() =>
      useNewWorktreeHandlers(data, setters, undefined, getMatches)
    )
    return { result, createWorktree }
  }

  beforeEach(() => {
    vi.clearAllMocks()
    useUIStore.setState({
      newWorktreeModalOpen: true,
      autoOpenSessionWorktreeIds: new Set(),
      pendingAutoOpenSessionIds: {},
    })
    useProjectsStore.setState({
      selectedProjectId: 'project-1',
      selectedWorktreeId: null,
    })
    useChatStore.setState({ activeWorktreePath: null })
  })

  it('opens a match on another server by switching to its project', async () => {
    const remoteMatch = { ...match, sessionId: 'session-1' }
    vi.mocked(invoke).mockResolvedValue(undefined as never)
    const { result } = setup(() => [remoteMatch], {
      selectedProjectId: 'srv:project-2',
    })

    await act(async () => {
      await result.current.handleSelectIssue({ number: 42 } as GitHubIssue)
    })

    expect(openContextLinkMatch).not.toHaveBeenCalled()
    expect(useProjectsStore.getState().selectedProjectId).toBe('srv:project-2')
    expect(useProjectsStore.getState().selectedWorktreeId).toBe('wt-existing')
    expect(useUIStore.getState().pendingAutoOpenSessionIds).toEqual({
      'wt-existing': 'session-1',
    })
  })

  it('switches to the base session of a project on another server', () => {
    const { result } = setup(() => [], {
      selectedProjectId: 'srv:project-2',
      hasBaseSession: true,
      baseSession: { id: 'srv:base', path: '/remote/repo', name: 'repo' },
    })
    const opened = vi.fn()
    window.addEventListener('open-worktree-modal', opened)

    act(() => result.current.handleBaseSession())
    window.removeEventListener('open-worktree-modal', opened)

    expect(opened).not.toHaveBeenCalled()
    expect(useProjectsStore.getState().selectedProjectId).toBe('srv:project-2')
    expect(useProjectsStore.getState().selectedWorktreeId).toBe('srv:base')
    expect(
      useUIStore.getState().autoOpenSessionWorktreeIds.has('srv:base')
    ).toBe(true)
    expect(useUIStore.getState().newWorktreeModalOpen).toBe(false)
  })

  it('opens the existing worktree instead of creating one for a matched issue', async () => {
    const getMatches = vi.fn(() => [match])
    const { result, createWorktree } = setup(getMatches)

    await act(async () => {
      await result.current.handleSelectIssue({ number: 42 } as GitHubIssue)
    })

    expect(getMatches).toHaveBeenCalledWith({ type: 'issue', id: 42 })
    expect(openContextLinkMatch).toHaveBeenCalledWith(match)
    expect(invoke).not.toHaveBeenCalled()
    expect(createWorktree.mutate).not.toHaveBeenCalled()
    expect(useUIStore.getState().newWorktreeModalOpen).toBe(false)
    expect(toast.info).toHaveBeenCalledWith(
      expect.stringContaining('Issue #42 already has a worktree')
    )
  })

  it('skips matched items in bulk investigate', async () => {
    const getMatches = vi.fn((ref: { id: number | string }) =>
      ref.id === 1 ? [match] : []
    )
    const { result, createWorktree } = setup(getMatches)
    vi.mocked(invoke).mockResolvedValue({ number: 2, title: 't' } as never)
    createWorktree.mutateAsync.mockImplementation(async () => {
      const worktree = { id: 'wt-new' }
      for (const [event, handler] of vi.mocked(listen).mock.calls) {
        if (event === 'worktree:created') handler({ payload: { worktree } })
      }
      return worktree
    })

    await act(async () => {
      await result.current.handleBulkInvestigateIssues([
        { number: 1 },
        { number: 2 },
      ] as GitHubIssue[])
    })

    expect(invoke).toHaveBeenCalledTimes(1)
    expect(invoke).toHaveBeenCalledWith('get_github_issue', {
      projectPath: '/repo',
      projectId: 'project-1',
      issueNumber: 2,
    })
    expect(toast.info).toHaveBeenCalledWith(
      'Skipped 1 item that already has a worktree'
    )
    expect(openContextLinkMatch).not.toHaveBeenCalled()
  })

  it('opens the existing worktree for an Orbit task of the same workspace only', async () => {
    const task = {
      id: 'task-1',
      identifier: 'ENG-12',
      instanceUrl: 'https://app.orbit.so',
      workspaceId: 'ws-1',
    } as OrbitTask
    const linkedKey = orbitTaskLinkKey({
      instanceUrl: task.instanceUrl,
      workspaceId: task.workspaceId,
      taskId: task.id,
    })
    const getMatches = vi.fn((ref: { id: number | string }) =>
      ref.id === linkedKey ? [match] : []
    )
    const { result, createWorktree } = setup(getMatches)

    await act(async () => {
      await result.current.handleSelectOrbitTask(task)
    })

    expect(getMatches).toHaveBeenCalledWith({ type: 'orbit', id: linkedKey })
    expect(openContextLinkMatch).toHaveBeenCalledWith(match)
    expect(invoke).not.toHaveBeenCalled()
    expect(createWorktree.mutateAsync).not.toHaveBeenCalled()

    // Same identifier in another workspace is a different task
    vi.mocked(invoke).mockResolvedValue({ ...task, comments: [] } as never)
    createWorktree.mutateAsync.mockResolvedValue({ id: 'wt-new' })
    await act(async () => {
      await result.current.handleSelectOrbitTask({
        ...task,
        id: 'task-2',
        workspaceId: 'ws-2',
      })
    })
    expect(invoke).toHaveBeenCalledWith('get_orbit_task', {
      projectId: 'project-1',
      taskId: 'task-2',
    })
    expect(createWorktree.mutateAsync).toHaveBeenCalledWith(
      expect.objectContaining({ projectId: 'project-1' })
    )
  })

  it('creates one worktree when an Orbit task is selected twice in flight', async () => {
    const task = {
      id: 'task-1',
      identifier: 'ENG-12',
      instanceUrl: 'https://app.orbit.so',
      workspaceId: 'ws-1',
    } as OrbitTask
    const { result, createWorktree } = setup(() => [])
    let resolveDetail: (value: unknown) => void = () => undefined
    vi.mocked(invoke).mockImplementation(
      () => new Promise(resolve => (resolveDetail = resolve)) as never
    )
    createWorktree.mutateAsync.mockResolvedValue({ id: 'wt-new' })

    await act(async () => {
      const first = result.current.handleSelectOrbitTask(task, true)
      const second = result.current.handleSelectOrbitTask(task, true)
      const bulk = result.current.handleBulkInvestigateOrbitTasks([task])
      resolveDetail({ ...task, comments: [] })
      await Promise.all([first, second, bulk])
    })

    expect(invoke).toHaveBeenCalledTimes(1)
    expect(createWorktree.mutateAsync).toHaveBeenCalledTimes(1)

    // The reservation is released after creation
    vi.mocked(invoke).mockResolvedValue({ ...task, comments: [] } as never)
    await act(async () => {
      await result.current.handleSelectOrbitTask(task, true)
    })
    expect(createWorktree.mutateAsync).toHaveBeenCalledTimes(2)
  })

  it('creates a worktree for the same issue number on a non-primary remote', async () => {
    const getMatches = vi.fn(() => [match])
    const { result, createWorktree } = setup(getMatches, {
      hasMultipleGitHubRemotes: true,
      primaryGitHubRemote: 'origin',
    })
    vi.mocked(invoke).mockResolvedValue({
      number: 42,
      title: 'Fork issue',
      body: 'from the fork',
      comments: [],
    } as never)

    await act(async () => {
      await result.current.handleSelectIssue({
        number: 42,
        title: 'Fork issue',
        remote: 'fork',
        repo: 'octocat/jean',
      } as GitHubIssue)
    })

    expect(openContextLinkMatch).not.toHaveBeenCalled()
    expect(invoke).toHaveBeenCalledWith('get_github_issue', {
      projectPath: '/repo',
      projectId: 'project-1',
      issueNumber: 42,
      repo: 'octocat/jean',
    })
    expect(createWorktree.mutate).toHaveBeenCalledWith(
      expect.objectContaining({
        projectId: 'project-1',
        issueContext: expect.objectContaining({
          number: 42,
          repo: 'octocat/jean',
        }),
      })
    )
  })

  it('still reuses an existing worktree for the primary remote', async () => {
    const getMatches = vi.fn(() => [match])
    const { result } = setup(getMatches, {
      hasMultipleGitHubRemotes: true,
      primaryGitHubRemote: 'origin',
    })

    await act(async () => {
      await result.current.handleSelectIssue({
        number: 42,
        remote: 'origin',
        repo: 'coollabsio/jean',
      } as GitHubIssue)
    })

    expect(openContextLinkMatch).toHaveBeenCalledWith(match)
    expect(invoke).not.toHaveBeenCalled()
  })

  it('creates one worktree when a branch is double-clicked', () => {
    const createWorktreeFromBranch = {
      mutateAsync: vi.fn(() => Promise.resolve({ id: 'wt-branch' })),
    }
    const { result } = setup(
      vi.fn(() => []),
      { createWorktreeFromBranch }
    )

    act(() => {
      result.current.handleSelectBranch('origin/next')
      result.current.handleSelectBranch('origin/next')
    })

    expect(createWorktreeFromBranch.mutateAsync).toHaveBeenCalledTimes(1)
  })

  it('creates one worktree for repeated background selects of a branch', () => {
    const createWorktreeFromBranch = {
      mutateAsync: vi.fn(() => new Promise(() => undefined)),
    }
    const { result } = setup(
      vi.fn(() => []),
      { createWorktreeFromBranch }
    )

    act(() => {
      result.current.handleSelectBranch('origin/next', true)
      result.current.handleSelectBranch('origin/next', true)
      result.current.handleSelectBranch('origin/main', true)
    })
    expect(createWorktreeFromBranch.mutateAsync).toHaveBeenCalledTimes(2)
  })
})
