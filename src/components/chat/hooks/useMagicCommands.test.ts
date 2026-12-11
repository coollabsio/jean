import { beforeEach, describe, expect, it, vi } from 'vitest'
import { renderHook } from '@/test/test-utils'
import { useMagicCommands } from './useMagicCommands'
import { useChatStore } from '@/store/chat-store'

function renderUseMagicCommands(
  overrides: Partial<Parameters<typeof useMagicCommands>[0]> = {}
) {
  const handlers: Parameters<typeof useMagicCommands>[0] = {
    handleLoadContext: vi.fn(),
    handleLinkedProjects: vi.fn(),
    handleForkSession: vi.fn(),
    handleCheckGitHubIssues: vi.fn(),
    handlePreReleaseReview: vi.fn(),
    handleCommit: vi.fn(),
    handleCommitAndPush: vi.fn(),
    handleCommitInSession: vi.fn(),
    handleCommentAndCloseIssue: vi.fn(),
    handlePull: vi.fn(),
    handlePush: vi.fn(),
    handleRevertLastCommit: vi.fn(),
    handleOpenPr: vi.fn(),
    handleReview: vi.fn(),
    handleMerge: vi.fn(),
    handleMergePr: vi.fn(),
    handleResolveConflicts: vi.fn(),
    handleInvestigateWorkflowRun: vi.fn(),
    handleInvestigate: vi.fn(),
    handleReviewComments: vi.fn(),
    handleCustomCommand: vi.fn(() => false),
    ...overrides,
  }
  renderHook(() => useMagicCommands(handlers))
  return handlers
}

describe('useMagicCommands review comments batch', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    useChatStore.getState().setPendingMagicCommand(null)
  })

  it('marks a custom command handled only when the window sends it', () => {
    const handleCustomCommand = vi.fn(() => true)
    renderUseMagicCommands({ handleCustomCommand })
    const detail = {
      command: 'custom',
      commandId: 'lint',
      worktreeId: 'wt-1',
      prompt: 'Run lint',
      executionMode: 'build',
      handled: false,
    }

    window.dispatchEvent(new CustomEvent('magic-command', { detail }))

    expect(handleCustomCommand).toHaveBeenCalledWith(detail)
    expect(detail.handled).toBe(true)
  })

  it('leaves a custom command unhandled when the window declines it', () => {
    renderUseMagicCommands()
    const detail = {
      command: 'custom',
      commandId: 'lint',
      worktreeId: 'other-wt',
      prompt: 'Run lint',
      executionMode: 'plan',
      handled: false,
    }

    window.dispatchEvent(new CustomEvent('magic-command', { detail }))

    expect(detail.handled).toBe(false)
  })

  it('dispatches the fork session magic command', () => {
    const handlers = renderUseMagicCommands()

    window.dispatchEvent(
      new CustomEvent('magic-command', {
        detail: { command: 'fork-session' },
      })
    )

    expect(handlers.handleForkSession).toHaveBeenCalledTimes(1)
  })

  it('dispatches the check GitHub issues magic command', () => {
    const handlers = renderUseMagicCommands()

    window.dispatchEvent(
      new CustomEvent('magic-command', {
        detail: { command: 'check-github-issues' },
      })
    )

    expect(handlers.handleCheckGitHubIssues).toHaveBeenCalledTimes(1)
  })

  it('dispatches the pre-release review magic command', () => {
    const handlers = renderUseMagicCommands()

    window.dispatchEvent(
      new CustomEvent('magic-command', {
        detail: { command: 'pre-release-review' },
      })
    )

    expect(handlers.handlePreReleaseReview).toHaveBeenCalledTimes(1)
  })

  it('dispatches the commit in session command to the current chat', () => {
    const handlers = renderUseMagicCommands()

    window.dispatchEvent(
      new CustomEvent('magic-command', {
        detail: { command: 'commit-in-session' },
      })
    )

    expect(handlers.handleCommitInSession).toHaveBeenCalledTimes(1)
  })

  it('dispatches the comment and close issue command to the current chat', () => {
    const handlers = renderUseMagicCommands()

    window.dispatchEvent(
      new CustomEvent('magic-command', {
        detail: { command: 'comment-and-close-issue' },
      })
    )

    expect(handlers.handleCommentAndCloseIssue).toHaveBeenCalledTimes(1)
  })

  it('passes separate review comment prompts and plan mode from event detail', () => {
    const handlers = renderUseMagicCommands()

    window.dispatchEvent(
      new CustomEvent('magic-command', {
        detail: {
          command: 'review-comments',
          prompts: ['prompt one', 'prompt two'],
          executionMode: 'plan',
          override: { backend: 'codex', model: 'gpt-6.1-sol' },
        },
      })
    )

    expect(handlers.handleReviewComments).toHaveBeenCalledWith(
      ['prompt one', 'prompt two'],
      {
        executionMode: 'plan',
        override: { backend: 'codex', model: 'gpt-6.1-sol' },
      }
    )
  })
})
