import { createElement, type PropsWithChildren } from 'react'
import { renderHook, waitFor } from '@testing-library/react'
import { serverConnectionManager } from '@/lib/server-connections'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { toast } from 'sonner'
import useStreamingEvents, {
  formatBackendRetryToast,
} from './useStreamingEvents'
import { useChatStore } from '@/store/chat-store'
import { hydrateRunningSnapshot } from '@/lib/hydrate-running-snapshot'
import { preferencesQueryKeys } from '@/services/preferences'
import {
  SEND_MESSAGE_MUTATION_KEY,
  beginOwnSend,
  resetSendTracking,
} from '@/services/chat'
import type { AppPreferences } from '@/types/preferences'

const {
  mockInvoke,
  mockInvokeForServer,
  mockIsNativeApp,
  mockConnectedServerIds,
  mockListen,
  mockSaveWorktreePr,
  mockPlayNotificationSound,
  registeredListeners,
  mockNotifyIfBackground,
  mockNotifySessionNeedsAttention,
} = vi.hoisted(() => ({
  mockInvoke: vi.fn().mockResolvedValue(undefined),
  mockInvokeForServer: vi.fn(),
  mockIsNativeApp: vi.fn(() => false),
  mockConnectedServerIds: vi.fn(() => [] as string[]),
  mockListen: vi.fn(),
  mockSaveWorktreePr: vi.fn(),
  mockPlayNotificationSound: vi.fn(),
  registeredListeners: new Map<string, (event: { payload: unknown }) => void>(),
  mockNotifyIfBackground: vi.fn(),
  mockNotifySessionNeedsAttention: vi.fn(),
}))

vi.mock('@/lib/transport', () => ({
  invoke: mockInvoke,
  invokeForServer: mockInvokeForServer,
  listen: mockListen,
  useWsConnectionStatus: () => true,
}))

vi.mock('@/lib/environment', async importOriginal => ({
  ...(await importOriginal<object>()),
  isNativeApp: mockIsNativeApp,
}))

vi.mock('@/services/run-states', () => ({
  connectedServerIds: mockConnectedServerIds,
}))

vi.mock('@/lib/sounds', () => ({
  playNotificationSound: mockPlayNotificationSound,
}))

vi.mock('@/lib/session-notifications', async () => {
  const actual = await vi.importActual('@/lib/session-notifications')
  return {
    ...actual,
    notifyIfBackground: mockNotifyIfBackground,
    notifySessionNeedsAttention: mockNotifySessionNeedsAttention,
  }
})

vi.mock('@/services/projects', () => ({
  isTauri: () => true,
  saveWorktreePr: mockSaveWorktreePr,
  projectsQueryKeys: {
    all: ['projects'],
    list: () => ['projects'],
  },
}))

function seedWaitingSoundPrefs(
  queryClient: QueryClient,
  waitingSound: AppPreferences['waiting_sound'] = 'workwork'
) {
  queryClient.setQueryData(preferencesQueryKeys.preferences(), {
    waiting_sound: waitingSound,
    web_access_sounds_enabled: true,
    desktop_notifications_enabled: false,
  } as AppPreferences)
}

function createQueryClient() {
  return new QueryClient({
    defaultOptions: {
      queries: { retry: false },
      mutations: { retry: false },
    },
  })
}

function createWrapper(queryClient: QueryClient) {
  return function Wrapper({ children }: PropsWithChildren) {
    return createElement(QueryClientProvider, { client: queryClient }, children)
  }
}

function setupListenMock() {
  vi.clearAllMocks()
  registeredListeners.clear()
  resetSendTracking()
  mockInvoke.mockImplementation((command: string) =>
    command === 'list_pending_wakeups'
      ? Promise.resolve([])
      : Promise.resolve(undefined)
  )

  mockListen.mockImplementation(
    (eventName: string, callback: (event: { payload: unknown }) => void) => {
      registeredListeners.set(eventName, callback)
      return Promise.resolve(() => {
        registeredListeners.delete(eventName)
      })
    }
  )
}

describe('useStreamingEvents pending wakeups', () => {
  beforeEach(() => {
    setupListenMock()
    useChatStore.setState({
      scheduledWakeups: {},
      scheduledWakeupSessionIds: {},
    })
  })

  afterEach(() => {
    mockIsNativeApp.mockReturnValue(false)
    mockConnectedServerIds.mockReturnValue([])
  })

  const entry = (toolCallId: string, sessionId: string) => ({
    session_id: sessionId,
    worktree_id: 'wt',
    wakeup: {
      fire_at_unix: 2,
      scheduled_at_unix: 1,
      delay_seconds: 1,
      prompt: 'p',
      reason: 'r',
      tool_call_id: toolCallId,
    },
  })

  it('native asks each connected server and scopes remote session ids', async () => {
    mockIsNativeApp.mockReturnValue(true)
    mockConnectedServerIds.mockReturnValue(['local', 'srv'])
    mockInvokeForServer.mockImplementation(async (serverId: string) =>
      serverId === 'local'
        ? [entry('tool-local', 'session-local')]
        : [entry('tool-remote', 'session-remote')]
    )
    const queryClient = createQueryClient()

    renderHook(() => useStreamingEvents({ queryClient }), {
      wrapper: createWrapper(queryClient),
    })

    await waitFor(() =>
      expect(useChatStore.getState().scheduledWakeupSessionIds).toEqual({
        'tool-local': 'session-local',
        'tool-remote': 'srv:session-remote',
      })
    )
    expect(mockInvoke).not.toHaveBeenCalledWith('list_pending_wakeups')
  })

  it('native asks a server that comes online after mount, once', async () => {
    mockIsNativeApp.mockReturnValue(true)
    mockConnectedServerIds.mockReturnValue([])
    let notify: (() => void) | undefined
    const subscribe = vi
      .spyOn(serverConnectionManager, 'subscribe')
      .mockImplementation(callback => {
        notify = callback
        return () => undefined
      })
    mockInvokeForServer.mockImplementation(async () => [
      entry('tool-remote', 'session-remote'),
    ])
    const queryClient = createQueryClient()

    try {
      renderHook(() => useStreamingEvents({ queryClient }), {
        wrapper: createWrapper(queryClient),
      })
      expect(mockInvokeForServer).not.toHaveBeenCalled()

      mockConnectedServerIds.mockReturnValue(['srv'])
      notify?.()
      notify?.()

      await waitFor(() =>
        expect(useChatStore.getState().scheduledWakeupSessionIds).toEqual({
          'tool-remote': 'srv:session-remote',
        })
      )
      expect(mockInvokeForServer).toHaveBeenCalledTimes(1)
    } finally {
      subscribe.mockRestore()
    }
  })
})

describe('useStreamingEvents sending mode sync', () => {
  beforeEach(() => {
    setupListenMock()
    useChatStore.setState({
      sendingSessionIds: {},
      executingModes: {},
      waitingForInputSessionIds: {},
      reviewingSessions: {},
      pendingPermissionDenials: {},
      deniedMessageContext: {},
    })
  })

  it('shows only the prompt the backend started while the next prompt stays queued', async () => {
    const queryClient = createQueryClient()
    const first = {
      id: 'first',
      message: 'first queued prompt',
      pendingImages: [],
      pendingFiles: [],
      pendingSkills: [],
      pendingTextFiles: [],
      model: 'gpt-6-sol-fast',
      provider: null,
      executionMode: 'yolo' as const,
      thinkingLevel: 'off' as const,
      queuedAt: 1,
    }
    const second = { ...first, id: 'second', message: 'second queued prompt' }
    queryClient.setQueryData(['chat', 'session', 'session-1'], {
      id: 'session-1',
      messages: [],
    })
    useChatStore.setState({
      messageQueues: {
        'session-1': [first, second],
      },
    })

    renderHook(() => useStreamingEvents({ queryClient }), {
      wrapper: createWrapper(queryClient),
    })
    await waitFor(() =>
      expect(registeredListeners.has('chat:sending')).toBe(true)
    )

    // Rust removes the first prompt from its queue, then reports the exact
    // prompt that it started. The second prompt remains queued.
    useChatStore.setState({
      messageQueues: {
        'session-1': [second],
      },
    })
    registeredListeners.get('chat:sending')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        user_message: 'first queued prompt',
        execution_mode: 'yolo',
      },
    })

    expect(
      queryClient
        .getQueryData<{
          messages: { content: string }[]
        }>(['chat', 'session', 'session-1'])
        ?.messages.map(message => message.content)
    ).toEqual(['first queued prompt'])
    expect(
      useChatStore
        .getState()
        .messageQueues['session-1']?.map(message => message.id)
    ).toEqual(['second'])
  })

  it('flushes live output when the webview does not run animation frames', async () => {
    vi.stubGlobal(
      'requestAnimationFrame',
      vi.fn(() => 1)
    )
    vi.stubGlobal('cancelAnimationFrame', vi.fn())

    const queryClient = createQueryClient()
    renderHook(() => useStreamingEvents({ queryClient }), {
      wrapper: createWrapper(queryClient),
    })

    await waitFor(() =>
      expect(registeredListeners.has('chat:chunk')).toBe(true)
    )

    registeredListeners.get('chat:chunk')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        content: 'Visible without changing sessions.',
        run_id: 'run-1',
      },
    })

    await waitFor(() =>
      expect(useChatStore.getState().streamingContents['session-1']).toBe(
        'Visible without changing sessions.'
      )
    )
  })

  it('uses the execution mode of a turn started through Jean MCP', async () => {
    const queryClient = createQueryClient()
    renderHook(() => useStreamingEvents({ queryClient }), {
      wrapper: createWrapper(queryClient),
    })

    await waitFor(() =>
      expect(registeredListeners.has('chat:sending')).toBe(true)
    )

    registeredListeners.get('chat:sending')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        user_message: 'run this now',
        execution_mode: 'yolo',
      },
    })

    const state = useChatStore.getState()
    expect(state.sendingSessionIds['session-1']).toBe(true)
    expect(state.executingModes['session-1']).toBe('yolo')
  })

  it('clears old Claude denials when a new prompt starts', async () => {
    const queryClient = createQueryClient()
    queryClient.setQueryData(['chat', 'session', 'session-1'], {
      id: 'session-1',
      messages: [],
      pending_permission_denials: [{ tool_use_id: 'old-denial' }],
    })
    useChatStore.setState({
      pendingPermissionDenials: {
        'session-1': [
          {
            tool_name: 'Bash',
            tool_use_id: 'old-denial',
            tool_input: {},
          },
        ],
      },
    })
    renderHook(() => useStreamingEvents({ queryClient }), {
      wrapper: createWrapper(queryClient),
    })
    await waitFor(() =>
      expect(registeredListeners.has('chat:sending')).toBe(true)
    )

    registeredListeners.get('chat:sending')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        user_message: 'new prompt',
        execution_mode: 'yolo',
      },
    })

    expect(
      useChatStore.getState().pendingPermissionDenials['session-1']
    ).toBeUndefined()
    expect(
      queryClient.getQueryData<{ pending_permission_denials: unknown[] }>([
        'chat',
        'session',
        'session-1',
      ])?.pending_permission_denials
    ).toEqual([])
  })

  it('drops the paused question tool state when another client starts a turn (#779)', async () => {
    const queryClient = createQueryClient()
    queryClient.setQueryData(['chat', 'session', 'session-1'], {
      id: 'session-1',
      name: 'Test',
      order: 0,
      created_at: 1,
      updated_at: 1,
      messages: [],
    })
    // Paused on an AskUserQuestion; this client is NOT the sender
    // (sendingSessionIds is empty), e.g. web access / queue / MCP.
    useChatStore.setState({
      sendingSessionIds: {},
      waitingForInputSessionIds: { 'session-1': true },
      answeredQuestions: {},
      streamingContents: {},
      activeToolCalls: {
        'session-1': [
          {
            id: 'old-question',
            name: 'AskUserQuestion',
            input: { questions: [] },
          },
        ],
        'session-2': [{ id: 'other-tool', name: 'Bash', input: {} }],
      },
      streamingContentBlocks: {
        'session-1': [
          { type: 'text', text: 'Which option?' },
          { type: 'tool_use', tool_call_id: 'old-question' },
        ],
        'session-2': [{ type: 'tool_use', tool_call_id: 'other-tool' }],
      },
    })
    renderHook(() => useStreamingEvents({ queryClient }), {
      wrapper: createWrapper(queryClient),
    })
    await waitFor(() => expect(registeredListeners.has('chat:done')).toBe(true))

    registeredListeners.get('chat:sending')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        user_message: 'answer from another client',
        execution_mode: 'build',
      },
    })

    let state = useChatStore.getState()
    expect(state.waitingForInputSessionIds['session-1']).toBeUndefined()
    expect(state.activeToolCalls['session-1']).toBeUndefined()
    expect(state.streamingContentBlocks['session-1']).toBeUndefined()
    // Other sessions untouched
    expect(state.activeToolCalls['session-2']).toHaveLength(1)
    expect(state.streamingContentBlocks['session-2']).toHaveLength(1)

    // New turn finishes without asking anything: the old question must not
    // pause the session again or be baked into the new assistant message.
    useChatStore.setState({
      streamingContents: { 'session-1': 'Done.' },
      streamingContentBlocks: {
        ...useChatStore.getState().streamingContentBlocks,
        'session-1': [{ type: 'text', text: 'Done.' }],
      },
    })
    registeredListeners.get('chat:done')?.({
      payload: { session_id: 'session-1', worktree_id: 'worktree-1' },
    })

    state = useChatStore.getState()
    expect(state.waitingForInputSessionIds['session-1']).toBeUndefined()
    expect(state.activeToolCalls['session-1'] ?? []).toEqual([])
    const messages =
      queryClient.getQueryData<{
        messages: { role: string; tool_calls?: { id: string }[] }[]
      }>(['chat', 'session', 'session-1'])?.messages ?? []
    expect(
      messages.some(message =>
        message.tool_calls?.some(tool => tool.id === 'old-question')
      )
    ).toBe(false)
  })
})

