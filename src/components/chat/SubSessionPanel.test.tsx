import { beforeEach, describe, expect, it, vi } from 'vitest'
import userEvent from '@testing-library/user-event'
import { render, screen, within } from '@/test/test-utils'
import { useChatStore } from '@/store/chat-store'
import { useProjectsStore } from '@/store/projects-store'
import { useSubSessionStore } from '@/store/sub-session-store'
import type * as Environment from '@/lib/environment'
import type * as Transport from '@/lib/transport'
import type { Session } from '@/types/chat'
import { SubSessionPanel, SubSessionStrip } from './SubSessionPanel'

const invoke = vi.hoisted(() => vi.fn())
vi.mock('@/lib/transport', async importOriginal => ({
  ...(await importOriginal<typeof Transport>()),
  invoke,
}))
vi.mock('@/lib/environment', async importOriginal => ({
  ...(await importOriginal<typeof Environment>()),
  hasBackendTransport: () => true,
  hasBackend: () => true,
}))

const now = Math.floor(Date.now() / 1000)

function session(partial: Partial<Session> & { id: string }): Session {
  return {
    name: partial.id,
    order: 0,
    created_at: now - 600,
    updated_at: now - 60,
    messages: [],
    ...partial,
  }
}

const lead = session({ id: 'lead', name: 'Plan the release' })
const running = session({
  id: 'child-a',
  name: 'Write changelog',
  last_run_status: 'running',
  last_run_started_at: now - 65,
  delegated_by: { origin_session_id: 'lead', origin_worktree_id: 'wt' },
})
const finished = session({
  id: 'child-b',
  name: 'Check CI',
  last_run_status: 'completed',
  updated_at: now - 30,
  delegated_by: {
    origin_session_id: 'lead',
    origin_worktree_id: 'wt',
    outcome: {
      status: 'done',
      body: 'CI is green on main.',
      ended_at: now - 120,
      reported_at: now - 100,
    },
  },
})
const unrelated = session({ id: 'other', name: 'Fix flaky test' })
const sessions = [lead, running, finished, unrelated]

beforeEach(() => {
  invoke.mockResolvedValue([])
  useChatStore.setState({
    sendingSessionIds: { 'child-a': true },
    executingModes: { 'child-a': 'build' },
    activeSessionIds: {},
  })
  useSubSessionStore.setState({
    railPanelSessionIds: new Set(),
    openStripSessionIds: new Set(),
    openFinishedSessionIds: new Set(),
  })
})

