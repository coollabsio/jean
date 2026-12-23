import { act, renderHook } from '@testing-library/react'
import { targetUsesEffort } from '@/lib/model-utils'
import { QueryClient } from '@tanstack/react-query'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { useChatStore } from '@/store/chat-store'
import { useMessageSending } from './useMessageSending'
import {
  chatQueryKeys,
  persistEnqueue,
  steerCodexTurn,
  steerGrokTurn,
  steerOpencodeTurn,
  steerPiTurn,
  steerClaudeTurn,
} from '@/services/chat'
import type { ExecutionMode, Session } from '@/types/chat'
import type * as ChatService from '@/services/chat'

const {
  mockInvoke,
  mockInstalledBackends,
  mockBackendAuthStatuses,
  backendProbeServerIds,
} = vi.hoisted(() => ({
  backendProbeServerIds: [] as (string | undefined)[],
  mockInvoke: vi.fn().mockResolvedValue(undefined),
  mockInstalledBackends: {
    installedBackends: [
      'claude',
      'codex',
      'opencode',
      'cursor',
      'pi',
      'commandcode',
      'grok',
      'kimi',
      'antigravity',
      'muse',
    ] as string[],
    isLoading: false,
  },
  mockBackendAuthStatuses: {
    authByBackend: {
      claude: true,
      codex: true,
      opencode: true,
      cursor: true,
      pi: true,
      commandcode: true,
      grok: true,
      kimi: true,
      antigravity: true,
      muse: true,
    } as Record<string, boolean | undefined>,
    refetchAuth: vi.fn(),
    isLoading: false,
  },
}))

vi.mock('@/lib/server-reachability', () => ({
  blockWhileOffline: () => false,
}))

vi.mock('@/lib/transport', () => ({
  invoke: mockInvoke,
}))

vi.mock('@/hooks/useInstalledBackends', () => ({
  useInstalledBackends: (options?: { serverId?: string }) => {
    backendProbeServerIds.push(options?.serverId)
    return mockInstalledBackends
  },
  useBackendAuthStatuses: (options?: { serverId?: string }) => {
    backendProbeServerIds.push(options?.serverId)
    return mockBackendAuthStatuses
  },
  isBackendUsable: (
    installed: boolean | undefined,
    authenticated: boolean | undefined
  ) => {
    if (!installed) return false
    if (authenticated === undefined) return true
    return authenticated
  },
}))

vi.mock('sonner', () => ({
  toast: {
    error: vi.fn(),
    message: vi.fn(),
    success: vi.fn(),
  },
}))

vi.mock('@/services/chat', async importOriginal => {
  const actual = await importOriginal<typeof ChatService>()
  return {
    ...actual,
    cancelChatMessage: vi.fn(),
    persistEnqueue: vi.fn(),
    steerCodexTurn: vi.fn(),
    steerGrokTurn: vi.fn(),
    steerOpencodeTurn: vi.fn(),
    steerPiTurn: vi.fn(),
    steerClaudeTurn: vi.fn(),
  }
})

function renderUseMessageSending({
  goalMode,
  autoSteer,
  opencodeAutoSteer,
  piAutoSteer,
  grokAutoSteer,
  claudeAutoSteer,
  inputValue = '/goal Ship the feature',
  activeWorktreeId = 'worktree-1',
  selectedBackend = 'codex',
  selectedModel = 'gpt-5.5',
  selectedEffortLevel = 'high',
  sessionsData = { sessions: [{ id: 'session-1' }] },
  createSession = {
    mutateAsync: vi.fn(async () => ({
      id: 'new-session',
      name: 'New Session',
      order: 2,
      created_at: Date.now(),
      updated_at: Date.now(),
      messages: [],
    })) as (args: {
      worktreeId: string
      worktreePath: string
    }) => Promise<Session>,
  },
}: {
  goalMode?: 'build' | 'yolo'
  autoSteer?: boolean
  opencodeAutoSteer?: boolean
  piAutoSteer?: boolean
  grokAutoSteer?: boolean
  claudeAutoSteer?: boolean
  inputValue?: string
  activeWorktreeId?: string
  selectedBackend?:
    | 'claude'
    | 'codex'
    | 'opencode'
    | 'cursor'
    | 'pi'
    | 'grok'
    | 'antigravity'
    | 'muse'
  selectedModel?: string
  selectedEffortLevel?:
    | 'off'
    | 'minimal'
    | 'low'
    | 'medium'
    | 'high'
    | 'xhigh'
    | 'ultra'
  sessionsData?: { sessions: { id: string }[] }
  createSession?: {
    mutateAsync: (args: {
      worktreeId: string
      worktreePath: string
    }) => Promise<Session>
  }
} = {}) {
  const sendMessage = { mutate: vi.fn() }
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  queryClient.setQueryData(chatQueryKeys.sessions('worktree-1'), sessionsData)
  const inputRef = {
    current: { value: inputValue } as HTMLTextAreaElement,
  }
  const executionModeRef = { current: 'plan' as ExecutionMode }

  const hook = renderHook(() =>
    useMessageSending({
      activeSessionId: 'session-1',
      activeWorktreeId,
      activeWorktreePath: '/tmp/worktree',
      inputRef,
      selectedModelRef: { current: selectedModel },
      selectedProviderRef: { current: null },
      selectedThinkingLevelRef: { current: 'off' },
      selectedEffortLevelRef: { current: selectedEffortLevel },
      executionModeRef,
      usesEffortFor: (backend, model) => targetUsesEffort({ backend, model }),
      mcpServersDataRef: { current: [] },
      enabledMcpServersRef: { current: [] },
      selectedBackendRef: { current: selectedBackend },
      preferences: {
        codex_goal_execution_mode: goalMode,
        codex_auto_steer_enabled: autoSteer,
        opencode_auto_steer_enabled: opencodeAutoSteer,
        pi_auto_steer_enabled: piAutoSteer,
        grok_auto_steer_enabled: grokAutoSteer,
        claude_auto_steer_enabled: claudeAutoSteer,
      },
      sendMessage,
      createSession,
      queryClient,
      markAtBottom: vi.fn(),
      clearInputDraft: vi.fn(),
      clearChatInputState: vi.fn(),
    })
  )

  return { ...hook, sendMessage, executionModeRef, createSession }
}