describe('useStreamingEvents sidebar Inbox refresh', () => {
  beforeEach(() => {
    setupListenMock()
  })

  it.each(['chat:done', 'chat:error'])(
    'marks the cached Inbox rows stale on %s',
    async eventName => {
      const queryClient = createQueryClient()
      const recentKey = ['recent-worktrees', 'project-1', 20, []]
      queryClient.setQueryData(recentKey, {
        items: [{ session: { id: 'session-1', last_run_status: 'running' } }],
        total: 1,
      })
      renderHook(() => useStreamingEvents({ queryClient }), {
        wrapper: createWrapper(queryClient),
      })
      await waitFor(() => expect(registeredListeners.has(eventName)).toBe(true))
      expect(queryClient.getQueryState(recentKey)?.isInvalidated).toBe(false)

      registeredListeners.get(eventName)?.({
        payload: {
          session_id: 'session-1',
          worktree_id: 'worktree-1',
          error: 'boom',
        },
      })

      expect(queryClient.getQueryState(recentKey)?.isInvalidated).toBe(true)
    }
  )

  it.each([
    ['chat:cancelled', 'cancelled'],
    ['chat:done', 'completed'],
    ['chat:error', 'crashed'],
    ['chat:sending', 'running'],
  ])(
    'shows the new status on %s before any refetch ends',
    async (eventName, expected) => {
      const queryClient = createQueryClient()
      const recentKey = ['recent-worktrees', 'project-1', 20, []]
      const row = (id: string, status: string) => ({
        session: { id, last_run_status: status, waiting_for_input: true },
      })
      const before = expected === 'running' ? 'completed' : 'running'
      const stale = {
        items: [row('session-1', before), row('session-2', 'running')],
        total: 2,
      }
      queryClient.setQueryData(recentKey, stale)
      useChatStore.setState({
        sendingSessionIds: {},
        sendStartedAt: {},
        waitingForInputSessionIds: {},
        runStateVersions: {},
        worktreePaths: { 'worktree-1': '/tmp/worktree' },
      })
      // The follow-up state save never answers, as on a slow server.
      mockInvoke.mockImplementation(() => new Promise(() => undefined))
      renderHook(() => useStreamingEvents({ queryClient }), {
        wrapper: createWrapper(queryClient),
      })
      await waitFor(() => expect(registeredListeners.has(eventName)).toBe(true))

      // A list load that read the old status is still in flight.
      let finishStaleLoad: (value: typeof stale) => void = () => undefined
      const staleLoad = queryClient
        .fetchQuery({
          queryKey: recentKey,
          queryFn: () =>
            new Promise<typeof stale>(resolve => {
              finishStaleLoad = resolve
            }),
          staleTime: 0,
        })
        .catch(() => undefined)

      registeredListeners.get(eventName)?.({
        payload: {
          session_id: 'session-1',
          worktree_id: 'worktree-1',
          emitted_at_ms: Date.now(),
          error: 'boom',
        },
      })
      finishStaleLoad(stale)
      await staleLoad

      const items = queryClient.getQueryData<typeof stale>(recentKey)?.items
      expect(items?.[0]?.session).toMatchObject({
        last_run_status: expected,
        waiting_for_input: false,
      })
      expect(items?.[1]).toBe(stale.items[1])
    }
  )
})

describe('useStreamingEvents Codex MCP elicitation', () => {
  beforeEach(() => {
    setupListenMock()
    mockPlayNotificationSound.mockClear()

    useChatStore.setState({
      enabledMcpServers: {},
      pendingCodexMcpElicitationRequests: {},
      waitingForInputSessionIds: {},
      worktreePaths: {},
    })
  })

  it('auto-accepts Codex MCP elicitation when server is enabled for the session', async () => {
    const queryClient = createQueryClient()
    const wrapper = createWrapper(queryClient)

    useChatStore.setState({
      enabledMcpServers: {
        'session-1': ['notion'],
      },
    })

    renderHook(() => useStreamingEvents({ queryClient }), { wrapper })

    await waitFor(() =>
      expect(
        registeredListeners.has('chat:codex_mcp_elicitation_request')
      ).toBe(true)
    )

    registeredListeners.get('chat:codex_mcp_elicitation_request')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        request: {
          rpc_id: 42,
          server_name: 'notion',
          message: 'Need auth',
          mode: 'url',
          url: 'https://example.com',
        },
      },
    })

    await waitFor(() =>
      expect(mockInvoke).toHaveBeenCalledWith('respond_codex_mcp_elicitation', {
        sessionId: 'session-1',
        rpcId: 42,
        action: 'accept',
      })
    )

    expect(
      useChatStore.getState().pendingCodexMcpElicitationRequests['session-1'] ??
        []
    ).toEqual([])
    expect(useChatStore.getState().waitingForInputSessionIds['session-1']).toBe(
      undefined
    )
  })

  it('queues Codex MCP elicitation when server is not enabled for the session', async () => {
    const queryClient = createQueryClient()
    seedWaitingSoundPrefs(queryClient)
    const wrapper = createWrapper(queryClient)

    renderHook(() => useStreamingEvents({ queryClient }), { wrapper })

    await waitFor(() =>
      expect(
        registeredListeners.has('chat:codex_mcp_elicitation_request')
      ).toBe(true)
    )

    registeredListeners.get('chat:codex_mcp_elicitation_request')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        request: {
          rpc_id: 99,
          server_name: 'notion',
          message: 'Need auth',
          mode: 'url',
          url: 'https://example.com',
        },
      },
    })

    await waitFor(() =>
      expect(
        useChatStore.getState().pendingCodexMcpElicitationRequests['session-1']
      ).toEqual([
        {
          rpc_id: 99,
          server_name: 'notion',
          message: 'Need auth',
          mode: 'url',
          url: 'https://example.com',
        },
      ])
    )

    expect(mockInvoke).not.toHaveBeenCalledWith(
      'respond_codex_mcp_elicitation',
      expect.anything()
    )
    expect(useChatStore.getState().waitingForInputSessionIds['session-1']).toBe(
      true
    )
    expect(mockPlayNotificationSound).toHaveBeenCalledWith('workwork', {
      webAccessSoundsEnabled: true,
    })
  })

  it('does not play waiting sound when MCP elicitation is auto-accepted', async () => {
    const queryClient = createQueryClient()
    seedWaitingSoundPrefs(queryClient)
    const wrapper = createWrapper(queryClient)

    useChatStore.setState({
      enabledMcpServers: {
        'session-1': ['notion'],
      },
    })

    renderHook(() => useStreamingEvents({ queryClient }), { wrapper })

    await waitFor(() =>
      expect(
        registeredListeners.has('chat:codex_mcp_elicitation_request')
      ).toBe(true)
    )

    registeredListeners.get('chat:codex_mcp_elicitation_request')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        request: {
          rpc_id: 42,
          server_name: 'notion',
          message: 'Need auth',
          mode: 'url',
          url: 'https://example.com',
        },
      },
    })

    await waitFor(() =>
      expect(mockInvoke).toHaveBeenCalledWith('respond_codex_mcp_elicitation', {
        sessionId: 'session-1',
        rpcId: 42,
        action: 'accept',
      })
    )

    expect(mockPlayNotificationSound).not.toHaveBeenCalled()
  })
})

