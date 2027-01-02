import { beforeEach, describe, expect, it, vi } from 'vitest'
import { QueryClient } from '@tanstack/react-query'

vi.mock('@/lib/transport', () => ({
  invoke: vi.fn(),
}))

vi.mock('@/lib/environment', () => ({
  hasBackend: () => true,
  hasBackendTransport: () => true,
}))

vi.mock('@/lib/terminal-instances', () => ({
  disposeTerminal: vi.fn(),
}))

vi.mock('sonner', () => ({
  toast: { success: vi.fn(), error: vi.fn() },
}))

import {
  canReconnectSession,
  isDuplicateSendError,
  prefetchSessions,
  prefetchWorktreeDefaultSession,
  reconnectNativeCliSession,
  touchRecentSessionCaches,
  loadOlderSessionRuns,
} from './chat'
import { preserveQueryCacheOnError } from '@/lib/query-error'
import { useChatStore } from '@/store/chat-store'
import { useUIStore } from '@/store/ui-store'
import { useTerminalStore } from '@/store/terminal-store'
import { toast } from 'sonner'
import { disposeTerminal } from '@/lib/terminal-instances'
import { isUnreadSession } from '@/components/unread/unread-utils'
import type { Session } from '@/types/chat'

const toastMock = toast as unknown as {
  success: ReturnType<typeof vi.fn>
  error: ReturnType<typeof vi.fn>
}

describe('touchRecentSessionCaches', () => {
  it('updates and reorders a continued session immediately', () => {
    const queryClient = new QueryClient()
    const session = (id: string, timestamp: number) => ({
      session: {
        id,
        name: id,
        order: 0,
        created_at: timestamp,
        updated_at: timestamp,
        last_opened_at: timestamp,
        last_run_status: 'completed' as const,
        messages: [],
      },
      lastActivityAt: timestamp,
    })
    const key = ['recent-worktrees', 'projects', 10, 'old']
    queryClient.setQueryData(key, {
      items: [session('new', 200), session('old', 100)],
    })

    touchRecentSessionCaches(queryClient, 'old', 300)

    const result = queryClient.getQueryData<{
      items: {
        lastActivityAt: number
        session: Session
      }[]
    }>(key)
    expect(result?.items.map(item => item.session.id)).toEqual(['old', 'new'])
    expect(result?.items[0]?.lastActivityAt).toBe(300)
    expect(result?.items[0]?.session.last_message_at).toBe(300)
    // Unread would move the row to "Needs you" before "Working".
    const sent = result?.items[0]?.session
    expect(sent && isUnreadSession(sent)).toBe(false)
    expect(sent?.last_run_status).toBe('running')
  })
})

describe('isDuplicateSendError', () => {
  it('recognizes the run-log duplicate guard error', () => {
    expect(
      isDuplicateSendError(
        'Session session-1 already has a Running run — refusing to create duplicate'
      )
    ).toBe(true)
  })

  it('recognizes the active-request duplicate guard error', () => {
    expect(
      isDuplicateSendError(new Error('Session already has an active request'))
    ).toBe(true)
  })

  it('does not classify unrelated send errors as duplicates', () => {
    expect(isDuplicateSendError('CLI process failed')).toBe(false)
  })
})

describe('transient WebSocket query failures', () => {
  it('rethrows disconnects so TanStack Query preserves cached session data', () => {
    const error = new Error('WebSocket disconnected')

    expect(() => preserveQueryCacheOnError(error)).toThrow(error)
  })

  it('does not convert other load failures into empty session data', () => {
    const error = new Error('session file is invalid')

    expect(() => preserveQueryCacheOnError(error)).toThrow(error)
  })
})

