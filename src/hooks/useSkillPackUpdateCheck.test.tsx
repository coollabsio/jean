import { act, renderHook } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { toast } from 'sonner'
import { useSkillPackUpdateCheck } from './useSkillPackUpdateCheck'

const prefs = vi.hoisted(() => ({
  opinionated_auto_update: [] as string[] | undefined,
}))
const connections = vi.hoisted(() => ({
  snapshot: new Map<string, { status: string }>(),
  notify: (): void => undefined,
}))

const invoke = vi.hoisted(() => vi.fn())
const calls = () => invoke.mock.calls as unknown[][]
// The server id is the third argument of `invoke`.
vi.mock('@/lib/transport', () => ({
  invokeForServer: (server: string, command: string, args?: unknown) =>
    invoke(command, args, server),
}))
vi.mock('@/lib/server-connections', () => ({
  serverConnectionManager: {
    getSnapshot: () => connections.snapshot,
    subscribe: (callback: () => void) => {
      connections.notify = callback
      return () => undefined
    },
  },
}))
vi.mock('@/lib/environment', () => ({
  isNativeApp: () => true,
  updateTargetLabel: (server: string) =>
    server === 'local' ? 'Local' : `Remote: ${server}`,
}))
vi.mock('sonner', () => ({
  toast: {
    info: vi.fn(),
    loading: vi.fn(() => 'progress'),
    success: vi.fn(),
    error: vi.fn(),
    dismiss: vi.fn(),
  },
}))

const statuses: Record<string, unknown> = {}

function mockBackend() {
  invoke.mockImplementation(async (command: string, args: unknown) => {
    if (command === 'get_server_preferences') return { preferences: prefs }
    const pluginName = (args as { pluginName: string }).pluginName
    if (command === 'check_opinionated_plugin_status') {
      return statuses[pluginName]
    }
    if (command === 'install_opinionated_plugin') {
      return `${pluginName} installed`
    }
    throw new Error(`unexpected ${command}`)
  })
}

interface ToastOptions {
  description: string
  action: { onClick: () => void }
  cancel: { onClick: () => void }
}

const firstCheck = () => act(async () => vi.advanceTimersByTimeAsync(20_000))
const nextCheck = () =>
  act(async () => vi.advanceTimersByTimeAsync(60 * 60_000))

describe('useSkillPackUpdateCheck', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    vi.clearAllMocks()
    statuses.pstack = { installed_version: '0.9.84', latest_version: '0.9.162' }
    statuses.caveman = { installed_version: '5.1.0', latest_version: '5.1.0' }
    prefs.opinionated_auto_update = []
    connections.snapshot = new Map([['local', { status: 'local' }]])
    mockBackend()
  })

  afterEach(() => vi.useRealTimers())

  it('checks and updates a remote server from the phone app', async () => {
    vi.stubGlobal('navigator', { userAgent: 'Mozilla/5.0 JeanMobile/1.0' })
    try {
      connections.snapshot = new Map([
        ['box', { status: 'online' }],
        ['off', { status: 'offline' }],
      ])
      renderHook(() => useSkillPackUpdateCheck())
      await firstCheck()
    } finally {
      vi.unstubAllGlobals()
    }

    expect(new Set(calls().map(call => call[2]))).toEqual(new Set(['box']))
    expect(toast.info).toHaveBeenCalledTimes(1)
    expect(toast.info).toHaveBeenCalledWith(
      'pstack (Remote: box) update available',
      expect.anything()
    )
    const options = vi.mocked(toast.info).mock
      .calls[0]?.[1] as unknown as ToastOptions
    await act(async () => options.action.onClick())
    expect(invoke).toHaveBeenCalledWith(
      'install_opinionated_plugin',
      { pluginName: 'pstack' },
      'box'
    )
  })

  it('checks a server when it comes online, at most once an hour', async () => {
    renderHook(() => useSkillPackUpdateCheck())
    await firstCheck()
    const setBox = (status: string) =>
      act(async () => {
        connections.snapshot = new Map([['box', { status }]])
        connections.notify()
      })
    const boxChecks = () =>
      calls().filter(
        call => call[0] === 'get_server_preferences' && call[2] === 'box'
      ).length

    await setBox('online')
    expect(boxChecks()).toBe(1)
    await setBox('reconnecting')
    await setBox('online')
    expect(boxChecks()).toBe(1)
    await nextCheck()
    expect(boxChecks()).toBe(2)
  })

  it('offers an update only for packs with a newer release and never installs by itself', async () => {
    renderHook(() => useSkillPackUpdateCheck())
    await firstCheck()

    expect(toast.info).toHaveBeenCalledTimes(1)
    expect(toast.info).toHaveBeenCalledWith(
      'pstack (Local) update available',
      expect.objectContaining({ description: 'v0.9.84 → v0.9.162' })
    )
    expect(invoke.mock.calls.map(call => call[0])).not.toContain(
      'install_opinionated_plugin'
    )
  })

  it('installs the pack when the user clicks Update', async () => {
    renderHook(() => useSkillPackUpdateCheck())
    await firstCheck()

    const options = vi.mocked(toast.info).mock
      .calls[0]?.[1] as unknown as ToastOptions
    await act(async () => options.action.onClick())

    expect(invoke).toHaveBeenCalledWith(
      'install_opinionated_plugin',
      { pluginName: 'pstack' },
      'local'
    )
    expect(toast.success).toHaveBeenCalledWith(
      'pstack installed (Local)',
      expect.objectContaining({ id: 'progress' })
    )
  })

  it('does not show the same version again after Later', async () => {
    renderHook(() => useSkillPackUpdateCheck())
    await firstCheck()
    const options = vi.mocked(toast.info).mock
      .calls[0]?.[1] as unknown as ToastOptions
    options.cancel.onClick()

    await nextCheck()
    expect(toast.info).toHaveBeenCalledTimes(1)

    statuses.pstack = { installed_version: '0.9.84', latest_version: '0.9.200' }
    await nextCheck()
    expect(toast.info).toHaveBeenCalledTimes(2)
  })

  it('stays quiet when the installed version is unknown', async () => {
    statuses.pstack = { installed_version: null, latest_version: '0.9.162' }
    renderHook(() => useSkillPackUpdateCheck())
    await firstCheck()

    expect(toast.info).not.toHaveBeenCalled()
  })

  it('leaves updates to the backend by default', async () => {
    prefs.opinionated_auto_update = undefined
    renderHook(() => useSkillPackUpdateCheck())
    await firstCheck()

    expect(toast.info).not.toHaveBeenCalled()
  })

  it('leaves packs with auto-update on to the backend', async () => {
    prefs.opinionated_auto_update = ['pstack']
    renderHook(() => useSkillPackUpdateCheck())
    await firstCheck()

    expect(toast.info).not.toHaveBeenCalled()
    expect(invoke.mock.calls.map(call => call[0])).not.toContain(
      'install_opinionated_plugin'
    )
  })
})