describe('useStreamingEvents mid-run waiting sounds', () => {
  beforeEach(() => {
    setupListenMock()
    mockPlayNotificationSound.mockClear()

    useChatStore.setState({
      pendingCodexPermissionRequests: {},
      pendingCodexCommandApprovalRequests: {},
      pendingCodexUserInputRequests: {},
      pendingCodexDynamicToolCallRequests: {},
      waitingForInputSessionIds: {},
      activeToolCalls: {},
      streamingContentBlocks: {},
      worktreePaths: { 'worktree-1': '/tmp/worktree' },
    })
  })

  it('plays waiting sound on Codex permission request', async () => {
    const queryClient = createQueryClient()
    seedWaitingSoundPrefs(queryClient)
    const wrapper = createWrapper(queryClient)

    renderHook(() => useStreamingEvents({ queryClient }), { wrapper })

    await waitFor(() =>
      expect(registeredListeners.has('chat:codex_permission_request')).toBe(
        true
      )
    )

    registeredListeners.get('chat:codex_permission_request')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        request: {
          request_id: 'perm-1',
          permissions: ['network'],
        },
      },
    })

    expect(useChatStore.getState().waitingForInputSessionIds['session-1']).toBe(
      true
    )
    expect(mockPlayNotificationSound).toHaveBeenCalledWith('workwork', {
      webAccessSoundsEnabled: true,
    })
  })

  it('plays waiting sound on Codex command approval request', async () => {
    const queryClient = createQueryClient()
    seedWaitingSoundPrefs(queryClient, 'jobsdone')
    const wrapper = createWrapper(queryClient)

    renderHook(() => useStreamingEvents({ queryClient }), { wrapper })

    await waitFor(() =>
      expect(
        registeredListeners.has('chat:codex_command_approval_request')
      ).toBe(true)
    )

    registeredListeners.get('chat:codex_command_approval_request')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        request: {
          request_id: 'cmd-1',
          command: 'rm -rf /',
        },
      },
    })

    expect(mockPlayNotificationSound).toHaveBeenCalledWith('jobsdone', {
      webAccessSoundsEnabled: true,
    })
  })

  it('removes only the resolved Devin permission and preserves newer requests', async () => {
    const queryClient = createQueryClient()
    const wrapper = createWrapper(queryClient)
    renderHook(() => useStreamingEvents({ queryClient }), { wrapper })
    await waitFor(() =>
      expect(registeredListeners.has('chat:devin_permission_resolved')).toBe(
        true
      )
    )
    const request = (rpc_id: number) => ({
      rpc_id,
      item_id: 'tool',
      thread_id: 'thread',
      turn_id: '',
    })
    useChatStore
      .getState()
      .setPendingCodexCommandApprovalRequests('session-1', [
        request(100),
        request(101),
      ])
    useChatStore.getState().setWaitingForInput('session-1', true)
    const resolve = (rpc_id: number) =>
      registeredListeners.get('chat:devin_permission_resolved')?.({
        payload: { session_id: 'session-1', worktree_id: 'worktree-1', rpc_id },
      })
    resolve(100)
    expect(
      useChatStore
        .getState()
        .getPendingCodexCommandApprovalRequests('session-1')
        .map(item => item.rpc_id)
    ).toEqual([101])
    expect(useChatStore.getState().waitingForInputSessionIds['session-1']).toBe(
      true
    )
    resolve(100)
    expect(useChatStore.getState().waitingForInputSessionIds['session-1']).toBe(
      true
    )
    resolve(101)
    expect(
      useChatStore
        .getState()
        .getPendingCodexCommandApprovalRequests('session-1')
    ).toEqual([])
    expect(
      useChatStore.getState().waitingForInputSessionIds['session-1']
    ).toBeFalsy()
  })

  it('plays waiting sound on Codex dynamic tool call request', async () => {
    const queryClient = createQueryClient()
    seedWaitingSoundPrefs(queryClient)
    const wrapper = createWrapper(queryClient)

    renderHook(() => useStreamingEvents({ queryClient }), { wrapper })

    await waitFor(() =>
      expect(
        registeredListeners.has('chat:codex_dynamic_tool_call_request')
      ).toBe(true)
    )

    registeredListeners.get('chat:codex_dynamic_tool_call_request')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        request: {
          request_id: 'tool-1',
          tool_name: 'custom_tool',
        },
      },
    })

    expect(mockPlayNotificationSound).toHaveBeenCalledWith('workwork', {
      webAccessSoundsEnabled: true,
    })
  })

  it('plays waiting sound once for a new Codex user input request', async () => {
    const queryClient = createQueryClient()
    seedWaitingSoundPrefs(queryClient)
    const wrapper = createWrapper(queryClient)

    renderHook(() => useStreamingEvents({ queryClient }), { wrapper })

    await waitFor(() =>
      expect(registeredListeners.has('chat:codex_user_input_request')).toBe(
        true
      )
    )

    const event = {
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        request: {
          rpc_id: 42,
          item_id: 'question-1',
          questions: [
            {
              id: 'model',
              question: 'How should I continue?',
              options: [{ label: 'Wait' }, { label: 'Use Codex' }],
            },
          ],
        },
      },
    }
    const listener = registeredListeners.get('chat:codex_user_input_request')
    listener?.(event)
    listener?.(event)

    expect(mockPlayNotificationSound).toHaveBeenCalledTimes(1)
    expect(mockPlayNotificationSound).toHaveBeenCalledWith('workwork', {
      webAccessSoundsEnabled: true,
    })
  })

  it('does not play when waiting_sound is none', async () => {
    const queryClient = createQueryClient()
    seedWaitingSoundPrefs(queryClient, 'none')
    const wrapper = createWrapper(queryClient)

    renderHook(() => useStreamingEvents({ queryClient }), { wrapper })

    await waitFor(() =>
      expect(registeredListeners.has('chat:codex_permission_request')).toBe(
        true
      )
    )

    registeredListeners.get('chat:codex_permission_request')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        request: {
          request_id: 'perm-1',
          permissions: ['network'],
        },
      },
    })

    expect(mockPlayNotificationSound).toHaveBeenCalledWith('none', {
      webAccessSoundsEnabled: true,
    })
  })
})

describe('useStreamingEvents Codex user input', () => {
  beforeEach(() => {
    setupListenMock()
    mockPlayNotificationSound.mockClear()

    useChatStore.setState({
      pendingCodexUserInputRequests: {},
      waitingForInputSessionIds: {},
      activeToolCalls: {},
      streamingContentBlocks: {},
      worktreePaths: { 'worktree-1': '/tmp/worktree' },
    })
  })

  it('upserts a repeated request instead of rendering a second prompt', async () => {
    const queryClient = createQueryClient()
    const wrapper = createWrapper(queryClient)

    renderHook(() => useStreamingEvents({ queryClient }), { wrapper })

    await waitFor(() =>
      expect(registeredListeners.has('chat:codex_user_input_request')).toBe(
        true
      )
    )

    const event = {
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        request: {
          rpc_id: 42,
          item_id: 'question-1',
          questions: [
            {
              id: 'model',
              question: 'How should I continue?',
              options: [{ label: 'Wait' }, { label: 'Use Codex' }],
            },
          ],
        },
      },
    }
    const listener = registeredListeners.get('chat:codex_user_input_request')
    listener?.(event)
    listener?.(event)

    expect(
      useChatStore.getState().pendingCodexUserInputRequests['session-1']
    ).toHaveLength(1)
    expect(useChatStore.getState().activeToolCalls['session-1']).toHaveLength(1)
    expect(useChatStore.getState().streamingContentBlocks['session-1']).toEqual(
      [{ type: 'tool_use', tool_call_id: 'question-1' }]
    )
  })
})

