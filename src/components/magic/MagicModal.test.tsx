import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import userEvent from '@testing-library/user-event'
import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@/test/test-utils'
import { MagicModal } from './MagicModal'
import type { CliBackend } from '@/types/preferences'
import { queryClient } from '@/lib/query-client'
import { chatQueryKeys } from '@/services/chat'

const mocks = vi.hoisted(() => {
  const worktree = {
    id: 'wt-1',
    project_id: 'project-1',
    name: 'feature',
    path: '/repo/worktree',
    branch: 'feature-branch',
    pr_number: null as number | null,
    pr_url: null as string | null,
  }
  return {
    setMagicModalOpen: vi.fn(),
    selectWorktree: vi.fn(),
    setActiveWorktree: vi.fn(),
    setPendingMagicCommand: vi.fn(),
    invokeMock: vi.fn(),
    invalidateQueries: vi.fn(),
    triggerImmediateGitPoll: vi.fn(),
    fetchWorktreesStatus: vi.fn(),
    setActiveSession: vi.fn(),
    registerWorktreePath: vi.fn(),
    setSelectedBackend: vi.fn(),
    setSelectedModel: vi.fn(),
    setSelectedProvider: vi.fn(),
    setExecutionMode: vi.fn(),
    setExecutingMode: vi.fn(),
    setLastSentMessage: vi.fn(),
    setError: vi.fn(),
    clearInputDraft: vi.fn(),
    setEnabledMcpServers: vi.fn(),
    toastSuccess: vi.fn(),
    toastError: vi.fn(),
    toastLoading: vi.fn(() => 'toast-1'),
    startCommitJob: vi.fn(),
    closeSession: vi.fn(),
    gitPush: vi.fn(),
    openExternal: vi.fn(),
    activeWorktreePath: null as string | null,
    hasIssueContexts: false,
    activeSessionIds: {} as Record<string, string>,
    selectedBackends: {} as Record<string, CliBackend>,
    selectedModels: {} as Record<string, string>,
    investigationSession: null as {
      backend: CliBackend
      selected_model: string
    } | null,
    selectedWorktreeId: 'wt-1',
    installedBackendsOptions: vi.fn(),
    installedBackends: ['claude', 'codex'] as CliBackend[],
    resolveConflictsBackend: 'codex' as CliBackend,
    preferencesServerId: vi.fn(),
    worktreePaths: {} as Record<string, string>,
    worktree,
    customCommands: [] as {
      id: string
      name: string
      prompt: string
      target: 'new_session' | 'current_session'
      source: 'global' | 'jean_json' | 'project'
    }[],
    runCustomMagicCommand: vi.fn(),
    isNativeApp: false,
    setReleaseNotesModalOpen: vi.fn(),
    gitProvider: {
      provider: 'github' as 'github' | 'gitlab' | 'gitea',
      host: 'github.com',
    },
  }
})

interface UiState {
  magicModalOpen: boolean
  setMagicModalOpen: typeof mocks.setMagicModalOpen
  sessionChatModalWorktreeId: string | null
  sessionChatModalOpen: boolean
  setUpdatePrModalOpen: ReturnType<typeof vi.fn>
  setReviewCommentsModalOpen: ReturnType<typeof vi.fn>
  setReleaseNotesModalOpen: ReturnType<typeof vi.fn>
  setLinkedProjectsModalOpen: ReturnType<typeof vi.fn>
}

interface ProjectsState {
  selectedWorktreeId: string
  selectedProjectId: string
}

interface ChatState {
  activeWorktreeId: string | null
  activeWorktreePath: string | null
  activeSessionIds: Record<string, string>
  selectedBackends: Record<string, CliBackend>
  selectedModels: Record<string, string>
}

vi.mock('@/store/ui-store', () => ({
  useUIStore: Object.assign(
    (selector?: (state: UiState) => unknown) => {
      const state: UiState = {
        magicModalOpen: true,
        setMagicModalOpen: mocks.setMagicModalOpen,
        sessionChatModalWorktreeId: null,
        sessionChatModalOpen: false,
        setUpdatePrModalOpen: vi.fn(),
        setReviewCommentsModalOpen: vi.fn(),
        setReleaseNotesModalOpen: mocks.setReleaseNotesModalOpen,
        setLinkedProjectsModalOpen: vi.fn(),
      }
      return selector ? selector(state) : state
    },
    {
      getState: () => ({
        setUpdatePrModalOpen: vi.fn(),
        setReviewCommentsModalOpen: vi.fn(),
        setReleaseNotesModalOpen: mocks.setReleaseNotesModalOpen,
        setLinkedProjectsModalOpen: vi.fn(),
        gitDiffSelectedFiles: new Set<string>(),
        clearGitDiffSelectedFiles: vi.fn(),
      }),
    }
  ),
}))

vi.mock('@/store/projects-store', () => ({
  useProjectsStore: Object.assign(
    (selector?: (state: ProjectsState) => unknown) => {
      const state: ProjectsState = {
        selectedWorktreeId: mocks.selectedWorktreeId,
        selectedProjectId: 'project-1',
      }
      return selector ? selector(state) : state
    },
    { getState: () => ({ selectWorktree: mocks.selectWorktree }) }
  ),
}))