vi.mock('@/lib/cli-auth', async importOriginal => {
  const actual = await importOriginal()
  return {
    ...(actual as object),
    handleCliAuthError: vi.fn((error: string) => error),
    openBackendLoginModal: vi.fn().mockResolvedValue(true),
  }
})

import { handleCliAuthError } from '@/lib/cli-auth'

function resetInstalledBackendsMock() {
  mockInstalledBackends.installedBackends = [
    'claude',
    'codex',
    'opencode',
    'cursor',
    'pi',
    'commandcode',
    'grok',
    'kimi',
    'antigravity',
    'muse',
  ]
  mockInstalledBackends.isLoading = false
  mockBackendAuthStatuses.authByBackend = {
    claude: true,
    codex: true,
    opencode: true,
    cursor: true,
    pi: true,
    commandcode: true,
    grok: true,
    kimi: true,
    antigravity: true,
    muse: true,
  }
  mockBackendAuthStatuses.refetchAuth
    .mockReset()
    .mockImplementation(
      async (backend: string) => mockBackendAuthStatuses.authByBackend[backend]
    )
  mockBackendAuthStatuses.isLoading = false
}

describe('useMessageSending Codex /goal', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockInvoke.mockResolvedValue(undefined)
    resetInstalledBackendsMock()
    useChatStore.setState({
      inputDrafts: {},
      pendingImages: {},
      pendingFiles: {},
      pendingTextFiles: {},
      pendingSkills: {},
      sendingSessionIds: {},
      executionModes: {},
      permissionModes: {},
      selectedModels: {},
      executingModes: {},
      errors: {},
      lastSentMessages: {},
      reviewingSessions: {},
      waitingForInputSessionIds: {},
      messageQueues: {},
      approvedTools: {},
      streamingContents: {},
      activeToolCalls: {},
      streamingContentBlocks: {},
      streamingThinkingContent: {},
    })
  })

  it('blocks send when the selected backend is not installed', async () => {
    mockInstalledBackends.installedBackends = ['claude']
    const { result, sendMessage } = renderUseMessageSending({
      inputValue: 'hello',
      selectedBackend: 'codex',
    })

    await act(async () => {
      await result.current.handleSubmit({
        preventDefault: vi.fn(),
      } as unknown as React.FormEvent)
    })

    expect(handleCliAuthError).toHaveBeenCalledWith(
      'codex is not installed',
      'codex',
      undefined
    )
    expect(sendMessage.mutate).not.toHaveBeenCalled()
  })

  it('checks the backend and opens login on the session server', async () => {
    mockInstalledBackends.installedBackends = ['claude']
    backendProbeServerIds.length = 0
    const { result } = renderUseMessageSending({
      inputValue: 'hello',
      selectedBackend: 'codex',
      activeWorktreeId: 'remote-1:worktree-1',
    })

    await act(async () => {
      await result.current.handleSubmit({
        preventDefault: vi.fn(),
      } as unknown as React.FormEvent)
    })

    expect(new Set(backendProbeServerIds)).toEqual(new Set(['remote-1']))
    expect(handleCliAuthError).toHaveBeenCalledWith(
      'codex is not installed',
      'codex',
      'remote-1'
    )
  })

  it('sends through the backend when the cached session list is stale', async () => {
    const { result, sendMessage } = renderUseMessageSending({
      inputValue: 'keep this message',
      sessionsData: { sessions: [] },
    })

    await act(async () => {
      await result.current.handleSubmit({
        preventDefault: vi.fn(),
      } as unknown as React.FormEvent)
    })

    expect(sendMessage.mutate).toHaveBeenCalledWith(
      expect.objectContaining({
        sessionId: 'session-1',
        message: 'keep this message',
      }),
      expect.any(Object)
    )
  })

  it('runs a Claude custom command before the slash popover loaded the lists', async () => {
    const win = window as unknown as { __JEAN_E2E_MOCK__?: boolean }
    win.__JEAN_E2E_MOCK__ = true
    mockInvoke.mockImplementation(async (command: string) =>
      command === 'list_claude_commands'
        ? [{ name: 'deploy', path: '/repo/.claude/commands/deploy.md' }]
        : command.startsWith('list_')
          ? []
          : undefined
    )
    try {
      const { result, sendMessage } = renderUseMessageSending({
        inputValue: '/deploy staging',
        selectedBackend: 'claude',
      })

      await act(async () => {
        await result.current.handleSubmit({
          preventDefault: vi.fn(),
        } as unknown as React.FormEvent)
      })

      expect(sendMessage.mutate).toHaveBeenCalledWith(
        expect.objectContaining({
          message:
            'Run the /deploy command from /repo/.claude/commands/deploy.md with arguments: staging',
        }),
        expect.any(Object)
      )
    } finally {
      delete win.__JEAN_E2E_MOCK__
      mockInvoke.mockReset()
      mockInvoke.mockResolvedValue(undefined)
    }
  })

  it('enters Plan mode and starts a planning turn from /plan', async () => {
    useChatStore.setState({
      executionModes: { 'session-1': 'yolo' },
      permissionModes: { 'session-1': 'yolo' },
    })
    const { result, sendMessage, executionModeRef } = renderUseMessageSending({
      inputValue: '/plan Tighten auth checks',
      selectedBackend: 'claude',
    })

    await act(async () => {
      await result.current.handleSubmit({
        preventDefault: vi.fn(),
      } as unknown as React.FormEvent)
    })

    expect(useChatStore.getState().executionModes['session-1']).toBe('plan')
    expect(useChatStore.getState().permissionModes['session-1']).toBe('yolo')
    expect(executionModeRef.current).toBe('plan')
    expect(sendMessage.mutate).toHaveBeenCalledWith(
      expect.objectContaining({
        message: 'Tighten auth checks',
        executionMode: 'plan',
      }),
      expect.any(Object)
    )
  })

  it('starts a default planning turn when /plan has no task', async () => {
    const { result, sendMessage } = renderUseMessageSending({
      inputValue: '/plan',
      selectedBackend: 'claude',
    })

    await act(async () => {
      await result.current.handleSubmit({
        preventDefault: vi.fn(),
      } as unknown as React.FormEvent)
    })

    expect(sendMessage.mutate).toHaveBeenCalledWith(
      expect.objectContaining({
        message: expect.stringMatching(/propose a plan/i),
        executionMode: 'plan',
      }),
      expect.any(Object)
    )
  })

  it('leaves Plan without a turn when /build has no task', async () => {
    useChatStore.setState({
      executionModes: { 'session-1': 'plan' },
      permissionModes: { 'session-1': 'yolo' },
    })
    const { result, sendMessage } = renderUseMessageSending({
      inputValue: '/build',
      selectedBackend: 'claude',
    })

    await act(async () => {
      await result.current.handleSubmit({
        preventDefault: vi.fn(),
      } as unknown as React.FormEvent)
    })

    expect(useChatStore.getState().executionModes['session-1']).toBe('yolo')
    expect(sendMessage.mutate).not.toHaveBeenCalled()
  })

  it('leaves Plan and implements when /build includes a task', async () => {
    useChatStore.setState({
      executionModes: { 'session-1': 'plan' },
      permissionModes: { 'session-1': 'supervised' },
    })
    const { result, sendMessage } = renderUseMessageSending({
      inputValue: '/build Apply the approved steps',
      selectedBackend: 'claude',
    })

    await act(async () => {
      await result.current.handleSubmit({
        preventDefault: vi.fn(),
      } as unknown as React.FormEvent)
    })

    expect(useChatStore.getState().executionModes['session-1']).toBe(
      'supervised'
    )
    expect(sendMessage.mutate).toHaveBeenCalledWith(
      expect.objectContaining({
        message: 'Apply the approved steps',
        executionMode: 'supervised',
      }),
      expect.any(Object)
    )
  })

  it('queues direct magic prompts without clearing an active turn', () => {
    useChatStore.setState({
      sendingSessionIds: { 'session-1': true },
      streamingContents: { 'session-1': 'Active response' },
      activeToolCalls: {
        'session-1': [
          {
            id: 'tool-1',
            name: 'Read',
            input: {},
            status: 'running',
          },
        ],
      },
    })
    const { result, sendMessage } = renderUseMessageSending({
      inputValue: 'unused',
    })

    act(() => {
      result.current.sendMessageNow({
        id: 'magic-prompt-1',
        message: 'Check GitHub issues',
        pendingImages: [],
        pendingFiles: [],
        pendingSkills: [],
        pendingTextFiles: [],
        model: 'gpt-5.5',
        provider: null,
        executionMode: 'plan',
        thinkingLevel: 'off',
        backend: 'codex',
        queuedAt: Date.now(),
      })
    })

    expect(useChatStore.getState().messageQueues['session-1']).toEqual([
      expect.objectContaining({
        id: 'magic-prompt-1',
        message: 'Check GitHub issues',
      }),
    ])
    expect(useChatStore.getState().streamingContents['session-1']).toBe(
      'Active response'
    )
    expect(useChatStore.getState().activeToolCalls['session-1']).toHaveLength(1)
    expect(persistEnqueue).toHaveBeenCalledWith(
      'worktree-1',
      '/tmp/worktree',
      'session-1',
      expect.objectContaining({ id: 'magic-prompt-1' })
    )
    expect(sendMessage.mutate).not.toHaveBeenCalled()
  })

  it('blocks send when the selected backend is installed but not authenticated', async () => {
    mockInstalledBackends.installedBackends = ['claude', 'codex']
    mockBackendAuthStatuses.authByBackend = {
      ...mockBackendAuthStatuses.authByBackend,
      codex: false,
    }
    const { result, sendMessage } = renderUseMessageSending({
      inputValue: 'hello',
      selectedBackend: 'codex',
    })

    await act(async () => {
      await result.current.handleSubmit({
        preventDefault: vi.fn(),
      } as unknown as React.FormEvent)
    })

    expect(handleCliAuthError).toHaveBeenCalledWith(
      'codex is not authenticated',
      'codex',
      undefined
    )
    expect(sendMessage.mutate).not.toHaveBeenCalled()
  })

  it('sends when cached auth is stale but a fresh probe is authenticated', async () => {
    mockInstalledBackends.installedBackends = ['claude', 'codex']
    mockBackendAuthStatuses.authByBackend = {
      ...mockBackendAuthStatuses.authByBackend,
      claude: false,
    }
    mockBackendAuthStatuses.refetchAuth.mockResolvedValueOnce(true)
    const { result, sendMessage } = renderUseMessageSending({
      inputValue: 'hello',
      selectedBackend: 'claude',
    })

    await act(async () => {
      await result.current.handleSubmit({
        preventDefault: vi.fn(),
      } as unknown as React.FormEvent)
    })

    expect(mockBackendAuthStatuses.refetchAuth).toHaveBeenCalledWith('claude')
    expect(handleCliAuthError).not.toHaveBeenCalled()
    expect(sendMessage.mutate).toHaveBeenCalled()
  })

  it('starts goals in build mode by default', async () => {
    const { result, sendMessage, executionModeRef } = renderUseMessageSending()

    await act(async () => {
      await result.current.handleSubmit({
        preventDefault: vi.fn(),
      } as unknown as React.FormEvent)
    })

    expect(mockInvoke).toHaveBeenCalledWith('codex_goal_set', {
      worktreeId: 'worktree-1',
      worktreePath: '/tmp/worktree',
      sessionId: 'session-1',
      objective: 'Ship the feature',
    })
    expect(useChatStore.getState().executionModes['session-1']).toBe('build')
    expect(executionModeRef.current).toBe('build')
    expect(sendMessage.mutate).toHaveBeenCalledWith(
      expect.objectContaining({
        executionMode: 'build',
        message: 'Complete this goal in the current turn:\n\nShip the feature',
        backend: 'codex',
      }),
      expect.any(Object)
    )
  })

  it('starts goals in yolo mode when configured', async () => {
    const { result, sendMessage, executionModeRef } = renderUseMessageSending({
      goalMode: 'yolo',
    })

    await act(async () => {
      await result.current.handleSubmit({
        preventDefault: vi.fn(),
      } as unknown as React.FormEvent)
    })

    expect(useChatStore.getState().executionModes['session-1']).toBe('yolo')
    expect(executionModeRef.current).toBe('yolo')
    expect(sendMessage.mutate).toHaveBeenCalledWith(
      expect.objectContaining({
        executionMode: 'yolo',
        message: 'Complete this goal in the current turn:\n\nShip the feature',
      }),
      expect.any(Object)
    )
  })
})