describe('useStreamingEvents cancellation sanitization', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    registeredListeners.clear()
    resetSendTracking()

    mockListen.mockImplementation(
      (eventName: string, callback: (event: { payload: unknown }) => void) => {
        registeredListeners.set(eventName, callback)
        return Promise.resolve(() => {
          registeredListeners.delete(eventName)
        })
      }
    )

    useChatStore.setState({
      streamingContents: {},
      streamingContentBlocks: {},
      streamingReplayContentBlocks: {},
      streamingThinkingContent: {},
      activeToolCalls: {},
      sendingSessionIds: {},
      sendStartedAt: {},
      sessionWorktreeMap: {},
      worktreePaths: {},
      messageQueues: {},
      lastSentMessages: {},
      compactingSessions: {},
    })
  })

  afterEach(() => {
    vi.unstubAllGlobals()
  })

  it('does not park a plain plan completion when prompts are queued', async () => {
    const queryClient = createQueryClient()
    const wrapper = createWrapper(queryClient)

    queryClient.setQueryData(['chat', 'session', 'session-1'], {
      id: 'session-1',
      name: 'Test',
      order: 0,
      created_at: 1,
      updated_at: 1,
      messages: [
        {
          id: 'user-1',
          session_id: 'session-1',
          role: 'user',
          content: 'hello',
          timestamp: 1,
          tool_calls: [],
        },
      ],
    })
    queryClient.setQueryData(['chat', 'sessions', 'worktree-1'], {
      worktree_id: 'worktree-1',
      sessions: [
        {
          id: 'session-1',
          name: 'Test',
          order: 0,
          created_at: 1,
          updated_at: 1,
          messages: [],
        },
      ],
    })
    useChatStore.setState({
      streamingContents: { 'session-1': 'Hello. What would you like to do?' },
      streamingContentBlocks: {
        'session-1': [
          { type: 'text', text: 'Hello. What would you like to do?' },
        ],
      },
      sendingSessionIds: { 'session-1': true },
      sendStartedAt: { 'session-1': 1000 },
      sessionWorktreeMap: { 'session-1': 'worktree-1' },
      worktreePaths: { 'worktree-1': '/tmp/worktree' },
      messageQueues: {
        'session-1': [
          {
            id: 'queued-1',
            message: 'who are you',
            pendingImages: [],
            pendingFiles: [],
            pendingSkills: [],
            pendingTextFiles: [],
            model: 'opencode/gpt-5.5',
            provider: null,
            executionMode: 'plan',
            thinkingLevel: 'off',
            backend: 'opencode',
            queuedAt: 1,
          },
        ],
      },
    })

    renderHook(() => useStreamingEvents({ queryClient }), { wrapper })

    await waitFor(() => expect(registeredListeners.has('chat:done')).toBe(true))

    registeredListeners.get('chat:done')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        waiting_for_plan: true,
      },
    })

    expect(
      useChatStore.getState().waitingForInputSessionIds['session-1']
    ).toBeUndefined()
    expect(useChatStore.getState().sendingSessionIds['session-1']).toBe(
      undefined
    )
    expect(
      queryClient.getQueryData<{ waiting_for_input?: boolean }>([
        'chat',
        'session',
        'session-1',
      ])?.waiting_for_input
    ).not.toBe(true)
  })

  it('does not turn a normal completed session into review loading when a finished review session exists', async () => {
    const queryClient = createQueryClient()
    const wrapper = createWrapper(queryClient)

    queryClient.setQueryData(['chat', 'session', 'normal-session'], {
      id: 'normal-session',
      name: 'Normal session',
      order: 0,
      created_at: 1,
      updated_at: 1,
      messages: [
        {
          id: 'user-1',
          session_id: 'normal-session',
          role: 'user',
          content: 'finish this task',
          timestamp: 1,
          tool_calls: [],
        },
      ],
    })
    queryClient.setQueryData(['chat', 'sessions', 'worktree-1'], {
      worktree_id: 'worktree-1',
      sessions: [
        {
          id: 'normal-session',
          name: 'Normal session',
          order: 0,
          created_at: 1,
          updated_at: 1,
          messages: [],
          is_reviewing: false,
        },
        {
          id: 'review-session',
          name: 'Code Review',
          order: 1,
          created_at: 2,
          updated_at: 2,
          messages: [],
          is_reviewing: false,
          review_results: {
            summary: 'Review finished.',
            approval_status: 'approved',
            findings: [],
          },
        },
      ],
    })
    queryClient.setQueryData(
      ['chat', 'sessions', 'worktree-1', 'with-counts'],
      {
        worktree_id: 'worktree-1',
        sessions: [
          {
            id: 'normal-session',
            name: 'Normal session',
            order: 0,
            created_at: 1,
            updated_at: 1,
            messages: [],
            is_reviewing: false,
            last_run_status: 'running',
          },
        ],
      }
    )

    useChatStore.setState({
      streamingContents: { 'normal-session': 'Done.' },
      streamingContentBlocks: {
        'normal-session': [{ type: 'text', text: 'Done.' }],
      },
      sendingSessionIds: { 'normal-session': true },
      sendStartedAt: { 'normal-session': 1000 },
      sessionWorktreeMap: {
        'normal-session': 'worktree-1',
        'review-session': 'worktree-1',
      },
      worktreePaths: { 'worktree-1': '/tmp/worktree' },
      reviewingSessions: {},
    })

    renderHook(() => useStreamingEvents({ queryClient }), { wrapper })

    await waitFor(() => expect(registeredListeners.has('chat:done')).toBe(true))

    registeredListeners.get('chat:done')?.({
      payload: {
        session_id: 'normal-session',
        worktree_id: 'worktree-1',
      },
    })

    expect(
      queryClient.getQueryData<{ is_reviewing?: boolean }>([
        'chat',
        'session',
        'normal-session',
      ])?.is_reviewing
    ).toBe(false)
    const sessionsCache = queryClient.getQueryData<{
      sessions: { id: string; is_reviewing?: boolean }[]
    }>(['chat', 'sessions', 'worktree-1'])
    expect(
      sessionsCache?.sessions.find(s => s.id === 'normal-session')?.is_reviewing
    ).toBe(false)
    expect(
      sessionsCache?.sessions.find(s => s.id === 'review-session')?.is_reviewing
    ).toBe(false)
    expect(
      useChatStore.getState().reviewingSessions['normal-session']
    ).toBeUndefined()
    const canvasSessionsCache = queryClient.getQueryData<{
      sessions: { id: string; last_run_status?: string }[]
    }>(['chat', 'sessions', 'worktree-1', 'with-counts'])
    expect(
      canvasSessionsCache?.sessions.find(s => s.id === 'normal-session')
        ?.last_run_status
    ).toBe('completed')
  })

  it('keeps the prompt and the partial assistant output (incl tool calls) when cancelling a partial response', async () => {
    const queryClient = createQueryClient()
    const wrapper = createWrapper(queryClient)
    const compactSummary =
      'This session is being continued from a previous conversation that ran out of context. The summary below covers the earlier portion of the conversation.\n\nSummary:\n- old compacted work\n\nContinue the conversation from where it left off without asking the user any further questions.'

    queryClient.setQueryData(['chat', 'session', 'session-1'], {
      id: 'session-1',
      name: 'Test',
      order: 0,
      created_at: 1,
      updated_at: 1,
      messages: [
        {
          id: 'user-1',
          session_id: 'session-1',
          role: 'user',
          content: 'continue',
          timestamp: 1,
          tool_calls: [],
        },
      ],
    })

    useChatStore.setState({
      streamingContents: {
        'session-1': `${compactSummary}Actual partial response.`,
      },
      streamingContentBlocks: {
        'session-1': [
          { type: 'text', text: compactSummary },
          { type: 'text', text: 'Actual partial response.' },
        ],
      },
      sendingSessionIds: { 'session-1': true },
      sendStartedAt: { 'session-1': 1000 },
      sessionWorktreeMap: { 'session-1': 'worktree-1' },
      worktreePaths: { 'worktree-1': '/tmp/worktree' },
    })

    renderHook(() => useStreamingEvents({ queryClient }), { wrapper })

    await waitFor(() =>
      expect(registeredListeners.has('chat:cancelled')).toBe(true)
    )

    registeredListeners.get('chat:cancelled')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        undo_send: false,
        emitted_at_ms: 2000,
      },
    })

    const session = queryClient.getQueryData<{
      messages: {
        role: string
        content: string
        cancelled?: boolean
        content_blocks?: { type: string; text?: string }[]
      }[]
    }>(['chat', 'session', 'session-1'])
    // Prompt stays, plus a cancelled assistant turn with the compaction summary
    // stripped from the persisted/visible partial content.
    expect(session?.messages.map(message => message.content)).toEqual([
      'continue',
      'Actual partial response.',
    ])
    const assistant = session?.messages[1]
    expect(assistant?.role).toBe('assistant')
    expect(assistant?.cancelled).toBe(true)
    expect(assistant?.content_blocks).toEqual([
      { type: 'text', text: 'Actual partial response.' },
    ])
    // Partial content is persisted to the run JSONL so it survives reload.
    expect(mockInvoke).toHaveBeenCalledWith(
      'save_cancelled_message',
      expect.objectContaining({
        sessionId: 'session-1',
        content: 'Actual partial response.',
      })
    )
    // A cancelled run must show as cancelled, not as ready for review.
    expect(useChatStore.getState().isSessionReviewing('session-1')).toBe(false)
    expect(mockInvoke).toHaveBeenCalledWith(
      'update_session_state',
      expect.objectContaining({ sessionId: 'session-1', isReviewing: false })
    )

    registeredListeners.get('chat:chunk')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        content: 'Late cancelled chunk.',
      },
    })

    expect(useChatStore.getState().sendingSessionIds['session-1']).toBe(
      undefined
    )
    expect(useChatStore.getState().streamingContents['session-1']).toBe(
      undefined
    )
  })

  it('keeps prior history, current prompt, and the cancelled partial assistant turn', async () => {
    const queryClient = createQueryClient()
    const wrapper = createWrapper(queryClient)

    queryClient.setQueryData(['chat', 'session', 'session-1'], {
      id: 'session-1',
      name: 'Test',
      order: 0,
      created_at: 1,
      updated_at: 1,
      messages: [
        {
          id: 'old-user',
          session_id: 'session-1',
          role: 'user',
          content: 'old prompt',
          timestamp: 1,
          tool_calls: [],
        },
        {
          id: 'old-assistant',
          session_id: 'session-1',
          role: 'assistant',
          content: 'old answer',
          timestamp: 2,
          tool_calls: [],
        },
        {
          id: 'current-user',
          session_id: 'session-1',
          role: 'user',
          content: 'cancel this',
          timestamp: 3,
          tool_calls: [],
        },
      ],
    })

    useChatStore.setState({
      streamingContents: { 'session-1': 'Partial response.' },
      streamingContentBlocks: {
        'session-1': [{ type: 'text', text: 'Partial response.' }],
      },
      sendingSessionIds: { 'session-1': true },
      sendStartedAt: { 'session-1': 1000 },
      sessionWorktreeMap: { 'session-1': 'worktree-1' },
      worktreePaths: { 'worktree-1': '/tmp/worktree' },
    })

    renderHook(() => useStreamingEvents({ queryClient }), { wrapper })

    await waitFor(() =>
      expect(registeredListeners.has('chat:cancelled')).toBe(true)
    )

    registeredListeners.get('chat:cancelled')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        undo_send: false,
        emitted_at_ms: 2000,
      },
    })

    const session = queryClient.getQueryData<{
      messages: {
        id: string
        role: string
        content: string
        cancelled?: boolean
      }[]
    }>(['chat', 'session', 'session-1'])

    // Prior history + current prompt + the cancelled partial assistant turn.
    expect(session?.messages.map(message => message.id)).toEqual([
      'old-user',
      'old-assistant',
      'current-user',
      'cancelled-session-1-2000',
    ])
    const cancelledTurn = session?.messages[3]
    expect(cancelledTurn?.role).toBe('assistant')
    expect(cancelledTurn?.content).toBe('Partial response.')
    expect(cancelledTurn?.cancelled).toBe(true)
    expect(mockInvoke).toHaveBeenCalledWith(
      'save_cancelled_message',
      expect.objectContaining({ sessionId: 'session-1' })
    )
    expect(useChatStore.getState().isSessionReviewing('session-1')).toBe(false)
  })

  it('keeps the sent prompt on chat:error after tool calls without text', async () => {
    const queryClient = createQueryClient()
    const wrapper = createWrapper(queryClient)
    mockInvoke.mockImplementation((command: string) => {
      if (command === 'list_pending_wakeups') return Promise.resolve([])
      return Promise.resolve(undefined)
    })

    queryClient.setQueryData(['chat', 'session', 'session-1'], {
      id: 'session-1',
      name: 'Test',
      order: 0,
      created_at: 1,
      updated_at: 1,
      messages: [
        {
          id: 'current-user',
          session_id: 'session-1',
          role: 'user',
          content: 'run tools',
          timestamp: 1,
          tool_calls: [],
        },
      ],
    })

    useChatStore.setState({
      streamingContents: {},
      streamingContentBlocks: {},
      streamingThinkingContent: {},
      activeToolCalls: {
        'session-1': [{ id: 'tool-1', name: 'Read', input: {} }],
      },
      sendingSessionIds: { 'session-1': true },
      sessionWorktreeMap: { 'session-1': 'worktree-1' },
      lastSentMessages: { 'session-1': 'run tools' },
      inputDrafts: { 'session-1': '' },
    })

    renderHook(() => useStreamingEvents({ queryClient }), { wrapper })

    await waitFor(() =>
      expect(registeredListeners.has('chat:error')).toBe(true)
    )

    registeredListeners.get('chat:error')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        error: 'API Error: overloaded',
      },
    })

    const session = queryClient.getQueryData<{
      messages: { id: string }[]
    }>(['chat', 'session', 'session-1'])
    expect(session?.messages.map(message => message.id)).toContain(
      'current-user'
    )
    expect(useChatStore.getState().inputDrafts['session-1']).toBe('')
  })

  // The prompt's fate is the backend's call. chat:cancelled only ends the live
  // turn; chat:user-turn says whether the prompt stays in history or returns
  // to the composer, and a rejected invoke means it was never recorded.
  const priorMessages = [
    {
      id: 'old-user',
      session_id: 'session-1',
      role: 'user',
      content: 'old prompt',
      timestamp: 1,
      tool_calls: [],
    },
    {
      id: 'old-assistant',
      session_id: 'session-1',
      role: 'assistant',
      content: 'old answer',
      timestamp: 2,
      tool_calls: [],
    },
  ]
  const currentUser = {
    id: 'current-user',
    session_id: 'session-1',
    role: 'user',
    content: 'cancel this',
    timestamp: 3,
    tool_calls: [],
  }
  const sentImage = {
    id: 'image-1',
    path: '/tmp/image.png',
    filename: 'image.png',
  }

  function seedSendInFlight(queryClient: QueryClient, inputDraft = '') {
    queryClient.setQueryData(['chat', 'session', 'session-1'], {
      id: 'session-1',
      name: 'Test',
      order: 0,
      created_at: 1,
      updated_at: 3,
      messages: [...priorMessages, currentUser],
    })
    useChatStore.setState({
      streamingContents: {},
      streamingContentBlocks: {},
      streamingThinkingContent: {},
      activeToolCalls: {},
      sendingSessionIds: { 'session-1': true },
      sendStartedAt: { 'session-1': 1000 },
      sessionWorktreeMap: { 'session-1': 'worktree-1' },
      worktreePaths: { 'worktree-1': '/tmp/worktree' },
      lastSentMessages: { 'session-1': 'cancel this' },
      lastSentArgs: {
        'session-1': {
          sessionId: 'session-1',
          worktreeId: 'worktree-1',
          worktreePath: '/tmp/worktree',
          message: 'cancel this\n\n[Image attached: /tmp/image.png]',
        },
      },
      lastSentAttachments: {
        'session-1': {
          images: [sentImage],
          files: [],
          textFiles: [],
          skills: [],
        },
      },
      pendingImages: {},
      inputDrafts: { 'session-1': inputDraft },
    })
  }

  const messageIds = (queryClient: QueryClient) =>
    queryClient
      .getQueryData<{
        messages: { id: string }[]
      }>(['chat', 'session', 'session-1'])
      ?.messages.map(message => message.id)

  async function renderListeners(queryClient: QueryClient) {
    renderHook(() => useStreamingEvents({ queryClient }), {
      wrapper: createWrapper(queryClient),
    })
    await waitFor(() =>
      expect(registeredListeners.has('chat:user-turn')).toBe(true)
    )
  }

  const cancelled = (emitted_at_ms = 2000) =>
    registeredListeners.get('chat:cancelled')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        emitted_at_ms,
        run_id: 'run-1',
      },
    })

  const userTurn = (
    user_turn: 'withdrawn' | 'persisted',
    emitted_at_ms = 2100,
    verdict: {
      run_id?: string
      user_message_id?: string
      failed?: boolean
    } = {}
  ) =>
    registeredListeners.get('chat:user-turn')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        run_id: verdict.run_id ?? 'run-1',
        user_message_id: verdict.user_message_id,
        user_turn,
        restore_draft: user_turn === 'withdrawn',
        failed: verdict.failed ?? false,
        emitted_at_ms,
      },
    })

  const sending = (user_message_id: string) =>
    registeredListeners.get('chat:sending')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        user_message: 'cancel this',
        user_message_id,
      },
    })

  it('ends the live turn on chat:cancelled without deciding the prompt', async () => {
    const queryClient = createQueryClient()
    seedSendInFlight(queryClient)
    await renderListeners(queryClient)

    cancelled()

    const state = useChatStore.getState()
    expect(state.sendingSessionIds['session-1']).toBeUndefined()
    expect(messageIds(queryClient)).toEqual([
      'old-user',
      'old-assistant',
      'current-user',
    ])
    expect(state.inputDrafts['session-1']).toBe('')
    expect(state.lastSentMessages['session-1']).toBe('cancel this')
    expect(state.pendingImages['session-1']).toBeUndefined()
  })

  it('restores text and images and drops the optimistic turn when the backend withdraws the prompt', async () => {
    const queryClient = createQueryClient()
    seedSendInFlight(queryClient)
    await renderListeners(queryClient)

    cancelled()
    userTurn('withdrawn')

    const state = useChatStore.getState()
    expect(messageIds(queryClient)).toEqual(['old-user', 'old-assistant'])
    expect(state.inputDrafts['session-1']).toBe('cancel this')
    expect(state.pendingImages['session-1']).toEqual([sentImage])
    expect(state.lastSentMessages['session-1']).toBeUndefined()
    expect(state.lastSentAttachments['session-1']).toBeUndefined()
    expect(
      queryClient.getQueryState(['chat', 'session', 'session-1'])?.isInvalidated
    ).toBe(true)
  })

  it('keeps the prompt and leaves the composer alone when the backend persists a rejected turn', async () => {
    const queryClient = createQueryClient()
    seedSendInFlight(queryClient)
    await renderListeners(queryClient)

    registeredListeners.get('chat:error')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        error: 'Provider rejected the request',
      },
    })
    userTurn('persisted')

    const state = useChatStore.getState()
    expect(messageIds(queryClient)).toEqual([
      'old-user',
      'old-assistant',
      'current-user',
    ])
    expect(state.inputDrafts['session-1']).toBe('')
    expect(state.pendingImages['session-1']).toBeUndefined()
    expect(state.lastSentMessages['session-1']).toBeUndefined()
    expect(state.lastSentAttachments['session-1']).toBeUndefined()
    expect(
      queryClient.getQueryState(['chat', 'session', 'session-1'])?.isInvalidated
    ).toBe(true)
  })

  it('keeps the prompt visible after chat:error until the backend reports the turn', async () => {
    const queryClient = createQueryClient()
    seedSendInFlight(queryClient)
    await renderListeners(queryClient)

    registeredListeners.get('chat:error')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        error: 'boom',
      },
    })

    const state = useChatStore.getState()
    expect(messageIds(queryClient)).toContain('current-user')
    expect(state.inputDrafts['session-1']).toBe('')
    expect(state.lastSentMessages['session-1']).toBe('cancel this')
    expect(state.errors['session-1']).toBe('boom')
  })

  it('returns a steer to the composer with its withdrawn prompt', async () => {
    const queryClient = createQueryClient()
    seedSendInFlight(queryClient)
    await renderListeners(queryClient)

    registeredListeners.get('chat:steered')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        text: 'also check tests',
      },
    })
    cancelled()
    userTurn('withdrawn')

    const state = useChatStore.getState()
    expect(state.inputDrafts['session-1']).toBe(
      'cancel this\n\nalso check tests'
    )
    expect(messageIds(queryClient)).toEqual(['old-user', 'old-assistant'])
  })

  it('keeps newer typing when a withdrawn prompt would be restored', async () => {
    const queryClient = createQueryClient()
    seedSendInFlight(queryClient, 'newer draft')
    await renderListeners(queryClient)

    cancelled()
    userTurn('withdrawn')

    const state = useChatStore.getState()
    expect(state.inputDrafts['session-1']).toBe('newer draft')
    expect(state.pendingImages['session-1']).toBeUndefined()
    expect(state.lastSentAttachments['session-1']).toBeUndefined()
    expect(messageIds(queryClient)).toEqual(['old-user', 'old-assistant'])
  })

  it('gives the prompt back and keeps the bubble when the backend reports a failed turn', async () => {
    const info = vi.spyOn(toast, 'info').mockImplementation(() => 'id')
    const queryClient = createQueryClient()
    seedSendInFlight(queryClient)
    await renderListeners(queryClient)

    registeredListeners.get('chat:error')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        error: 'Usage limit reached',
      },
    })
    userTurn('persisted', 2100, { failed: true })

    const state = useChatStore.getState()
    expect(messageIds(queryClient)).toEqual([
      'old-user',
      'old-assistant',
      'current-user',
    ])
    expect(state.inputDrafts['session-1']).toBe('cancel this')
    expect(state.pendingImages['session-1']).toEqual([sentImage])
    expect(state.lastSentMessages['session-1']).toBeUndefined()
    expect(state.lastSentAttachments['session-1']).toBeUndefined()
    expect(info).toHaveBeenCalledWith('Message restored to input')
    expect(
      queryClient.getQueryState(['chat', 'session', 'session-1'])?.isInvalidated
    ).toBe(true)
  })

  it('ignores a late verdict of the cancelled run while this client has a newer send in flight', async () => {
    const queryClient = createQueryClient()
    seedSendInFlight(queryClient)
    await renderListeners(queryClient)

    // The new send started (onMutate) but chat:sending has not named it yet.
    beginOwnSend('session-1')
    userTurn('withdrawn', 5000, {
      run_id: 'run-old',
      user_message_id: 'msg-old',
    })

    let state = useChatStore.getState()
    expect(messageIds(queryClient)).toContain('current-user')
    expect(state.inputDrafts['session-1']).toBe('')
    expect(state.lastSentMessages['session-1']).toBe('cancel this')

    // Named now; a verdict for another id is still not ours.
    sending('msg-new')
    userTurn('withdrawn', 5100, {
      run_id: 'run-old',
      user_message_id: 'msg-old',
    })
    state = useChatStore.getState()
    expect(messageIds(queryClient)).toContain('current-user')
    expect(state.lastSentMessages['session-1']).toBe('cancel this')

    userTurn('withdrawn', 5200, {
      run_id: 'run-new',
      user_message_id: 'msg-new',
    })
    state = useChatStore.getState()
    expect(messageIds(queryClient)).toEqual(['old-user', 'old-assistant'])
    expect(state.inputDrafts['session-1']).toBe('cancel this')
    expect(state.lastSentMessages['session-1']).toBeUndefined()
  })

  it('restores at once on an early withdrawn verdict and ignores the repeat for the same run', async () => {
    const info = vi.spyOn(toast, 'info').mockImplementation(() => 'id')
    const queryClient = createQueryClient()
    seedSendInFlight(queryClient)
    await renderListeners(queryClient)

    cancelled()
    userTurn('withdrawn', 2050)
    expect(useChatStore.getState().inputDrafts['session-1']).toBe('cancel this')
    expect(messageIds(queryClient)).toEqual(['old-user', 'old-assistant'])

    // Another client's prompt lands before the send's teardown repeats the verdict.
    queryClient.setQueryData(['chat', 'session', 'session-1'], {
      id: 'session-1',
      name: 'Test',
      order: 0,
      created_at: 1,
      updated_at: 4,
      messages: [
        ...priorMessages,
        { ...currentUser, id: 'other-client-user', content: 'from web' },
      ],
    })
    useChatStore.getState().setInputDraft('session-1', 'cancel this, edited')
    userTurn('withdrawn', 2600)

    const state = useChatStore.getState()
    expect(state.inputDrafts['session-1']).toBe('cancel this, edited')
    expect(messageIds(queryClient)).toEqual([
      'old-user',
      'old-assistant',
      'other-client-user',
    ])
    expect(info).toHaveBeenCalledTimes(1)
  })

  it('ignores a verdict for an older send once a newer send has started', async () => {
    const queryClient = createQueryClient()
    seedSendInFlight(queryClient)
    useChatStore.setState({ sendStartedAt: { 'session-1': 3000 } })
    await renderListeners(queryClient)

    userTurn('withdrawn', 2100)

    const state = useChatStore.getState()
    expect(messageIds(queryClient)).toEqual([
      'old-user',
      'old-assistant',
      'current-user',
    ])
    expect(state.inputDrafts['session-1']).toBe('')
    expect(state.lastSentMessages['session-1']).toBe('cancel this')
  })

  it('ignores late chunks from a cancelled run after the same session starts a new run', async () => {
    vi.stubGlobal('requestAnimationFrame', (callback: FrameRequestCallback) => {
      callback(0)
      return 1
    })
    vi.stubGlobal('cancelAnimationFrame', vi.fn())

    const queryClient = createQueryClient()
    const wrapper = createWrapper(queryClient)

    queryClient.setQueryData(['chat', 'session', 'session-1'], {
      id: 'session-1',
      name: 'Test',
      order: 0,
      created_at: 1,
      updated_at: 1,
      messages: [
        {
          id: 'cancelled-user',
          session_id: 'session-1',
          role: 'user',
          content: 'cancel this',
          timestamp: 1,
          tool_calls: [],
        },
      ],
    })

    useChatStore.setState({
      streamingContents: { 'session-1': 'Partial response.' },
      streamingContentBlocks: {
        'session-1': [{ type: 'text', text: 'Partial response.' }],
      },
      sendingSessionIds: { 'session-1': true },
      sendStartedAt: { 'session-1': 1000 },
      sessionWorktreeMap: { 'session-1': 'worktree-1' },
      worktreePaths: { 'worktree-1': '/tmp/worktree' },
    })

    renderHook(() => useStreamingEvents({ queryClient }), { wrapper })

    await waitFor(() =>
      expect(registeredListeners.has('chat:cancelled')).toBe(true)
    )

    registeredListeners.get('chat:cancelled')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        undo_send: false,
        emitted_at_ms: 2000,
        run_id: 'run-old',
      },
    })

    registeredListeners.get('chat:sending')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        user_message: 'new prompt',
      },
    })

    registeredListeners.get('chat:chunk')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        content: 'Late cancelled chunk.',
        run_id: 'run-old',
      },
    })

    expect(useChatStore.getState().streamingContents['session-1']).toBe(
      undefined
    )

    registeredListeners.get('chat:chunk')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        content: 'New run chunk.',
        run_id: 'run-new',
      },
    })

    expect(useChatStore.getState().streamingContents['session-1']).toBe(
      'New run chunk.'
    )
  })

  it('ignores late untagged chunks after a tagged cancellation', async () => {
    vi.stubGlobal('requestAnimationFrame', (callback: FrameRequestCallback) => {
      callback(0)
      return 1
    })
    vi.stubGlobal('cancelAnimationFrame', vi.fn())

    const queryClient = createQueryClient()
    const wrapper = createWrapper(queryClient)

    queryClient.setQueryData(['chat', 'session', 'session-1'], {
      id: 'session-1',
      name: 'Test',
      order: 0,
      created_at: 1,
      updated_at: 1,
      messages: [],
    })

    useChatStore.setState({
      streamingContents: { 'session-1': 'Partial response.' },
      streamingContentBlocks: {
        'session-1': [{ type: 'text', text: 'Partial response.' }],
      },
      sendingSessionIds: { 'session-1': true },
      sendStartedAt: { 'session-1': 1000 },
      sessionWorktreeMap: { 'session-1': 'worktree-1' },
      worktreePaths: { 'worktree-1': '/tmp/worktree' },
    })

    renderHook(() => useStreamingEvents({ queryClient }), { wrapper })

    await waitFor(() =>
      expect(registeredListeners.has('chat:cancelled')).toBe(true)
    )

    registeredListeners.get('chat:cancelled')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        undo_send: false,
        emitted_at_ms: 2000,
        run_id: 'run-old',
      },
    })

    // Session persistence may restore is_reviewing=false before a delayed
    // backend chunk arrives, so cancellation filtering cannot rely on it.
    useChatStore.getState().setSessionReviewing('session-1', false)

    const chunkListener = registeredListeners.get('chat:chunk')
    expect(chunkListener).toBeDefined()
    chunkListener?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        content: 'Late untagged Grok chunk.',
      },
    })

    expect(
      useChatStore.getState().sendingSessionIds['session-1']
    ).toBeUndefined()
    expect(
      useChatStore.getState().streamingContents['session-1']
    ).toBeUndefined()
  })

  it('continues ignoring cancelled run chunks after accepting a new run chunk', async () => {
    vi.stubGlobal('requestAnimationFrame', (callback: FrameRequestCallback) => {
      callback(0)
      return 1
    })
    vi.stubGlobal('cancelAnimationFrame', vi.fn())

    const queryClient = createQueryClient()
    const wrapper = createWrapper(queryClient)

    queryClient.setQueryData(['chat', 'session', 'session-1'], {
      id: 'session-1',
      name: 'Test',
      order: 0,
      created_at: 1,
      updated_at: 1,
      messages: [
        {
          id: 'cancelled-user',
          session_id: 'session-1',
          role: 'user',
          content: 'cancel this',
          timestamp: 1,
          tool_calls: [],
        },
      ],
    })

    useChatStore.setState({
      streamingContents: { 'session-1': 'Partial response.' },
      streamingContentBlocks: {
        'session-1': [{ type: 'text', text: 'Partial response.' }],
      },
      sendingSessionIds: { 'session-1': true },
      sendStartedAt: { 'session-1': 1000 },
      sessionWorktreeMap: { 'session-1': 'worktree-1' },
      worktreePaths: { 'worktree-1': '/tmp/worktree' },
    })

    renderHook(() => useStreamingEvents({ queryClient }), { wrapper })

    await waitFor(() =>
      expect(registeredListeners.has('chat:cancelled')).toBe(true)
    )

    registeredListeners.get('chat:cancelled')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        undo_send: false,
        emitted_at_ms: 2000,
        run_id: 'run-old',
      },
    })

    registeredListeners.get('chat:sending')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        user_message: 'new prompt',
      },
    })

    registeredListeners.get('chat:chunk')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        content: 'New run chunk.',
        run_id: 'run-new',
      },
    })

    registeredListeners.get('chat:chunk')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        content: 'Late cancelled chunk.',
        run_id: 'run-old',
      },
    })

    expect(useChatStore.getState().streamingContents['session-1']).toBe(
      'New run chunk.'
    )
  })

  it('accepts untagged new run chunks after a tagged cancellation and restart', async () => {
    vi.stubGlobal('requestAnimationFrame', (callback: FrameRequestCallback) => {
      callback(0)
      return 1
    })
    vi.stubGlobal('cancelAnimationFrame', vi.fn())

    const queryClient = createQueryClient()
    const wrapper = createWrapper(queryClient)

    queryClient.setQueryData(['chat', 'session', 'session-1'], {
      id: 'session-1',
      name: 'Test',
      order: 0,
      created_at: 1,
      updated_at: 1,
      messages: [
        {
          id: 'cancelled-user',
          session_id: 'session-1',
          role: 'user',
          content: 'cancel this',
          timestamp: 1,
          tool_calls: [],
        },
      ],
    })

    useChatStore.setState({
      streamingContents: { 'session-1': 'Partial response.' },
      streamingContentBlocks: {
        'session-1': [{ type: 'text', text: 'Partial response.' }],
      },
      sendingSessionIds: { 'session-1': true },
      sendStartedAt: { 'session-1': 1000 },
      sessionWorktreeMap: { 'session-1': 'worktree-1' },
      worktreePaths: { 'worktree-1': '/tmp/worktree' },
    })

    renderHook(() => useStreamingEvents({ queryClient }), { wrapper })

    await waitFor(() =>
      expect(registeredListeners.has('chat:cancelled')).toBe(true)
    )

    registeredListeners.get('chat:cancelled')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        undo_send: false,
        emitted_at_ms: 2000,
        run_id: 'run-old',
      },
    })

    registeredListeners.get('chat:sending')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        user_message: 'new prompt',
      },
    })

    registeredListeners.get('chat:chunk')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        content: 'Untagged new run chunk.',
      },
    })

    expect(useChatStore.getState().streamingContents['session-1']).toBe(
      'Untagged new run chunk.'
    )
  })
})