vi.mock('@/store/chat-store', () => ({
  DEFAULT_MODEL: 'claude-opus-4-8[1m]',
  useChatStore: Object.assign(
    (selector?: (state: ChatState) => unknown) => {
      const state: ChatState = {
        activeWorktreeId: null,
        activeWorktreePath: mocks.activeWorktreePath,
        activeSessionIds: mocks.activeSessionIds,
        selectedBackends: mocks.selectedBackends,
        selectedModels: mocks.selectedModels,
      }
      return selector ? selector(state) : state
    },
    {
      getState: () => ({
        activeWorktreePath: mocks.activeWorktreePath,
        activeSessionIds: mocks.activeSessionIds,
        selectedBackends: mocks.selectedBackends,
        selectedModels: mocks.selectedModels,
        worktreePaths: mocks.worktreePaths as Record<string, string>,
        setWorktreeLoading: vi.fn(),
        clearWorktreeLoading: vi.fn(),
        setActiveWorktree: mocks.setActiveWorktree,
        setPendingMagicCommand: mocks.setPendingMagicCommand,
        registerWorktreePath: mocks.registerWorktreePath,
        getWorktreePath: (worktreeId: string) =>
          mocks.worktreePaths[worktreeId],
        setActiveSession: mocks.setActiveSession,
        setSelectedBackend: mocks.setSelectedBackend,
        setSelectedModel: mocks.setSelectedModel,
        setSelectedProvider: mocks.setSelectedProvider,
        setExecutionMode: mocks.setExecutionMode,
        setExecutingMode: mocks.setExecutingMode,
        setLastSentMessage: mocks.setLastSentMessage,
        setError: mocks.setError,
        clearInputDraft: mocks.clearInputDraft,
        setEnabledMcpServers: mocks.setEnabledMcpServers,
        copySessionSettings: vi.fn(),
        sendingSessionIds: {},
        waitingForInputSessionIds: {},
      }),
    }
  ),
}))

vi.mock('@/services/projects', () => ({
  useWorktree: () => ({ data: mocks.worktree }),
  useProjects: () => ({
    data: [
      {
        id: 'project-1',
        name: 'Project',
        path: '/repo',
        default_branch: 'main',
      },
    ],
  }),
  saveWorktreePr: vi.fn(),
  linkWorktreePr: (
    worktreeId: string,
    worktreePath: string,
    prNumber: number
  ) =>
    mocks.invokeMock('link_worktree_pr', {
      worktreeId,
      worktreePath,
      prNumber,
    }),
  clearWorktreePr: (worktreeId: string) =>
    mocks.invokeMock('clear_worktree_pr', { worktreeId }),
  projectsQueryKeys: {
    worktrees: (projectId: string) => ['projects', projectId, 'worktrees'],
    all: ['projects'],
  },
}))

vi.mock('@/services/github', () => ({
  useLoadedIssueContexts: () => ({
    data: mocks.hasIssueContexts ? [{ number: 123 }] : [],
  }),
  useLoadedPRContexts: () => ({ data: [] }),
  useLoadedAdvisoryContexts: () => ({ data: [] }),
}))

vi.mock('@/services/preferences', () => ({
  usePreferences: (serverId?: string) => {
    mocks.preferencesServerId(serverId)
    return {
      data: {
        default_backend: 'claude',
        selected_model: 'claude-opus-4-8[1m]',
        selected_codex_model: 'gpt-5.5',
        selected_muse_model: 'muse/muse-spark-1.2',
        magic_prompt_models: {},
        magic_prompt_efforts: {},
        magic_prompt_modes: {},
        magic_prompts: {
          resolve_conflicts: 'Resolve and finish.',
        },
        magic_prompt_backends: {
          resolve_conflicts_backend: mocks.resolveConflictsBackend,
        },
      },
    }
  },
}))

vi.mock('@/services/chat', async importOriginal => ({
  ...(await importOriginal()),
  useSession: () => ({ data: mocks.investigationSession }),
  useCloseSession: () => ({ mutate: mocks.closeSession }),
  useRestoreSession: () => ({ mutate: vi.fn() }),
}))

vi.mock('@/services/opencode-cli', () => ({
  useAvailableOpencodeModels: () => ({ data: [] }),
}))

vi.mock('@/hooks/useInstalledBackends', () => ({
  useInstalledBackends: (options?: { serverId?: string }) => {
    mocks.installedBackendsOptions(options)
    return { installedBackends: mocks.installedBackends }
  },
}))

vi.mock('@/hooks/useRemotePicker', () => ({
  useRemotePicker: () =>
    vi.fn((action: (remote: string) => void) => action('origin')),
}))

vi.mock('@/services/git-status', () => ({
  pullAndPushToastOptions: vi.fn(),
  triggerImmediateGitPoll: mocks.triggerImmediateGitPoll,
  fetchWorktreesStatus: mocks.fetchWorktreesStatus,
  gitPush: mocks.gitPush,
  performGitPull: vi.fn(),
  performGitSync: vi.fn(),
}))

vi.mock('@/services/commit-jobs', () => ({
  startCommitJob: mocks.startCommitJob,
}))

vi.mock('@/lib/transport', () => ({ invoke: mocks.invokeMock }))
vi.mock('@/services/magic', async importOriginal => ({
  ...(await importOriginal()),
  useEffectiveMagic: () => ({
    data: { custom_magic_commands: mocks.customCommands },
  }),
}))
vi.mock('@/lib/custom-magic-command', () => ({
  runCustomMagicCommand: mocks.runCustomMagicCommand,
}))
vi.mock('@/lib/environment', async importOriginal => ({
  ...(await importOriginal()),
  isNativeApp: () => mocks.isNativeApp,
}))
vi.mock('@/lib/platform', () => ({
  openExternal: mocks.openExternal,
  isMacOS: false,
  isWindows: false,
  isLinux: true,
  getServerPlatform: vi.fn(() => 'linux'),
  isServerWindows: vi.fn(() => false),
}))
vi.mock('@tanstack/react-query', async importOriginal => ({
  ...(await importOriginal()),
  useQueryClient: () => ({
    invalidateQueries: mocks.invalidateQueries,
    setQueryData: vi.fn(),
  }),
}))
vi.mock('sonner', () => ({
  toast: {
    success: mocks.toastSuccess,
    error: mocks.toastError,
    loading: mocks.toastLoading,
    info: vi.fn(),
    warning: vi.fn(),
  },
}))