describe('useMessageSending Grok /goal', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockInvoke.mockResolvedValue(undefined)
    resetInstalledBackendsMock()
    useChatStore.setState({
      inputDrafts: {},
      pendingImages: {},
      pendingFiles: {},
      pendingTextFiles: {},
      pendingSkills: {},
      sendingSessionIds: {},
      executionModes: {},
      permissionModes: {},
      selectedModels: {},
      executingModes: {},
      errors: {},
      lastSentMessages: {},
      reviewingSessions: {},
      waitingForInputSessionIds: {},
      messageQueues: {},
      approvedTools: {},
      streamingContents: {},
      activeToolCalls: {},
      streamingContentBlocks: {},
      streamingThinkingContent: {},
    })
  })

  it('passes /goal commands through to Grok without Codex RPC wrapping', async () => {
    const { result, sendMessage, executionModeRef } = renderUseMessageSending({
      selectedBackend: 'grok',
      selectedModel: 'grok/grok-4.5',
      inputValue: '/goal Ship the Grok feature',
    })

    await act(async () => {
      await result.current.handleSubmit({
        preventDefault: vi.fn(),
      } as unknown as React.FormEvent)
    })

    expect(mockInvoke).not.toHaveBeenCalledWith(
      'codex_goal_set',
      expect.anything()
    )
    expect(executionModeRef.current).toBe('plan')
    expect(sendMessage.mutate).toHaveBeenCalledWith(
      expect.objectContaining({
        backend: 'grok',
        executionMode: 'plan',
        message: '/goal Ship the Grok feature',
      }),
      expect.any(Object)
    )
  })
})

