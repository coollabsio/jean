import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactNode } from 'react'
import { beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import type { AllSessionsResponse, Session } from '@/types/chat'
import { UnreadBell } from './UnreadBell'

const invokeMock = vi.fn()
const invokeForServerMock = vi.fn()
let allSessions: AllSessionsResponse | undefined
let allSessionsLoading = false
let allSessionsFetching = false
let unreadCount = 2
let unreadSessionsEnabled: boolean | undefined
let sendingSessionIds: Record<string, boolean> = {}

vi.mock('@/lib/transport', () => ({
  invoke: (...args: unknown[]) => invokeMock(...args),
  invokeForServer: (...args: unknown[]) => invokeForServerMock(...args),
}))

vi.mock('@/services/chat', () => ({
  chatQueryKeys: {
    unreadSessionCount: () => ['unread-session-count'],
  },
  useUnreadSessions: (enabled: boolean) => {
    unreadSessionsEnabled = enabled
    return {
      data: allSessions,
      isLoading: allSessionsLoading,
      isFetching: allSessionsFetching,
    }
  },
}))

let finishedSessionAnimationEnabled = true
vi.mock('@/services/preferences', () => ({
  usePreferences: () => ({
    data: {
      finished_session_animation_enabled: finishedSessionAnimationEnabled,
    },
  }),
}))

vi.mock('./useUnreadCount', () => ({
  useUnreadCount: () => unreadCount,
}))

vi.mock('@/hooks/use-mobile', () => ({
  useIsMobile: () =>
    (globalThis as typeof globalThis & { __JEAN_TEST_IS_MOBILE__?: boolean })
      .__JEAN_TEST_IS_MOBILE__ ?? false,
}))

vi.mock('@/lib/environment', async importOriginal => ({
  ...(await importOriginal()),
  isNativeApp: () =>
    (globalThis as typeof globalThis & { __JEAN_TEST_IS_NATIVE__?: boolean })
      .__JEAN_TEST_IS_NATIVE__ ?? true,
}))

let viewedSessionIds = new Set<string>()
let windowActive = true
vi.mock('@/lib/session-notifications', () => ({
  isSessionCurrentlyViewed: (id: string) => viewedSessionIds.has(id),
}))
vi.mock('@/lib/native-window', () => ({
  isWindowActive: () => windowActive,
  onWindowActivated: () => () => undefined,
}))

const selectProjectMock = vi.fn()
vi.mock('@/store/projects-store', () => ({
  useProjectsStore: {
    getState: () => ({
      selectedProjectId: 'project-1',
      selectProject: selectProjectMock,
    }),
  },
}))

const setActiveSessionMock = vi.fn()
const clearActiveWorktreeMock = vi.fn()
const setLastOpenedForProjectMock = vi.fn()
vi.mock('@/store/chat-store', () => ({
  useChatStore: Object.assign(
    (
      selector: (state: {
        sendingSessionIds: Record<string, boolean>
      }) => unknown
    ) => selector({ sendingSessionIds }),
    {
      getState: () => ({
        setActiveSession: setActiveSessionMock,
        clearActiveWorktree: clearActiveWorktreeMock,
        setLastOpenedForProject: setLastOpenedForProjectMock,
      }),
    }
  ),
}))

const markWorktreeForAutoOpenSessionMock = vi.fn()
vi.mock('@/store/ui-store', () => ({
  useUIStore: {
    getState: () => ({
      markWorktreeForAutoOpenSession: markWorktreeForAutoOpenSessionMock,
    }),
  },
}))

function session(overrides: Partial<Session>): Session {
  return {
    id: 'session-1',
    worktree_id: 'worktree-1',
    name: 'Session one',
    created_at: 1,
    updated_at: 2_000,
    last_opened_at: 1_000,
    messages: [],
    archived_at: null,
    backend: 'claude',
    backend_session_id: null,
    claude_session_id: null,
    codex_session_id: null,
    cursor_session_id: null,
    opencode_session_id: null,
    last_run_status: 'completed',
    waiting_for_input: false,
    waiting_for_input_type: null,
    is_reviewing: false,
    ...overrides,
  } as Session
}

beforeAll(() => {
  Element.prototype.scrollIntoView = vi.fn()
})

function renderWithQueryClient(children: ReactNode) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  return render(children, {
    wrapper: ({ children: wrappedChildren }) => (
      <QueryClientProvider client={queryClient}>
        {wrappedChildren}
      </QueryClientProvider>
    ),
  })
}

async function openDropdown() {
  const user = userEvent.setup()
  renderWithQueryClient(<UnreadBell />)
  await user.click(screen.getByRole('button', { name: /2 finished sessions/i }))
  await screen.findByText('Session one')
  return user
}

