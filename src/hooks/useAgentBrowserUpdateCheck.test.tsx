import { act, renderHook } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { toast } from 'sonner'
import { useAgentBrowserUpdateCheck } from './useAgentBrowserUpdateCheck'

const fake = vi.hoisted(() => ({
  snapshot: new Map<string, { status: string }>(),
  prefs: {} as Record<string, Record<string, unknown>>,
  managed: true,
  calls: [] as string[],
  install: async (): Promise<unknown> => ({}),
}))

vi.mock('@/lib/transport', () => ({
  invokeForServer: async (server: string, command: string) => {
    fake.calls.push(`${server} ${command}`)
    if (command === 'get_server_preferences')
      return { preferences: fake.prefs[server] }
    if (command === 'check_agent_browser_update')
      return {
        installed: true,
        managedInstall: fake.managed,
        currentVersion: '0.8.0',
        latestVersion: '0.9.0',
        updateAvailable: true,
      }
    if (command === 'install_agent_browser') return fake.install()
    return undefined
  },
}))
vi.mock('@/lib/server-connections', () => ({
  serverConnectionManager: {
    getSnapshot: () => fake.snapshot,
    subscribe: () => () => undefined,
  },
}))
vi.mock('@/lib/query-client', () => ({
  queryClient: { invalidateQueries: vi.fn() },
}))
vi.mock('@/lib/environment', () => ({
  isNativeApp: () => true,
  updateTargetLabel: (server: string) => server,
}))
vi.mock('@/services/mcp', () => ({ invalidateAllMcpServers: vi.fn() }))
vi.mock('sonner', () => ({
  toast: {
    info: vi.fn(),
    loading: vi.fn(() => 'progress'),
    success: vi.fn(),
    error: vi.fn(),
    dismiss: vi.fn(),
  },
}))

const advance = (ms: number) => act(async () => vi.advanceTimersByTimeAsync(ms))
const clickUpdate = (call = 0) =>
  act(async () => {
    const action = vi.mocked(toast.info).mock.calls[call]?.[1]
      ?.action as unknown as {
      onClick: () => void
    }
    action.onClick()
  })

describe('useAgentBrowserUpdateCheck', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    vi.clearAllMocks()
    fake.snapshot = new Map([['box', { status: 'online' }]])
    fake.prefs = {
      local: { agent_browser_enabled: false },
      box: { agent_browser_enabled: true, auto_update_ai_backends: false },
    }
    fake.managed = true
    fake.calls = []
    fake.install = async () => ({})
  })

  afterEach(() => vi.useRealTimers())

  it('follows the settings of each server and updates that server', async () => {
    renderHook(() => useAgentBrowserUpdateCheck())
    await advance(15_000)

    expect(fake.calls).not.toContain('local check_agent_browser_update')
    expect(toast.info).toHaveBeenCalledTimes(1)
    expect(toast.info).toHaveBeenCalledWith(
      'Agent Browser (box) update available',
      expect.objectContaining({ description: '0.8.0 → 0.9.0' })
    )
    expect(fake.calls).not.toContain('box install_agent_browser')

    await clickUpdate()
    expect(fake.calls.slice(-2)).toEqual([
      'box install_agent_browser',
      'box install_agent_browser_mcp',
    ])
    expect(toast.success).toHaveBeenCalledWith(
      'Agent Browser (box) updated to 0.9.0',
      expect.anything()
    )
  })

  it('leaves a Jean-managed install to the server when auto-update is on', async () => {
    fake.prefs.box = {
      agent_browser_enabled: true,
      auto_update_ai_backends: true,
    }
    renderHook(() => useAgentBrowserUpdateCheck())
    await advance(15_000)
    expect(toast.info).not.toHaveBeenCalled()

    // The server does not update an install on PATH.
    fake.managed = false
    await advance(30 * 60_000)
    expect(toast.info).toHaveBeenCalledTimes(1)
  })

  it('checks again every 30 minutes, but not during an update', async () => {
    let finish: (value: unknown) => void = () => undefined
    fake.install = () => new Promise(resolve => (finish = resolve))
    renderHook(() => useAgentBrowserUpdateCheck())
    await advance(15_000)
    await advance(30 * 60_000)
    expect(toast.info).toHaveBeenCalledTimes(2)

    await clickUpdate(1)
    await advance(30 * 60_000)
    expect(toast.info).toHaveBeenCalledTimes(2)

    await act(async () => finish({}))
    await advance(30 * 60_000)
    expect(toast.info).toHaveBeenCalledTimes(3)
  })
})