describe('useStreamingEvents replay dedupe', () => {
  beforeEach(() => {
    setupListenMock()
    vi.stubGlobal('requestAnimationFrame', (callback: FrameRequestCallback) => {
      callback(0)
      return 1
    })
    vi.stubGlobal('cancelAnimationFrame', vi.fn())

    useChatStore.setState({
      sendingSessionIds: { 'session-1': true },
      streamingContents: { 'session-1': 'Before tool. After tool.' },
      streamingContentBlocks: {
        'session-1': [
          { type: 'text', text: 'Before tool. ' },
          { type: 'tool_use', tool_call_id: 'tool-1' },
          { type: 'text', text: 'After tool.' },
        ],
      },
      streamingReplayContentBlocks: {
        'session-1': [
          { type: 'text', text: 'Before tool. ' },
          { type: 'tool_use', tool_call_id: 'tool-1' },
          { type: 'text', text: 'After tool.' },
        ],
      },
      activeToolCalls: {
        'session-1': [{ id: 'tool-1', name: 'Bash', input: {} }],
      },
    })
  })

  afterEach(() => {
    vi.unstubAllGlobals()
  })

  it('drops replayed chunk and tool-block events from recovered running snapshots', async () => {
    const queryClient = createQueryClient()
    const wrapper = createWrapper(queryClient)

    renderHook(() => useStreamingEvents({ queryClient }), { wrapper })

    await waitFor(() =>
      expect(registeredListeners.has('chat:chunk')).toBe(true)
    )

    registeredListeners.get('chat:chunk')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        content: 'Before tool. ',
      },
    })
    registeredListeners.get('chat:tool_block')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        tool_call_id: 'tool-1',
      },
    })
    registeredListeners.get('chat:chunk')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        content: 'After tool.',
      },
    })

    expect(useChatStore.getState().streamingContents['session-1']).toBe(
      'Before tool. After tool.'
    )
    expect(useChatStore.getState().streamingContentBlocks['session-1']).toEqual(
      [
        { type: 'text', text: 'Before tool. ' },
        { type: 'tool_use', tool_call_id: 'tool-1' },
        { type: 'text', text: 'After tool.' },
      ]
    )
    expect(
      useChatStore.getState().streamingReplayContentBlocks['session-1']
    ).toBeUndefined()
  })

  it('does not repeat buffered text when a snapshot loads before the next flush', async () => {
    const queryClient = createQueryClient()
    const wrapper = createWrapper(queryClient)
    vi.stubGlobal('requestAnimationFrame', () => 1)
    useChatStore.setState({
      streamingContents: {},
      streamingContentBlocks: {},
      streamingReplayContentBlocks: {},
      activeToolCalls: {},
    })

    const { unmount } = renderHook(() => useStreamingEvents({ queryClient }), {
      wrapper,
    })
    await waitFor(() =>
      expect(registeredListeners.has('chat:tool_block')).toBe(true)
    )
    const ids = { session_id: 'session-1', worktree_id: 'worktree-1' }
    const emit = (name: string, payload: object) =>
      registeredListeners.get(name)?.({ payload: { ...ids, ...payload } })

    // The text is still in the buffer when the snapshot, which has it, loads.
    emit('chat:chunk', { content: 'Intro.' })
    hydrateRunningSnapshot(
      'session-1',
      {
        id: 'running-1',
        session_id: 'session-1',
        role: 'assistant',
        content: 'Intro.',
        timestamp: 1,
        tool_calls: [{ id: 'tool-1', name: 'Bash', input: {} }],
        content_blocks: [
          { type: 'text', text: 'Intro.' },
          { type: 'tool_use', tool_call_id: 'tool-1' },
        ],
      },
      { allowWhileSending: true, dedupeReplayedOutput: true }
    )
    emit('chat:tool_block', { tool_call_id: 'tool-1' })
    emit('chat:chunk', { content: 'Reply.' })
    unmount() // flushes the buffer

    const state = useChatStore.getState()
    expect(state.streamingContentBlocks['session-1']).toEqual([
      { type: 'text', text: 'Intro.' },
      { type: 'tool_use', tool_call_id: 'tool-1' },
      { type: 'text', text: 'Reply.' },
    ])
    expect(state.streamingContents['session-1']).toBe('Intro.Reply.')
  })

  it('does not double snapshot content when Grok re-emits tool_block for the same id', async () => {
    // Reproduces web reconnect while Grok is mid-turn: the running snapshot is
    // hydrated with dedupe blocks, then the WS buffer replays tool_use/tool_block
    // pairs — including a second tool_block for the same id from tool_call_update.
    const queryClient = createQueryClient()
    const wrapper = createWrapper(queryClient)

    renderHook(() => useStreamingEvents({ queryClient }), { wrapper })

    await waitFor(() =>
      expect(registeredListeners.has('chat:tool_block')).toBe(true)
    )

    registeredListeners.get('chat:chunk')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        content: 'Before tool. ',
      },
    })
    registeredListeners.get('chat:tool_block')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        tool_call_id: 'tool-1',
      },
    })
    // Grok ACP tool_call_update re-emits the same tool_block.
    registeredListeners.get('chat:tool_block')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        tool_call_id: 'tool-1',
      },
    })
    registeredListeners.get('chat:chunk')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        content: 'After tool.',
      },
    })

    expect(useChatStore.getState().streamingContents['session-1']).toBe(
      'Before tool. After tool.'
    )
    expect(useChatStore.getState().streamingContentBlocks['session-1']).toEqual(
      [
        { type: 'text', text: 'Before tool. ' },
        { type: 'tool_use', tool_call_id: 'tool-1' },
        { type: 'text', text: 'After tool.' },
      ]
    )
    // Must not become: Before, tool, After, Before, tool, After
    const blocks = useChatStore.getState().streamingContentBlocks['session-1']
    const textBlocks = blocks?.filter(b => b.type === 'text') ?? []
    expect(textBlocks).toHaveLength(2)
  })

  it('keeps deduplicating snapshot output when replay contains unpersisted thinking', async () => {
    const queryClient = createQueryClient()
    const wrapper = createWrapper(queryClient)

    renderHook(() => useStreamingEvents({ queryClient }), { wrapper })

    await waitFor(() =>
      expect(registeredListeners.has('chat:thinking')).toBe(true)
    )

    registeredListeners.get('chat:thinking')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        content: 'Reasoning omitted from the running snapshot.',
      },
    })
    registeredListeners.get('chat:chunk')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        content: 'Before tool. ',
      },
    })
    registeredListeners.get('chat:tool_block')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        tool_call_id: 'tool-1',
      },
    })
    registeredListeners.get('chat:chunk')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        content: 'After tool.',
      },
    })

    expect(useChatStore.getState().streamingContents['session-1']).toBe(
      'Before tool. After tool.'
    )
    expect(useChatStore.getState().streamingContentBlocks['session-1']).toEqual(
      [
        { type: 'text', text: 'Before tool. ' },
        { type: 'tool_use', tool_call_id: 'tool-1' },
        { type: 'text', text: 'After tool.' },
      ]
    )
    expect(
      useChatStore.getState().streamingReplayContentBlocks['session-1']
    ).toBeUndefined()
  })

  it('does not duplicate a steered prompt already present in the running snapshot', async () => {
    const queryClient = createQueryClient()
    const wrapper = createWrapper(queryClient)

    useChatStore.setState({
      streamingContentBlocks: {
        'session-1': [
          { type: 'text', text: 'Before steering.' },
          { type: 'user_input', text: 'Also fix the header.' },
          { type: 'text', text: 'After steering.' },
        ],
      },
      streamingReplayContentBlocks: {
        'session-1': [
          { type: 'text', text: 'Before steering.' },
          { type: 'user_input', text: 'Also fix the header.' },
          { type: 'text', text: 'After steering.' },
        ],
      },
    })

    renderHook(() => useStreamingEvents({ queryClient }), { wrapper })

    await waitFor(() =>
      expect(registeredListeners.has('chat:steered')).toBe(true)
    )

    registeredListeners.get('chat:chunk')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        content: 'Before steering.',
      },
    })
    registeredListeners.get('chat:steered')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        text: 'Also fix the header.',
      },
    })
    registeredListeners.get('chat:chunk')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        content: 'After steering.',
      },
    })

    expect(useChatStore.getState().streamingContentBlocks['session-1']).toEqual(
      [
        { type: 'text', text: 'Before steering.' },
        { type: 'user_input', text: 'Also fix the header.' },
        { type: 'text', text: 'After steering.' },
      ]
    )
    expect(
      useChatStore.getState().streamingReplayContentBlocks['session-1']
    ).toBeUndefined()
  })
})