describe('SubSessionPanel', () => {
  it('lists the sub-sessions with live status and time, without the last reply', async () => {
    render(
      <SubSessionPanel sessionId="lead" sessions={sessions} worktreeId="wt" />
    )

    const panel = screen.getByRole('complementary', { name: 'Sub-sessions' })
    const [first, ...rest] = within(panel).getAllByTestId('linked-session-card')
    expect(rest).toHaveLength(0)
    if (!first) throw new Error('expected a sub-session card')

    expect(first).toHaveTextContent('Write changelog')
    expect(within(first).getByRole('img', { name: 'Vibing' })).toBeVisible()
    expect(first).toHaveTextContent(/1m [56]s/)
    expect(
      within(panel).getByRole('button', { name: /Finished \(1\)/ })
    ).toBeVisible()

    await userEvent.click(
      within(panel).getByRole('button', { name: /Finished \(1\)/ })
    )
    const second = within(panel).getByText('Check CI').closest('button')
    if (!second) throw new Error('expected finished sub-session card')
    expect(within(second).getByRole('img', { name: 'Completed' })).toBeVisible()
    expect(second).toHaveTextContent('2m ago')
    expect(second).not.toHaveTextContent('CI is green on main.')

    expect(panel).not.toHaveTextContent('Fix flaky test')
    expect(panel).not.toHaveTextContent('Plan the release')
  })

  it('opens the clicked sub-session', async () => {
    render(
      <SubSessionPanel sessionId="lead" sessions={sessions} worktreeId="wt" />
    )

    await userEvent.click(
      screen.getByRole('button', { name: /Finished \(1\)/ })
    )
    await userEvent.click(screen.getByText('Check CI'))

    expect(useChatStore.getState().activeSessionIds['wt']).toBe('child-b')
  })

  it('shows a sub-session of another worktree with its name and opens it there', async () => {
    const away = session({
      id: 'child-c',
      name: 'Fix the login bug',
      delegated_by: { origin_session_id: 'lead', origin_worktree_id: 'wt' },
    })
    const worktree = (id: string, name: string) => ({
      id,
      name,
      path: `/tmp/${id}`,
      project_id: 'project',
    })
    invoke.mockImplementation(
      async (command: string, args: { worktreeId?: string }) => {
        if (command === 'list_sub_session_worktrees') {
          return [worktree('wt', 'base'), worktree('wt-2', 'fuzzy-tiger')]
        }
        if (command === 'get_worktree') return worktree('wt', 'base')
        if (command === 'get_sessions' && args.worktreeId === 'wt-2') {
          return { worktree_id: 'wt-2', sessions: [away, unrelated] }
        }
        throw new Error(`unexpected ${command}`)
      }
    )
    render(
      <SubSessionPanel sessionId="lead" sessions={sessions} worktreeId="wt" />
    )

    await userEvent.click(await screen.findByText('Fix the login bug'))

    const cards = screen.getAllByTestId('linked-session-card')
    expect(cards).toHaveLength(2)
    expect(cards[1]).toHaveTextContent('fuzzy-tiger')
    expect(cards[0]).not.toHaveTextContent('base')
    expect(useChatStore.getState().activeSessionIds['wt-2']).toBe('child-c')
    expect(useProjectsStore.getState().selectedWorktreeId).toBe('wt-2')
  })

  it('folds to a rail with one status dot per sub-session', async () => {
    render(
      <SubSessionPanel sessionId="lead" sessions={sessions} worktreeId="wt" />
    )

    await userEvent.click(
      screen.getByRole('button', { name: 'Collapse session panel' })
    )

    const rail = screen.getByRole('complementary', { name: 'Sub-sessions' })
    expect(within(rail).queryByTestId('linked-session-card')).toBeNull()
    expect(
      within(rail).getByRole('button', { name: 'Write changelog: Vibing' })
    ).toBeVisible()
    expect(
      within(rail).queryByRole('button', { name: 'Check CI: Completed' })
    ).toBeNull()
    await userEvent.click(
      within(rail).getByRole('button', {
        name: 'Show 1 finished sub-session',
      })
    )

    await userEvent.click(
      screen.getByRole('button', { name: /Finished \(1\)/ })
    )
    await userEvent.click(screen.getByText('Check CI'))
    expect(useChatStore.getState().activeSessionIds['wt']).toBe('child-b')

    await userEvent.click(
      screen.getByRole('button', { name: 'Collapse session panel' })
    )
    await userEvent.click(
      screen.getByRole('button', { name: 'Expand session panel' })
    )
    expect(screen.getAllByTestId('linked-session-card')).toHaveLength(2)
  })

  it('shows the parent of a sub-session and opens it', async () => {
    render(
      <SubSessionPanel
        sessionId="child-b"
        sessions={sessions}
        worktreeId="wt"
      />
    )

    const panel = screen.getByRole('complementary', { name: 'Parent session' })
    expect(within(panel).getAllByTestId('linked-session-card')).toHaveLength(1)
    await userEvent.click(within(panel).getByText('Plan the release'))

    expect(useChatStore.getState().activeSessionIds['wt']).toBe('lead')
  })

  it('shows a parent above the sub-sessions of a nested session', () => {
    const nested = session({
      id: 'grandchild',
      name: 'Read the logs',
      delegated_by: { origin_session_id: 'child-b', origin_worktree_id: 'wt' },
    })
    render(
      <SubSessionPanel
        sessionId="child-b"
        sessions={[...sessions, nested]}
        worktreeId="wt"
      />
    )

    expect(
      within(
        screen.getByRole('region', { name: 'Parent session' })
      ).getByTestId('linked-session-card')
    ).toHaveTextContent('Plan the release')
    expect(
      within(screen.getByRole('region', { name: 'Sub-sessions' })).getByTestId(
        'linked-session-card'
      )
    ).toHaveTextContent('Read the logs')
  })

  it('does not show a closed parent', () => {
    render(
      <SubSessionPanel
        sessionId="child-b"
        sessions={[{ ...lead, archived_at: now }, finished]}
        worktreeId="wt"
      />
    )

    expect(screen.queryByRole('complementary')).toBeNull()
  })

  it('shows a parent of another worktree and opens it there', async () => {
    const away = session({
      id: 'child-d',
      delegated_by: { origin_session_id: 'lead', origin_worktree_id: 'wt' },
    })
    invoke.mockImplementation(
      async (command: string, args: { worktreeId?: string }) => {
        if (command === 'list_sub_session_worktrees') return []
        if (command === 'get_worktree' && args.worktreeId === 'wt') {
          return {
            id: 'wt',
            name: 'base',
            path: '/tmp/wt',
            project_id: 'project',
          }
        }
        if (command === 'get_sessions' && args.worktreeId === 'wt') {
          return { worktree_id: 'wt', sessions }
        }
        throw new Error(`unexpected ${command}`)
      }
    )
    render(
      <SubSessionPanel
        sessionId="child-d"
        sessions={[away]}
        worktreeId="wt-2"
      />
    )

    await userEvent.click(await screen.findByText('Plan the release'))

    expect(screen.getByTestId('linked-session-card')).toHaveTextContent('base')
    expect(useChatStore.getState().activeSessionIds['wt']).toBe('lead')
    expect(useProjectsStore.getState().selectedWorktreeId).toBe('wt')
  })

  it('renders nothing for a session without a parent or sub-sessions', () => {
    render(
      <SubSessionPanel sessionId="other" sessions={sessions} worktreeId="wt" />
    )

    expect(screen.queryByRole('complementary')).toBeNull()
  })

  it('folds finished sub-sessions and keeps failed ones visible', async () => {
    const failed = session({
      id: 'child-f',
      name: 'Fix build',
      last_run_status: 'completed',
      delegated_by: {
        origin_session_id: 'lead',
        origin_worktree_id: 'wt',
        outcome: {
          status: 'failed',
          body: 'Build failed.',
          ended_at: now - 90,
        },
      },
    })
    render(
      <SubSessionPanel
        sessionId="lead"
        sessions={[lead, running, finished, failed]}
        worktreeId="wt"
      />
    )

    const panel = screen.getByRole('complementary', { name: 'Sub-sessions' })
    expect(within(panel).getAllByTestId('linked-session-card')).toHaveLength(2)
    expect(within(panel).getByText('Fix build')).toBeVisible()
    expect(within(panel).queryByText('Check CI')).toBeNull()

    await userEvent.click(
      within(panel).getByRole('button', { name: /Finished \(1\)/ })
    )
    expect(within(panel).getByText('Check CI')).toBeVisible()
  })

  it('closes only finished sub-sessions of the same worktree', async () => {
    const wt = {
      id: 'wt',
      name: 'base',
      path: '/tmp/wt',
      project_id: 'project',
    }
    const wt2 = {
      id: 'wt-2',
      name: 'fuzzy-tiger',
      path: '/tmp/wt-2',
      project_id: 'project',
    }
    const done = (id: string) =>
      session({
        id,
        name: id,
        last_run_status: 'completed',
        delegated_by: {
          origin_session_id: 'lead',
          origin_worktree_id: 'wt',
          outcome: { status: 'done', body: '', ended_at: now - 40 },
        },
      })
    const doneA = done('done-a')
    const doneB = done('done-b')
    const withBusyChild = done('done-parent')
    const busyChild = session({
      id: 'busy-child',
      name: 'Busy child',
      last_run_status: 'running',
      delegated_by: {
        origin_session_id: 'done-parent',
        origin_worktree_id: 'wt',
      },
    })
    const nested = done('done-nested')
    nested.delegated_by = {
      origin_session_id: 'done-b',
      origin_worktree_id: 'wt',
      outcome: { status: 'done', body: '', ended_at: now - 50 },
    }
    const away = done('away')
    const localSessions = [
      lead,
      doneA,
      doneB,
      nested,
      withBusyChild,
      busyChild,
      unrelated,
    ]
    const closed: {
      worktreeId: string
      worktreePath: string
      sessionId: string
    }[] = []
    invoke.mockImplementation(
      async (command: string, args: Record<string, string>) => {
        if (command === 'list_sub_session_worktrees') return [wt, wt2]
        if (command === 'get_worktree') return wt
        if (command === 'get_sessions') {
          return {
            worktree_id: args.worktreeId,
            sessions: args.worktreeId === 'wt-2' ? [away] : [],
          }
        }
        if (command === 'close_session') {
          closed.push(args as never)
          return null
        }
        throw new Error(`unexpected ${command}`)
      }
    )
    render(
      <SubSessionPanel
        sessionId="lead"
        sessions={localSessions}
        worktreeId="wt"
      />
    )

    await screen.findByRole('button', { name: /Finished \(4\)/ })
    await userEvent.click(
      screen.getByRole('button', { name: 'Close finished sub-sessions' })
    )

    expect(closed).toEqual([
      { worktreeId: 'wt', worktreePath: '/tmp/wt', sessionId: 'done-a' },
      { worktreeId: 'wt', worktreePath: '/tmp/wt', sessionId: 'done-nested' },
      { worktreeId: 'wt', worktreePath: '/tmp/wt', sessionId: 'done-b' },
    ])
  })

  it('skips a finished sub-session that started to work again', async () => {
    const done = (id: string) =>
      session({
        id,
        name: id,
        last_run_status: 'completed',
        delegated_by: {
          origin_session_id: 'lead',
          origin_worktree_id: 'wt',
          outcome: { status: 'done', body: '', ended_at: now - 40 },
        },
      })
    const first = done('done-first')
    const second = done('done-second')
    const wt = {
      id: 'wt',
      name: 'base',
      path: '/tmp/wt',
      project_id: 'project',
    }
    const closed: string[] = []
    invoke.mockImplementation(
      async (command: string, args: Record<string, string>) => {
        if (command === 'list_sub_session_worktrees') return []
        if (command === 'get_worktree') return wt
        if (command === 'close_session') {
          closed.push(args.sessionId ?? '')
          if (args.sessionId === 'done-first') {
            useChatStore.setState(state => ({
              sendingSessionIds: {
                ...state.sendingSessionIds,
                'done-second': true,
              },
            }))
          }
          return null
        }
        throw new Error(`unexpected ${command}`)
      }
    )
    render(
      <SubSessionPanel
        sessionId="lead"
        sessions={[lead, first, second]}
        worktreeId="wt"
      />
    )

    await userEvent.click(
      await screen.findByRole('button', { name: 'Close finished sub-sessions' })
    )

    expect(closed).toEqual(['done-first'])
  })
})