describe('useMessageSending Claude /goal', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockInvoke.mockResolvedValue(undefined)
    resetInstalledBackendsMock()
    useChatStore.setState({
      inputDrafts: {},
      pendingImages: {},
      pendingFiles: {},
      pendingTextFiles: {},
      pendingSkills: {},
      sendingSessionIds: {},
      executionModes: {},
      permissionModes: {},
      selectedModels: {},
      executingModes: {},
      errors: {},
      lastSentMessages: {},
      reviewingSessions: {},
      waitingForInputSessionIds: {},
      messageQueues: {},
      approvedTools: {},
      streamingContents: {},
      activeToolCalls: {},
      streamingContentBlocks: {},
      streamingThinkingContent: {},
    })
  })

  it('passes /goal through to Claude, mirrors the goal, and switches mode', async () => {
    const { result, sendMessage, executionModeRef } = renderUseMessageSending({
      selectedBackend: 'claude',
      selectedModel: 'claude-sonnet-4-6',
      inputValue: '/goal all tests pass',
      goalMode: 'yolo',
    })

    await act(async () => {
      await result.current.handleSubmit({
        preventDefault: vi.fn(),
      } as unknown as React.FormEvent)
    })

    expect(mockInvoke).toHaveBeenCalledWith('codex_goal_set', {
      worktreeId: 'worktree-1',
      worktreePath: '/tmp/worktree',
      sessionId: 'session-1',
      objective: 'all tests pass',
    })
    expect(executionModeRef.current).toBe('yolo')
    expect(sendMessage.mutate).toHaveBeenCalledWith(
      expect.objectContaining({
        backend: 'claude',
        executionMode: 'yolo',
        message: '/goal all tests pass',
      }),
      expect.any(Object)
    )
  })

  it('clears the mirrored goal for clear aliases and still sends to Claude', async () => {
    const { result, sendMessage, executionModeRef } = renderUseMessageSending({
      selectedBackend: 'claude',
      selectedModel: 'claude-sonnet-4-6',
      inputValue: '/goal stop',
    })

    await act(async () => {
      await result.current.handleSubmit({
        preventDefault: vi.fn(),
      } as unknown as React.FormEvent)
    })

    expect(mockInvoke).toHaveBeenCalledWith('codex_goal_clear', {
      worktreeId: 'worktree-1',
      worktreePath: '/tmp/worktree',
      sessionId: 'session-1',
    })
    expect(mockInvoke).not.toHaveBeenCalledWith(
      'codex_goal_set',
      expect.anything()
    )
    expect(executionModeRef.current).toBe('plan')
    expect(sendMessage.mutate).toHaveBeenCalledWith(
      expect.objectContaining({ message: '/goal stop' }),
      expect.any(Object)
    )
  })
})

describe('useMessageSending PI effort', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockInvoke.mockResolvedValue(undefined)
    resetInstalledBackendsMock()
    useChatStore.setState({
      inputDrafts: {},
      pendingImages: {},
      pendingFiles: {},
      pendingTextFiles: {},
      pendingSkills: {},
      sendingSessionIds: {},
      executionModes: {},
      permissionModes: {},
      selectedModels: {},
      executingModes: {},
      errors: {},
      lastSentMessages: {},
      reviewingSessions: {},
      waitingForInputSessionIds: {},
      messageQueues: {},
      approvedTools: {},
      streamingContents: {},
      activeToolCalls: {},
      streamingContentBlocks: {},
      streamingThinkingContent: {},
    })
  })

  it('passes selected PI effort when sending a PI prompt', async () => {
    const { result, sendMessage } = renderUseMessageSending({
      selectedBackend: 'pi',
      selectedModel: 'pi/openai-codex/gpt-5.5',
      selectedEffortLevel: 'xhigh',
      inputValue: 'inspect pi effort',
    })

    await act(async () => {
      await result.current.handleSubmit({
        preventDefault: vi.fn(),
      } as unknown as React.FormEvent)
    })

    expect(sendMessage.mutate).toHaveBeenCalledWith(
      expect.objectContaining({
        backend: 'pi',
        effortLevel: 'xhigh',
        thinkingLevel: 'off',
      }),
      expect.any(Object)
    )
  })
})