describe('prefetchSessions', () => {
  beforeEach(() => {
    ;(window as unknown as Record<string, unknown>).__JEAN_E2E_MOCK__ = true
    useChatStore.setState({
      sessionWorktreeMap: {},
      worktreePaths: {},
      reviewingSessions: {},
      waitingForInputSessionIds: {},
      executionModes: {},
      sessionLabels: {},
      reviewResults: {},
      answeredQuestions: {},
      submittedAnswers: {},
      fixedReviewFindings: {},
    })
  })

  it('hydrates answered question state and submitted answers from prefetched sessions', async () => {
    const { invoke } = await import('@/lib/transport')
    ;(invoke as ReturnType<typeof vi.fn>).mockResolvedValueOnce({
      worktree_id: 'wt-1',
      sessions: [
        {
          id: 'session-1',
          name: 'Session 1',
          order: 0,
          created_at: 1,
          updated_at: 1,
          messages: [],
          version: 2,
          answered_questions: ['tool-1'],
          submitted_answers: {
            'tool-1': [{ questionIndex: 0, selectedOptions: [1] }],
          },
          fixed_findings: [],
          waiting_for_input: false,
        },
      ],
      active_session_id: 'session-1',
      version: 2,
    })

    const queryClient = new QueryClient({
      defaultOptions: {
        queries: { retry: false },
        mutations: { retry: false },
      },
    })

    await prefetchSessions(queryClient, 'wt-1', '/tmp/wt-1')

    const state = useChatStore.getState()
    expect(state.sessionWorktreeMap['session-1']).toBe('wt-1')
    expect(state.answeredQuestions['session-1']?.has('tool-1')).toBe(true)
    expect(state.submittedAnswers['session-1']).toEqual({
      'tool-1': [{ questionIndex: 0, selectedOptions: [1] }],
    })
  })

  it('merges prefetched answers with in-memory answers instead of replacing them (#779)', async () => {
    useChatStore.setState({
      answeredQuestions: {
        'session-1': new Set(['memory-tool']),
        'session-other': new Set(['other-tool']),
      },
      submittedAnswers: {
        'session-1': {
          'memory-tool': [{ questionIndex: 0, selectedOptions: [2] }],
          'shared-tool': [{ questionIndex: 0, selectedOptions: [2] }],
        },
      },
    })
    const { invoke } = await import('@/lib/transport')
    ;(invoke as ReturnType<typeof vi.fn>).mockResolvedValueOnce({
      worktree_id: 'wt-1',
      sessions: [
        {
          id: 'session-1',
          name: 'Session 1',
          order: 0,
          created_at: 1,
          updated_at: 1,
          messages: [],
          version: 2,
          answered_questions: ['disk-tool'],
          submitted_answers: {
            'disk-tool': [{ questionIndex: 0, selectedOptions: [0] }],
            'shared-tool': [{ questionIndex: 0, selectedOptions: [0] }],
          },
          fixed_findings: [],
          waiting_for_input: false,
        },
      ],
      active_session_id: 'session-1',
      version: 2,
    })

    const queryClient = new QueryClient({
      defaultOptions: {
        queries: { retry: false },
        mutations: { retry: false },
      },
    })

    await prefetchSessions(queryClient, 'wt-1', '/tmp/wt-1')

    const state = useChatStore.getState()
    expect(state.answeredQuestions['session-1']).toEqual(
      new Set(['disk-tool', 'memory-tool'])
    )
    expect(state.answeredQuestions['session-other']).toEqual(
      new Set(['other-tool'])
    )
    expect(state.submittedAnswers['session-1']).toEqual({
      'disk-tool': [{ questionIndex: 0, selectedOptions: [0] }],
      'memory-tool': [{ questionIndex: 0, selectedOptions: [2] }],
      // In-memory answer wins over the on-disk one
      'shared-tool': [{ questionIndex: 0, selectedOptions: [2] }],
    })
  })
})

