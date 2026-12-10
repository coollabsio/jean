import { beforeEach, describe, expect, it, vi } from 'vitest'

const state = vi.hoisted(() => ({
  snapshot: new Map<string, { name: string; status: string }>(),
  connected: true,
  checking: false,
}))
const toastError = vi.hoisted(() => vi.fn())

vi.mock('sonner', () => ({ toast: { error: toastError } }))
vi.mock('@/lib/server-connections', () => ({
  serverConnectionManager: { getSnapshot: () => state.snapshot },
  useServerConnectionSnapshots: () => state.snapshot,
}))
vi.mock('@/lib/transport', () => ({
  isTransportConnected: () => state.connected,
  isTransportChecking: () => state.checking,
  useWsConnectionStatus: () => state.connected,
  useWsConnectionChecking: () => state.checking,
}))

import { blockWhileOffline, offlineServerName } from './server-reachability'

describe('offlineServerName', () => {
  beforeEach(() => {
    state.snapshot = new Map([
      ['srv', { name: 'Box', status: 'online' }],
      ['local', { name: 'Local', status: 'local' }],
    ])
    state.connected = true
    state.checking = false
    toastError.mockClear()
  })

  it('names a remote server that is reconnecting', () => {
    expect(offlineServerName('srv:wt-1')).toBeNull()
    state.snapshot.set('srv', { name: 'Box', status: 'connecting' })
    expect(offlineServerName('srv:wt-1')).toBe('Box')
  })

  it('never blocks the local machine', () => {
    state.connected = false
    expect(offlineServerName('local:wt-1')).toBeNull()
  })

  it('uses the page socket for web access ids', () => {
    expect(offlineServerName('wt-1')).toBeNull()
    state.checking = true
    expect(offlineServerName('wt-1')).toBe('the server')
    state.checking = false
    state.connected = false
    expect(offlineServerName('wt-1')).toBe('the server')
  })

  it('blocks an action with a reason only while offline', () => {
    expect(blockWhileOffline('srv:wt-1')).toBe(false)
    expect(toastError).not.toHaveBeenCalled()
    state.snapshot.set('srv', { name: 'Box', status: 'connecting' })
    expect(blockWhileOffline('srv:wt-1')).toBe(true)
    expect(toastError).toHaveBeenCalledWith(
      'Not connected to Box. Try again when it reconnects.'
    )
  })
})
