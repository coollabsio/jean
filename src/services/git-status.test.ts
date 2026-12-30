import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { renderHook, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { Fragment, createElement, isValidElement } from 'react'
import { render, screen } from '@testing-library/react'
import {
  gitStatusQueryKeys,
  setAppFocusState,
  setActiveWorktreeForPolling,
  triggerImmediateGitPoll,
  gitPull,
  getGitRemotes,
  triggerImmediateRemotePoll,
  getGitDiff,
  areGitStatusValuesEqual,
  syncRecentRowsWithGitStatus,
  useGitStatus,
  useGitStatusEvents,
  useAppFocusTracking,
  useWorktreePolling,
  performGitPull,
  performGitSync,
  pullAndPushToastOptions,
  useIsGitSyncing,
  type WorktreePollingInfo,
  type GitStatusEvent,
} from './git-status'

const mockInvoke = vi.fn()
const mockListen = vi.fn()
let mockWsConnected = true
const mockToast = {
  loading: vi.fn(() => 'toast-1'),
  success: vi.fn(),
  warning: vi.fn(),
  error: vi.fn(),
  info: vi.fn(),
}
const mockSetWorktreeLoading = vi.fn()
const mockClearWorktreeLoading = vi.fn()
const mockIsWorktreeRunningNonPlan = vi.fn(() => false)

vi.mock('@/lib/transport', () => ({
  invoke: (...args: unknown[]) => mockInvoke(...args),
  listen: (...args: unknown[]) => mockListen(...args),
  useWsConnectionStatus: () => mockWsConnected,
}))

const mockInvokeOnServer = vi.fn()
let mockServerSnapshot = new Map<string, { serverId: string; status: string }>()
const mockServerSubscribers = new Set<() => void>()
vi.mock('@/lib/server-connections', () => ({
  invokeOnServer: (...args: unknown[]) => mockInvokeOnServer(...args),
  serverConnectionManager: {
    getSnapshot: () => mockServerSnapshot,
    subscribe: (callback: () => void) => {
      mockServerSubscribers.add(callback)
      return () => mockServerSubscribers.delete(callback)
    },
  },
}))

function setServerSnapshot(servers: { serverId: string; status: string }[]) {
  mockServerSnapshot = new Map(servers.map(s => [s.serverId, s]))
  for (const callback of mockServerSubscribers) callback()
}

vi.mock('@/services/projects', () => ({
  isTauri: vi.fn(() => true),
  updateWorktreeCachedStatus: vi.fn(),
}))

vi.mock('@/lib/environment', async importOriginal => ({
  ...(await importOriginal()),
  isNativeApp: () => true,
}))

vi.mock('sonner', () => ({
  toast: mockToast,
}))

vi.mock('@/store/chat-store', () => ({
  useChatStore: {
    getState: () => ({
      setWorktreeLoading: mockSetWorktreeLoading,
      clearWorktreeLoading: mockClearWorktreeLoading,
      isWorktreeRunningNonPlan: mockIsWorktreeRunningNonPlan,
    }),
  },
}))

const createTestQueryClient = () =>
  new QueryClient({
    defaultOptions: {
      queries: { retry: false },
    },
  })

const createWrapper = (queryClient: QueryClient) => {
  const Wrapper = ({ children }: { children: React.ReactNode }) =>
    createElement(QueryClientProvider, { client: queryClient }, children)
  Wrapper.displayName = 'TestQueryClientWrapper'
  return Wrapper
}

const createGitStatus = (
  overrides: Partial<GitStatusEvent> = {}
): GitStatusEvent => ({
  worktree_id: 'wt-123',
  current_branch: 'feature/test',
  base_branch: 'main',
  base_remote: undefined,
  behind_count: 0,
  ahead_count: 1,
  has_updates: false,
  checked_at: 100,
  uncommitted_added: 0,
  uncommitted_removed: 0,
  branch_diff_added: 10,
  branch_diff_removed: 2,
  base_branch_ahead_count: 0,
  base_branch_behind_count: 0,
  worktree_ahead_count: 1,
  unpushed_count: 1,
  ...overrides,
})

describe('git-status service', () => {
  let queryClient: QueryClient

  beforeEach(async () => {
    queryClient = createTestQueryClient()
    vi.clearAllMocks()
    Object.defineProperty(window, 'innerWidth', {
      configurable: true,
      value: 1024,
    })
    mockToast.loading.mockReturnValue('toast-1')
    mockListen.mockResolvedValue(vi.fn())
    mockIsWorktreeRunningNonPlan.mockReturnValue(false)
    mockWsConnected = true
    // Mock a connected backend
    const { isTauri } = vi.mocked(await import('@/services/projects'))
    isTauri.mockReturnValue(true)
    const { updateWorktreeCachedStatus } = vi.mocked(
      await import('@/services/projects')
    )
    updateWorktreeCachedStatus.mockResolvedValue(undefined)
  })

  afterEach(() => {
    queryClient.clear()
  })

  describe('gitStatusQueryKeys', () => {
    it('returns correct all key', () => {
      expect(gitStatusQueryKeys.all).toEqual(['git-status'])
    })

    it('returns correct worktree key', () => {
      expect(gitStatusQueryKeys.worktree('wt-123')).toEqual([
        'git-status',
        'wt-123',
      ])
    })
  })

  describe('areGitStatusValuesEqual', () => {
    it('ignores polling timestamps when status values are unchanged', () => {
      expect(
        areGitStatusValuesEqual(
          createGitStatus({ checked_at: 100 }),
          createGitStatus({ checked_at: 200 })
        )
      ).toBe(true)
    })

    it('detects repository status changes', () => {
      expect(
        areGitStatusValuesEqual(
          createGitStatus(),
          createGitStatus({ uncommitted_added: 1 })
        )
      ).toBe(false)
    })
  })

  describe('syncRecentRowsWithGitStatus', () => {
    const createRecentRow = (sessionType: 'base' | 'worktree') =>
      ({
        added: 99,
        removed: 88,
        worktree: { id: 'wt-123', session_type: sessionType },
      }) as Parameters<typeof syncRecentRowsWithGitStatus>[0][number]

    it('uses working-tree and branch changes for a worktree session', () => {
      const row = createRecentRow('worktree')
      const result = syncRecentRowsWithGitStatus(
        [row],
        createGitStatus({
          uncommitted_added: 2,
          uncommitted_removed: 3,
          branch_diff_added: 5,
          branch_diff_removed: 7,
        })
      )

      expect(result[0]).toMatchObject({ added: 7, removed: 10 })
    })

    it('uses only working-tree changes for a base session', () => {
      const result = syncRecentRowsWithGitStatus(
        [createRecentRow('base')],
        createGitStatus({
          uncommitted_added: 2,
          uncommitted_removed: 3,
          branch_diff_added: 50,
          branch_diff_removed: 70,
        })
      )

      expect(result[0]).toMatchObject({ added: 2, removed: 3 })
    })

    it('keeps the same array when the event belongs to another worktree', () => {
      const rows = [createRecentRow('worktree')]
      expect(
        syncRecentRowsWithGitStatus(
          rows,
          createGitStatus({ worktree_id: 'other' })
        )
      ).toBe(rows)
    })
  })

  describe('setAppFocusState', () => {
    it('calls invoke with focused state', async () => {
      mockInvoke.mockResolvedValueOnce(undefined)

      await setAppFocusState(true)

      expect(mockInvoke).toHaveBeenCalledWith('set_app_focus_state', {
        focused: true,
      })
    })

    it('skips without a backend connection', async () => {
      const { isTauri } = vi.mocked(await import('@/services/projects'))
      isTauri.mockReturnValue(false)

      await setAppFocusState(true)

      expect(mockInvoke).not.toHaveBeenCalled()
    })

    it('tells every online remote server in the phone app', async () => {
      vi.stubGlobal('navigator', { userAgent: 'Mozilla/5.0 JeanMobile/1.0' })
      setServerSnapshot([
        { serverId: 'srv-a', status: 'online' },
        { serverId: 'srv-b', status: 'offline' },
      ])
      mockInvokeOnServer.mockResolvedValue(undefined)
      try {
        await setAppFocusState(true)
        expect(mockInvoke).not.toHaveBeenCalled()
        expect(mockInvokeOnServer).toHaveBeenCalledTimes(1)
        expect(mockInvokeOnServer).toHaveBeenCalledWith(
          'srv-a',
          'set_app_focus_state',
          { focused: true }
        )
      } finally {
        vi.unstubAllGlobals()
        setServerSnapshot([])
      }
    })

    it('tells the local core and remote servers on desktop', async () => {
      setServerSnapshot([
        { serverId: 'local', status: 'local' },
        { serverId: 'srv-a', status: 'online' },
      ])
      mockInvoke.mockResolvedValue(undefined)
      mockInvokeOnServer.mockResolvedValue(undefined)
      try {
        await setAppFocusState(false)
        expect(mockInvoke).toHaveBeenCalledWith('set_app_focus_state', {
          focused: false,
        })
        expect(mockInvokeOnServer).toHaveBeenCalledTimes(1)
        expect(mockInvokeOnServer).toHaveBeenCalledWith(
          'srv-a',
          'set_app_focus_state',
          { focused: false }
        )
      } finally {
        setServerSnapshot([])
      }
    })
  })

  describe('setActiveWorktreeForPolling', () => {
    it('calls invoke with worktree info', async () => {
      mockInvoke.mockResolvedValueOnce(undefined)

      const info: WorktreePollingInfo = {
        worktreeId: 'wt-123',
        worktreePath: '/path/to/worktree',
        baseBranch: 'main',
        prNumber: 42,
        prUrl: 'https://github.com/org/repo/pull/42',
      }

      await setActiveWorktreeForPolling(info)

      expect(mockInvoke).toHaveBeenCalledWith(
        'set_active_worktree_for_polling',
        {
          worktreeId: 'wt-123',
          worktreePath: '/path/to/worktree',
          baseBranch: 'main',
          prNumber: 42,
          prUrl: 'https://github.com/org/repo/pull/42',
        }
      )
    })

    it('calls invoke with nulls when clearing', async () => {
      mockInvoke.mockResolvedValueOnce(undefined)

      await setActiveWorktreeForPolling(null)

      expect(mockInvoke).toHaveBeenCalledWith(
        'set_active_worktree_for_polling',
        {
          worktreeId: null,
          worktreePath: null,
          baseBranch: null,
          prNumber: null,
          prUrl: null,
        }
      )
    })

    it('skips clearing in the phone app but still sends a scoped worktree', async () => {
      vi.stubGlobal('navigator', { userAgent: 'Mozilla/5.0 JeanMobile/1.0' })
      try {
        await setActiveWorktreeForPolling(null)
        expect(mockInvoke).not.toHaveBeenCalled()

        mockInvoke.mockResolvedValueOnce(undefined)
        await setActiveWorktreeForPolling({
          worktreeId: 'srv:wt-1',
          worktreePath: '/repo',
          baseBranch: 'main',
        })
        expect(mockInvoke).toHaveBeenCalledWith(
          'set_active_worktree_for_polling',
          expect.objectContaining({ worktreeId: 'srv:wt-1' })
        )
      } finally {
        vi.unstubAllGlobals()
      }
    })

    it('defaults prNumber and prUrl to null', async () => {
      mockInvoke.mockResolvedValueOnce(undefined)

      const info: WorktreePollingInfo = {
        worktreeId: 'wt-123',
        worktreePath: '/path/to/worktree',
        baseBranch: 'main',
      }

      await setActiveWorktreeForPolling(info)

      expect(mockInvoke).toHaveBeenCalledWith(
        'set_active_worktree_for_polling',
        {
          worktreeId: 'wt-123',
          worktreePath: '/path/to/worktree',
          baseBranch: 'main',
          prNumber: null,
          prUrl: null,
        }
      )
    })
  })

  describe('triggerImmediateGitPoll', () => {
    it('routes the poll to the worktree server', async () => {
      mockInvoke.mockResolvedValueOnce(undefined)

      await triggerImmediateGitPoll('wt-1')

      expect(mockInvoke).toHaveBeenCalledWith('trigger_immediate_git_poll', {
        worktreeId: 'wt-1',
      })
    })

    it('sends no args without a worktree id', async () => {
      mockInvoke.mockResolvedValueOnce(undefined)

      await triggerImmediateGitPoll()

      expect(mockInvoke).toHaveBeenCalledWith(
        'trigger_immediate_git_poll',
        undefined
      )
    })

    it('skips a poll with no worktree id in the phone app', async () => {
      vi.stubGlobal('navigator', { userAgent: 'Mozilla/5.0 JeanMobile/1.0' })
      try {
        await triggerImmediateGitPoll()
        expect(mockInvoke).not.toHaveBeenCalled()
      } finally {
        vi.unstubAllGlobals()
      }
    })

    it('does not fail the caller when the poll fails', async () => {
      mockInvoke.mockRejectedValueOnce(
        new Error('Unknown command: trigger_immediate_git_poll')
      )

      await expect(triggerImmediateGitPoll('wt-1')).resolves.toBeUndefined()
    })
  })

  describe('gitPull', () => {
    it('calls invoke and returns output', async () => {
      mockInvoke.mockResolvedValueOnce('Already up to date.')

      const result = await gitPull('wt-1', '/path/to/repo', 'main')

      expect(result).toBe('Already up to date.')
      expect(mockInvoke).toHaveBeenCalledWith('git_pull', {
        worktreeId: 'wt-1',
        worktreePath: '/path/to/repo',
        baseBranch: 'main',
        remote: null,
      })
    })

    it('throws without a backend connection', async () => {
      const { isTauri } = vi.mocked(await import('@/services/projects'))
      isTauri.mockReturnValue(false)

      await expect(gitPull('wt-1', '/path', 'main')).rejects.toThrow(
        'Git pull needs a backend connection'
      )
    })
  })

  describe('getGitRemotes', () => {
    it('returns remotes with origin first', async () => {
      mockInvoke.mockResolvedValueOnce([
        { name: 'upstream' },
        { name: 'origin' },
        { name: 'fork' },
      ])

      const result = await getGitRemotes(
        { projectId: 'proj-1' },
        '/path/to/repo'
      )

      expect(result).toEqual([
        { name: 'origin' },
        { name: 'upstream' },
        { name: 'fork' },
      ])
      expect(mockInvoke).toHaveBeenCalledWith('get_git_remotes', {
        worktreeId: undefined,
        projectId: 'proj-1',
        repoPath: '/path/to/repo',
      })
    })

    it('keeps order unchanged when origin is missing', async () => {
      mockInvoke.mockResolvedValueOnce([{ name: 'upstream' }, { name: 'fork' }])

      const result = await getGitRemotes(
        { worktreeId: 'wt-1' },
        '/path/to/repo'
      )

      expect(result).toEqual([{ name: 'upstream' }, { name: 'fork' }])
    })
  })

  describe('triggerImmediateRemotePoll', () => {
    it('routes the poll to the worktree server', async () => {
      mockInvoke.mockResolvedValueOnce(undefined)

      await triggerImmediateRemotePoll('wt-1')

      expect(mockInvoke).toHaveBeenCalledWith('trigger_immediate_remote_poll', {
        worktreeId: 'wt-1',
      })
    })

    it('sends no args without a worktree id', async () => {
      mockInvoke.mockResolvedValueOnce(undefined)

      await triggerImmediateRemotePoll()

      expect(mockInvoke).toHaveBeenCalledWith(
        'trigger_immediate_remote_poll',
        undefined
      )
    })
  })

  describe('getGitDiff', () => {
    it('calls invoke with uncommitted diff type', async () => {
      const mockDiff = {
        files: [],
        summary: { total_additions: 0, total_deletions: 0 },
      }
      mockInvoke.mockResolvedValueOnce(mockDiff)

      const result = await getGitDiff('/path/to/repo', 'uncommitted')

      expect(result).toEqual(mockDiff)
      expect(mockInvoke).toHaveBeenCalledWith('get_git_diff', {
        worktreePath: '/path/to/repo',
        diffType: 'uncommitted',
        baseBranch: undefined,
      })
    })

    it('calls invoke with branch diff type and base branch', async () => {
      const mockDiff = {
        files: [],
        summary: { total_additions: 10, total_deletions: 5 },
      }
      mockInvoke.mockResolvedValueOnce(mockDiff)

      const result = await getGitDiff('/path/to/repo', 'branch', 'main')

      expect(result).toEqual(mockDiff)
      expect(mockInvoke).toHaveBeenCalledWith('get_git_diff', {
        worktreePath: '/path/to/repo',
        diffType: 'branch',
        baseBranch: 'main',
      })
    })

    it('throws without a backend connection', async () => {
      const { isTauri } = vi.mocked(await import('@/services/projects'))
      isTauri.mockReturnValue(false)

      await expect(getGitDiff('/path', 'uncommitted')).rejects.toThrow(
        'Git diff needs a backend connection'
      )
    })

    it('sends the worktree id so a shared path can be routed', async () => {
      mockInvoke.mockResolvedValueOnce({ files: [] })

      await getGitDiff('/srv/project', 'uncommitted', 'main', 'origin', 'wt-1')

      expect(mockInvoke).toHaveBeenCalledWith('get_git_diff', {
        worktreeId: 'wt-1',
        worktreePath: '/srv/project',
        diffType: 'uncommitted',
        baseBranch: 'main',
        baseRemote: 'origin',
      })
    })

    it('writes fresh totals into the polled status so the header matches the diff', async () => {
      const { queryClient: appQueryClient } = await import('@/lib/query-client')
      const key = gitStatusQueryKeys.worktree('wt-1')
      appQueryClient.setQueryData(
        key,
        createGitStatus({ uncommitted_added: 973, uncommitted_removed: 336 })
      )
      mockInvoke.mockResolvedValueOnce({
        diff_type: 'uncommitted',
        base_ref: 'HEAD',
        total_additions: 1069,
        total_deletions: 401,
        files: [],
      })
      await getGitDiff('/srv/project', 'uncommitted', 'main', undefined, 'wt-1')

      mockInvoke.mockResolvedValueOnce({
        diff_type: 'branch',
        base_ref: 'fork/main',
        total_additions: 99,
        total_deletions: 99,
        files: [],
      })
      await getGitDiff('/srv/project', 'branch', 'main', 'fork', 'wt-1')

      const status = appQueryClient.getQueryData<GitStatusEvent>(key)
      expect(status?.uncommitted_added).toBe(1069)
      expect(status?.uncommitted_removed).toBe(401)
      // Branch diff against another base than the poll must not overwrite it
      expect(status?.branch_diff_added).toBe(10)
    })
  })

  describe('performGitPull', () => {
    it('runs conflict resolver only when the Resolve Conflicts toast action is clicked', async () => {
      const onMergeConflict = vi.fn()
      mockInvoke.mockRejectedValueOnce('Merge conflicts in:\nfile.txt')

      const ok = await performGitPull({
        worktreeId: 'wt-123',
        worktreePath: '/path/to/repo',
        baseBranch: 'main',
        projectId: 'proj-1',
        onMergeConflict,
      })

      expect(ok).toBe(false)
      expect(onMergeConflict).not.toHaveBeenCalled()
      expect(mockToast.warning).toHaveBeenCalledWith(
        'Pull resulted in merge conflicts',
        expect.objectContaining({
          id: 'toast-1',
          duration: Infinity,
          action: expect.objectContaining({ label: expect.anything() }),
        })
      )

      const warningOptions = mockToast.warning.mock.calls.at(-1)?.[1] as {
        action: { label: React.ReactNode; onClick: () => void }
      }
      expect(isValidElement(warningOptions.action.label)).toBe(true)
      render(createElement(Fragment, null, warningOptions.action.label))
      expect(screen.getByText('Resolve Conflicts')).toBeInTheDocument()
      expect(screen.getByText('Alt+Enter')).toBeInTheDocument()

      warningOptions.action.onClick()

      expect(onMergeConflict).toHaveBeenCalledTimes(1)
    })
  })

  describe('pullAndPushToastOptions', () => {
    const target = {
      worktreeId: 'wt-123',
      worktreePath: '/path/to/repo',
      prNumber: 7,
    }

    it('offers no button for other push errors', () => {
      expect(pullAndPushToastOptions('Permission denied', target)).toBe(
        undefined
      )
    })

    it('pulls the PR branch, then pushes to the PR again', async () => {
      const calls: [string, Record<string, unknown>][] = []
      mockInvoke.mockImplementation(async (cmd: string, args) => {
        if (cmd === 'git_pull' || cmd === 'git_push') calls.push([cmd, args])
        if (cmd === 'git_push') return { fellBack: false }
        return undefined
      })
      const options = pullAndPushToastOptions(
        "The remote branch contrib/fix/a has commits that you do not have. Run 'git pull --no-rebase contrib fix/a' in this worktree, then try again.",
        target
      )
      const action = options?.action as unknown as { onClick: () => void }
      action.onClick()

      await waitFor(() => expect(calls).toHaveLength(2))
      expect(calls[0]).toEqual([
        'git_pull',
        expect.objectContaining({ baseBranch: 'fix/a', remote: 'contrib' }),
      ])
      expect(calls[1]).toEqual([
        'git_push',
        expect.objectContaining({ prNumber: 7, worktreeId: 'wt-123' }),
      ])
    })

    it('does not push when the pull has merge conflicts', async () => {
      mockInvoke.mockImplementation(async (cmd: string) => {
        if (cmd === 'git_pull') throw 'Merge conflicts in: a.txt'
        return undefined
      })
      const options = pullAndPushToastOptions(
        "Run 'git pull --no-rebase origin fix' in this worktree, then try again.",
        target
      )
      const action = options?.action as unknown as { onClick: () => void }
      action.onClick()

      await waitFor(() =>
        expect(mockToast.warning).toHaveBeenCalledWith(
          'Pull resulted in merge conflicts',
          expect.anything()
        )
      )
      expect(mockInvoke).not.toHaveBeenCalledWith('git_push', expect.anything())
    })
  })

  describe('performGitSync', () => {
    it('reports the worktree as syncing for the whole pull and push, then clears', async () => {
      const { result } = renderHook(() => useIsGitSyncing('wt-sync'))
      const seen: boolean[] = []
      mockInvoke.mockImplementation(async (cmd: string) => {
        if (cmd === 'git_pull' || cmd === 'git_push') seen.push(result.current)
        if (cmd === 'git_pull') return 'Already up to date.'
        if (cmd === 'git_push') throw new Error('rejected')
        return undefined
      })

      expect(result.current).toBe(false)
      await performGitSync({
        needsPull: true,
        needsPush: true,
        pull: {
          worktreeId: 'wt-sync',
          worktreePath: '/path/to/repo',
          baseBranch: 'main',
        },
      })

      expect(seen).toEqual([true, true])
      await waitFor(() => expect(result.current).toBe(false))
    })

    it('pulls then pushes when both are needed with sync toasts', async () => {
      mockInvoke.mockImplementation(async (cmd: string) => {
        if (cmd === 'git_pull') return 'Already up to date.'
        if (cmd === 'git_push') return { fellBack: false, remote: 'origin' }
        return undefined
      })

      await performGitSync({
        needsPull: true,
        needsPush: true,
        pull: {
          worktreeId: 'wt-123',
          worktreePath: '/path/to/repo',
          baseBranch: 'main',
          projectId: 'proj-1',
        },
      })

      expect(mockToast.loading).toHaveBeenCalledWith('Syncing main...')
      expect(mockInvoke).toHaveBeenCalledWith(
        'git_pull',
        expect.objectContaining({
          worktreePath: '/path/to/repo',
          baseBranch: 'main',
        })
      )
      expect(mockInvoke).toHaveBeenCalledWith(
        'git_push',
        expect.objectContaining({
          worktreePath: '/path/to/repo',
        })
      )
      expect(mockToast.success).toHaveBeenCalledWith(
        'Synced with remote',
        expect.objectContaining({ id: 'toast-1' })
      )
      // Should not show intermediate "Changes pulled" / "Pushing changes..."
      expect(mockToast.success).not.toHaveBeenCalledWith(
        'Changes pulled',
        expect.anything()
      )
      expect(mockToast.loading).not.toHaveBeenCalledWith('Pushing changes...')
    })

    it('pushes after a pull even when the branch was not ahead before syncing', async () => {
      mockInvoke.mockImplementation(async (cmd: string) => {
        if (cmd === 'git_pull') return 'Already up to date.'
        if (cmd === 'git_push') return { fellBack: false, remote: 'origin' }
        return undefined
      })

      await performGitSync({
        needsPull: true,
        needsPush: false,
        pull: {
          worktreeId: 'wt-123',
          worktreePath: '/path/to/repo',
          baseBranch: 'feature',
        },
      })

      expect(mockToast.loading).toHaveBeenCalledWith('Syncing feature...')
      expect(mockInvoke).toHaveBeenCalledWith(
        'git_push',
        expect.objectContaining({
          worktreePath: '/path/to/repo',
        })
      )
      expect(mockToast.success).toHaveBeenCalledWith(
        'Synced with remote',
        expect.objectContaining({ id: 'toast-1' })
      )
    })

    it('skips push when pull fails', async () => {
      mockInvoke.mockImplementation(async (cmd: string) => {
        if (cmd === 'git_pull') throw new Error('network error')
        if (cmd === 'git_push') return { fellBack: false }
        return undefined
      })

      await performGitSync({
        needsPull: true,
        needsPush: true,
        pull: {
          worktreeId: 'wt-123',
          worktreePath: '/path/to/repo',
          baseBranch: 'main',
        },
      })

      expect(mockToast.loading).toHaveBeenCalledWith('Syncing main...')
      expect(mockInvoke).toHaveBeenCalledWith('git_pull', expect.anything())
      expect(mockInvoke).not.toHaveBeenCalledWith('git_push', expect.anything())
    })

    it('reports a denied push as a sync failure', async () => {
      mockInvoke.mockImplementation(async (cmd: string) => {
        if (cmd === 'git_push') {
          return {
            output: 'remote: error: GH013: Repository rule violations found',
            fellBack: false,
            permissionDenied: true,
          }
        }
        return undefined
      })

      await performGitSync({
        needsPull: false,
        needsPush: true,
        pull: {
          worktreeId: 'wt-123',
          worktreePath: '/path/to/repo',
          baseBranch: 'v4.x',
        },
      })

      expect(mockToast.error).toHaveBeenCalledWith(
        'Sync failed',
        expect.objectContaining({
          id: 'toast-1',
          duration: Infinity,
          description: 'remote: error: GH013: Repository rule violations found',
        })
      )
      expect(mockToast.success).not.toHaveBeenCalled()
    })
  })

  describe('useGitStatus', () => {
    it('returns null data when no worktree ID', async () => {
      const { result } = renderHook(() => useGitStatus(null), {
        wrapper: createWrapper(queryClient),
      })

      // Query should be disabled
      expect(result.current.data).toBeUndefined()
      expect(result.current.fetchStatus).toBe('idle')
    })

    it('returns cached status for worktree', async () => {
      // Pre-populate cache
      queryClient.setQueryData(gitStatusQueryKeys.worktree('wt-123'), {
        worktree_id: 'wt-123',
        behind_count: 5,
        ahead_count: 2,
      })

      const { result } = renderHook(() => useGitStatus('wt-123'), {
        wrapper: createWrapper(queryClient),
      })

      await waitFor(() => expect(result.current.isSuccess).toBe(true))

      expect(result.current.data?.behind_count).toBe(5)
      expect(result.current.data?.ahead_count).toBe(2)
    })
  })

  describe('useGitStatusEvents', () => {
    it('updates the live UI cache for status already persisted by the backend', async () => {
      const staleStatus = createGitStatus({ uncommitted_added: 12 })
      const freshStatus = createGitStatus({
        uncommitted_added: 0,
        cache_persisted: true,
      })
      queryClient.setQueryData(
        gitStatusQueryKeys.worktree('wt-123'),
        staleStatus
      )
      queryClient.setQueryData(['recent-worktrees', 'projects', 10, null], {
        items: [
          {
            added: 12,
            removed: 4,
            worktree: { id: 'wt-123', session_type: 'worktree' },
          },
        ],
      })

      renderHook(() => useGitStatusEvents(), {
        wrapper: createWrapper(queryClient),
      })

      await waitFor(() => expect(mockListen).toHaveBeenCalled())
      const statusHandler = mockListen.mock.calls.find(
        ([eventName]) => eventName === 'git:status-update'
      )?.[1] as (event: { payload: GitStatusEvent }) => void

      statusHandler({ payload: freshStatus })

      expect(
        queryClient.getQueryData(gitStatusQueryKeys.worktree('wt-123'))
      ).toEqual(freshStatus)
      expect(
        queryClient.getQueryData<{
          items: { added: number; removed: number }[]
        }>(['recent-worktrees', 'projects', 10, null])?.items[0]
      ).toMatchObject({ added: 10, removed: 2 })
      const { updateWorktreeCachedStatus } = vi.mocked(
        await import('@/services/projects')
      )
      expect(updateWorktreeCachedStatus).not.toHaveBeenCalled()
    })
  })

  describe('background polling hooks', () => {
    it('swallows rejected focus state updates so global error toasts are not triggered', async () => {
      mockInvoke.mockRejectedValue(new Error('Command timed out after 60s'))
      const unhandledRejection = vi.fn()
      window.addEventListener('unhandledrejection', unhandledRejection)

      renderHook(() => useAppFocusTracking())

      await new Promise(resolve => setTimeout(resolve, 0))

      expect(unhandledRejection).not.toHaveBeenCalled()
      expect(mockInvoke).toHaveBeenCalledWith('set_app_focus_state', {
        focused: document.hasFocus(),
      })

      window.removeEventListener('unhandledrejection', unhandledRejection)
    })

    it('reports focus again when a remote server comes online', async () => {
      mockInvoke.mockResolvedValue(undefined)
      mockInvokeOnServer.mockResolvedValue(undefined)
      const { unmount } = renderHook(() => useAppFocusTracking())
      try {
        expect(mockInvokeOnServer).not.toHaveBeenCalled()
        setServerSnapshot([{ serverId: 'srv-a', status: 'online' }])
        expect(mockInvokeOnServer).toHaveBeenCalledWith(
          'srv-a',
          'set_app_focus_state',
          { focused: document.hasFocus() }
        )
        mockInvokeOnServer.mockClear()
        // Same online set: no extra report.
        setServerSnapshot([{ serverId: 'srv-a', status: 'online' }])
        expect(mockInvokeOnServer).not.toHaveBeenCalled()
      } finally {
        unmount()
        setServerSnapshot([])
      }
    })

    it('swallows rejected active worktree polling updates so global error toasts are not triggered', async () => {
      mockInvoke.mockRejectedValue(new Error('Command timed out after 60s'))
      const unhandledRejection = vi.fn()
      window.addEventListener('unhandledrejection', unhandledRejection)

      renderHook(() =>
        useWorktreePolling({
          worktreeId: 'wt-123',
          worktreePath: '/path/to/worktree',
          baseBranch: 'main',
        })
      )

      await new Promise(resolve => setTimeout(resolve, 0))

      expect(unhandledRejection).not.toHaveBeenCalled()
      expect(mockInvoke).toHaveBeenCalledWith(
        'set_active_worktree_for_polling',
        {
          worktreeId: 'wt-123',
          worktreePath: '/path/to/worktree',
          baseBranch: 'main',
          prNumber: null,
          prUrl: null,
        }
      )

      window.removeEventListener('unhandledrejection', unhandledRejection)
    })
  })
})