describe('useStreamingEvents ordered blocks flush buffered stream', () => {
  beforeEach(() => {
    setupListenMock()
    // Never fire animation frames: chunks/thinking stay buffered until an
    // ordered event (tool block, steer) forces a flush.
    vi.stubGlobal('requestAnimationFrame', () => 1)
    vi.stubGlobal('cancelAnimationFrame', vi.fn())

    useChatStore.setState({
      sendingSessionIds: { 'session-1': true },
      reviewingSessions: {},
      streamingContents: {},
      streamingContentBlocks: {},
      streamingReplayContentBlocks: {},
      activeToolCalls: {},
    })
  })

  afterEach(() => {
    vi.unstubAllGlobals()
  })

  it('commits buffered thinking and text before adding a tool block', async () => {
    const queryClient = createQueryClient()
    const wrapper = createWrapper(queryClient)

    renderHook(() => useStreamingEvents({ queryClient }), { wrapper })

    await waitFor(() =>
      expect(registeredListeners.has('chat:tool_block')).toBe(true)
    )

    registeredListeners.get('chat:thinking')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        content: 'Considering.',
      },
    })
    registeredListeners.get('chat:chunk')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        content: 'Let me check.',
      },
    })
    registeredListeners.get('chat:tool_block')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        tool_call_id: 'tool-1',
      },
    })

    expect(useChatStore.getState().streamingContentBlocks['session-1']).toEqual(
      [
        { type: 'thinking', thinking: 'Considering.' },
        { type: 'text', text: 'Let me check.' },
        { type: 'tool_use', tool_call_id: 'tool-1' },
      ]
    )
    expect(useChatStore.getState().streamingContents['session-1']).toBe(
      'Let me check.'
    )
  })

  it('commits buffered text before a steered user input block', async () => {
    const queryClient = createQueryClient()
    const wrapper = createWrapper(queryClient)

    renderHook(() => useStreamingEvents({ queryClient }), { wrapper })

    await waitFor(() =>
      expect(registeredListeners.has('chat:steered')).toBe(true)
    )

    registeredListeners.get('chat:chunk')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        content: 'Working on it.',
      },
    })
    registeredListeners.get('chat:steered')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        text: 'also do X',
      },
    })

    const blocks = useChatStore.getState().streamingContentBlocks['session-1']
    expect(blocks?.[0]).toEqual({ type: 'text', text: 'Working on it.' })
    expect(blocks?.[1]?.type).toBe('user_input')
  })
})

