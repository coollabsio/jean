import { useEffect, useLayoutEffect, useRef } from 'react'
import { useChatStore } from '@/store/chat-store'
import type { ExecutionMode } from '@/types/chat'
import type { CliBackend } from '@/types/preferences'
import type { CustomMagicCommandDetail } from '@/lib/custom-magic-command'

export interface WorkflowRunDetail {
  workflowName: string
  runUrl: string
  runId: string
  branch: string
  displayTitle: string
  projectPath: string | null
}

export interface InvestigateOverride {
  backend: CliBackend
  model: string
}

interface MagicCommandHandlers {
  handleLoadContext: () => void
  handleLinkedProjects: () => void
  handleForkSession: () => void
  handleCheckGitHubIssues: () => void
  handlePreReleaseReview: () => void
  handleCommit: () => void
  handleCommitAndPush: () => void
  handleCommitInSession: (closeSession?: boolean) => void
  handleCommentAndCloseIssue: (closeSession?: boolean) => void
  handlePull: () => void
  handlePush: () => void
  handleRevertLastCommit: () => void
  handleOpenPr: () => void
  handleReview: () => void
  handleMerge: () => void
  handleMergePr: () => void
  handleResolveConflicts: (override?: InvestigateOverride) => void
  handleInvestigateWorkflowRun: (detail: WorkflowRunDetail) => void
  handleInvestigate: (
    type: 'issue' | 'pr' | 'advisory' | 'sentry-issue' | 'orbit-task',
    override?: InvestigateOverride,
    options?: { separate?: boolean }
  ) => void
  handleReviewComments: (
    prompt: string | string[],
    options?: { executionMode?: ExecutionMode; override?: InvestigateOverride }
  ) => void
  /** Send a custom command prompt; false when this window cannot take it. */
  handleCustomCommand: (detail: CustomMagicCommandDetail) => boolean
}

interface UseMagicCommandsOptions extends MagicCommandHandlers {
  /** Whether this ChatWindow is rendered in modal mode */
  isModal?: boolean
  /** Whether the session chat modal is currently open */
  sessionModalOpen?: boolean
}

/**
 * Listens for 'magic-command' custom events from MagicModal and dispatches to appropriate handlers.
 *
 * PERFORMANCE: Uses refs to keep event listener stable across handler changes.
 * The event listener is set up once and uses refs to access current handler versions.
 *
 * DEDUPLICATION: When a session modal is open, the main ChatWindow skips listener registration.
 * The modal ChatWindow (inside SessionChatModal) will handle events instead.
 */
