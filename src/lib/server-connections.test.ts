import { describe, expect, it, vi } from 'vitest'
import type { RemoteConnection } from './remote-connections'
import { ServerConnectionManager, showsServerData } from './server-connections'
import type { WsRecoveryHandlers } from './transport'

const warnRemoteVersionMismatch = vi.hoisted(() => vi.fn())
vi.mock('./remote-version', () => ({
  getLocalJeanVersion: () => '1.0.0',
  warnRemoteVersionMismatch,
}))

function remote(id: string): RemoteConnection {
  return {
    id,
    name: `Server ${id}`,
    url: `https://${id}.test`,
    token: `${id}-token`,
    enabled: true,
  }
}

function adapter() {
  return {
    connected: true,
    authError: null,
    enableConnect: vi.fn(),
    reconnect: vi.fn(),
    invoke: vi.fn(async (): Promise<unknown> => 'ok'),
    listen: vi.fn(
      (_event: string, _handler: (event: { payload: unknown }) => void) => () =>
        undefined
    ),
    subscribe: vi.fn(() => () => undefined),
    dispose: vi.fn(),
  }
}

function memoryStorage(initial: Record<string, string> = {}) {
  const items = new Map(Object.entries(initial))
  return {
    getItem: (key: string) => items.get(key) ?? null,
    setItem: (key: string, value: string) => void items.set(key, value),
    items,
  }
}