describe('useMessageSending beforeSend', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockInvoke.mockResolvedValue(undefined)
    resetInstalledBackendsMock()
    useChatStore.setState({
      inputDrafts: {},
      pendingImages: {},
      pendingFiles: {},
      pendingTextFiles: {},
      pendingSkills: {},
      sendingSessionIds: {},
      messageQueues: {},
    })
  })

  it('sends only after beforeSend resolves', async () => {
    const { result, sendMessage } = renderUseMessageSending({
      selectedBackend: 'claude',
      selectedModel: 'claude-opus-5-5',
      inputValue: 'Investigate issue #1',
    })
    let finishLoad: () => void = () => undefined
    const beforeSend = vi.fn(
      () => new Promise<void>(resolve => (finishLoad = resolve))
    )

    let submit: Promise<void> | undefined
    act(() => {
      submit = result.current.handleSubmit(undefined, { beforeSend })
    })
    expect(beforeSend).toHaveBeenCalledTimes(1)
    expect(sendMessage.mutate).not.toHaveBeenCalled()

    await act(async () => {
      finishLoad()
      await submit
    })
    expect(sendMessage.mutate).toHaveBeenCalledWith(
      expect.objectContaining({
        sessionId: 'session-1',
        message: 'Investigate issue #1',
      }),
      expect.any(Object)
    )
  })

  it('restores the draft and skips send when beforeSend fails', async () => {
    const { result, sendMessage } = renderUseMessageSending({
      selectedBackend: 'claude',
      selectedModel: 'claude-opus-5-5',
      inputValue: 'Investigate issue #1',
    })

    await act(async () => {
      await result.current.handleSubmit(undefined, {
        beforeSend: () => Promise.reject(new Error('load failed')),
      })
    })

    expect(sendMessage.mutate).not.toHaveBeenCalled()
    expect(useChatStore.getState().inputDrafts['session-1']).toBe(
      'Investigate issue #1'
    )
  })
})

describe('useMessageSending Antigravity effort', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockInvoke.mockResolvedValue(undefined)
    resetInstalledBackendsMock()
    useChatStore.setState({
      inputDrafts: {},
      pendingImages: {},
      pendingFiles: {},
      pendingTextFiles: {},
      pendingSkills: {},
      sendingSessionIds: {},
      executionModes: {},
      permissionModes: {},
      selectedModels: {},
      executingModes: {},
      errors: {},
      lastSentMessages: {},
      reviewingSessions: {},
      waitingForInputSessionIds: {},
      messageQueues: {},
      approvedTools: {},
      streamingContents: {},
      activeToolCalls: {},
      streamingContentBlocks: {},
      streamingThinkingContent: {},
    })
  })

  it('passes selected Antigravity effort when sending a prompt', async () => {
    const { result, sendMessage } = renderUseMessageSending({
      selectedBackend: 'antigravity',
      selectedModel: 'antigravity/auto',
      selectedEffortLevel: 'medium',
      inputValue: 'inspect antigravity effort',
    })

    await act(async () => {
      await result.current.handleSubmit({
        preventDefault: vi.fn(),
      } as unknown as React.FormEvent)
    })

    expect(sendMessage.mutate).toHaveBeenCalledWith(
      expect.objectContaining({
        backend: 'antigravity',
        effortLevel: 'medium',
        thinkingLevel: 'off',
      }),
      expect.any(Object)
    )
  })

  it('queues antigravity prompts while a turn is running (no steer API)', async () => {
    useChatStore.setState({ sendingSessionIds: { 'session-1': true } })
    const { result, sendMessage } = renderUseMessageSending({
      selectedBackend: 'antigravity',
      selectedModel: 'antigravity/auto',
      inputValue: 'also inspect antigravity',
    })

    await act(async () => {
      await result.current.handleSubmit({
        preventDefault: vi.fn(),
      } as unknown as React.FormEvent)
    })

    expect(steerCodexTurn).not.toHaveBeenCalled()
    expect(steerGrokTurn).not.toHaveBeenCalled()
    expect(steerOpencodeTurn).not.toHaveBeenCalled()
    expect(steerPiTurn).not.toHaveBeenCalled()
    expect(persistEnqueue).toHaveBeenCalled()
    expect(useChatStore.getState().messageQueues['session-1']).toHaveLength(1)
    expect(sendMessage.mutate).not.toHaveBeenCalled()
  })
})

describe('useMessageSending Muse', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockInvoke.mockResolvedValue(undefined)
    resetInstalledBackendsMock()
    useChatStore.setState({
      inputDrafts: {},
      pendingImages: {},
      pendingFiles: {},
      pendingTextFiles: {},
      pendingSkills: {},
      sendingSessionIds: {},
      executionModes: {},
      permissionModes: {},
      selectedModels: {},
      executingModes: {},
      errors: {},
      lastSentMessages: {},
      reviewingSessions: {},
      waitingForInputSessionIds: {},
      messageQueues: {},
      approvedTools: {},
      streamingContents: {},
      activeToolCalls: {},
      streamingContentBlocks: {},
      streamingThinkingContent: {},
    })
  })

  it('sends with the muse backend, model, and Muse-only effort level', async () => {
    const { result, sendMessage } = renderUseMessageSending({
      selectedBackend: 'muse',
      selectedModel: 'muse/muse-spark-1.2',
      selectedEffortLevel: 'ultra',
      inputValue: 'inspect muse effort',
    })

    await act(async () => {
      await result.current.handleSubmit({
        preventDefault: vi.fn(),
      } as unknown as React.FormEvent)
    })

    expect(sendMessage.mutate).toHaveBeenCalledWith(
      expect.objectContaining({
        backend: 'muse',
        model: 'muse/muse-spark-1.2',
        effortLevel: 'ultra',
        thinkingLevel: 'off',
      }),
      expect.any(Object)
    )
  })

  it('queues muse prompts while a turn is running (no steer API)', async () => {
    useChatStore.setState({ sendingSessionIds: { 'session-1': true } })
    const { result, sendMessage } = renderUseMessageSending({
      selectedBackend: 'muse',
      selectedModel: 'muse/default',
      inputValue: 'also inspect muse',
    })

    await act(async () => {
      await result.current.handleSubmit({
        preventDefault: vi.fn(),
      } as unknown as React.FormEvent)
    })

    expect(steerCodexTurn).not.toHaveBeenCalled()
    expect(steerGrokTurn).not.toHaveBeenCalled()
    expect(steerOpencodeTurn).not.toHaveBeenCalled()
    expect(steerPiTurn).not.toHaveBeenCalled()
    expect(steerClaudeTurn).not.toHaveBeenCalled()
    expect(persistEnqueue).toHaveBeenCalled()
    const queued = useChatStore.getState().messageQueues['session-1']
    expect(queued?.map(m => [m.backend, m.model, m.message])).toEqual([
      ['muse', 'muse/default', 'also inspect muse'],
    ])
    expect(sendMessage.mutate).not.toHaveBeenCalled()
  })
})

