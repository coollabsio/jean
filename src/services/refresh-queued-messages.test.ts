import { beforeEach, describe, expect, it, vi } from 'vitest'
import { invoke } from '@/lib/transport'
import { serverResourceKey } from '@/lib/server-resource'
import { refreshQueuedMessages } from '@/services/reconnect-resync'
import { useChatStore } from '@/store/chat-store'
import type { QueuedMessage } from '@/types/chat'

vi.mock('@/lib/transport', () => ({ invoke: vi.fn() }))

const queued = (id: string) =>
  ({ id, message: id, queuedAt: 1 }) as unknown as QueuedMessage

const remoteSession = serverResourceKey({
  serverId: 'remote-1',
  resourceId: 's2',
})

describe('refreshQueuedMessages (native reconnect)', () => {
  beforeEach(() => {
    vi.mocked(invoke).mockReset()
    vi.mocked(invoke).mockImplementation(async (_command, args) => ({
      messages: [],
      queued_messages:
        (args as { sessionId: string }).sessionId === 's1'
          ? []
          : [queued('kept')],
    }))
    useChatStore.setState({
      messageQueues: { s1: [queued('ran')], [remoteSession]: [queued('kept')] },
      sessionWorktreeMap: { s1: 'wt1', [remoteSession]: 'wt2' },
      worktreePaths: { wt1: '/p1', wt2: '/p2' },
    })
  })

  it('drops queued prompts that the server ran during the gap', async () => {
    await refreshQueuedMessages()
    const { messageQueues } = useChatStore.getState()
    expect(messageQueues.s1).toEqual([])
    expect(messageQueues[remoteSession]).toEqual([queued('kept')])
  })

  it('reloads only the reconnected server sessions', async () => {
    await refreshQueuedMessages('remote-1')
    expect(vi.mocked(invoke)).toHaveBeenCalledTimes(1)
    expect(useChatStore.getState().messageQueues.s1).toEqual([queued('ran')])
  })
})