describe('ServerConnectionManager', () => {
  it('shows cached data of a server reached in an earlier run while it connects', () => {
    const offline = { ...adapter(), connected: false }
    const manager = new ServerConnectionManager({
      isNative: () => true,
      invokeLocal: vi.fn(),
      createRemote: () => offline,
      storage: memoryStorage({ 'jean-server-last-connected:r1': '1700' }),
    })

    manager.sync([remote('r1')])

    const snapshot = manager.getSnapshot().get('r1')
    expect(snapshot?.status).toBe('connecting')
    expect(snapshot?.lastConnectedAt).toBe(1700)
    expect(showsServerData(snapshot)).toBe(true)
  })

  it('waits for a server this device never reached', () => {
    const offline = { ...adapter(), connected: false }
    const manager = new ServerConnectionManager({
      isNative: () => true,
      invokeLocal: vi.fn(),
      createRemote: () => offline,
      storage: memoryStorage(),
    })

    manager.sync([remote('r1')])

    expect(showsServerData(manager.getSnapshot().get('r1'))).toBe(false)
  })

  it('remembers a connect for the next run', () => {
    let notify: () => void = () => undefined
    const remoteAdapter = {
      ...adapter(),
      connected: false,
      subscribe: vi.fn((listener: () => void) => {
        notify = listener
        return () => undefined
      }),
    }
    const storage = memoryStorage()
    const manager = new ServerConnectionManager({
      isNative: () => true,
      invokeLocal: vi.fn(),
      createRemote: () => remoteAdapter,
      storage,
    })

    manager.sync([remote('r1')])
    remoteAdapter.connected = true
    notify()

    expect(Number(storage.items.get('jean-server-last-connected:r1'))).toBe(
      manager.getSnapshot().get('r1')?.lastConnectedAt
    )
  })

  it('routes by server and isolates removal', async () => {
    const adapters = { r1: adapter(), r2: adapter() }
    const invokeLocal = vi.fn(async () => 'local')
    const manager = new ServerConnectionManager({
      isNative: () => true,
      invokeLocal,
      createRemote: connection => adapters[connection.id as 'r1' | 'r2'],
    })

    manager.sync([remote('r1'), remote('r2')])
    await expect(manager.invoke('r2', 'list_projects')).resolves.toBe('ok')
    await expect(manager.invoke('local', 'list_projects')).resolves.toBe(
      'local'
    )
    manager.sync([remote('r2')])

    expect(adapters.r2.invoke).toHaveBeenCalledWith('list_projects', undefined)
    expect(adapters.r1.invoke).not.toHaveBeenCalledWith(
      'list_projects',
      undefined
    )
    expect(adapters.r1.dispose).toHaveBeenCalledOnce()
    expect(manager.getSnapshot().get('r2')?.status).toBe('online')
    expect([...manager.getSnapshot().values()]).not.toEqual(
      expect.arrayContaining([expect.objectContaining({ token: 'r2-token' })])
    )
  })

  it('renames a server without reconnecting it', () => {
    const remoteAdapter = adapter()
    const createRemote = vi.fn(() => remoteAdapter)
    const manager = new ServerConnectionManager({
      isNative: () => true,
      invokeLocal: vi.fn(),
      createRemote,
    })

    manager.sync([remote('r1')])
    manager.sync([{ ...remote('r1'), name: 'devbox' }])

    expect(createRemote).toHaveBeenCalledOnce()
    expect(remoteAdapter.dispose).not.toHaveBeenCalled()
    expect(manager.getSnapshot().get('r1')?.name).toBe('devbox')
  })

  it('manually reconnects only the requested remote server', () => {
    const adapters = { r1: adapter(), r2: adapter() }
    const manager = new ServerConnectionManager({
      isNative: () => true,
      invokeLocal: vi.fn(),
      createRemote: connection => adapters[connection.id as 'r1' | 'r2'],
    })

    manager.sync([remote('r1'), remote('r2')])
    manager.reconnect('r2')

    expect(adapters.r1.reconnect).not.toHaveBeenCalled()
    expect(adapters.r2.reconnect).toHaveBeenCalledOnce()
  })

  it('keeps showing data of a server that reconnects, not of one never connected', () => {
    let notifyAdapter: () => void = () => undefined
    const remoteAdapter = {
      ...adapter(),
      connected: false,
      subscribe: (callback: () => void) => {
        notifyAdapter = callback
        return () => undefined
      },
    }
    const manager = new ServerConnectionManager({
      isNative: () => true,
      invokeLocal: vi.fn(),
      createRemote: () => remoteAdapter,
    })
    manager.sync([remote('r1')])
    expect(showsServerData(manager.getSnapshot().get('r1'))).toBe(false)

    remoteAdapter.connected = true
    notifyAdapter()
    expect(showsServerData(manager.getSnapshot().get('r1'))).toBe(true)

    // The phone app went to the background: the socket drops and reconnects.
    remoteAdapter.connected = false
    notifyAdapter()
    const snapshot = manager.getSnapshot().get('r1')
    expect(snapshot?.status).toBe('connecting')
    expect(showsServerData(snapshot)).toBe(true)
  })

  it('notifies reconnect listeners only after a dropped socket reconnects', () => {
    let notifyAdapter: () => void = () => undefined
    const remoteAdapter = {
      ...adapter(),
      connected: false,
      subscribe: (callback: () => void) => {
        notifyAdapter = callback
        return () => undefined
      },
    }
    const manager = new ServerConnectionManager({
      isNative: () => true,
      invokeLocal: vi.fn(),
      createRemote: () => remoteAdapter,
    })
    const onReconnect = vi.fn()
    manager.onRemoteReconnect(onReconnect)
    manager.sync([remote('r1')])

    remoteAdapter.connected = true
    notifyAdapter()
    expect(onReconnect).not.toHaveBeenCalled()

    notifyAdapter()
    remoteAdapter.connected = false
    notifyAdapter()
    remoteAdapter.connected = true
    notifyAdapter()
    expect(onReconnect).toHaveBeenCalledOnce()
    expect(onReconnect).toHaveBeenCalledWith('r1')
  })

  it('resyncs an adapter-held reconnect once and shows it as syncing', async () => {
    let notifyAdapter: () => void = () => undefined
    let recovery: WsRecoveryHandlers | undefined
    const remoteAdapter = {
      ...adapter(),
      connected: true,
      subscribe: (callback: () => void) => {
        notifyAdapter = callback
        return () => undefined
      },
      onRecovery: (handlers: WsRecoveryHandlers) => {
        recovery = handlers
        return () => undefined
      },
    }
    const manager = new ServerConnectionManager({
      isNative: () => true,
      invokeLocal: vi.fn(),
      createRemote: () => remoteAdapter,
    })
    let finishResync: () => void = () => undefined
    const onReconnect = vi.fn(
      () => new Promise<void>(resolve => (finishResync = resolve))
    )
    manager.onRemoteReconnect(onReconnect)
    manager.sync([remote('r1')])

    remoteAdapter.connected = false
    notifyAdapter()
    remoteAdapter.connected = true
    notifyAdapter()
    // The adapter reports the reconnect through its recovery handler.
    expect(onReconnect).not.toHaveBeenCalled()

    const held = recovery?.reconnected?.()
    expect(onReconnect).toHaveBeenCalledWith('r1')
    expect(manager.getSnapshot().get('r1')?.syncing).toBe(true)

    finishResync()
    await held
    expect(manager.getSnapshot().get('r1')?.syncing).toBe(false)
  })

  it('does not create remote adapters in Web Access', () => {
    const createRemote = vi.fn(() => adapter())
    const manager = new ServerConnectionManager({
      isNative: () => false,
      invokeLocal: vi.fn(),
      createRemote,
    })

    manager.sync([remote('r1')])

    expect(createRemote).not.toHaveBeenCalled()
    expect(manager.getSnapshot().size).toBe(0)
  })

  it('reuses the selected legacy transport without creating a duplicate', () => {
    const selected = adapter()
    const createRemote = vi.fn(() => adapter())
    const manager = new ServerConnectionManager({
      isNative: () => true,
      invokeLocal: vi.fn(),
      createRemote,
    })

    manager.sync([remote('r1')], { serverId: 'r1', adapter: selected })

    expect(createRemote).not.toHaveBeenCalled()
    expect(selected.enableConnect).not.toHaveBeenCalled()
    expect(manager.getSnapshot().get('r1')?.status).toBe('online')
  })

  it('isolates an incompatible server after capability negotiation', async () => {
    const incompatible = adapter()
    incompatible.invoke.mockResolvedValue({
      schemaVersion: 1,
      appVersion: 'future',
      apiProtocol: 3,
      apiProtocolMin: 2,
      capabilities: {},
      magicPrompts: [],
    })
    const manager = new ServerConnectionManager({
      isNative: () => true,
      invokeLocal: vi.fn(),
      createRemote: () => incompatible,
    })

    manager.sync([remote('future')])
    await vi.waitFor(() => {
      expect(manager.getSnapshot().get('future')?.status).toBe('incompatible')
    })
    expect(incompatible.invoke).toHaveBeenCalledWith('get_server_capabilities')
  })

  it.each([
    [true, 1],
    [false, 0],
  ])(
    'warns about a version mismatch on connect only in the phone app (%s)',
    async (isPhone, calls) => {
      const ua = vi
        .spyOn(navigator, 'userAgent', 'get')
        .mockReturnValue(
          isPhone ? 'Mozilla/5.0 (iPhone) JeanMobile/0.1.0' : 'Mozilla/5.0'
        )
      warnRemoteVersionMismatch.mockClear()
      const server = adapter()
      server.invoke.mockResolvedValue({
        schemaVersion: 1,
        appVersion: '2.0.0',
        apiProtocol: 1,
        apiProtocolMin: 1,
        capabilities: {},
        magicPrompts: [],
      })
      const manager = new ServerConnectionManager({
        isNative: () => true,
        invokeLocal: vi.fn(),
        createRemote: () => server,
      })

      manager.sync([remote('r1')])
      await vi.waitFor(() => {
        expect(manager.getSnapshot().get('r1')?.appVersion).toBe('2.0.0')
      })
      expect(warnRemoteVersionMismatch).toHaveBeenCalledTimes(calls)
      if (calls) {
        expect(warnRemoteVersionMismatch).toHaveBeenCalledWith(
          '2.0.0',
          '1.0.0',
          'Server r1'
        )
      }
      ua.mockRestore()
    }
  )

  it('scopes equal event ids and follows adapter changes', () => {
    const handlers = new Map<string, (event: { payload: unknown }) => void>()
    const adapters = { r1: adapter(), r2: adapter() }
    adapters.r1.listen.mockImplementation((_event, handler) => {
      handlers.set('r1', handler)
      return () => {
        handlers.delete('r1')
      }
    })
    adapters.r2.listen.mockImplementation((_event, handler) => {
      handlers.set('r2', handler)
      return () => {
        handlers.delete('r2')
      }
    })
    const manager = new ServerConnectionManager({
      isNative: () => true,
      invokeLocal: vi.fn(),
      createRemote: connection => adapters[connection.id as 'r1' | 'r2'],
    })
    const received: unknown[] = []
    const unlisten = manager.listenAllRemotes('chat:done', event =>
      received.push(event)
    )

    manager.sync([remote('r1'), remote('r2')])
    handlers.get('r1')?.({ payload: { session_id: 'same' } })
    handlers.get('r2')?.({ payload: { session_id: 'same' } })
    manager.sync([remote('r2')])

    expect(received).toEqual([
      { serverId: 'r1', payload: { session_id: 'r1:same' } },
      { serverId: 'r2', payload: { session_id: 'r2:same' } },
    ])
    expect(handlers.has('r1')).toBe(false)
    unlisten()
    expect(handlers.size).toBe(0)
  })

  it('leaves Local out of the snapshot in the phone app', () => {
    const ua = vi
      .spyOn(navigator, 'userAgent', 'get')
      .mockReturnValue('Mozilla/5.0 (iPhone) JeanMobile/0.1.0')
    try {
      const manager = new ServerConnectionManager({
        isNative: () => true,
        invokeLocal: vi.fn(async () => 'local'),
        createRemote: () => adapter(),
      })
      manager.sync([remote('r1')])
      expect([...manager.getSnapshot().keys()]).toEqual(['r1'])
    } finally {
      ua.mockRestore()
    }
  })
})
