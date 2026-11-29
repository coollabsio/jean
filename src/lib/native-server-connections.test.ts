import { beforeEach, describe, expect, it, vi } from 'vitest'

const {
  isNativeApp,
  isRemoteOnlyShell,
  sync,
  dispose,
  subscribeRemoteConnections,
  getTransportConnections,
  subscribeSshTunnels,
  reconcileSshTunnels,
  stopSshTunnelEvents,
  hydrateSshSecrets,
  startSshTunnelEvents,
  refreshSshTunnelStatus,
  getActiveRemoteConnection,
  getLegacyWsTransport,
  retargetLegacyTransport,
} = vi.hoisted(() => ({
  isNativeApp: vi.fn(() => false),
  isRemoteOnlyShell: vi.fn(() => false),
  sync: vi.fn(),
  dispose: vi.fn(),
  subscribeRemoteConnections: vi.fn((_callback?: () => void) => vi.fn()),
  getTransportConnections: vi.fn(() => []),
  subscribeSshTunnels: vi.fn(() => vi.fn()),
  reconcileSshTunnels: vi.fn(async () => undefined),
  stopSshTunnelEvents: vi.fn(),
  hydrateSshSecrets: vi.fn(async () => undefined),
  startSshTunnelEvents: vi.fn(async () => undefined),
  refreshSshTunnelStatus: vi.fn(async () => undefined),
  getActiveRemoteConnection: vi.fn(
    (): {
      id: string
      name: string
      url: string
      token: string
    } | null => null
  ),
  getLegacyWsTransport: vi.fn(() => ({ id: 'legacy' })),
  retargetLegacyTransport: vi.fn(),
}))

vi.mock('./environment', () => ({
  isNativeApp,
  isRemoteOnlyShell,
}))
vi.mock('./server-connections', () => ({
  serverConnectionManager: { sync, dispose },
}))
vi.mock('./remote-connections', () => ({
  getRemoteConnections: vi.fn(() => []),
  getActiveRemoteConnection,
  subscribeRemoteConnections,
}))
vi.mock('./transport', () => ({
  getLegacyWsTransport,
  retargetLegacyTransport,
}))
vi.mock('./ssh-tunnel', () => ({
  getTransportConnections,
  subscribeSshTunnels,
  reconcileSshTunnels,
  stopSshTunnelEvents,
  hydrateSshSecrets,
  startSshTunnelEvents,
  refreshSshTunnelStatus,
}))

describe('native server connection bootstrap', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    isNativeApp.mockReturnValue(false)
    isRemoteOnlyShell.mockReturnValue(false)
    getActiveRemoteConnection.mockReturnValue(null)
    subscribeRemoteConnections.mockImplementation(() => vi.fn())
  })

  it('does not start the connection manager in Web Access', async () => {
    const { startNativeServerConnections } =
      await import('./native-server-connections')

    const cleanup = await startNativeServerConnections()
    cleanup()

    expect(sync).not.toHaveBeenCalled()
    expect(subscribeRemoteConnections).not.toHaveBeenCalled()
  })

  it('starts and disposes the connection manager in native mode', async () => {
    isNativeApp.mockReturnValue(true)
    const { startNativeServerConnections } =
      await import('./native-server-connections')

    const cleanup = await startNativeServerConnections()
    cleanup()

    expect(sync).toHaveBeenCalledOnce()
    expect(sync).toHaveBeenCalledWith([], undefined)
    expect(subscribeRemoteConnections).toHaveBeenCalledOnce()
    expect(subscribeSshTunnels).toHaveBeenCalledOnce()
    expect(reconcileSshTunnels).toHaveBeenCalledOnce()
    expect(stopSshTunnelEvents).toHaveBeenCalledOnce()
    expect(dispose).toHaveBeenCalledOnce()
  })

  it('retargets one socket when the active remote changes', async () => {
    isRemoteOnlyShell.mockReturnValue(true)
    const first = {
      id: 'a',
      name: 'One',
      url: 'http://127.0.0.1:1',
      token: 't1',
    }
    const second = {
      id: 'b',
      name: 'Two',
      url: 'http://127.0.0.1:2',
      token: 't2',
    }
    getActiveRemoteConnection.mockReturnValue(first)
    let listener: () => void = () => undefined
    subscribeRemoteConnections.mockImplementation(callback => {
      listener = callback ?? (() => undefined)
      return vi.fn()
    })

    const { startNativeServerConnections } =
      await import('./native-server-connections')
    const cleanup = await startNativeServerConnections()

    expect(sync).toHaveBeenCalledWith([first], {
      serverId: 'a',
      adapter: { id: 'legacy' },
    })
    expect(retargetLegacyTransport).toHaveBeenCalledOnce()
    expect(subscribeSshTunnels).not.toHaveBeenCalled()

    getActiveRemoteConnection.mockReturnValue(second)
    listener()

    expect(sync).toHaveBeenLastCalledWith([second], {
      serverId: 'b',
      adapter: { id: 'legacy' },
    })
    expect(retargetLegacyTransport).toHaveBeenCalledTimes(2)

    listener()
    expect(retargetLegacyTransport).toHaveBeenCalledTimes(2)

    cleanup()
    expect(dispose).toHaveBeenCalledOnce()
  })
})
