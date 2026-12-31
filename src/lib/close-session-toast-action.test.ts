import { beforeEach, describe, expect, it, vi } from 'vitest'
import { toast } from 'sonner'
import { useChatStore } from '@/store/chat-store'
import { queryClient } from '@/lib/query-client'
import { chatQueryKeys } from '@/services/chat'
import {
  afterSuccessCloseOptions,
  CLOSE_SESSION_TOAST_DURATION_MS,
  closeSessionToastOptions,
} from './close-session-toast-action'

vi.mock('sonner', () => ({ toast: { error: vi.fn(), success: vi.fn() } }))

const target = {
  worktreeId: 'wt-1',
  worktreePath: '/repo/wt-1',
  sessionId: 's-1',
}

function cacheSessions(ids: string[], subSessions: object[] = []) {
  queryClient.setQueryData(chatQueryKeys.sessions(target.worktreeId), {
    worktree_id: target.worktreeId,
    sessions: [...ids.map(id => ({ id })), ...subSessions],
    active_session_id: ids[0] ?? null,
    version: 1,
  })
}

function tapAction(options: { action?: unknown } | undefined) {
  const action = options?.action as { onClick: () => void }
  action.onClick()
}

function makeActions() {
  return {
    close: vi.fn(async (_target: typeof target) => undefined),
    restore: vi.fn(async (_target: typeof target) => undefined),
  }
}

describe('closeSessionToastOptions', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    useChatStore.setState({
      sendingSessionIds: {},
      waitingForInputSessionIds: {},
    })
    queryClient.clear()
    cacheSessions([target.sessionId])
  })

  it('closes the captured session, then Undo restores it', async () => {
    const actions = makeActions()
    const options = closeSessionToastOptions(target, actions)

    expect(options.duration).toBe(CLOSE_SESSION_TOAST_DURATION_MS)
    tapAction(options)
    expect(actions.close).toHaveBeenCalledWith(target)

    await vi.waitFor(() => expect(toast.success).toHaveBeenCalled())
    const [message, undoToast] = vi.mocked(toast.success).mock.calls[0] ?? []
    expect(message).toBe('Session closed')
    tapAction(undoToast)
    expect(actions.restore).toHaveBeenCalledWith(target)
  })

  it('offers nothing without a session', () => {
    expect(closeSessionToastOptions(null, makeActions())).toEqual({})
    expect(
      closeSessionToastOptions(
        { ...target, sessionId: undefined },
        makeActions()
      )
    ).toEqual({})
  })

  it('offers nothing for a stale session ID the worktree no longer has', () => {
    cacheSessions([])
    expect(closeSessionToastOptions(target, makeActions())).toEqual({})

    const actions = makeActions()
    expect(afterSuccessCloseOptions(target, actions, true)).toEqual({})
    expect(actions.close).not.toHaveBeenCalled()
  })

  it('offers nothing while the session runs or waits for input', () => {
    useChatStore.setState({ sendingSessionIds: { 's-1': true } })
    expect(closeSessionToastOptions(target, makeActions())).toEqual({})

    useChatStore.setState({
      sendingSessionIds: {},
      waitingForInputSessionIds: { 's-1': true },
    })
    expect(closeSessionToastOptions(target, makeActions())).toEqual({})
  })

  it('keeps the session open when it became busy before the tap', () => {
    const actions = makeActions()
    const options = closeSessionToastOptions(target, actions)

    useChatStore.setState({ sendingSessionIds: { 's-1': true } })
    tapAction(options)

    expect(actions.close).not.toHaveBeenCalled()
    expect(toast.error).toHaveBeenCalled()
  })
})

describe('afterSuccessCloseOptions', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    useChatStore.setState({
      sendingSessionIds: {},
      waitingForInputSessionIds: {},
    })
    queryClient.clear()
    cacheSessions([target.sessionId])
  })

  it('closes at once when asked, with Undo and no toast action', async () => {
    const actions = makeActions()
    expect(afterSuccessCloseOptions(target, actions, true)).toEqual({})
    expect(actions.close).toHaveBeenCalledWith(target)
    await vi.waitFor(() => expect(toast.success).toHaveBeenCalled())
    expect(vi.mocked(toast.success).mock.calls[0]?.[0]).toBe('Session closed')
  })

  describe('with sub-sessions', () => {
    const sub = (id: string, leadId: string, extra: object = {}) => ({
      id,
      delegated_by: { origin_session_id: leadId, origin_worktree_id: 'wt-1' },
      last_run_status: 'completed',
      ...extra,
    })
    const idsOf = (fn: ReturnType<typeof makeActions>['close']) =>
      fn.mock.calls.map(([called]) => called.sessionId)

    it('closes idle sub-sessions first, and Undo restores all', async () => {
      cacheSessions(
        ['s-1', 'other'],
        [
          sub('child', 's-1'),
          sub('grandchild', 'child'),
          sub('running', 's-1', { last_run_status: 'running' }),
          sub('waiting', 's-1', { waiting_for_input: true }),
          sub('foreign', 'other'),
        ]
      )
      const actions = makeActions()
      afterSuccessCloseOptions(target, actions, true)
      await vi.waitFor(() => expect(toast.success).toHaveBeenCalled())

      expect(idsOf(actions.close)).toEqual(['grandchild', 'child', 's-1'])
      const [message, undoToast] = vi.mocked(toast.success).mock.calls[0] ?? []
      expect(message).toBe('Session and 2 sub-sessions closed')

      tapAction(undoToast)
      await vi.waitFor(() =>
        expect(idsOf(actions.restore)).toEqual(['grandchild', 'child', 's-1'])
      )
    })

    it('keeps the session open when a sub-session does not close', async () => {
      cacheSessions(['s-1'], [sub('child', 's-1')])
      const actions = makeActions()
      actions.close.mockRejectedValueOnce(new Error('failed'))
      afterSuccessCloseOptions(target, actions, true)
      await new Promise(resolve => setTimeout(resolve))

      expect(idsOf(actions.close)).toEqual(['child'])
      expect(toast.success).not.toHaveBeenCalled()
    })
  })

  it('only offers the toast action when not asked to close', () => {
    const actions = makeActions()
    const options = afterSuccessCloseOptions(target, actions, false)
    expect(actions.close).not.toHaveBeenCalled()
    expect(options.action).toBeDefined()
  })

  it('reports a busy session and keeps it open', () => {
    useChatStore.setState({ sendingSessionIds: { 's-1': true } })
    const actions = makeActions()
    afterSuccessCloseOptions(target, actions, true)
    expect(actions.close).not.toHaveBeenCalled()
    expect(toast.error).toHaveBeenCalled()
  })
})