describe('useStreamingEvents tool results', () => {
  beforeEach(() => {
    setupListenMock()
    useChatStore.setState({
      pendingPermissionDenials: {},
      activeToolCalls: {
        'session-1': [{ id: 'tool-1', name: 'Bash', input: { command: 'x' } }],
      },
    })
  })

  it('stores is_error from chat:tool_result on the tool call', async () => {
    const queryClient = createQueryClient()
    const wrapper = createWrapper(queryClient)

    renderHook(() => useStreamingEvents({ queryClient }), { wrapper })

    await waitFor(() =>
      expect(registeredListeners.has('chat:tool_result')).toBe(true)
    )

    registeredListeners.get('chat:tool_result')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        tool_use_id: 'tool-1',
        output: 'command not found',
        is_error: true,
      },
    })

    const toolCall = useChatStore.getState().activeToolCalls['session-1']?.[0]
    expect(toolCall?.output).toBe('command not found')
    expect(toolCall?.is_error).toBe(true)
  })
})

describe('useStreamingEvents notification session names', () => {
  beforeEach(() => {
    setupListenMock()
    mockNotifyIfBackground.mockClear()
    mockNotifySessionNeedsAttention.mockClear()
    useChatStore.setState({
      pendingCodexPermissionRequests: {},
      waitingForInputSessionIds: {},
      worktreePaths: { 'worktree-1': '/tmp/worktree' },
    })
  })

  async function renderWithNotifications(queryClient: QueryClient) {
    queryClient.setQueryData(preferencesQueryKeys.preferences(), {
      desktop_notifications_enabled: true,
      waiting_sound: 'none',
      web_access_sounds_enabled: true,
    } as AppPreferences)
    renderHook(() => useStreamingEvents({ queryClient }), {
      wrapper: createWrapper(queryClient),
    })
    await waitFor(() => {
      expect(registeredListeners.has('chat:codex_permission_request')).toBe(
        true
      )
      expect(registeredListeners.has('chat:error')).toBe(true)
    })
  }

  it('falls back to the session id when the cached name is missing', async () => {
    const queryClient = createQueryClient()
    const waitingId = 'abcd1234-waiting'
    const failedId = 'efgh5678-failed'
    queryClient.setQueryData(['chat', 'session', waitingId], {
      id: waitingId,
      name: '   ',
      messages: [],
    })

    await renderWithNotifications(queryClient)

    registeredListeners.get('chat:codex_permission_request')?.({
      payload: {
        session_id: waitingId,
        worktree_id: 'worktree-1',
        request: { request_id: 'perm-1', permissions: ['network'] },
      },
    })
    registeredListeners.get('chat:error')?.({
      payload: {
        session_id: failedId,
        worktree_id: 'worktree-1',
        error: 'boom',
      },
    })

    expect(mockNotifySessionNeedsAttention).toHaveBeenCalledWith(
      waitingId,
      'Needs your input',
      'Session abcd1234'
    )
    expect(mockNotifyIfBackground).toHaveBeenCalledWith(
      'Session failed',
      'Session efgh5678'
    )
  })

  it('uses the trimmed session name for waiting and lifecycle notifications', async () => {
    const queryClient = createQueryClient()
    const waitingId = 'session-waiting'
    const failedId = 'session-failed'
    queryClient.setQueryData(['chat', 'session', waitingId], {
      id: waitingId,
      name: '  Waiting work  ',
      messages: [],
    })
    queryClient.setQueryData(['chat', 'session', failedId], {
      id: failedId,
      name: '  Failed work  ',
      messages: [],
    })

    await renderWithNotifications(queryClient)

    registeredListeners.get('chat:codex_permission_request')?.({
      payload: {
        session_id: waitingId,
        worktree_id: 'worktree-1',
        request: { request_id: 'perm-1', permissions: ['network'] },
      },
    })
    registeredListeners.get('chat:error')?.({
      payload: {
        session_id: failedId,
        worktree_id: 'worktree-1',
        error: 'boom',
      },
    })

    expect(mockNotifySessionNeedsAttention).toHaveBeenCalledWith(
      waitingId,
      'Needs your input',
      'Waiting work'
    )
    expect(mockNotifyIfBackground).toHaveBeenCalledWith(
      'Session failed',
      'Failed work'
    )
  })
})