describe('reconnectNativeCliSession', () => {
  const terminalSession: Session = {
    id: 'session-1',
    name: 'Claude',
    order: 0,
    created_at: 1,
    updated_at: 1,
    messages: [],
    version: 2,
    backend: 'claude',
    claude_session_id: 'abc123',
    primary_surface: 'terminal',
    terminal_command: '/usr/local/bin/claude',
    terminal_label: 'Claude',
  } as Session

  beforeEach(async () => {
    toastMock.success.mockClear()
    toastMock.error.mockClear()
    ;(disposeTerminal as ReturnType<typeof vi.fn>).mockClear()
    ;(disposeTerminal as ReturnType<typeof vi.fn>).mockResolvedValue(undefined)
    const { invoke } = await import('@/lib/transport')
    ;(invoke as ReturnType<typeof vi.fn>).mockClear()
    ;(invoke as ReturnType<typeof vi.fn>).mockResolvedValue(undefined)
    useUIStore.setState({ sessionPrimarySurface: {}, sessionTerminalIds: {} })
    useTerminalStore.setState({ terminals: {}, modalTerminalOpen: {} })
    // reconnectNativeCliSession calls setActiveSession; isolate the chat-store
    // from the neighbouring describe block.
    useChatStore.setState({ activeSessionIds: {}, sessionWorktreeMap: {} })
  })

  it('relaunches the terminal and restores the terminal surface', async () => {
    await reconnectNativeCliSession(terminalSession, 'wt-1')

    const ui = useUIStore.getState()
    expect(ui.sessionPrimarySurface['session-1']).toBe('terminal')
    const terminalId = ui.sessionTerminalIds['session-1']
    expect(terminalId).toBeDefined()

    const terminal = useTerminalStore
      .getState()
      .terminals['wt-1']?.find(t => t.id === terminalId)
    // Resumes the same Claude conversation via --resume <id>.
    expect(terminal?.command).toBe('/usr/local/bin/claude')
    expect(terminal?.commandArgs).toEqual(['--resume', 'abc123'])
  })

  it('preserves native CLI global flags when resuming', async () => {
    await reconnectNativeCliSession(
      {
        ...terminalSession,
        terminal_command_args: [
          '--permission-mode',
          'bypassPermissions',
          '--session-id',
          'abc123',
        ],
      },
      'wt-1'
    )

    const terminalId = useUIStore.getState().sessionTerminalIds['session-1']
    const terminal = useTerminalStore
      .getState()
      .terminals['wt-1']?.find(t => t.id === terminalId)
    expect(terminal?.commandArgs).toEqual([
      '--permission-mode',
      'bypassPermissions',
      '--resume',
      'abc123',
    ])
  })

  it('refuses to reconnect native sessions without a persisted resume ID', () => {
    expect(
      canReconnectSession({
        ...terminalSession,
        claude_session_id: undefined,
        terminal_command_args: ['--permission-mode', 'bypassPermissions'],
      })
    ).toBe(false)
  })

  it('opens the modal drawer and toasts by default (manual reconnect)', async () => {
    await reconnectNativeCliSession(terminalSession, 'wt-1')

    expect(useTerminalStore.getState().modalTerminalOpen['wt-1']).toBe(true)
    expect(toastMock.success).toHaveBeenCalledTimes(1)
  })

  it('stays silent and inline when openModal/showToast are false (startup auto-restore)', async () => {
    await reconnectNativeCliSession(terminalSession, 'wt-1', {
      openModal: false,
      showToast: false,
      markOpened: false,
    })

    // Terminal still restored...
    expect(useUIStore.getState().sessionTerminalIds['session-1']).toBeDefined()
    // ...but no floating drawer pops and no toast fires.
    expect(
      useTerminalStore.getState().modalTerminalOpen['wt-1']
    ).toBeUndefined()
    expect(toastMock.success).not.toHaveBeenCalled()
  })

  it('does not mark the session opened when markOpened is false', async () => {
    const { invoke } = await import('@/lib/transport')

    await reconnectNativeCliSession(terminalSession, 'wt-1', {
      openModal: false,
      showToast: false,
      markOpened: false,
    })

    expect(invoke).not.toHaveBeenCalledWith('set_session_last_opened', {
      sessionId: 'session-1',
    })
  })

  it('marks the session opened by default (manual reconnect)', async () => {
    const { invoke } = await import('@/lib/transport')

    await reconnectNativeCliSession(terminalSession, 'wt-1')

    expect(invoke).toHaveBeenCalledWith('set_session_last_opened', {
      sessionId: 'session-1',
    })
  })

  it('keeps the Jean session id when reconnecting a native CLI terminal', async () => {
    await reconnectNativeCliSession(terminalSession, 'wt-1', {
      openModal: false,
      showToast: false,
    })

    expect(useTerminalStore.getState().terminals['wt-1']?.[0]?.sessionId).toBe(
      'session-1'
    )
  })

  it('continues reconnecting when old terminal disposal fails', async () => {
    useUIStore.setState({
      sessionPrimarySurface: {},
      sessionTerminalIds: { 'session-1': 'old-terminal' },
    })
    useTerminalStore.setState({
      terminals: {
        'wt-1': [
          {
            id: 'old-terminal',
            worktreeId: 'wt-1',
            label: 'Old Terminal',
            command: 'claude',
          },
        ],
      },
      modalTerminalOpen: {},
    })
    ;(disposeTerminal as ReturnType<typeof vi.fn>).mockRejectedValueOnce(
      new Error('already disposed')
    )

    await reconnectNativeCliSession(terminalSession, 'wt-1')

    const terminalId = useUIStore.getState().sessionTerminalIds['session-1']
    expect(terminalId).toBeDefined()
    expect(terminalId).not.toBe('old-terminal')
    expect(
      useTerminalStore
        .getState()
        .terminals['wt-1']?.some(terminal => terminal.id === 'old-terminal')
    ).toBe(false)
  })
})