describe('UnreadBell', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    ;(
      globalThis as typeof globalThis & { __JEAN_TEST_IS_MOBILE__?: boolean }
    ).__JEAN_TEST_IS_MOBILE__ = false
    ;(
      globalThis as typeof globalThis & { __JEAN_TEST_IS_NATIVE__?: boolean }
    ).__JEAN_TEST_IS_NATIVE__ = true
    unreadCount = 2
    allSessionsLoading = false
    allSessionsFetching = false
    sendingSessionIds = {}
    viewedSessionIds = new Set()
    windowActive = true
    finishedSessionAnimationEnabled = true
    allSessions = {
      entries: [
        {
          project_id: 'project-1',
          project_name: 'Jean',
          worktree_id: 'worktree-1',
          worktree_name: 'main',
          worktree_path: '/repo',
          sessions: [
            session({
              id: 'session-1',
              name: 'Session one',
              updated_at: 2_000,
            }),
            session({
              id: 'session-2',
              name: 'Session two',
              updated_at: 1_900,
            }),
          ],
        },
      ],
    }
    invokeMock.mockResolvedValue(undefined)
    invokeForServerMock.mockResolvedValue(undefined)
  })

  it('loads the unread list before the popover opens while sessions are unread', () => {
    renderWithQueryClient(<UnreadBell />)
    expect(unreadSessionsEnabled).toBe(true)
  })

  it('does not load the unread list when nothing is unread', () => {
    unreadCount = 0
    renderWithQueryClient(<UnreadBell />)
    expect(unreadSessionsEnabled).toBe(false)
  })

  it('shows sessions that finish loading after the shortcut opens the popover', async () => {
    const loadedSessions = allSessions
    allSessions = undefined
    allSessionsLoading = true
    const view = renderWithQueryClient(<UnreadBell />)

    fireEvent(window, new CustomEvent('command:open-unread-sessions'))

    expect(
      screen.getByRole('button', { name: /2 finished sessions/i })
    ).toBeInTheDocument()
    allSessions = loadedSessions
    allSessionsLoading = false
    view.rerender(<UnreadBell />)

    expect(await screen.findByText('Session one')).toBeInTheDocument()
  })

  it('does not snapshot a stale empty list while the first open refetches', async () => {
    unreadCount = 1
    allSessions = { entries: [] }
    allSessionsFetching = true
    const view = renderWithQueryClient(<UnreadBell />)

    await userEvent.click(
      screen.getByRole('button', { name: /1 finished session/i })
    )

    expect(
      screen.getByRole('button', { name: /1 finished session/i })
    ).toBeInTheDocument()

    allSessions = {
      entries: [
        {
          project_id: 'project-1',
          project_name: 'Jean',
          worktree_id: 'worktree-1',
          worktree_name: 'main',
          worktree_path: '/repo',
          sessions: [session({ id: 'session-1', name: 'Session one' })],
        },
      ],
    }
    allSessionsFetching = false
    view.rerender(<UnreadBell />)

    expect(await screen.findByText('Session one')).toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: /1 finished session/i })
    ).toBeInTheDocument()
  })

  it('shows a new finished session on the first open after the last one was read', async () => {
    ;(
      globalThis as typeof globalThis & { __JEAN_TEST_IS_NATIVE__?: boolean }
    ).__JEAN_TEST_IS_NATIVE__ = false
    unreadCount = 1
    allSessions = {
      entries: [
        {
          project_id: 'project-1',
          project_name: 'Jean',
          worktree_id: 'worktree-1',
          worktree_name: 'main',
          worktree_path: '/repo',
          sessions: [session({ id: 'session-1', name: 'Session one' })],
        },
      ],
    }
    const user = userEvent.setup()
    const view = renderWithQueryClient(<UnreadBell />)

    await user.click(
      screen.getByRole('button', { name: /1 finished session/i })
    )
    await user.click(screen.getByText('Session one'))
    await waitFor(() =>
      expect(screen.queryByText('Session one')).not.toBeInTheDocument()
    )

    unreadCount = 0
    allSessions = { entries: [] }
    view.rerender(<UnreadBell />)
    unreadCount = 1
    view.rerender(<UnreadBell />)

    await user.click(
      screen.getByRole('button', { name: /1 finished session/i })
    )
    expect(screen.queryByText('Session one')).not.toBeInTheDocument()

    allSessions = {
      entries: [
        {
          project_id: 'project-1',
          project_name: 'Jean',
          worktree_id: 'worktree-1',
          worktree_name: 'main',
          worktree_path: '/repo',
          sessions: [session({ id: 'session-2', name: 'Session two' })],
        },
      ],
    }
    view.rerender(<UnreadBell />)

    expect(await screen.findByText('Session two')).toBeInTheDocument()
  })

  it('shows the refetched session when the cached one was read elsewhere', async () => {
    unreadCount = 1
    allSessions = {
      entries: [
        {
          project_id: 'project-1',
          project_name: 'Jean',
          worktree_id: 'worktree-1',
          worktree_name: 'main',
          worktree_path: '/repo',
          sessions: [session({ id: 'session-1', name: 'Session one' })],
        },
      ],
    }
    allSessionsFetching = true
    const view = renderWithQueryClient(<UnreadBell />)

    await userEvent.click(
      screen.getByRole('button', { name: /1 finished session/i })
    )

    allSessions = {
      entries: [
        {
          project_id: 'project-1',
          project_name: 'Jean',
          worktree_id: 'worktree-1',
          worktree_name: 'main',
          worktree_path: '/repo',
          sessions: [session({ id: 'session-2', name: 'Session two' })],
        },
      ],
    }
    allSessionsFetching = false
    view.rerender(<UnreadBell />)

    expect(await screen.findByText('Session two')).toBeInTheDocument()
    expect(screen.queryByText('No unread sessions')).not.toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: /1 finished session/i })
    ).toBeInTheDocument()
  })

  it('shows cached unread sessions on the first click while refetching', async () => {
    allSessionsFetching = true
    renderWithQueryClient(<UnreadBell />)

    await userEvent.click(
      screen.getByRole('button', { name: /2 finished sessions/i })
    )

    expect(screen.getByText('Session one')).toBeInTheDocument()
    expect(screen.getByText('Session two')).toBeInTheDocument()
  })

  it('opens the list instead of selecting the only unread session from the bell', async () => {
    unreadCount = 1
    allSessions = {
      entries: [
        {
          project_id: 'project-1',
          project_name: 'Jean',
          worktree_id: 'worktree-1',
          worktree_name: 'main',
          worktree_path: '/repo',
          sessions: [session({ id: 'session-1', name: 'Session one' })],
        },
      ],
    }
    renderWithQueryClient(<UnreadBell />)

    await userEvent.click(
      screen.getByRole('button', { name: /1 finished session/i })
    )

    expect(screen.getByText('Session one')).toBeInTheDocument()
    expect(markWorktreeForAutoOpenSessionMock).not.toHaveBeenCalled()

    await userEvent.click(screen.getByText('Session one'))

    expect(markWorktreeForAutoOpenSessionMock).toHaveBeenCalledWith(
      'worktree-1',
      'session-1'
    )
  })

  it('shows a running Claude session instead of stale waiting state', async () => {
    sendingSessionIds = { 'session-1': true }
    const firstEntry = allSessions?.entries[0]
    if (!firstEntry) throw new Error('Expected an unread session entry')
    firstEntry.sessions[0] = session({
      waiting_for_input: true,
      waiting_for_input_type: 'question',
      last_run_status: 'running',
    })

    await openDropdown()

    const row = screen.getByText('Session one').closest('button')
    expect(row?.querySelector('svg')?.getAttribute('class') ?? '').toContain(
      'animate-spin'
    )
  })

  it('marks a finished session read while it is open on screen', async () => {
    viewedSessionIds = new Set(['session-2'])
    renderWithQueryClient(<UnreadBell />)

    await waitFor(() => {
      expect(invokeMock).toHaveBeenCalledWith('set_session_last_opened', {
        sessionId: 'session-2',
      })
    })
    expect(invokeMock).not.toHaveBeenCalledWith('set_session_last_opened', {
      sessionId: 'session-1',
    })
  })

  it('does not mark the open session read while the window has no focus', () => {
    viewedSessionIds = new Set(['session-2'])
    windowActive = false
    renderWithQueryClient(<UnreadBell />)

    expect(invokeMock).not.toHaveBeenCalled()
  })

  it('marks the focused unread session read when R is pressed', async () => {
    const user = await openDropdown()

    await user.keyboard('{ArrowDown}')
    await user.keyboard('r')

    await waitFor(() => {
      expect(invokeMock).toHaveBeenCalledWith('set_session_last_opened', {
        sessionId: 'session-2',
      })
    })
    expect(screen.queryByText('Session two')).not.toBeInTheDocument()
    expect(screen.getByText('Session one')).toBeInTheDocument()
  })

  it('marks all sessions read on their owning instances', async () => {
    allSessions = {
      entries: [
        {
          project_id: 'project-1',
          project_name: 'Jean',
          worktree_id: 'worktree-1',
          worktree_name: 'main',
          worktree_path: '/repo',
          serverId: 'local',
          serverName: 'Local',
          sessions: [session({ id: 'session-1' })],
        },
        {
          project_id: 'remote-1:project-2',
          project_name: 'API',
          worktree_id: 'remote-1:worktree-2',
          worktree_name: 'feature',
          worktree_path: '/api',
          serverId: 'remote-1',
          serverName: 'Build box',
          sessions: [
            session({ id: 'remote-1:session-2', name: 'Remote session' }),
          ],
        },
      ],
    }

    const user = await openDropdown()
    await user.click(screen.getByRole('button', { name: 'Mark all read' }))

    await waitFor(() => {
      expect(invokeForServerMock).toHaveBeenCalledWith(
        'local',
        'set_session_last_opened',
        { sessionId: 'session-1' }
      )
      expect(invokeForServerMock).toHaveBeenCalledWith(
        'remote-1',
        'set_session_last_opened',
        { sessionId: 'session-2' }
      )
    })
  })

  it('shows an R keyboard affordance on the focused unread row', async () => {
    await openDropdown()

    const firstRow = screen.getByText('Session one').closest('button')
    const secondRow = screen.getByText('Session two').closest('button')

    if (!firstRow || !secondRow) {
      throw new Error('Expected both unread session rows to render')
    }

    expect(within(firstRow).getByText('R')).toBeInTheDocument()
    expect(within(secondRow).queryByText('R')).not.toBeInTheDocument()

    fireEvent.mouseEnter(secondRow)

    expect(within(secondRow).getByText('R')).toBeInTheDocument()
    expect(within(firstRow).queryByText('R')).not.toBeInTheDocument()
  })

  it('shows the finished sessions shortcut hint while a modifier is held on native desktop', () => {
    renderWithQueryClient(<UnreadBell />)

    expect(
      screen
        .getByText(/(?:⌘|⌃|Ctrl) \+ ⇧|Shift \+ F/i)
        .closest('[data-mod-hint]')
    ).not.toBeNull()
  })

  it('uses a bell ring animation on the finished-sessions badge by default', () => {
    const { container } = renderWithQueryClient(<UnreadBell />)

    const bell = container.querySelector('svg')
    expect(bell?.getAttribute('class') ?? '').toContain('bell-ring')
    expect(container.querySelector('.finished-session-glow')).toBeNull()
    expect(container.querySelector('.card-border-spin')).toBeNull()
  })

  it('disables the finished-sessions animation when preference is off', () => {
    finishedSessionAnimationEnabled = false
    const { container } = renderWithQueryClient(<UnreadBell />)

    const bell = container.querySelector('svg')
    expect(bell?.getAttribute('class') ?? '').not.toContain('bell-ring')
    expect(container.querySelector('.finished-session-glow')).toBeNull()
    expect(container.querySelector('.card-border-spin')).toBeNull()
    expect(
      screen.getByRole('button', { name: /2 finished sessions/i })
    ).toBeInTheDocument()
  })

  it('hides unread keyboard affordances in web access', async () => {
    ;(
      globalThis as typeof globalThis & { __JEAN_TEST_IS_NATIVE__?: boolean }
    ).__JEAN_TEST_IS_NATIVE__ = false

    const user = await openDropdown()

    expect(
      screen.queryByText(/(?:⌘|⌃|Ctrl) \+ (?:⇧|Shift) \+ F/i)
    ).not.toBeInTheDocument()

    const firstRow = screen.getByText('Session one').closest('button')
    if (!firstRow) throw new Error('Expected first unread session row')
    expect(within(firstRow).queryByText('R')).not.toBeInTheDocument()

    await user.keyboard('r')

    expect(invokeMock).not.toHaveBeenCalled()
    expect(screen.getByText('Session one')).toBeInTheDocument()
  })

  it('hides unread keyboard affordances on mobile', async () => {
    ;(
      globalThis as typeof globalThis & { __JEAN_TEST_IS_MOBILE__?: boolean }
    ).__JEAN_TEST_IS_MOBILE__ = true

    const user = await openDropdown()

    expect(
      screen.queryByText(/(?:⌘|⌃|Ctrl) \+ (?:⇧|Shift) \+ F/i)
    ).not.toBeInTheDocument()

    const firstRow = screen.getByText('Session one').closest('button')
    if (!firstRow) throw new Error('Expected first unread session row')
    expect(within(firstRow).queryByText('R')).not.toBeInTheDocument()

    await user.keyboard('r')

    expect(invokeMock).not.toHaveBeenCalled()
    expect(screen.getByText('Session one')).toBeInTheDocument()
  })
})