describe('useStreamingEvents completion hydration', () => {
  const userMessage = {
    id: 'user-1',
    session_id: 'session-1',
    role: 'user' as const,
    content: 'do the work',
    timestamp: 1,
    tool_calls: [],
  }
  const persistedReply = {
    id: 'assistant-1',
    session_id: 'session-1',
    role: 'assistant' as const,
    content: 'First. Middle. Final.',
    timestamp: 2,
    tool_calls: [],
    content_blocks: [
      { type: 'text', text: 'First.' },
      { type: 'text', text: 'Middle.' },
      { type: 'text', text: 'Final.' },
    ],
  }

  async function finishTurn(queryClient: QueryClient) {
    setupListenMock()
    mockInvoke.mockImplementation((command: string) => {
      if (command === 'list_pending_wakeups') return Promise.resolve([])
      if (command === 'get_session')
        return Promise.resolve({
          id: 'session-1',
          messages: [userMessage, persistedReply],
        })
      return Promise.resolve(undefined)
    })
    queryClient.setQueryData(['chat', 'session', 'session-1'], {
      id: 'session-1',
      messages: [userMessage],
    })
    useChatStore.setState({
      // Live blocks lost the middle text part
      streamingContents: { 'session-1': 'First.Final.' },
      streamingContentBlocks: {
        'session-1': [
          { type: 'text', text: 'First.' },
          { type: 'tool_use', tool_call_id: 'tool-1' },
          { type: 'text', text: 'Final.' },
        ],
      },
      activeToolCalls: {
        'session-1': [{ id: 'tool-1', name: 'Bash', input: {} }],
      },
      sendingSessionIds: { 'session-1': true },
      sendStartedAt: { 'session-1': 1000 },
      sessionWorktreeMap: { 'session-1': 'worktree-1' },
      worktreePaths: { 'worktree-1': '/tmp/worktree' },
    })

    renderHook(() => useStreamingEvents({ queryClient }), {
      wrapper: createWrapper(queryClient),
    })
    await waitFor(() => expect(registeredListeners.has('chat:done')).toBe(true))
    registeredListeners.get('chat:done')?.({
      payload: { session_id: 'session-1', worktree_id: 'worktree-1' },
    })
  }

  it('loads the persisted reply for a turn started outside this client', async () => {
    const queryClient = createQueryClient()

    await finishTurn(queryClient)

    await waitFor(() =>
      expect(
        queryClient.getQueryData<{ messages: unknown[] }>([
          'chat',
          'session',
          'session-1',
        ])?.messages
      ).toEqual([userMessage, persistedReply])
    )
  })

  it('leaves the reply to the local send when one is in flight', async () => {
    const queryClient = createQueryClient()
    void queryClient
      .getMutationCache()
      .build(queryClient, {
        mutationKey: SEND_MESSAGE_MUTATION_KEY,
        mutationFn: () => new Promise(() => undefined),
      })
      .execute({ sessionId: 'session-1' })

    await finishTurn(queryClient)

    expect(mockInvoke).not.toHaveBeenCalledWith(
      'get_session',
      expect.anything()
    )
  })
})

describe('useStreamingEvents backend retry', () => {
  beforeEach(() => {
    setupListenMock()
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('formats the retry number and the wait', () => {
    expect(formatBackendRetryToast({ attempt: 2, delay_ms: 30_000 }, '')).toBe(
      'Provider request failed, retry 2 in 30s'
    )
    expect(
      formatBackendRetryToast(
        { attempt: 5, delay_ms: 300_000 },
        'proj / wt / chat'
      )
    ).toBe('Provider request failed: proj / wt / chat, retry 5 in 5 min')
    // `next` already passed: OpenCode retries now.
    expect(formatBackendRetryToast({ attempt: 1, delay_ms: 0 }, '')).toBe(
      'Provider request failed, retry 1 in 1s'
    )
  })

  it('shows one replaceable toast per session for each retry', async () => {
    const info = vi.spyOn(toast, 'info').mockImplementation(() => 'id')
    const queryClient = createQueryClient()
    renderHook(() => useStreamingEvents({ queryClient }), {
      wrapper: createWrapper(queryClient),
    })
    await waitFor(() =>
      expect(registeredListeners.has('chat:backend_retry')).toBe(true)
    )

    registeredListeners.get('chat:backend_retry')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        backend: 'opencode',
        attempt: 1,
        delay_ms: 7_000,
        reason: 'Rate limit exceeded',
      },
    })

    expect(info).toHaveBeenCalledWith(
      'Provider request failed, retry 1 in 7s',
      {
        id: 'backend-retry-session-1',
        description: 'Rate limit exceeded',
        duration: 8_000,
      }
    )
  })

  it('dismisses the retry toast when the run ends', async () => {
    const dismiss = vi.spyOn(toast, 'dismiss').mockImplementation(() => 'id')
    const queryClient = createQueryClient()
    renderHook(() => useStreamingEvents({ queryClient }), {
      wrapper: createWrapper(queryClient),
    })
    await waitFor(() =>
      expect(registeredListeners.has('chat:error')).toBe(true)
    )

    registeredListeners.get('chat:error')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        error: 'Rate limited',
      },
    })

    expect(dismiss).toHaveBeenCalledWith('backend-retry-session-1')
  })

  it('dismisses the retry toast on chat:done', async () => {
    const dismiss = vi.spyOn(toast, 'dismiss').mockImplementation(() => 'id')
    const queryClient = createQueryClient()
    renderHook(() => useStreamingEvents({ queryClient }), {
      wrapper: createWrapper(queryClient),
    })
    await waitFor(() => expect(registeredListeners.has('chat:done')).toBe(true))

    registeredListeners.get('chat:done')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
      },
    })

    expect(dismiss).toHaveBeenCalledWith('backend-retry-session-1')
  })

  it('dismisses the retry toast on chat:cancelled', async () => {
    const dismiss = vi.spyOn(toast, 'dismiss').mockImplementation(() => 'id')
    const queryClient = createQueryClient()
    renderHook(() => useStreamingEvents({ queryClient }), {
      wrapper: createWrapper(queryClient),
    })
    await waitFor(() =>
      expect(registeredListeners.has('chat:cancelled')).toBe(true)
    )

    registeredListeners.get('chat:cancelled')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        undo_send: false,
        emitted_at_ms: Date.now(),
        run_id: null,
      },
    })

    expect(dismiss).toHaveBeenCalledWith('backend-retry-session-1')
  })
})

describe('useStreamingEvents fired wakeups', () => {
  beforeEach(() => {
    setupListenMock()
    useChatStore.setState({
      messageQueues: {},
      selectedModels: {},
      executionModes: {},
      thinkingLevels: {},
    })
  })

  async function fireWakeup(execution_mode?: string) {
    const queryClient = createQueryClient()
    renderHook(() => useStreamingEvents({ queryClient }), {
      wrapper: createWrapper(queryClient),
    })
    await waitFor(() =>
      expect(registeredListeners.has('chat:wakeup_fired')).toBe(true)
    )
    registeredListeners.get('chat:wakeup_fired')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        worktree_path: '/tmp/worktree-1',
        prompt: 'Continue',
        tool_call_id: 'tool-1',
        execution_mode,
      },
    })
    const call = mockInvoke.mock.calls.find(
      ([command]) => command === 'enqueue_message'
    )
    // What the backend receives: JSON drops unset fields
    return JSON.parse(JSON.stringify(call?.[1])).message
  }

  it('leaves the settings of an unopened session to the backend', async () => {
    const message = await fireWakeup()
    expect(message.message).toBe('Continue')
    expect(message).not.toHaveProperty('executionMode')
    expect(message).not.toHaveProperty('model')
    expect(message).not.toHaveProperty('thinkingLevel')
  })

  it('prefers the mode of the event over the store', async () => {
    useChatStore.setState({ executionModes: { 'session-1': 'yolo' } })
    expect(await fireWakeup('plan')).toMatchObject({ executionMode: 'plan' })
  })
})

describe('useStreamingEvents run-state versions', () => {
  beforeEach(() => {
    setupListenMock()
    useChatStore.setState({
      sendingSessionIds: {},
      sendStartedAt: {},
      runStateVersions: {},
      streamingContents: {},
      waitingForInputSessionIds: {},
    })
  })

  it('drops a chat:done older than the run state already applied', async () => {
    const queryClient = createQueryClient()
    renderHook(() => useStreamingEvents({ queryClient }), {
      wrapper: createWrapper(queryClient),
    })
    await waitFor(() => expect(registeredListeners.has('chat:done')).toBe(true))

    const store = useChatStore.getState()
    store.addSendingSession('session-1', Date.now() - 10_000)
    // A snapshot already told this client the newer run is live (version 5).
    store.applyRunStateSnapshot(
      [
        {
          sessionId: 'session-1',
          worktreeId: 'worktree-1',
          status: 'running',
          statusVersion: 5,
          activelyManaged: true,
          waitingForInput: false,
        },
      ],
      { requestedAt: Date.now() }
    )

    registeredListeners.get('chat:done')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        status_version: 4,
      },
    })
    expect(useChatStore.getState().sendingSessionIds['session-1']).toBe(true)

    registeredListeners.get('chat:done')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        status_version: 6,
      },
    })
    const state = useChatStore.getState()
    expect(state.sendingSessionIds['session-1']).toBeUndefined()
    expect(state.runStateVersions['session-1']).toBe(6)
  })

  it('drops a chat:cancelled older than the run state already applied', async () => {
    const queryClient = createQueryClient()
    renderHook(() => useStreamingEvents({ queryClient }), {
      wrapper: createWrapper(queryClient),
    })
    await waitFor(() =>
      expect(registeredListeners.has('chat:cancelled')).toBe(true)
    )
    const store = useChatStore.getState()
    store.addSendingSession('session-1', Date.now() - 10_000)
    expect(store.acceptRunStateVersion('session-1', 3)).toBe(true)

    registeredListeners.get('chat:cancelled')?.({
      payload: {
        session_id: 'session-1',
        worktree_id: 'worktree-1',
        emitted_at_ms: Date.now(),
        status_version: 2,
      },
    })
    expect(useChatStore.getState().sendingSessionIds['session-1']).toBe(true)
  })
})