describe('useMessageSending git diff Add to prompt', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockInvoke.mockResolvedValue(undefined)
    resetInstalledBackendsMock()
    useChatStore.setState({
      activeSessionIds: { 'worktree-1': 'session-1' },
      inputDrafts: { 'session-1': 'existing draft' },
      pendingImages: {},
      pendingFiles: {},
      pendingTextFiles: {},
      pendingSkills: {},
      sendingSessionIds: { 'session-1': true },
      executionModes: { 'session-1': 'yolo' },
      selectedModels: { 'session-1': 'gpt-5.5' },
      executingModes: {},
      errors: {},
      lastSentMessages: {},
      reviewingSessions: {},
      waitingForInputSessionIds: {},
      messageQueues: {},
      approvedTools: {},
      streamingContents: {},
      activeToolCalls: {},
      streamingContentBlocks: {},
      streamingThinkingContent: {},
    })
  })

  it('creates a new current-worktree session and drafts diff comments without sending', async () => {
    const { result, sendMessage, createSession } = renderUseMessageSending()

    await act(async () => {
      await result.current.handleGitDiffAddToPrompt('review this selected line')
    })

    expect(vi.mocked(createSession.mutateAsync)).toHaveBeenCalledWith({
      worktreeId: 'worktree-1',
      worktreePath: '/tmp/worktree',
    })
    expect(useChatStore.getState().activeSessionIds['worktree-1']).toBe(
      'new-session'
    )
    expect(useChatStore.getState().inputDrafts['new-session']).toBe(
      'existing draft\nreview this selected line'
    )
    expect(useChatStore.getState().executionModes['new-session']).toBe('yolo')
    expect(sendMessage.mutate).not.toHaveBeenCalled()
  })
})