export function useMagicCommands({
  handleLoadContext,
  handleLinkedProjects,
  handleForkSession,
  handleCheckGitHubIssues,
  handlePreReleaseReview,
  handleCommit,
  handleCommitAndPush,
  handleCommitInSession,
  handleCommentAndCloseIssue,
  handlePull,
  handlePush,
  handleRevertLastCommit,
  handleOpenPr,
  handleReview,
  handleMerge,
  handleMergePr,
  handleResolveConflicts,
  handleInvestigateWorkflowRun,
  handleInvestigate,
  handleReviewComments,
  handleCustomCommand,
  isModal = false,
  sessionModalOpen = false,
}: UseMagicCommandsOptions): void {
  // Store handlers in ref so event listener always has access to current versions
  const handlersRef = useRef<MagicCommandHandlers>({
    handleLoadContext,
    handleLinkedProjects,
    handleForkSession,
    handleCheckGitHubIssues,
    handlePreReleaseReview,
    handleCommit,
    handleCommitAndPush,
    handleCommitInSession,
    handleCommentAndCloseIssue,
    handlePull,
    handlePush,
    handleRevertLastCommit,
    handleOpenPr,
    handleReview,
    handleMerge,
    handleMergePr,
    handleResolveConflicts,
    handleInvestigateWorkflowRun,
    handleInvestigate,
    handleReviewComments,
    handleCustomCommand,
  })

  // Update refs in useLayoutEffect to avoid linter warning about ref updates during render
  // useLayoutEffect runs synchronously after render, ensuring refs are updated before effects
  useLayoutEffect(() => {
    handlersRef.current = {
      handleLoadContext,
      handleLinkedProjects,
      handleForkSession,
      handleCheckGitHubIssues,
      handlePreReleaseReview,
      handleCommit,
      handleCommitAndPush,
      handleCommitInSession,
      handleCommentAndCloseIssue,
      handlePull,
      handlePush,
      handleRevertLastCommit,
      handleOpenPr,
      handleReview,
      handleMerge,
      handleMergePr,
      handleResolveConflicts,
      handleInvestigateWorkflowRun,
      handleInvestigate,
      handleReviewComments,
      handleCustomCommand,
    }
  })

  useEffect(() => {
    // If a session modal is open, don't register listener here — the modal
    // ChatWindow will handle events instead.
    if (!isModal && sessionModalOpen) {
      return
    }

    const handleMagicCommand = (
      e: CustomEvent<
        {
          command: string
          sessionId?: string
          prompt?: string
          prompts?: string[]
          executionMode?: ExecutionMode
        } & Partial<WorkflowRunDetail>
      >
    ) => {
      const { command, ...rest } = e.detail
      const handlers = handlersRef.current
      switch (command) {
        case 'load-context':
        case 'inject-session':
          // Inject Context opens the context picker on the Sessions list.
          handlers.handleLoadContext()
          break
        case 'linked-projects':
          handlers.handleLinkedProjects()
          break
        case 'fork-session':
          handlers.handleForkSession()
          break
        case 'check-github-issues':
          handlers.handleCheckGitHubIssues()
          break
        case 'pre-release-review':
          handlers.handlePreReleaseReview()
          break
        case 'commit':
          handlers.handleCommit()
          break
        case 'commit-and-push':
          handlers.handleCommitAndPush()
          break
        case 'commit-in-session':
          handlers.handleCommitInSession(
            (rest as { closeSession?: boolean }).closeSession
          )
          break
        case 'comment-and-close-issue':
          handlers.handleCommentAndCloseIssue(
            (rest as { closeSession?: boolean }).closeSession
          )
          break
        case 'pull':
          handlers.handlePull()
          break
        case 'push':
          handlers.handlePush()
          break
        case 'revert-last-commit':
          handlers.handleRevertLastCommit()
          break
        case 'open-pr':
          handlers.handleOpenPr()
          break
        case 'review':
          handlers.handleReview()
          break
        case 'merge':
          handlers.handleMerge()
          break
        case 'merge-pr':
          handlers.handleMergePr()
          break
        case 'resolve-conflicts':
          handlers.handleResolveConflicts(
            (rest as { override?: InvestigateOverride }).override
          )
          break
        case 'investigate': {
          const detail = rest as {
            type?: 'issue' | 'pr' | 'advisory' | 'sentry-issue' | 'orbit-task'
            override?: InvestigateOverride
            separate?: boolean
          }
          handlers.handleInvestigate(detail.type ?? 'issue', detail.override, {
            separate: detail.separate,
          })
          break
        }
        case 'investigate-workflow-run':
          handlers.handleInvestigateWorkflowRun(rest as WorkflowRunDetail)
          break
        case 'custom': {
          // The runner reads `handled` after the synchronous dispatch and
          // opens a new session when no window took the prompt.
          const detail = e.detail as unknown as CustomMagicCommandDetail
          if (!detail.handled && handlers.handleCustomCommand(detail)) {
            detail.handled = true
          }
          break
        }
        case 'review-comments': {
          const detail = rest as {
            prompt?: string
            prompts?: string[]
            executionMode?: ExecutionMode
            override?: InvestigateOverride
          }
          handlers.handleReviewComments(detail.prompts ?? detail.prompt ?? '', {
            executionMode: detail.executionMode,
            override: detail.override,
          })
          break
        }
      }
    }

    window.addEventListener(
      'magic-command',
      handleMagicCommand as EventListener
    )
    return () =>
      window.removeEventListener(
        'magic-command',
        handleMagicCommand as EventListener
      )
  }, [isModal, sessionModalOpen]) // Re-register when modal state changes

  // Consume pending magic command set by MagicModal or canvas navigation.
  // Any mounted ChatWindow can consume it (cleared immediately to prevent double-processing).
  const pendingMagicCommand = useChatStore(state => state.pendingMagicCommand)
  useEffect(() => {
    if (!pendingMagicCommand) return

    useChatStore.getState().setPendingMagicCommand(null)

    const handlers = handlersRef.current
    switch (pendingMagicCommand.command) {
      case 'merge':
        handlers.handleMerge()
        break
      case 'merge-pr':
        handlers.handleMergePr()
        break
      case 'resolve-conflicts':
        handlers.handleResolveConflicts()
        break
    }
  }, [pendingMagicCommand, isModal])
}
