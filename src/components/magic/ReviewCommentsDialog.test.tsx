import { beforeEach, describe, expect, it, vi } from 'vitest'
import userEvent from '@testing-library/user-event'
import { render, screen, waitFor } from '@/test/test-utils'
import { ReviewCommentsDialog, previewLine } from './ReviewCommentsDialog'

const mocks = vi.hoisted(() => {
  let reviewCommentsModalOpen = true
  let reviewCommentsMode: 'plan' | 'yolo' = 'yolo'

  return {
    getReviewCommentsModalOpen: () => reviewCommentsModalOpen,
    setReviewCommentsModalOpen: vi.fn((open: boolean) => {
      reviewCommentsModalOpen = open
    }),
    resetReviewCommentsModalOpen: (open = true) => {
      reviewCommentsModalOpen = open
    },
    setReviewCommentsMode: (mode: 'plan' | 'yolo') => {
      reviewCommentsMode = mode
    },
    getReviewCommentsMode: () => reviewCommentsMode,
    activeWorktreePath: '/repo/worktree' as string | null,
    createSession: vi.fn(),
    sendMessage: vi.fn(),
    invokeMock: vi.fn(),
  }
})

vi.mock('@/store/ui-store', () => ({
  useUIStore: () => ({
    reviewCommentsModalOpen: mocks.getReviewCommentsModalOpen(),
    setReviewCommentsModalOpen: mocks.setReviewCommentsModalOpen,
  }),
}))

vi.mock('@/store/projects-store', () => ({
  useProjectsStore: (selector: (state: unknown) => unknown) =>
    selector({
      selectedProjectId: 'project-1',
      selectedWorktreeId: 'wt-1',
    }),
}))

vi.mock('@/store/chat-store', () => ({
  useChatStore: {
    getState: () => ({
      activeWorktreePath: mocks.activeWorktreePath,
      registerWorktreePath: vi.fn(),
      setSelectedBackend: vi.fn(),
      setSelectedModel: vi.fn(),
      setSelectedProvider: vi.fn(),
      setExecutionMode: vi.fn(),
      setExecutingMode: vi.fn(),
      setLastSentMessage: vi.fn(),
      setError: vi.fn(),
      setEnabledMcpServers: vi.fn(),
    }),
  },
}))

vi.mock('@/hooks/useInstalledBackends', () => ({
  useInstalledBackends: () => ({ installedBackends: ['claude'] }),
}))

vi.mock('@/components/chat/toolbar/DesktopBackendModelPicker', () => ({
  DesktopBackendModelPicker: ({
    onBackendModelChange,
  }: {
    onBackendModelChange: (backend: string, model: string) => void
  }) => (
    <button
      type="button"
      onClick={() => onBackendModelChange('codex', 'gpt-6.1-sol')}
    >
      pick codex
    </button>
  ),
}))

vi.mock('@/services/projects', () => ({
  useProjects: () => ({ data: [] }),
  useWorktree: (id: string | null) => ({
    data:
      id === 'wt-1'
        ? { id: 'wt-1', path: '/repo/worktree', pr_number: 123 }
        : null,
  }),
}))

vi.mock('@/services/preferences', () => ({
  usePreferences: () => ({
    data: {
      magic_prompt_modes: {
        review_comments_mode: mocks.getReviewCommentsMode(),
      },
    },
  }),
}))

vi.mock('@/lib/transport', () => ({ invoke: mocks.invokeMock }))

vi.mock('@/services/chat', () => ({
  useCreateSession: () => ({ mutateAsync: mocks.createSession }),
  useSendMessage: () => ({ mutate: mocks.sendMessage }),
}))

vi.mock('@/services/mcp', () => ({
  resolveMcpConfigForSend: () =>
    Promise.resolve({ mcpConfig: undefined, enabledServers: [] }),
}))

vi.mock('@/lib/magic-prompt-session', () => ({
  openMagicPromptInTerminal: () => Promise.resolve(null),
}))

