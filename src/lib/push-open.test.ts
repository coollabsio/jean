import { describe, expect, it, vi } from 'vitest'
import type { ServerConnectionSnapshot } from '@/lib/server-connections'
import type { ServerId } from '@/types/server-resource'
import { waitForServerOnline } from './push-open'

function fakeConnections(status: ServerConnectionSnapshot['status']) {
  const listeners = new Set<() => void>()
  let current = status
  return {
    getSnapshot: () =>
      new Map<ServerId, ServerConnectionSnapshot>([
        [
          'srv',
          {
            serverId: 'srv',
            name: 'srv',
            status: current,
            lastConnectedAt: null,
            syncing: false,
            error: null,
            appVersion: null,
            capabilities: {},
          },
        ],
      ]),
    subscribe: (callback: () => void) => {
      listeners.add(callback)
      return () => listeners.delete(callback)
    },
    set(next: ServerConnectionSnapshot['status']) {
      current = next
      for (const listener of listeners) listener()
    },
    listeners,
  }
}

describe('waitForServerOnline', () => {
  it('resolves at once when the machine is online', async () => {
    await expect(
      waitForServerOnline('srv', fakeConnections('online'))
    ).resolves.toBe(true)
  })

  it('waits until a cold start connects, then stops listening', async () => {
    const connections = fakeConnections('connecting')
    const result = waitForServerOnline('srv', connections, 1000)
    connections.set('offline')
    connections.set('online')
    await expect(result).resolves.toBe(true)
    expect(connections.listeners.size).toBe(0)
  })

  it('gives up after the timeout', async () => {
    vi.useFakeTimers()
    try {
      const connections = fakeConnections('offline')
      const result = waitForServerOnline('srv', connections, 1000)
      vi.advanceTimersByTime(1000)
      await expect(result).resolves.toBe(false)
      expect(connections.listeners.size).toBe(0)
    } finally {
      vi.useRealTimers()
    }
  })

  it('does not treat an unknown machine as online', async () => {
    vi.useFakeTimers()
    try {
      const result = waitForServerOnline('other', fakeConnections('online'), 10)
      vi.advanceTimersByTime(10)
      await expect(result).resolves.toBe(false)
    } finally {
      vi.useRealTimers()
    }
  })
})