describe('prefetchWorktreeDefaultSession', () => {
  const sessionStub = (id: string, archived = false) => ({
    id,
    name: id,
    order: 0,
    created_at: 0,
    updated_at: 0,
    messages: [],
    archived_at: archived ? 1 : null,
  })

  beforeEach(async () => {
    useChatStore.setState({ activeSessionIds: {} })
    const { invoke } = await import('@/lib/transport')
    ;(invoke as ReturnType<typeof vi.fn>).mockReset()
  })

  it('loads the backend-active session the worktree opens by default', async () => {
    const { invoke } = await import('@/lib/transport')
    const invokeMock = invoke as ReturnType<typeof vi.fn>
    invokeMock.mockImplementation(async (command: string, args: unknown) => {
      if (command === 'get_sessions') {
        return {
          worktree_id: 'wt-1',
          sessions: [sessionStub('s-1'), sessionStub('s-2')],
          active_session_id: 's-2',
        }
      }
      if (command === 'get_session') {
        const { sessionId } = args as { sessionId: string }
        return { ...sessionStub(sessionId), messages: [{ id: 'm-1' }] }
      }
      throw new Error(`unexpected ${command}`)
    })
    const queryClient = new QueryClient()

    await prefetchWorktreeDefaultSession(queryClient, 'wt-1', '/tmp/wt-1')

    expect(
      queryClient.getQueryData<Session>(['chat', 'session', 's-2'])?.messages
    ).toHaveLength(1)
    expect(queryClient.getQueryData(['chat', 'session', 's-1'])).toBeUndefined()
  })

  it('prefers the session the user last had open and reuses a cached list', async () => {
    const { invoke } = await import('@/lib/transport')
    const invokeMock = invoke as ReturnType<typeof vi.fn>
    invokeMock.mockImplementation(async (_command: string, args: unknown) => ({
      ...sessionStub((args as { sessionId: string }).sessionId),
    }))
    const queryClient = new QueryClient()
    queryClient.setQueryData(['chat', 'sessions', 'wt-1'], {
      worktree_id: 'wt-1',
      sessions: [sessionStub('s-1'), sessionStub('s-2')],
      active_session_id: 's-2',
    })
    useChatStore.setState({ activeSessionIds: { 'wt-1': 's-1' } })

    await prefetchWorktreeDefaultSession(queryClient, 'wt-1', '/tmp/wt-1')

    expect(invokeMock).toHaveBeenCalledTimes(1)
    expect(invokeMock).toHaveBeenCalledWith('get_session', {
      worktreeId: 'wt-1',
      worktreePath: '/tmp/wt-1',
      sessionId: 's-1',
      previewToolOutputs: true,
      holdBackSubagentCalls: true,
      limit: 1,
    })
  })

  it('shows the latest run first and loads older runs in pages on demand', async () => {
    const { invoke } = await import('@/lib/transport')
    const invokeMock = invoke as ReturnType<typeof vi.fn>
    invokeMock.mockImplementation(async (command: string, args: unknown) => {
      if (command === 'get_session') {
        return {
          ...sessionStub('s-1'),
          messages: [{ id: 'u-12' }, { id: 'a-12' }],
          total_runs: 13,
          loaded_run_start_index: 12,
        }
      }
      if (command === 'load_older_session_messages') {
        const { beforeRunIndex } = args as { beforeRunIndex: number }
        expect(args).toEqual({
          sessionId: 's-1',
          beforeRunIndex,
          limit: 10,
          previewToolOutputs: true,
          holdBackSubagentCalls: true,
        })
        const start = Math.max(0, beforeRunIndex - 10)
        return {
          messages: [{ id: `u-${start}` }],
          total_runs: 13,
          loaded_run_start_index: start,
        }
      }
      throw new Error(`unexpected ${command}`)
    })
    const queryClient = new QueryClient()
    queryClient.setQueryData(['chat', 'sessions', 'wt-1'], {
      worktree_id: 'wt-1',
      sessions: [sessionStub('s-1')],
      active_session_id: 's-1',
    })
    const cached = () =>
      queryClient.getQueryData<Session>(['chat', 'session', 's-1'])

    await prefetchWorktreeDefaultSession(queryClient, 'wt-1', '/tmp/wt-1')
    expect(cached()?.messages.map(message => message.id)).toEqual([
      'u-12',
      'a-12',
    ])
    // Nothing older loads until the user scrolls up.
    expect(invokeMock).not.toHaveBeenCalledWith(
      'load_older_session_messages',
      expect.anything()
    )

    // A second call while the first runs shares it.
    await Promise.all([
      loadOlderSessionRuns(queryClient, 's-1'),
      loadOlderSessionRuns(queryClient, 's-1'),
    ])
    expect(cached()?.loaded_run_start_index).toBe(2)
    await loadOlderSessionRuns(queryClient, 's-1')
    await loadOlderSessionRuns(queryClient, 's-1') // nothing older is left
    expect(cached()?.messages.map(message => message.id)).toEqual([
      'u-0',
      'u-2',
      'u-12',
      'a-12',
    ])
    expect(
      invokeMock.mock.calls.filter(
        ([command]) => command === 'load_older_session_messages'
      )
    ).toHaveLength(2)
  })

  it('merges the newest run into a cached session', async () => {
    const { invoke } = await import('@/lib/transport')
    const invokeMock = invoke as ReturnType<typeof vi.fn>
    invokeMock.mockImplementation(async () => ({
      ...sessionStub('s-1'),
      messages: [
        { id: 'u-2', role: 'user', content: 'two' },
        { id: 'a-2', role: 'assistant', content: 'done' },
      ],
      total_runs: 2,
      loaded_run_start_index: 1,
    }))
    const queryClient = new QueryClient()
    queryClient.setQueryData(['chat', 'sessions', 'wt-1'], {
      worktree_id: 'wt-1',
      sessions: [sessionStub('s-1')],
      active_session_id: 's-1',
    })
    queryClient.setQueryData(['chat', 'session', 's-1'], {
      ...sessionStub('s-1'),
      messages: [
        { id: 'u-1', role: 'user', content: 'one' },
        { id: 'a-1', role: 'assistant', content: 'old' },
        { id: 'u-2', role: 'user', content: 'two' },
      ],
      loaded_run_start_index: 0,
    })
    // Stale so prefetch refetches.
    await queryClient.invalidateQueries({
      queryKey: ['chat', 'session', 's-1'],
    })

    await prefetchWorktreeDefaultSession(queryClient, 'wt-1', '/tmp/wt-1')

    expect(invokeMock).toHaveBeenCalledTimes(1)
    expect(invokeMock).toHaveBeenCalledWith('get_session', {
      worktreeId: 'wt-1',
      worktreePath: '/tmp/wt-1',
      sessionId: 's-1',
      previewToolOutputs: true,
      holdBackSubagentCalls: true,
      limit: 1,
    })
    const cached = queryClient.getQueryData<Session>(['chat', 'session', 's-1'])
    expect(cached?.messages.map(message => message.id)).toEqual([
      'u-1',
      'a-1',
      'u-2',
      'a-2',
    ])
    expect(cached?.loaded_run_start_index).toBe(0)
  })

  it('loads the full history when the cache misses more runs than a tail holds', async () => {
    const { invoke } = await import('@/lib/transport')
    const invokeMock = invoke as ReturnType<typeof vi.fn>
    invokeMock.mockImplementation(async (_command: string, args: unknown) => {
      const { limit } = args as { limit?: number }
      return limit
        ? {
            ...sessionStub('s-1'),
            messages: [{ id: 'u-30', role: 'user', content: 'thirty' }],
            loaded_run_start_index: 40 - limit,
          }
        : {
            ...sessionStub('s-1'),
            messages: [{ id: 'u-1', role: 'user', content: 'all' }],
            loaded_run_start_index: 0,
          }
    })
    const queryClient = new QueryClient()
    queryClient.setQueryData(['chat', 'sessions', 'wt-1'], {
      worktree_id: 'wt-1',
      sessions: [sessionStub('s-1')],
      active_session_id: 's-1',
    })
    queryClient.setQueryData(['chat', 'session', 's-1'], {
      ...sessionStub('s-1'),
      messages: [{ id: 'u-0', role: 'user', content: 'zero' }],
    })
    await queryClient.invalidateQueries({
      queryKey: ['chat', 'session', 's-1'],
    })

    await prefetchWorktreeDefaultSession(queryClient, 'wt-1', '/tmp/wt-1')

    expect(
      invokeMock.mock.calls.map(
        ([, args]) => (args as { limit?: number }).limit
      )
    ).toEqual([1, 10, undefined])
    expect(
      queryClient
        .getQueryData<Session>(['chat', 'session', 's-1'])
        ?.messages.map(message => message.id)
    ).toEqual(['u-1'])
  })

  it('does nothing when the session list fails to load', async () => {
    const { invoke } = await import('@/lib/transport')
    const invokeMock = invoke as ReturnType<typeof vi.fn>
    invokeMock.mockRejectedValue(new Error('offline'))
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })

    await expect(
      prefetchWorktreeDefaultSession(queryClient, 'wt-1', '/tmp/wt-1')
    ).resolves.toBeUndefined()
    expect(invokeMock).toHaveBeenCalledTimes(1)
  })
})
