import { beforeEach, describe, expect, it, vi } from 'vitest'
import { toast } from 'sonner'
import { openSessionInWorktree } from '@/components/chat/open-session'
import { invoke } from '@/lib/transport'
import { useProjectsStore } from '@/store/projects-store'
import { openFromPush } from './push-open'

vi.mock('sonner', () => ({
  toast: { info: vi.fn(), error: vi.fn() },
}))
vi.mock('@/components/chat/open-session', () => ({
  openSessionInWorktree: vi.fn(),
}))
vi.mock('@/lib/transport', () => ({
  invoke: vi.fn(),
  listenLocal: vi.fn(),
}))
vi.mock('@/lib/server-connections', () => ({
  serverConnectionManager: {
    getSnapshot: () => new Map([['srv', { status: 'online' }]]),
    subscribe: () => () => undefined,
  },
}))

const worktree = { id: 'srv::wt', path: '/repo/wt', project_id: 'srv::p' }
const push = { serverRef: 'srv', worktreeId: 'wt', sessionId: 's1' }

function backend(
  session: object | Error,
  worktreeResult: object | Error = worktree
) {
  const calls: { cmd: string; args: unknown }[] = []
  vi.mocked(invoke).mockImplementation(async (cmd: string, args?: unknown) => {
    calls.push({ cmd, args })
    const result =
      cmd === 'get_worktree'
        ? worktreeResult
        : cmd === 'get_session'
          ? session
          : null
    if (result instanceof Error) throw result
    return result
  })
  return calls
}

function restoreAction() {
  const options = vi.mocked(toast.info).mock.calls[0]?.[1] as {
    action: { label: string; onClick: () => void }
  }
  return options.action
}

describe('openFromPush', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    useProjectsStore.setState({ selectedWorktreeId: null })
  })

  it('opens a session that still exists', async () => {
    backend({ id: 'srv::s1', name: 'Fix', archived_at: null })
    await openFromPush(push)
    expect(openSessionInWorktree).toHaveBeenCalledWith(
      worktree,
      expect.stringContaining('s1')
    )
    expect(toast.info).not.toHaveBeenCalled()
  })

  it('does not open another session when the session is archived, and offers Restore', async () => {
    const calls = backend({ id: 'srv::s1', name: 'Fix', archived_at: 123 })
    await openFromPush(push)
    expect(openSessionInWorktree).not.toHaveBeenCalled()
    expect(useProjectsStore.getState().selectedWorktreeId).toBeNull()
    expect(toast.info).toHaveBeenCalledWith(
      'Session "Fix" was closed',
      expect.anything()
    )

    const action = restoreAction()
    expect(action.label).toBe('Restore')
    action.onClick()
    await vi.waitFor(() => expect(openSessionInWorktree).toHaveBeenCalled())
    expect(calls.some(c => c.cmd === 'restore_session')).toBe(true)
  })

  it('does not open another session when the session was deleted', async () => {
    backend(new Error('Session not found: s1'))
    await openFromPush(push)
    expect(openSessionInWorktree).not.toHaveBeenCalled()
    expect(useProjectsStore.getState().selectedWorktreeId).toBeNull()
    expect(toast.info).toHaveBeenCalledWith(
      'The session of this notification was deleted'
    )
  })

  it('says so when the worktree was deleted', async () => {
    backend({}, new Error('Worktree not found'))
    await openFromPush(push)
    expect(openSessionInWorktree).not.toHaveBeenCalled()
    expect(toast.info).toHaveBeenCalledWith(
      'The worktree of this notification was deleted'
    )
  })

  it('retries a dropped connection instead of saying the session was deleted', async () => {
    let failures = 1
    vi.mocked(invoke).mockImplementation(async (cmd: string) => {
      if (cmd === 'get_worktree') return worktree
      if (failures-- > 0) throw new Error('WebSocket disconnected')
      return { id: 'srv::s1', name: 'Fix', archived_at: null }
    })
    await openFromPush(push)
    expect(openSessionInWorktree).toHaveBeenCalled()
    expect(toast.info).not.toHaveBeenCalled()
  })

  it('shows the error, not "deleted", when the connection keeps failing', async () => {
    backend(new Error('WebSocket disconnected'))
    await openFromPush(push)
    expect(openSessionInWorktree).not.toHaveBeenCalled()
    expect(toast.info).not.toHaveBeenCalled()
    expect(toast.error).toHaveBeenCalledWith(
      'Could not open the session of this notification',
      { description: 'WebSocket disconnected' }
    )
  })
})
