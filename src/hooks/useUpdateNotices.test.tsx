import { act, renderHook } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { toast } from 'sonner'
import { useUpdateNotices } from './useUpdateNotices'

interface Notice {
  id: number
  pluginId: string
  message: string
  failed: boolean
}

const fake = vi.hoisted(() => ({
  native: true,
  emit: (_event: unknown): void => undefined,
  servers: {} as Record<string, { latestId: number; notices: unknown[] }>,
  snapshot: new Map<string, { status: string }>(),
  notify: (): void => undefined,
}))

function list(server: string, since?: number) {
  const data = fake.servers[server]
  if (!data) throw new Error('Unknown command: list_update_notices')
  return {
    latestId: data.latestId,
    notices:
      since === undefined
        ? []
        : (data.notices as Notice[]).filter(n => n.id > since),
  }
}

vi.mock('@/lib/transport', () => ({
  invokeForServer: async (
    server: string,
    _command: string,
    args: { since?: number }
  ) => list(server, args.since),
  listen: async (_name: string, handler: (event: unknown) => void) => {
    fake.emit = handler
    return () => undefined
  },
  useWsConnectionStatus: () => true,
}))
vi.mock('@/lib/environment', () => ({
  isNativeApp: () => fake.native,
  updateTargetLabel: (id?: string) => (id === 'local' ? 'page' : id),
}))
vi.mock('@/lib/server-connections', () => ({
  serverConnectionManager: {
    getSnapshot: () => fake.snapshot,
    subscribe: (callback: () => void) => {
      fake.notify = callback
      return () => undefined
    },
  },
}))
vi.mock('@/lib/query-client', () => ({
  queryClient: { invalidateQueries: vi.fn() },
}))
vi.mock('@/services/mcp', () => ({ invalidateAllMcpServers: vi.fn() }))
vi.mock('sonner', () => ({
  toast: { success: vi.fn(), error: vi.fn(), dismiss: vi.fn() },
}))

const settle = () => act(async () => new Promise(r => setTimeout(r, 0)))
const setStatus = async (status: string) => {
  fake.snapshot = new Map([['box', { status }]])
  fake.notify()
  await settle()
}
const publish = (server: string, notice: Notice) => {
  const data = (fake.servers[server] ??= { latestId: 0, notices: [] })
  data.latestId = notice.id
  data.notices.push(notice)
}
const claude = (id: number, failed = false): Notice => ({
  id,
  pluginId: 'claude',
  message: `Claude CLI updated to v${id}`,
  failed,
})

describe('useUpdateNotices', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    const stored = new Map<string, string>()
    vi.stubGlobal('localStorage', {
      getItem: (key: string) => stored.get(key) ?? null,
      setItem: (key: string, value: string) => stored.set(key, value),
    })
    fake.native = true
    fake.servers = {}
    fake.snapshot = new Map([['box', { status: 'online' }]])
  })

  it('shows an update that ran while the server was not connected, once', async () => {
    publish('box', claude(1))
    renderHook(() => useUpdateNotices())
    await settle()
    // The first connect does not show old notices.
    expect(toast.success).not.toHaveBeenCalled()

    await setStatus('reconnecting')
    publish('box', claude(2))
    await setStatus('online')
    expect(toast.success).toHaveBeenCalledTimes(1)
    expect(toast.success).toHaveBeenCalledWith(
      'Auto-update (box): Claude CLI updated to v2',
      expect.anything()
    )

    await setStatus('reconnecting')
    await setStatus('online')
    expect(toast.success).toHaveBeenCalledTimes(1)
  })

  it('shows a live update once and a missed one before it', async () => {
    fake.servers.box = { latestId: 0, notices: [] }
    renderHook(() => useUpdateNotices())
    await settle()
    publish('box', { ...claude(1), pluginId: 'pi', message: 'PI' })
    publish('box', claude(2))
    fake.emit({ serverId: 'box', payload: claude(2) })
    fake.emit({ serverId: 'box', payload: claude(2) })
    await settle()

    expect(toast.success).toHaveBeenCalledTimes(1)
    expect(toast.success).toHaveBeenCalledWith(
      '2 tools were updated (box)',
      expect.objectContaining({ description: 'PI, Claude CLI updated to v2' })
    )
  })

  it('shows the event of an older server that has no notice list', async () => {
    renderHook(() => useUpdateNotices())
    await settle()
    fake.emit({
      serverId: 'box',
      payload: { pluginId: 'pstack', message: 'pstack updated' },
    })
    expect(toast.success).toHaveBeenCalledWith(
      'Auto-update (box): pstack updated',
      expect.anything()
    )
  })

  it('offers the installer for a failed update of the page server', async () => {
    fake.native = false
    fake.servers.local = { latestId: 0, notices: [] }
    renderHook(() => useUpdateNotices())
    await settle()
    publish('local', claude(1, true))
    fake.emit({ payload: claude(1, true) })
    await settle()
    expect(toast.success).not.toHaveBeenCalled()
    expect(toast.error).toHaveBeenCalledWith(
      'Auto-update (page)',
      expect.objectContaining({
        action: expect.objectContaining({ label: 'Open installer' }),
      })
    )
  })
})
