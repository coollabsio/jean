import { afterEach, describe, expect, it, vi } from 'vitest'
import {
  applyMobileRemoteSeed,
  parseMobileRemoteSeed,
  scheduleMobileRemoteSwitch,
} from './mobile-bootstrap'
import {
  getActiveConnectionId,
  getRemoteConnections,
  LOCAL_CONNECTION_ID,
  removeRemoteConnection,
  selectConnection,
} from './remote-connections'

afterEach(() => {
  for (const connection of [...getRemoteConnections()]) {
    removeRemoteConnection(connection.id)
  }
  selectConnection(LOCAL_CONNECTION_ID)
  vi.useRealTimers()
})

describe('mobile remote seed', () => {
  it('rejects a seed that has no usable servers', () => {
    expect(parseMobileRemoteSeed(null)).toBeNull()
    expect(parseMobileRemoteSeed({ connections: [] })).toBeNull()
    expect(
      parseMobileRemoteSeed({
        connections: [{ name: 'x', url: '', token: 't' }],
      })
    ).toBeNull()
  })

  it('saves two servers and selects the named one', () => {
    applyMobileRemoteSeed({
      connections: [
        { name: 'One', url: 'http://127.0.0.1:1', token: 't1' },
        { name: 'Two', url: 'http://127.0.0.1:2', token: 't2' },
      ],
      active: 'Two',
    })

    const saved = getRemoteConnections()
    expect(saved.map(connection => connection.name)).toEqual(['One', 'Two'])
    expect(saved.find(connection => connection.name === 'Two')?.token).toBe(
      't2'
    )
    expect(getActiveConnectionId()).toBe(
      saved.find(connection => connection.name === 'Two')?.id
    )
  })

  it('replaces a saved server with the same name', () => {
    applyMobileRemoteSeed({
      connections: [{ name: 'One', url: 'http://127.0.0.1:1', token: 'old' }],
      active: 'One',
    })
    applyMobileRemoteSeed({
      connections: [{ name: 'One', url: 'http://127.0.0.1:9', token: 'new' }],
      active: 'One',
    })

    expect(getRemoteConnections()).toHaveLength(1)
    expect(getRemoteConnections()[0]?.url).toBe('http://127.0.0.1:9')
    expect(getRemoteConnections()[0]?.token).toBe('new')
  })

  it('switches to the second server after the delay', () => {
    vi.useFakeTimers()
    applyMobileRemoteSeed({
      connections: [
        { name: 'One', url: 'http://127.0.0.1:1', token: 't1' },
        { name: 'Two', url: 'http://127.0.0.1:2', token: 't2' },
      ],
      active: 'One',
    })
    const second = getRemoteConnections().find(
      connection => connection.name === 'Two'
    )
    scheduleMobileRemoteSwitch({
      connections: [],
      switchTo: 'Two',
      switchAfterSecs: 8,
    })

    expect(getActiveConnectionId()).not.toBe(second?.id)
    vi.advanceTimersByTime(20_000)
    expect(getActiveConnectionId()).not.toBe(second?.id)
    window.dispatchEvent(new Event('jean:remote-connected'))
    vi.advanceTimersByTime(7999)
    expect(getActiveConnectionId()).not.toBe(second?.id)
    vi.advanceTimersByTime(1)
    expect(getActiveConnectionId()).toBe(second?.id)
  })
})