vi.mock('@/services/git-provider', () => ({
  useProjectGitProvider: () => ({ data: mocks.gitProvider }),
}))

vi.mock('@/services/coderabbit-cli', () => ({
  useCodeRabbitCliStatus: () => ({
    data: { installed: true, path: '/bin/coderabbit' },
    isLoading: false,
  }),
}))

vi.mock('@/components/chat/toolbar/DesktopBackendModelPicker', () => ({
  DesktopBackendModelPicker: ({
    onModelChange,
    onBackendModelChange,
  }: {
    onModelChange: (model: string) => void
    onBackendModelChange: (backend: string, model: string) => void
  }) => (
    <>
      <button onClick={() => onModelChange('claude-opus-4-8[1m]-fast')}>
        Select Claude Fast
      </button>
      <button onClick={() => onBackendModelChange('codex', 'gpt-5.5-fast')}>
        Select Codex Fast
      </button>
    </>
  ),
}))

describe('MagicModal manual PR link', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    Object.defineProperty(window, 'innerWidth', {
      configurable: true,
      value: 1024,
    })
    mocks.worktree.pr_number = null
    mocks.worktree.pr_url = null
    mocks.activeWorktreePath = null
    mocks.hasIssueContexts = false
    mocks.activeSessionIds = {}
    mocks.selectedBackends = {}
    mocks.selectedModels = {}
    mocks.investigationSession = null
    mocks.selectedWorktreeId = 'wt-1'
    mocks.installedBackends = ['claude', 'codex']
    mocks.resolveConflictsBackend = 'codex'
    mocks.customCommands = []
    mocks.isNativeApp = false
    mocks.gitProvider = { provider: 'github', host: 'github.com' }
    mocks.invokeMock.mockImplementation((command: string) => {
      if (command === 'detect_and_link_pr') return Promise.resolve(null)
      if (command === 'link_worktree_pr') {
        return Promise.resolve({
          pr_number: 123,
          pr_url: 'https://github.com/o/r/pull/123',
          title: 'Fix bug',
        })
      }
      return Promise.resolve(null)
    })
  })

  it.each([
    ['Claude', 'claude', 'claude-opus-4-8[1m]-fast'],
    ['Codex', 'codex', 'gpt-5.5-fast'],
  ])(
    'preserves the %s Fast model in investigation overrides',
    async (label, backend, model) => {
      const user = userEvent.setup()
      mocks.activeWorktreePath = '/repo/worktree'
      mocks.hasIssueContexts = true
      const events: unknown[] = []
      const onCommand = (event: Event) =>
        events.push((event as CustomEvent).detail)
      window.addEventListener('magic-command', onCommand)
      try {
        render(<MagicModal />)
        act(() => {
          window.dispatchEvent(
            new CustomEvent('magic-option', { detail: 'investigate-issue' })
          )
        })
        const dialog = await screen.findByRole('dialog', {
          name: 'Investigate Issue',
        })
        const modelButton = within(dialog).getByRole('button', {
          name: `Select ${label} Fast`,
        })
        modelButton.focus()
        await user.keyboard('{Enter}')
        expect(events).toEqual([])
        await user.click(
          within(dialog).getByRole('button', { name: 'Investigate' })
        )
        expect(events).toEqual([
          {
            command: 'investigate',
            type: 'issue',
            separate: false,
            override: { backend, model },
          },
        ])
      } finally {
        window.removeEventListener('magic-command', onCommand)
      }
    }
  )

  it.each(['toolbar', 'persisted', 'no-session', 'magic-settings'])(
    'uses the correct investigation defaults for %s',
    async source => {
      const user = userEvent.setup()
      mocks.activeWorktreePath = '/repo/worktree'
      mocks.hasIssueContexts = true
      if (source !== 'no-session') {
        mocks.activeSessionIds = { 'wt-1': 'session-1' }
        mocks.investigationSession = {
          backend: 'codex',
          selected_model: 'gpt-5.5-fast',
        }
      }
      if (source === 'toolbar') {
        mocks.selectedBackends = { 'session-1': 'claude' }
        mocks.selectedModels = { 'session-1': 'claude-opus-4-8[1m]-fast' }
      }
      const events: unknown[] = []
      const onCommand = (event: Event) =>
        events.push((event as CustomEvent).detail)
      window.addEventListener('magic-command', onCommand)
      try {
        render(<MagicModal />)
        act(() => {
          window.dispatchEvent(
            new CustomEvent('magic-option', { detail: 'investigate-issue' })
          )
        })
        const dialog = await screen.findByRole('dialog', {
          name: 'Investigate Issue',
        })
        if (source !== 'magic-settings') {
          await user.click(
            within(dialog).getByRole('radio', { name: /Choose backend/ })
          )
        }
        await user.click(
          within(dialog).getByRole('button', { name: 'Investigate' })
        )
        expect(events).toEqual([
          {
            command: 'investigate',
            type: 'issue',
            separate: false,
            ...(source === 'magic-settings'
              ? {}
              : {
                  override:
                    source === 'persisted'
                      ? { backend: 'codex', model: 'gpt-5.5-fast' }
                      : {
                          backend: 'claude',
                          model:
                            source === 'toolbar'
                              ? 'claude-opus-4-8[1m]-fast'
                              : 'claude-opus-4-8[1m]',
                        },
                }),
          },
        ])
      } finally {
        window.removeEventListener('magic-command', onCommand)
      }
    }
  )

  it('checks installed backends on the selected worktree server', () => {
    mocks.selectedWorktreeId = 'remote-1:wt-1'

    render(<MagicModal />)

    expect(mocks.installedBackendsOptions).toHaveBeenCalledWith({
      serverId: 'remote-1',
    })
    expect(mocks.preferencesServerId).toHaveBeenCalledWith('remote-1')
  })

  it('renders touch-friendly grouped actions for the mobile menu', () => {
    Object.defineProperty(window, 'innerWidth', {
      configurable: true,
      value: 390,
    })
    render(<MagicModal />)

    const mobileMenu = screen.getByTestId('magic-mobile-menu')
    expect(within(mobileMenu).getByText('Context')).toBeInTheDocument()
    expect(within(mobileMenu).getByText('Pull Request')).toBeInTheDocument()
    expect(
      within(mobileMenu).getByRole('button', { name: 'Reference Session' })
    ).toHaveClass('min-h-12')
    expect(mobileMenu.querySelector('kbd')).not.toBeInTheDocument()
  })

  it('offers release notes and CodeRabbit PR review for a GitHub project', async () => {
    const user = userEvent.setup()
    mocks.worktree.pr_number = 42
    mocks.worktree.pr_url = 'https://github.com/o/r/pull/42'
    render(<MagicModal />)

    expect(
      screen.getByRole('button', { name: 'Generate Release Notes G' })
    ).toBeInTheDocument()
    await user.keyboard('g')
    expect(mocks.setReleaseNotesModalOpen).toHaveBeenCalledWith(true)

    await user.click(screen.getByRole('button', { name: 'Review R' }))
    const dialog = await screen.findByRole('dialog', { name: 'Review with' })
    expect(
      within(dialog).getByRole('button', { name: 'PR' })
    ).toBeInTheDocument()
  })

  it('hides release notes for a GitLab project and ignores its shortcut', async () => {
    const user = userEvent.setup()
    mocks.gitProvider = { provider: 'gitlab', host: 'gitlab.com' }
    render(<MagicModal />)

    expect(
      screen.queryByRole('button', { name: /generate release notes/i })
    ).not.toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: 'Pre-release Review X' })
    ).toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: 'Generate PR Description E' })
    ).toBeInTheDocument()

    await user.keyboard('g')
    expect(mocks.setReleaseNotesModalOpen).not.toHaveBeenCalled()
  })

  it('hides release notes in the GitLab mobile menu without a section gap', () => {
    Object.defineProperty(window, 'innerWidth', {
      configurable: true,
      value: 390,
    })
    mocks.gitProvider = { provider: 'gitlab', host: 'gitlab.com' }
    render(<MagicModal />)

    const mobileMenu = screen.getByTestId('magic-mobile-menu')
    expect(
      within(mobileMenu).queryByText('Generate Release Notes')
    ).not.toBeInTheDocument()
    expect(within(mobileMenu).getByText('Release')).toBeInTheDocument()
    expect(
      within(mobileMenu).getByRole('button', { name: 'Pre-release Review' })
    ).toBeInTheDocument()
    expect(
      within(mobileMenu).getByRole('button', {
        name: 'Generate PR Description',
      })
    ).toBeInTheDocument()
  })

  it('offers only AI and local CodeRabbit CLI review for a GitLab project', async () => {
    const user = userEvent.setup()
    mocks.gitProvider = { provider: 'gitlab', host: 'gitlab.com' }
    render(<MagicModal />)

    await user.click(screen.getByRole('button', { name: 'Review R' }))
    const dialog = await screen.findByRole('dialog', { name: 'Review with' })
    expect(
      within(dialog).getByRole('button', { name: /Jean review/ })
    ).toBeInTheDocument()
    expect(
      within(dialog).getByRole('button', { name: 'CLI' })
    ).toBeInTheDocument()
    expect(
      within(dialog).queryByRole('button', { name: 'PR' })
    ).not.toBeInTheDocument()

    await user.keyboard('3')
    expect(mocks.invokeMock).not.toHaveBeenCalledWith(
      'trigger_coderabbit_pr_review',
      expect.anything()
    )
    expect(
      screen.getByRole('dialog', { name: 'Review with' })
    ).toBeInTheDocument()
  })

  it('uses the issue icon for the Issue investigation action', () => {
    render(<MagicModal />)

    const issueAction = within(
      screen.getByTestId('magic-column-right')
    ).getByRole('button', { name: 'Issue I' })
    expect(issueAction.querySelector('svg circle')).toBeInTheDocument()
    expect(issueAction.querySelector('svg path')).not.toBeInTheDocument()
  })

  it('opens a Link PR dialog and shows checking state while searching current branch', async () => {
    const user = userEvent.setup()
    let resolveDetection:
      | ((value: { pr_number: number; pr_url: string; title: string }) => void)
      | undefined
    const detectionPromise = new Promise<{
      pr_number: number
      pr_url: string
      title: string
    }>(resolve => {
      resolveDetection = resolve
    })
    mocks.invokeMock.mockImplementation((command: string) => {
      if (command === 'detect_and_link_pr') {
        return detectionPromise
      }
      return Promise.resolve(null)
    })

    render(<MagicModal />)

    await user.click(screen.getByRole('button', { name: /link pr/i }))

    await waitFor(() => {
      expect(mocks.invokeMock).toHaveBeenCalledWith('detect_and_link_pr', {
        worktreeId: 'wt-1',
        worktreePath: '/repo/worktree',
      })
    })
    expect(
      screen.getByText(/Checking current branch for an open PR/i)
    ).toBeInTheDocument()
    expect(screen.getByLabelText(/pr number/i)).toBeDisabled()
    expect(screen.getByRole('button', { name: /^checking/i })).toBeDisabled()

    if (!resolveDetection) throw new Error('Detection resolver not set')
    resolveDetection({
      pr_number: 456,
      pr_url: 'https://github.com/o/r/pull/456',
      title: 'Existing branch PR',
    })

    expect(await screen.findByDisplayValue('456')).toBeInTheDocument()
    expect(
      screen.getByText(/Found PR #456: Existing branch PR/i)
    ).toBeInTheDocument()
    expect(mocks.invalidateQueries).toHaveBeenCalledWith({
      queryKey: ['projects', 'project-1', 'worktrees'],
    })
  })

  it('opens Link PR from the mobile Magic option event', async () => {
    render(<MagicModal />)

    act(() => {
      window.dispatchEvent(
        new CustomEvent('magic-option', { detail: 'link-pr' })
      )
    })

    expect(
      await screen.findByRole('dialog', { name: /link pull request/i })
    ).toBeInTheDocument()
  })

  it('creates a PR, merges it, and deletes the worktree with Shift-click on Create', async () => {
    mocks.invokeMock.mockImplementation((command: string) => {
      if (command === 'create_pr_with_ai_content') {
        return Promise.resolve({
          pr_number: 7,
          pr_url: 'https://github.com/o/r/pull/7',
          title: 'Add feature',
          existing: false,
        })
      }
      if (command === 'merge_github_pr') {
        return Promise.resolve({ merged: true, message: 'Merged: Add feature' })
      }
      return Promise.resolve(null)
    })
    render(<MagicModal />)

    const create = screen.getByRole('button', { name: 'Create O' })
    expect(
      screen.queryByRole('button', { name: 'Create options' })
    ).not.toBeInTheDocument()
    fireEvent.keyDown(window, { key: 'Shift', shiftKey: true })
    expect(create).toHaveTextContent('(merge & remove worktree)')
    fireEvent.click(create, { shiftKey: true })

    await waitFor(() => {
      expect(mocks.invokeMock).toHaveBeenCalledWith('delete_worktree', {
        worktreeId: 'wt-1',
      })
    })
    const commands = mocks.invokeMock.mock.calls.map(call => call[0])
    expect(commands.indexOf('create_pr_with_ai_content')).toBeLessThan(
      commands.indexOf('merge_github_pr')
    )
    expect(commands.indexOf('merge_github_pr')).toBeLessThan(
      commands.indexOf('delete_worktree')
    )
    // One toast for the whole flow: one loading state, one final result.
    expect(mocks.toastLoading).toHaveBeenCalledTimes(1)
    expect(mocks.toastSuccess).toHaveBeenCalledTimes(1)
    expect(mocks.toastSuccess).toHaveBeenCalledWith(
      'PR merged and "feature" deleted',
      { id: 'toast-1' }
    )
  })

  it('does not merge or delete the worktree when PR creation fails', async () => {
    mocks.invokeMock.mockImplementation((command: string) =>
      command === 'create_pr_with_ai_content'
        ? Promise.reject(new Error('push failed'))
        : Promise.resolve(null)
    )
    render(<MagicModal />)

    act(() => {
      window.dispatchEvent(
        new CustomEvent('magic-option', {
          detail: { option: 'open-pr', mergeAndRemove: true },
        })
      )
    })

    await waitFor(() => {
      expect(mocks.toastError).toHaveBeenCalledWith(
        'Failed to create PR: Error: push failed',
        expect.any(Object)
      )
    })
    const commands = mocks.invokeMock.mock.calls.map(call => call[0])
    expect(commands).not.toContain('merge_github_pr')
    expect(commands).not.toContain('delete_worktree')
  })

  it('opens a Link PR dialog and links the selected PR number', async () => {
    const user = userEvent.setup()
    render(<MagicModal />)

    await user.click(screen.getByRole('button', { name: /link pr/i }))
    await user.type(screen.getByLabelText(/pr number/i), '123')
    await user.click(screen.getByRole('button', { name: /^link pr$/i }))

    await waitFor(() => {
      expect(mocks.invokeMock).toHaveBeenCalledWith('link_worktree_pr', {
        worktreeId: 'wt-1',
        worktreePath: '/repo/worktree',
        prNumber: 123,
      })
    })
    expect(mocks.invalidateQueries).toHaveBeenCalledWith({
      queryKey: ['projects', 'project-1', 'worktrees'],
    })
    expect(mocks.toastSuccess).toHaveBeenCalledWith(
      'Linked PR #123: Fix bug',
      expect.any(Object)
    )
  })

  it('shows an unlink action for a linked PR and clears the link', async () => {
    const user = userEvent.setup()
    mocks.worktree.pr_number = 9822
    mocks.worktree.pr_url = 'https://github.com/o/r/pull/9822'

    render(<MagicModal />)

    await user.click(screen.getByRole('button', { name: /link pr/i }))
    await user.click(screen.getByRole('button', { name: /unlink pr/i }))

    await waitFor(() => {
      expect(mocks.invokeMock).toHaveBeenCalledWith('clear_worktree_pr', {
        worktreeId: 'wt-1',
      })
    })
    expect(mocks.invalidateQueries).toHaveBeenCalledWith({
      queryKey: ['projects', 'project-1', 'worktrees'],
    })
    expect(mocks.toastSuccess).toHaveBeenCalledWith('Unlinked PR #9822')
  })

  it('sends resolve conflicts immediately in yolo from the direct canvas dialog', async () => {
    const user = userEvent.setup()
    mocks.invokeMock.mockImplementation((command: string) => {
      if (command === 'get_merge_conflicts') {
        return Promise.resolve({
          has_conflicts: true,
          conflicts: ['src/file.ts'],
          conflict_diff: '<<<<<<< HEAD\nours\n=======\ntheirs\n>>>>>>> branch',
        })
      }
      if (command === 'create_session') {
        return Promise.resolve({
          id: 'conflict-session',
          name: 'Resolve conflicts',
          order: 1,
          created_at: 1,
          updated_at: 1,
          messages: [],
          backend: 'claude',
        })
      }
      if (command === 'send_chat_message') {
        return Promise.resolve({ id: 'message-1' })
      }
      return Promise.resolve(undefined)
    })

    render(<MagicModal />)

    await user.click(screen.getByRole('button', { name: /resolve conflicts/i }))
    await user.click(
      screen.getByRole('button', { name: /^resolve conflicts$/i })
    )

    await waitFor(() => {
      expect(mocks.invokeMock).toHaveBeenCalledWith(
        'send_chat_message',
        expect.objectContaining({
          sessionId: 'conflict-session',
          worktreeId: 'wt-1',
          worktreePath: '/repo/worktree',
          model: 'gpt-5.5',
          executionMode: 'yolo',
          backend: 'codex',
        })
      )
    })
    const sendCall = mocks.invokeMock.mock.calls.find(
      call => call[0] === 'send_chat_message'
    )
    expect(sendCall?.[1].message).toContain(
      'I have merge conflicts that need to be resolved.'
    )
    expect(sendCall?.[1].message).toContain('Resolve and finish.')
    expect(mocks.setExecutionMode).toHaveBeenCalledWith(
      'conflict-session',
      'yolo'
    )
  })

  it.each([
    ['settings', /Use Magic Prompt settings/],
    ['custom', /Choose backend/],
  ])(
    'resolves conflicts with the Muse model when Muse is the magic prompt backend (%s)',
    async (_mode, radioName) => {
      const user = userEvent.setup()
      mocks.installedBackends = ['claude', 'muse']
      mocks.resolveConflictsBackend = 'muse'
      mocks.invokeMock.mockImplementation((command: string) => {
        if (command === 'get_merge_conflicts') {
          return Promise.resolve({
            has_conflicts: true,
            conflicts: ['src/file.ts'],
            conflict_diff: '<<<<<<< HEAD\nours\n=======\ntheirs\n>>>>>>> b',
          })
        }
        if (command === 'create_session') {
          return Promise.resolve({
            id: 'conflict-session',
            name: 'Resolve conflicts',
            order: 1,
            created_at: 1,
            updated_at: 1,
            messages: [],
            backend: 'muse',
          })
        }
        return Promise.resolve(undefined)
      })

      render(<MagicModal />)
      await user.click(
        screen.getByRole('button', { name: /resolve conflicts/i })
      )
      await user.click(screen.getByRole('radio', { name: radioName }))
      await user.click(
        screen.getByRole('button', { name: /^resolve conflicts$/i })
      )

      await waitFor(() => {
        expect(mocks.invokeMock).toHaveBeenCalledWith(
          'send_chat_message',
          expect.objectContaining({
            sessionId: 'conflict-session',
            model: 'muse/muse-spark-1.2',
            backend: 'muse',
          })
        )
      })
    }
  )

  it('sends resolve conflicts immediately in yolo from the keyboard shortcut', async () => {
    const user = userEvent.setup()
    mocks.invokeMock.mockImplementation((command: string) => {
      if (command === 'get_merge_conflicts') {
        return Promise.resolve({
          has_conflicts: true,
          conflicts: ['src/file.ts'],
          conflict_diff: '<<<<<<< HEAD\nours\n=======\ntheirs\n>>>>>>> branch',
        })
      }
      if (command === 'create_session') {
        return Promise.resolve({
          id: 'keyboard-conflict-session',
          name: 'Resolve conflicts',
          order: 1,
          created_at: 1,
          updated_at: 1,
          messages: [],
          backend: 'claude',
        })
      }
      if (command === 'send_chat_message') {
        return Promise.resolve({ id: 'message-1' })
      }
      return Promise.resolve(undefined)
    })

    render(<MagicModal />)

    await user.keyboard('f')
    await user.keyboard('{Enter}')

    await waitFor(() => {
      expect(mocks.invokeMock).toHaveBeenCalledWith(
        'send_chat_message',
        expect.objectContaining({
          sessionId: 'keyboard-conflict-session',
          executionMode: 'yolo',
          backend: 'codex',
        })
      )
    })
  })

  it('uses the PR conflict flow from magic when local conflicts are not present yet', async () => {
    const user = userEvent.setup()
    mocks.worktree.pr_number = 31
    mocks.worktree.pr_url = 'https://github.com/o/r/pull/31'
    mocks.invokeMock.mockImplementation((command: string) => {
      if (command === 'get_merge_conflicts') {
        return Promise.resolve({
          has_conflicts: false,
          conflicts: [],
          conflict_diff: '',
        })
      }
      if (command === 'fetch_and_merge_base') {
        return Promise.resolve({
          has_conflicts: true,
          conflicts: ['src/pr-file.ts'],
          conflict_diff: '<<<<<<< HEAD\nours\n=======\ntheirs\n>>>>>>> main',
        })
      }
      if (command === 'create_session') {
        return Promise.resolve({
          id: 'pr-conflict-session',
          name: 'PR: resolve conflicts',
          order: 1,
          created_at: 1,
          updated_at: 1,
          messages: [],
          backend: 'claude',
        })
      }
      if (command === 'send_chat_message') {
        return Promise.resolve({ id: 'message-1' })
      }
      return Promise.resolve(undefined)
    })

    render(<MagicModal />)

    await user.click(screen.getByRole('button', { name: /resolve conflicts/i }))
    await user.click(
      screen.getByRole('button', { name: /^resolve conflicts$/i })
    )

    await waitFor(() => {
      expect(mocks.invokeMock).toHaveBeenCalledWith('fetch_and_merge_base', {
        worktreeId: 'wt-1',
      })
      expect(mocks.invokeMock).toHaveBeenCalledWith(
        'send_chat_message',
        expect.objectContaining({
          sessionId: 'pr-conflict-session',
          executionMode: 'yolo',
          backend: 'codex',
        })
      )
    })
    const sendCall = mocks.invokeMock.mock.calls.find(
      call => call[0] === 'send_chat_message'
    )
    expect(sendCall?.[1].message).toContain(
      'I merged `origin/main` into this branch to resolve PR conflicts'
    )
  })

  it('asks for confirmation before reverting the last commit from the magic option', async () => {
    const user = userEvent.setup()
    mocks.invokeMock.mockImplementation((command: string) => {
      if (command === 'revert_last_local_commit') {
        return Promise.resolve({
          commit_hash: 'abc123',
          commit_message: 'Test commit',
        })
      }
      return Promise.resolve(null)
    })

    render(<MagicModal />)

    await user.click(screen.getByRole('button', { name: /revert commit/i }))

    expect(
      screen.getByRole('alertdialog', { name: /revert last commit/i })
    ).toBeInTheDocument()
    expect(
      screen.getByText(/This will undo the latest local commit/i)
    ).toBeInTheDocument()
    expect(mocks.invokeMock).not.toHaveBeenCalledWith(
      'revert_last_local_commit',
      expect.anything()
    )

    await user.click(screen.getByRole('button', { name: /cancel/i }))

    expect(
      screen.queryByRole('alertdialog', { name: /revert last commit/i })
    ).not.toBeInTheDocument()
    expect(mocks.invokeMock).not.toHaveBeenCalledWith(
      'revert_last_local_commit',
      expect.anything()
    )
  })

  it('does not show the removed release post action', () => {
    render(<MagicModal />)

    expect(screen.queryByRole('button', { name: /release post/i })).toBeNull()
  })

  it('runs a custom command from the Custom section on canvas', async () => {
    const user = userEvent.setup()
    mocks.customCommands = [
      {
        id: 'lint',
        name: 'Lint Fix',
        prompt: 'Fix lint on {branch}',
        target: 'current_session',
        source: 'jean_json',
      },
    ]
    render(<MagicModal />)

    const section = screen.getByTestId('magic-column-right')
    expect(within(section).getByText('Custom')).toBeInTheDocument()
    const action = screen.getByRole('button', { name: 'Lint Fix' })
    expect(action).toBeEnabled()
    expect(action).toHaveAttribute('title', 'From jean.json')
    await user.click(action)

    expect(mocks.runCustomMagicCommand).toHaveBeenCalledWith(
      expect.objectContaining({
        command: expect.objectContaining({ id: 'lint' }),
        worktree: expect.objectContaining({
          id: 'wt-1',
          path: '/repo/worktree',
        }),
      })
    )
  })

  it.each([
    [true, 1],
    [false, 0],
  ])(
    'digit keys run custom commands only in the native app (native=%s)',
    async (native, calls) => {
      const user = userEvent.setup()
      mocks.isNativeApp = native
      mocks.customCommands = [
        {
          id: 'docs',
          name: 'Docs',
          prompt: 'Write docs',
          target: 'new_session',
          source: 'global',
        },
      ]
      render(<MagicModal />)

      expect(
        screen.getByRole('button', { name: native ? 'Docs 1' : 'Docs' })
      ).toBeInTheDocument()
      await user.keyboard('1')

      expect(mocks.runCustomMagicCommand).toHaveBeenCalledTimes(calls)
    }
  )

  it('shows the fork session magic command', () => {
    render(<MagicModal />)

    expect(
      screen.getByRole('button', { name: /fork session/i })
    ).toBeInTheDocument()
  })

  it('shows one reference session command instead of load context', () => {
    render(<MagicModal />)

    expect(
      screen.getByRole('button', { name: /reference session/i })
    ).toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: /load context/i })
    ).not.toBeInTheDocument()
  })

  it('shows the check issues magic command', () => {
    render(<MagicModal />)

    expect(
      screen.getByRole('button', { name: /check issues/i })
    ).toBeInTheDocument()
  })

  it('only sends the comment and close issue action when issue context is loaded', async () => {
    const user = userEvent.setup()
    mocks.activeWorktreePath = '/repo/worktree'
    const dispatchSpy = vi.spyOn(window, 'dispatchEvent')
    const { rerender } = render(<MagicModal />)
    const action = screen.getByRole('button', {
      name: /comment & close issue/i,
    })
    expect(action).toBeDisabled()

    mocks.hasIssueContexts = true
    rerender(<MagicModal />)
    await user.click(
      screen.getByRole('button', { name: /comment & close issue/i })
    )

    expect(dispatchSpy).toHaveBeenCalledWith(
      expect.objectContaining({
        type: 'magic-command',
        detail: { command: 'comment-and-close-issue' },
      })
    )
    dispatchSpy.mockRestore()
  })

  it('dispatches the commit in session command to the current chat', async () => {
    const user = userEvent.setup()
    mocks.activeWorktreePath = '/repo/worktree'
    const dispatchSpy = vi.spyOn(window, 'dispatchEvent')
    render(<MagicModal />)

    await user.click(
      screen.getByRole('button', { name: /commit this session/i })
    )

    expect(dispatchSpy).toHaveBeenCalledWith(
      expect.objectContaining({
        type: 'magic-command',
        detail: { command: 'commit-in-session' },
      })
    )
    dispatchSpy.mockRestore()
  })

  it('does not show the removed smoke test magic command', () => {
    render(<MagicModal />)

    expect(
      screen.queryByRole('button', { name: /smoke test/i })
    ).not.toBeInTheDocument()
  })

  it('starts commit and push actions directly with loading notifications when chat is active', async () => {
    const user = userEvent.setup()
    mocks.activeWorktreePath = '/repo/worktree'
    mocks.startCommitJob.mockResolvedValue({})
    mocks.gitPush.mockResolvedValue({ fellBack: false })

    const { rerender } = render(<MagicModal />)

    await user.click(screen.getByRole('button', { name: /^commit c$/i }))

    expect(mocks.toastLoading).toHaveBeenCalledWith(
      'Creating commit on feature-branch...',
      expect.any(Object)
    )
    expect(mocks.startCommitJob).toHaveBeenCalledWith(
      expect.objectContaining({
        worktreePath: '/repo/worktree',
        push: false,
      }),
      expect.any(Function)
    )

    rerender(<MagicModal />)
    await user.click(screen.getByRole('button', { name: /^push u$/i }))

    expect(mocks.toastLoading).toHaveBeenCalledWith(
      'Pushing feature-branch...',
      expect.any(Object)
    )
    expect(mocks.gitPush).toHaveBeenCalledWith(
      '/repo/worktree',
      null,
      'origin',
      'wt-1'
    )

    rerender(<MagicModal />)
    await user.click(screen.getByRole('button', { name: /^commit & push p$/i }))

    expect(mocks.toastLoading).toHaveBeenCalledWith(
      'Committing and pushing on feature-branch...',
      expect.any(Object)
    )
    expect(mocks.startCommitJob).toHaveBeenLastCalledWith(
      expect.objectContaining({
        worktreePath: '/repo/worktree',
        push: true,
        remote: 'origin',
      }),
      expect.any(Function)
    )
  })

  it('reverts the last commit only after confirmation', async () => {
    const user = userEvent.setup()
    mocks.invokeMock.mockImplementation((command: string) => {
      if (command === 'revert_last_local_commit') {
        return Promise.resolve({
          commit_hash: 'abc123',
          commit_message: 'Test commit',
        })
      }
      return Promise.resolve(null)
    })

    render(<MagicModal />)

    await user.keyboard('z')
    await user.click(
      screen.getByRole('button', { name: /^revert last commit$/i })
    )

    await waitFor(() => {
      expect(mocks.invokeMock).toHaveBeenCalledWith(
        'revert_last_local_commit',
        { worktreeId: 'wt-1', worktreePath: '/repo/worktree' }
      )
    })
    expect(
      mocks.invokeMock.mock.calls.filter(
        call => call[0] === 'revert_last_local_commit'
      )
    ).toHaveLength(1)
    expect(mocks.triggerImmediateGitPoll).toHaveBeenCalled()
    expect(mocks.fetchWorktreesStatus).toHaveBeenCalledWith('project-1')
    expect(mocks.toastSuccess).toHaveBeenCalledWith('Reverted: Test commit', {
      id: 'toast-1',
    })
  })
})