describe('SubSessionStrip', () => {
  it('shows the running count closed and the same cards open', async () => {
    render(
      <SubSessionStrip sessionId="lead" sessions={sessions} worktreeId="wt" />
    )

    const strip = screen.getByTestId('sub-session-strip')
    expect(strip).toHaveTextContent('Sub-sessions1 running')
    expect(within(strip).queryByTestId('linked-session-card')).toBeNull()

    await userEvent.click(
      within(strip).getByRole('button', { name: /Sub-sessions/ })
    )

    const cards = within(strip).getAllByTestId('linked-session-card')
    expect(cards).toHaveLength(1)
    expect(cards[0]).toHaveTextContent('Write changelog')
    expect(within(strip).queryByText('Check CI')).toBeNull()

    await userEvent.click(
      within(strip).getByRole('button', { name: /Finished \(1\)/ })
    )
    expect(within(strip).getByText('Check CI')).toBeVisible()
  })

  it('opens the parent of a sub-session with one click', async () => {
    render(
      <SubSessionStrip
        sessionId="child-b"
        sessions={sessions}
        worktreeId="wt"
      />
    )

    await userEvent.click(
      screen.getByRole('button', { name: /Parent session.*Plan the release/ })
    )

    expect(useChatStore.getState().activeSessionIds['wt']).toBe('lead')
  })

  it('keeps the parent out of the sub-session dropdown of a nested session', async () => {
    const nested = session({
      id: 'grandchild',
      name: 'Read the logs',
      delegated_by: { origin_session_id: 'child-b', origin_worktree_id: 'wt' },
    })
    render(
      <SubSessionStrip
        sessionId="child-b"
        sessions={[...sessions, nested]}
        worktreeId="wt"
      />
    )

    await userEvent.click(screen.getByRole('button', { name: /Sub-sessions/ }))
    expect(screen.getByTestId('linked-session-card')).toHaveTextContent(
      'Read the logs'
    )

    await userEvent.click(
      screen.getByRole('button', { name: /Parent session/ })
    )
    expect(useChatStore.getState().activeSessionIds['wt']).toBe('lead')
  })

  it('renders nothing for a session without a parent or sub-sessions', () => {
    render(
      <SubSessionStrip sessionId="other" sessions={sessions} worktreeId="wt" />
    )

    expect(screen.queryByTestId('sub-session-strip')).toBeNull()
  })
})