describe('useMessageSending Codex auto-steer', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockInvoke.mockResolvedValue(undefined)
    resetInstalledBackendsMock()
    useChatStore.setState({
      inputDrafts: {},
      pendingImages: {},
      pendingFiles: {},
      pendingTextFiles: {},
      pendingSkills: {},
      sendingSessionIds: { 'session-1': true },
      executionModes: {},
      permissionModes: {},
      selectedModels: {},
      executingModes: {},
      errors: {},
      lastSentMessages: {},
      reviewingSessions: {},
      waitingForInputSessionIds: {},
      messageQueues: {},
      approvedTools: {},
      streamingContents: {},
      activeToolCalls: {},
      streamingContentBlocks: {},
      streamingThinkingContent: {},
    })
  })

  it('steers the running codex turn by default', async () => {
    vi.mocked(steerCodexTurn).mockResolvedValue(undefined)
    const { result, sendMessage } = renderUseMessageSending({
      inputValue: 'also check the tests',
    })

    await act(async () => {
      await result.current.handleSubmit({
        preventDefault: vi.fn(),
      } as unknown as React.FormEvent)
    })

    expect(steerCodexTurn).toHaveBeenCalledWith(
      'worktree-1',
      'session-1',
      'also check the tests'
    )
    expect(persistEnqueue).not.toHaveBeenCalled()
    expect(
      useChatStore.getState().messageQueues['session-1'] ?? []
    ).toHaveLength(0)
    expect(sendMessage.mutate).not.toHaveBeenCalled()
  })

  it('steers the running pi turn instead of queueing when auto-steer is enabled', async () => {
    vi.mocked(steerPiTurn).mockResolvedValue(undefined)
    const { result, sendMessage } = renderUseMessageSending({
      selectedBackend: 'pi',
      selectedModel: 'pi/openai-codex/gpt-5.5',
      piAutoSteer: true,
      inputValue: 'also inspect pi',
    })

    await act(async () => {
      await result.current.handleSubmit({
        preventDefault: vi.fn(),
      } as unknown as React.FormEvent)
    })

    expect(steerPiTurn).toHaveBeenCalledWith(
      'worktree-1',
      'session-1',
      'also inspect pi'
    )
    expect(persistEnqueue).not.toHaveBeenCalled()
    expect(
      useChatStore.getState().messageQueues['session-1'] ?? []
    ).toHaveLength(0)
    expect(sendMessage.mutate).not.toHaveBeenCalled()
  })

  it('steers the running grok turn instead of queueing when auto-steer is enabled', async () => {
    vi.mocked(steerGrokTurn).mockResolvedValue(undefined)
    const { result, sendMessage } = renderUseMessageSending({
      selectedBackend: 'grok',
      selectedModel: 'grok/grok-4.5',
      grokAutoSteer: true,
      inputValue: 'also inspect grok',
    })

    await act(async () => {
      await result.current.handleSubmit({
        preventDefault: vi.fn(),
      } as unknown as React.FormEvent)
    })

    expect(steerGrokTurn).toHaveBeenCalledWith(
      'worktree-1',
      'session-1',
      'also inspect grok'
    )
    expect(persistEnqueue).not.toHaveBeenCalled()
    expect(
      useChatStore.getState().messageQueues['session-1'] ?? []
    ).toHaveLength(0)
    expect(sendMessage.mutate).not.toHaveBeenCalled()
  })

  it('steers the running opencode turn when auto-steer is enabled', async () => {
    vi.mocked(steerOpencodeTurn).mockResolvedValue(undefined)
    const { result, sendMessage } = renderUseMessageSending({
      selectedBackend: 'opencode',
      selectedModel: 'opencode/gpt-5.5',
      opencodeAutoSteer: true,
      inputValue: 'also inspect opencode',
    })

    await act(async () => {
      await result.current.handleSubmit({
        preventDefault: vi.fn(),
      } as unknown as React.FormEvent)
    })

    expect(steerOpencodeTurn).toHaveBeenCalledWith(
      'worktree-1',
      '/tmp/worktree',
      'session-1',
      'also inspect opencode'
    )
    expect(persistEnqueue).not.toHaveBeenCalled()
    expect(
      useChatStore.getState().messageQueues['session-1'] ?? []
    ).toHaveLength(0)
    expect(sendMessage.mutate).not.toHaveBeenCalled()
  })

  it('steers codex attachments instead of queueing when auto-steer is enabled', async () => {
    vi.mocked(steerCodexTurn).mockResolvedValue(undefined)
    const { result } = renderUseMessageSending({
      autoSteer: true,
      inputValue: 'please inspect',
    })
    useChatStore.setState({
      pendingImages: {
        'session-1': [
          { id: 'img-1', path: '/tmp/img.png', filename: 'img.png' },
        ],
      },
    })

    await act(async () => {
      await result.current.handleSubmit({
        preventDefault: vi.fn(),
      } as unknown as React.FormEvent)
    })

    expect(steerCodexTurn).toHaveBeenCalledWith(
      'worktree-1',
      'session-1',
      `please inspect

[Image attached: /tmp/img.png - Use the Read tool to view this image]`,
      expect.objectContaining({
        pendingImages: [expect.objectContaining({ path: '/tmp/img.png' })],
      })
    )
    expect(persistEnqueue).not.toHaveBeenCalled()
  })

  it('queues instead of steering when auto-steer is disabled', async () => {
    const { result } = renderUseMessageSending({
      autoSteer: false,
      inputValue: 'also check the tests',
    })

    await act(async () => {
      await result.current.handleSubmit({
        preventDefault: vi.fn(),
      } as unknown as React.FormEvent)
    })

    expect(steerCodexTurn).not.toHaveBeenCalled()
    expect(persistEnqueue).toHaveBeenCalled()
    expect(useChatStore.getState().messageQueues['session-1']).toHaveLength(1)
  })

  it('steers when explicitly requested even if auto-steer is disabled', async () => {
    vi.mocked(steerCodexTurn).mockResolvedValue(undefined)
    const { result } = renderUseMessageSending({
      autoSteer: false,
      inputValue: 'steer this now',
    })

    await act(async () => {
      await result.current.handleSubmit(
        { preventDefault: vi.fn() } as unknown as React.FormEvent,
        { forceSteer: true }
      )
    })

    expect(steerCodexTurn).toHaveBeenCalledWith(
      'worktree-1',
      'session-1',
      'steer this now'
    )
    expect(persistEnqueue).not.toHaveBeenCalled()
  })

  it('queues pi prompts instead of steering when pi auto-steer is disabled', async () => {
    const { result } = renderUseMessageSending({
      selectedBackend: 'pi',
      selectedModel: 'pi/openai-codex/gpt-5.5',
      piAutoSteer: false,
      inputValue: 'also inspect pi',
    })

    await act(async () => {
      await result.current.handleSubmit({
        preventDefault: vi.fn(),
      } as unknown as React.FormEvent)
    })

    expect(steerPiTurn).not.toHaveBeenCalled()
    expect(persistEnqueue).toHaveBeenCalled()
    expect(useChatStore.getState().messageQueues['session-1']).toHaveLength(1)
  })

  it('queues grok prompts instead of steering when grok auto-steer is disabled', async () => {
    const { result } = renderUseMessageSending({
      selectedBackend: 'grok',
      selectedModel: 'grok/grok-4.5',
      grokAutoSteer: false,
      inputValue: 'also inspect grok',
    })

    await act(async () => {
      await result.current.handleSubmit({
        preventDefault: vi.fn(),
      } as unknown as React.FormEvent)
    })

    expect(steerGrokTurn).not.toHaveBeenCalled()
    expect(persistEnqueue).toHaveBeenCalled()
    expect(useChatStore.getState().messageQueues['session-1']).toHaveLength(1)
  })

  it('steers grok prompts with pasted images as path refs', async () => {
    vi.mocked(steerGrokTurn).mockResolvedValue(undefined)
    const { result } = renderUseMessageSending({
      selectedBackend: 'grok',
      selectedModel: 'grok/grok-4.5',
      grokAutoSteer: true,
      inputValue: 'also inspect grok',
    })
    useChatStore.setState({
      pendingImages: {
        'session-1': [
          { id: 'img-1', path: '/tmp/img.png', filename: 'img.png' },
        ],
      },
    })

    await act(async () => {
      await result.current.handleSubmit({
        preventDefault: vi.fn(),
      } as unknown as React.FormEvent)
    })

    expect(steerGrokTurn).toHaveBeenCalledWith(
      'worktree-1',
      'session-1',
      expect.stringContaining(
        '[Image attached: /tmp/img.png - Use the Read tool to view this image]'
      )
    )
    expect(persistEnqueue).not.toHaveBeenCalled()
  })

  it('steers grok prompts with pasted text files as path refs', async () => {
    vi.mocked(steerGrokTurn).mockResolvedValue(undefined)
    const { result } = renderUseMessageSending({
      selectedBackend: 'grok',
      selectedModel: 'grok/grok-4.5',
      grokAutoSteer: true,
      inputValue: 'check this paste',
    })
    useChatStore.setState({
      pendingTextFiles: {
        'session-1': [
          {
            id: 'txt-1',
            path: '/tmp/pasted-texts/paste-1.txt',
            filename: 'paste-1.txt',
            content: 'hello',
            size: 5,
          },
        ],
      },
    })

    await act(async () => {
      await result.current.handleSubmit({
        preventDefault: vi.fn(),
      } as unknown as React.FormEvent)
    })

    expect(steerGrokTurn).toHaveBeenCalledWith(
      'worktree-1',
      'session-1',
      expect.stringContaining(
        '[Text file attached: /tmp/pasted-texts/paste-1.txt - Use the Read tool to view this file]'
      )
    )
    expect(persistEnqueue).not.toHaveBeenCalled()
  })

  it('steers grok prompts with file @-mentions instead of queueing', async () => {
    vi.mocked(steerGrokTurn).mockResolvedValue(undefined)
    const { result } = renderUseMessageSending({
      selectedBackend: 'grok',
      selectedModel: 'grok/grok-4.5',
      grokAutoSteer: true,
      inputValue:
        'i dont think we need to change the @AppServiceProvider.php as it worked before without it',
    })
    useChatStore.setState({
      pendingFiles: {
        'session-1': [
          {
            id: 'file-1',
            relativePath: 'app/Providers/AppServiceProvider.php',
            extension: 'php',
            isDirectory: false,
          },
        ],
      },
    })

    await act(async () => {
      await result.current.handleSubmit({
        preventDefault: vi.fn(),
      } as unknown as React.FormEvent)
    })

    expect(steerGrokTurn).toHaveBeenCalledWith(
      'worktree-1',
      'session-1',
      expect.stringContaining(
        '[File: app/Providers/AppServiceProvider.php - Use the Read tool to view this file]'
      )
    )
    expect(persistEnqueue).not.toHaveBeenCalled()
    expect(
      useChatStore.getState().messageQueues['session-1'] ?? []
    ).toHaveLength(0)
  })

  it('queues opencode prompts instead of steering when opencode auto-steer is disabled', async () => {
    const { result } = renderUseMessageSending({
      selectedBackend: 'opencode',
      selectedModel: 'opencode/gpt-5.5',
      opencodeAutoSteer: false,
      inputValue: 'also inspect opencode',
    })

    await act(async () => {
      await result.current.handleSubmit({
        preventDefault: vi.fn(),
      } as unknown as React.FormEvent)
    })

    expect(steerOpencodeTurn).not.toHaveBeenCalled()
    expect(persistEnqueue).toHaveBeenCalled()
    expect(useChatStore.getState().messageQueues['session-1']).toHaveLength(1)
  })

  it('steers the running claude turn when claude steering is enabled', async () => {
    vi.mocked(steerClaudeTurn).mockResolvedValue(undefined)
    const { result, sendMessage } = renderUseMessageSending({
      selectedBackend: 'claude',
      claudeAutoSteer: true,
      inputValue: 'also run echo STEERED',
    })

    await act(async () => {
      await result.current.handleSubmit({
        preventDefault: vi.fn(),
      } as unknown as React.FormEvent)
    })

    expect(steerClaudeTurn).toHaveBeenCalledWith(
      'worktree-1',
      'session-1',
      'also run echo STEERED'
    )
    expect(persistEnqueue).not.toHaveBeenCalled()
    expect(sendMessage.mutate).not.toHaveBeenCalled()
  })

  it('queues claude prompts when claude steering is disabled, even with forceSteer', async () => {
    const { result } = renderUseMessageSending({
      selectedBackend: 'claude',
      claudeAutoSteer: false,
      inputValue: 'wait for it',
    })

    await act(async () => {
      await result.current.handleSubmit(
        { preventDefault: vi.fn() } as unknown as React.FormEvent,
        { forceSteer: true }
      )
    })

    expect(steerClaudeTurn).not.toHaveBeenCalled()
    expect(persistEnqueue).toHaveBeenCalled()
    expect(useChatStore.getState().messageQueues['session-1']).toHaveLength(1)
  })

  it('queues claude prompts with forceQueue even when claude steering is enabled', async () => {
    const { result } = renderUseMessageSending({
      selectedBackend: 'claude',
      claudeAutoSteer: true,
      inputValue: 'run this after',
    })

    await act(async () => {
      await result.current.handleSubmit(
        { preventDefault: vi.fn() } as unknown as React.FormEvent,
        { forceQueue: true }
      )
    })

    expect(steerClaudeTurn).not.toHaveBeenCalled()
    // noSteer keeps the backend queue drain from steering it anyway
    expect(vi.mocked(persistEnqueue).mock.calls[0]?.[3]).toMatchObject({
      noSteer: true,
    })
    expect(useChatStore.getState().messageQueues['session-1']).toHaveLength(1)
  })

  it('steers claude prompts with attachments as path refs', async () => {
    vi.mocked(steerClaudeTurn).mockResolvedValue(undefined)
    const { result } = renderUseMessageSending({
      selectedBackend: 'claude',
      claudeAutoSteer: true,
      inputValue: 'look at this',
    })
    useChatStore.setState({
      pendingImages: {
        'session-1': [
          { id: 'img-1', path: '/tmp/img.png', filename: 'img.png' },
        ],
      },
    })

    await act(async () => {
      await result.current.handleSubmit({
        preventDefault: vi.fn(),
      } as unknown as React.FormEvent)
    })

    expect(steerClaudeTurn).toHaveBeenCalledTimes(1)
    expect(vi.mocked(steerClaudeTurn).mock.calls[0]?.[2]).toContain(
      '/tmp/img.png'
    )
    expect(persistEnqueue).not.toHaveBeenCalled()
  })

  it('falls back to queueing when claude steering fails', async () => {
    vi.mocked(steerClaudeTurn).mockRejectedValue(
      new Error('Claude run is not steerable')
    )
    const { result } = renderUseMessageSending({
      selectedBackend: 'claude',
      claudeAutoSteer: true,
      inputValue: 'also check the tests',
    })

    await act(async () => {
      await result.current.handleSubmit({
        preventDefault: vi.fn(),
      } as unknown as React.FormEvent)
    })

    expect(steerClaudeTurn).toHaveBeenCalled()
    expect(persistEnqueue).toHaveBeenCalled()
    expect(useChatStore.getState().messageQueues['session-1']).toHaveLength(1)
  })

  it('falls back to queueing when steering fails', async () => {
    vi.mocked(steerCodexTurn).mockRejectedValue(new Error('turn ended'))
    const { result } = renderUseMessageSending({
      autoSteer: true,
      inputValue: 'also check the tests',
    })

    await act(async () => {
      await result.current.handleSubmit({
        preventDefault: vi.fn(),
      } as unknown as React.FormEvent)
    })

    expect(steerCodexTurn).toHaveBeenCalled()
    expect(persistEnqueue).toHaveBeenCalled()
    expect(useChatStore.getState().messageQueues['session-1']).toHaveLength(1)
  })
})