const inlineComments = [
  {
    path: 'src/file.ts',
    line: 12,
    body: 'Please fix this',
    diffHunk: '@@ -1 +1 @@',
    createdAt: '2026-05-25T10:00:00Z',
    author: { login: 'reviewer' },
    isOutdated: false,
    isResolved: false,
  },
  {
    path: 'src/other.ts',
    line: 34,
    body: 'Second comment body\nExpanded details only',
    diffHunk: '@@ -2 +2 @@',
    createdAt: '2026-05-24T10:00:00Z',
    author: { login: 'second-reviewer' },
    isOutdated: false,
    isResolved: false,
  },
  {
    path: 'src/resolved.ts',
    line: 5,
    body: 'Already fixed finding',
    diffHunk: '@@ -3 +3 @@',
    createdAt: '2026-05-23T10:00:00Z',
    author: { login: 'bot' },
    isOutdated: false,
    isResolved: true,
  },
  {
    path: 'src/outdated.ts',
    line: 8,
    body: 'Line moved away',
    diffHunk: '@@ -4 +4 @@',
    createdAt: '2026-05-22T10:00:00Z',
    author: { login: 'bot' },
    isOutdated: true,
    isResolved: false,
  },
]

describe('ReviewCommentsDialog', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mocks.resetReviewCommentsModalOpen()
    mocks.setReviewCommentsMode('yolo')
    mocks.activeWorktreePath = '/repo/worktree'
    let sessionCount = 0
    mocks.createSession.mockImplementation(() =>
      Promise.resolve({ id: `session-${++sessionCount}` })
    )
    mocks.invokeMock.mockImplementation(
      (command: string, _args: Record<string, unknown>) => {
        if (command === 'get_pr_review_comments') {
          return Promise.resolve(inlineComments)
        }

        if (command === 'get_github_pr') {
          return Promise.resolve({
            comments: [
              {
                body: 'Conversation comment body',
                created_at: '2026-05-23T10:00:00Z',
                author: { login: 'commenter' },
              },
            ],
            reviews: [
              {
                state: 'COMMENTED',
                body: 'Review summary body',
                submittedAt: '2026-05-22T10:00:00Z',
                author: { login: 'reviewer' },
              },
            ],
          })
        }

        return Promise.reject(new Error(`unexpected command: ${command}`))
      }
    )
  })

  it('clears send loading state when reopened after sending comments to chat', async () => {
    const user = userEvent.setup()
    const { rerender } = render(<ReviewCommentsDialog />)

    const sendButton = await screen.findByRole('button', {
      name: /send to chat/i,
    })
    expect(sendButton).toBeEnabled()

    await user.click(sendButton)

    await waitFor(() => {
      expect(mocks.setReviewCommentsModalOpen).toHaveBeenCalledWith(false)
    })

    mocks.resetReviewCommentsModalOpen()
    rerender(<ReviewCommentsDialog />)

    await waitFor(() => {
      expect(
        screen.getByRole('button', { name: /send to chat/i })
      ).toBeEnabled()
    })
  })

  it('supports keyboard navigation, expand, and selection in the active comments tab', async () => {
    const user = userEvent.setup()
    render(<ReviewCommentsDialog />)

    const firstRow = await screen.findByTestId('review-comment-row-inline-0')
    const secondRow = await screen.findByTestId('review-comment-row-inline-1')

    expect(firstRow).toHaveAttribute('data-active', 'true')
    expect(secondRow).toHaveAttribute('data-active', 'false')

    await user.keyboard('{ArrowDown}')
    expect(firstRow).toHaveAttribute('data-active', 'false')
    expect(secondRow).toHaveAttribute('data-active', 'true')

    expect(screen.queryByText('Diff context')).not.toBeInTheDocument()
    await user.keyboard('{Enter}')
    expect(screen.getByText('Diff context')).toBeInTheDocument()
    await user.keyboard('{Enter}')
    expect(screen.queryByText('Diff context')).not.toBeInTheDocument()

    expect(screen.getByText('2 of 2 selected')).toBeInTheDocument()
    await user.keyboard(' ')
    expect(screen.getByText('1 of 2 selected')).toBeInTheDocument()

    await user.keyboard('{ArrowUp}')
    expect(firstRow).toHaveAttribute('data-active', 'true')
    expect(secondRow).toHaveAttribute('data-active', 'false')
  })

  it('uses cmd+enter to send selected comments separately', async () => {
    const user = userEvent.setup()
    const magicCommand = vi.fn()
    window.addEventListener('magic-command', magicCommand)

    try {
      render(<ReviewCommentsDialog />)
      await screen.findByRole('button', { name: /send to chat/i })

      await user.keyboard('{Meta>}{Enter}{/Meta}')

      await waitFor(() => {
        expect(magicCommand).toHaveBeenCalledTimes(1)
      })
      const detail = (magicCommand.mock.calls[0]?.[0] as CustomEvent).detail
      expect(detail).toMatchObject({
        command: 'review-comments',
        executionMode: 'yolo',
      })
      expect(detail.prompts).toHaveLength(2)
      expect(detail.prompts[0]).toContain('Please fix this')
      expect(detail.prompts[1]).toContain('Second comment body')
      expect(detail.prompt).toBeUndefined()
    } finally {
      window.removeEventListener('magic-command', magicCommand)
    }
  })

  it('sends the picked backend and model, and resets it on reopen', async () => {
    const user = userEvent.setup()
    const magicCommand = vi.fn()
    window.addEventListener('magic-command', magicCommand)

    try {
      const { rerender } = render(<ReviewCommentsDialog />)
      await screen.findByRole('button', { name: /send to chat/i })

      await user.click(screen.getByRole('button', { name: 'pick codex' }))
      await user.click(screen.getByRole('button', { name: /send to chat/i }))

      await waitFor(() => {
        expect(magicCommand).toHaveBeenCalledTimes(1)
      })
      expect(
        (magicCommand.mock.calls[0]?.[0] as CustomEvent).detail.override
      ).toEqual({ backend: 'codex', model: 'gpt-6.1-sol' })

      mocks.resetReviewCommentsModalOpen(false)
      rerender(<ReviewCommentsDialog />)
      mocks.resetReviewCommentsModalOpen()
      rerender(<ReviewCommentsDialog />)

      await waitFor(() => {
        expect(
          screen.getByRole('button', { name: /send to chat/i })
        ).toBeEnabled()
      })
      await user.click(screen.getByRole('button', { name: /send to chat/i }))

      await waitFor(() => {
        expect(magicCommand).toHaveBeenCalledTimes(2)
      })
      expect(
        (magicCommand.mock.calls[1]?.[0] as CustomEvent).detail.override
      ).toBeUndefined()
    } finally {
      window.removeEventListener('magic-command', magicCommand)
    }
  })

  it('uses the configured review comments execution mode', async () => {
    const user = userEvent.setup()
    const magicCommand = vi.fn()
    window.addEventListener('magic-command', magicCommand)
    mocks.setReviewCommentsMode('plan')

    try {
      render(<ReviewCommentsDialog />)
      await screen.findByRole('button', { name: /send to chat/i })

      await user.keyboard('{Meta>}{Enter}{/Meta}')

      await waitFor(() => {
        expect(magicCommand).toHaveBeenCalledTimes(1)
      })
      const detail = (magicCommand.mock.calls[0]?.[0] as CustomEvent).detail
      expect(detail).toMatchObject({
        command: 'review-comments',
        executionMode: 'plan',
      })
    } finally {
      window.removeEventListener('magic-command', magicCommand)
    }
  })

  it('starts sessions in the background from the worktree list without opening the worktree', async () => {
    const user = userEvent.setup()
    const magicCommand = vi.fn()
    const openSessionModal = vi.fn()
    window.addEventListener('magic-command', magicCommand)
    window.addEventListener('open-session-modal', openSessionModal)
    mocks.activeWorktreePath = null
    mocks.setReviewCommentsMode('plan')

    try {
      render(<ReviewCommentsDialog />)
      await screen.findByRole('button', { name: /send to chat/i })

      await user.keyboard('{Meta>}{Enter}{/Meta}')

      await waitFor(() => {
        expect(mocks.sendMessage).toHaveBeenCalledTimes(2)
      })
      expect(mocks.createSession).toHaveBeenCalledTimes(2)
      expect(mocks.createSession).toHaveBeenCalledWith({
        worktreeId: 'wt-1',
        worktreePath: '/repo/worktree',
      })
      const sends = mocks.sendMessage.mock.calls.map(call => call[0])
      expect(sends.map(send => send.sessionId)).toEqual([
        'session-1',
        'session-2',
      ])
      expect(sends[0]).toMatchObject({
        worktreeId: 'wt-1',
        executionMode: 'plan',
      })
      expect(sends[0].message).toContain('Please fix this')
      expect(sends[1].message).toContain('Second comment body')
      expect(openSessionModal).not.toHaveBeenCalled()
      expect(magicCommand).not.toHaveBeenCalled()
    } finally {
      window.removeEventListener('magic-command', magicCommand)
      window.removeEventListener('open-session-modal', openSessionModal)
    }
  })

  it('uses shift+cmd+enter to send selected comments to chat', async () => {
    const user = userEvent.setup()
    const magicCommand = vi.fn()
    window.addEventListener('magic-command', magicCommand)

    try {
      render(<ReviewCommentsDialog />)
      await screen.findByRole('button', { name: /send separately/i })

      await user.keyboard('{Shift>}{Meta>}{Enter}{/Meta}{/Shift}')

      await waitFor(() => {
        expect(magicCommand).toHaveBeenCalledTimes(1)
      })
      const detail = (magicCommand.mock.calls[0]?.[0] as CustomEvent).detail
      expect(detail).toMatchObject({
        command: 'review-comments',
        executionMode: 'yolo',
      })
      expect(detail.prompt).toContain('Please fix this')
      expect(detail.prompt).toContain('Second comment body')
      expect(detail.prompt).toContain('resolveReviewThread')
      expect(detail.prompt).toContain('coderabbitai')
      expect(detail.prompt).toContain('implemented and verified')
      expect(detail.prompts).toBeUndefined()
    } finally {
      window.removeEventListener('magic-command', magicCommand)
    }
  })

  it('shows modifier-held hints on actions, no key legend, no cancel button', async () => {
    render(<ReviewCommentsDialog />)

    await screen.findByRole('button', { name: /send to chat/i })

    expect(
      screen.getAllByRole('button', { name: /send (to chat|separately)/i })
    ).toEqual([
      screen.getByRole('button', { name: /send to chat/i }),
      screen.getByRole('button', { name: /send separately/i }),
    ])

    expect(
      screen.queryByRole('button', { name: /cancel/i })
    ).not.toBeInTheDocument()
    expect(screen.queryByText('↑/↓')).not.toBeInTheDocument()
    expect(screen.getByText('⌘').closest('[data-mod-hint]')).not.toBeNull()
    expect(screen.getByText('⇧').closest('[data-mod-hint]')).not.toBeNull()
  })

  it('defaults to open review comments and hides resolved/outdated', async () => {
    const user = userEvent.setup()
    render(<ReviewCommentsDialog />)

    await screen.findByText('Please fix this')

    // Open filter is default — resolved/outdated bodies stay hidden
    expect(screen.getByText('2 of 2 selected')).toBeInTheDocument()
    expect(screen.getByText('Please fix this')).toBeInTheDocument()
    expect(screen.getByText('Second comment body')).toBeInTheDocument()
    expect(screen.queryByText('Already fixed finding')).not.toBeInTheDocument()
    expect(screen.queryByText('Line moved away')).not.toBeInTheDocument()
    expect(screen.getByTestId('review-filter-open')).toBeInTheDocument()

    // All filter reveals resolved/outdated with status badges
    await user.click(screen.getByTestId('review-filter-all'))
    expect(screen.getByText('Already fixed finding')).toBeInTheDocument()
    expect(screen.getByText('Line moved away')).toBeInTheDocument()
    expect(screen.getByText('Resolved')).toBeInTheDocument()
    expect(screen.getByText('Outdated')).toBeInTheDocument()
    // Only open comments stay pre-selected
    expect(screen.getByText('2 of 4 selected')).toBeInTheDocument()
  })
})

describe('previewLine', () => {
  it('skips HTML comments, nested details blocks, and tags in bot comments', () => {
    const body = [
      '<!-- coderabbit-ai-generated:v1 -->',
      '',
      '<details>',
      '<summary>Supported by static analysis</summary>',
      '<details><summary>Inner</summary>script output</details>',
      'trailing',
      '</details>',
      '',
      '**<picture><img src="x.svg" alt=""></picture> Minor** · **Quick win**',
    ].join('\n')

    expect(previewLine(body)).toBe('** Minor** · **Quick win**')
  })

  it('keeps the first line of plain comments', () => {
    expect(previewLine('\n## Fix the bug\nmore')).toBe('Fix the bug')
  })
})