describe('MagicModal commit and close session', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    Object.defineProperty(window, 'innerWidth', {
      configurable: true,
      value: 1024,
    })
    mocks.gitProvider = { provider: 'github', host: 'github.com' }
    mocks.activeWorktreePath = '/repo/worktree'
    mocks.activeSessionIds = { 'wt-1': 's-1' }
    mocks.selectedWorktreeId = 'wt-1'
    mocks.worktree.pr_number = null
    queryClient.setQueryData(chatQueryKeys.sessions('wt-1'), {
      worktree_id: 'wt-1',
      sessions: [{ id: 's-1' }],
      active_session_id: 's-1',
      version: 1,
    })
    mocks.startCommitJob.mockImplementation(
      async (
        _params: unknown,
        onDone: (job: { status: string; response: unknown }) => void
      ) =>
        onDone({
          status: 'completed',
          response: { commit_hash: 'abc123', message: 'feat: add thing' },
        })
    )
  })

  afterEach(() => {
    mocks.activeWorktreePath = null
    mocks.activeSessionIds = {}
    queryClient.clear()
  })

  it('Shift+C commits, then closes the session on screen', async () => {
    const user = userEvent.setup()
    render(<MagicModal />)

    await user.keyboard('{Shift>}C{/Shift}')

    await waitFor(() =>
      expect(mocks.closeSession).toHaveBeenCalledWith(
        {
          worktreeId: 'wt-1',
          worktreePath: '/repo/worktree',
          sessionId: 's-1',
        },
        expect.anything()
      )
    )
  })

  it('marks close-after options with (and close) only while Shift is held', async () => {
    render(<MagicModal />)
    const commit = () => screen.getByRole('button', { name: 'Commit C' })

    expect(commit()).not.toHaveTextContent('(and close)')

    fireEvent.keyDown(window, { key: 'Shift', shiftKey: true })
    expect(commit()).toHaveTextContent('(and close)')
    expect(
      screen.getByRole('button', { name: 'Pull D' })
    ).not.toHaveTextContent('(and close)')

    fireEvent.keyUp(window, { key: 'Shift', shiftKey: false })
    expect(commit()).not.toHaveTextContent('(and close)')
  })

  it('plain C commits and only offers Close session on the toast', async () => {
    const user = userEvent.setup()
    render(<MagicModal />)

    await user.keyboard('c')

    await waitFor(() => expect(mocks.startCommitJob).toHaveBeenCalled())
    expect(mocks.closeSession).not.toHaveBeenCalled()
    const successOptions = mocks.toastSuccess.mock.calls.at(-1)?.[1] as {
      action?: { onClick: () => void }
    }
    expect(successOptions.action).toBeDefined()
  })
})
