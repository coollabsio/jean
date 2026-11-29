import { afterEach, describe, expect, it, vi } from 'vitest'

class MockWebSocket {
  static instances: MockWebSocket[] = []
  static CONNECTING = 0
  static OPEN = 1
  static CLOSED = 3
  readyState = MockWebSocket.CONNECTING
  onopen: ((event: Event) => void) | null = null
  onclose: ((event: Event) => void) | null = null
  onmessage: ((event: MessageEvent) => void) | null = null
  onerror: ((event: Event) => void) | null = null
  send = vi.fn()
  close = vi.fn(() => {
    this.readyState = MockWebSocket.CLOSED
    this.onclose?.(new Event('close'))
  })

  receive(data: unknown) {
    this.onmessage?.({ data: JSON.stringify(data) } as MessageEvent)
  }

  constructor(public url: string) {
    MockWebSocket.instances.push(this)
    queueMicrotask(() => {
      this.readyState = MockWebSocket.OPEN
      this.onopen?.(new Event('open'))
    })
  }
}

const active = {
  current: null as null | {
    id: string
    name: string
    url: string
    token: string
  },
}

async function loadTransport() {
  vi.resetModules()
  MockWebSocket.instances = []
  vi.stubGlobal('WebSocket', MockWebSocket)
  vi.doMock('./environment', () => ({
    isNativeApp: () => false,
    isRemoteOnlyShell: () => true,
    isNativeOpenAllowed: () => false,
    setWsConnected: vi.fn(),
    setWebAccessEnabled: vi.fn(),
  }))
  vi.doMock('./remote-connections', () => ({
    getActiveRemoteConnection: () => active.current,
    getRemoteConnections: () => (active.current ? [active.current] : []),
  }))
  vi.doMock('@tauri-apps/api/core', () => ({
    invoke: vi.fn(() => {
      throw new Error('local invoke')
    }),
  }))
  return import('./transport')
}

afterEach(() => {
  vi.unstubAllGlobals()
  vi.resetModules()
  active.current = null
})

describe('remote-only transport', () => {
  it('does not call local Tauri commands before a server is selected', async () => {
    vi.stubGlobal('fetch', vi.fn())
    const transport = await loadTransport()

    await expect(transport.invoke('list_projects')).rejects.toThrow(
      'Connect to a Jean server first.'
    )
    await expect(transport.invoke('read_clipboard_text')).rejects.toThrow(
      'not available on this device'
    )
    expect(fetch).not.toHaveBeenCalled()
  })

  it('closes the first socket and opens the second server', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => ({ ok: true, json: async () => ({ ok: true }) }))
    )
    active.current = {
      id: 'a',
      name: 'One',
      url: 'http://127.0.0.1:18761',
      token: 'token-one',
    }
    const transport = await loadTransport()
    transport.connectTransport()

    await vi.waitFor(() => expect(MockWebSocket.instances).toHaveLength(1))
    expect(MockWebSocket.instances[0]?.url).toContain('127.0.0.1:18761')
    expect(MockWebSocket.instances[0]?.url).toContain('token-one')

    active.current = {
      id: 'b',
      name: 'Two',
      url: 'http://127.0.0.1:18762',
      token: 'token-two',
    }
    transport.retargetLegacyTransport()

    expect(MockWebSocket.instances[0]?.close).toHaveBeenCalled()
    await vi.waitFor(() => expect(MockWebSocket.instances).toHaveLength(2))
    expect(MockWebSocket.instances[1]?.url).toContain('127.0.0.1:18762')
    expect(MockWebSocket.instances[1]?.url).toContain('token-two')

    const reloadRequired = vi.fn()
    transport.onWsRecovery({
      disconnected: () => undefined,
      reloadRequired,
    })
    MockWebSocket.instances[0]?.receive({
      type: 'heartbeat',
      boot_id: 'server-one',
      interval_ms: 5000,
    })
    MockWebSocket.instances[1]?.receive({
      type: 'heartbeat',
      boot_id: 'server-two',
      interval_ms: 5000,
    })
    expect(reloadRequired).not.toHaveBeenCalled()
    expect(MockWebSocket.instances[1]?.close).not.toHaveBeenCalled()
  })
})
