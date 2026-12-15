import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, renderHook } from '@testing-library/react'
import { ACTIVE_SERVER_UPDATE_KEY, useUIStore } from '@/store/ui-store'
import { applyServerUpdate, useServerUpdateCheck } from './useServerUpdateCheck'

const invokeMock = vi.fn()
const invokeForServerMock = vi.fn()
const isNativeAppMock = vi.fn(() => false)

const connections = vi.hoisted(() => {
  let snapshot = new Map<string, { status: string }>()
  const subscribers = new Set<() => void>()
  return {
    set(next: Record<string, string>) {
      snapshot = new Map(
        Object.entries(next).map(([id, status]) => [id, { status }])
      )
      for (const callback of subscribers) callback()
    },
    manager: {
      getSnapshot: () => snapshot,
      subscribe: (callback: () => void) => {
        subscribers.add(callback)
        return () => subscribers.delete(callback)
      },
    },
  }
})

vi.mock('@/lib/server-connections', () => ({
  serverConnectionManager: connections.manager,
}))

vi.mock('@/lib/transport', () => ({
  invoke: (...args: unknown[]) => invokeMock(...args),
  invokeForServer: (...args: unknown[]) => invokeForServerMock(...args),
}))

vi.mock('@/lib/environment', () => ({
  isNativeApp: () => isNativeAppMock(),
  updateTargetLabel: (serverId?: string) =>
    serverId ? `Remote: ${serverId}` : 'Remote: devbox',
}))

const clearServerUpdates = () =>
  useUIStore.setState({ pendingServerUpdates: {} })
const activeUpdate = () =>
  useUIStore.getState().pendingServerUpdates[ACTIVE_SERVER_UPDATE_KEY] ?? null

vi.mock('sonner', () => ({
  toast: {
    info: vi.fn(),
    loading: vi.fn(() => 'toast-id'),
    success: vi.fn(),
    error: vi.fn(),
    dismiss: vi.fn(),
  },
}))

describe('useServerUpdateCheck', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    invokeMock.mockReset()
    invokeForServerMock.mockReset()
    isNativeAppMock.mockReturnValue(false)
    connections.set({})
    clearServerUpdates()
    useUIStore.getState().setPendingUpdateVersion(null)
    useUIStore.getState().setUpdateModalVersion(null)
  })

  afterEach(() => {
    vi.useRealTimers()
    clearServerUpdates()
    useUIStore.getState().setPendingUpdateVersion(null)
    useUIStore.getState().setUpdateModalVersion(null)
  })

  it('stores a sticky pending server update that survives toast-only dismissal', async () => {
    invokeMock.mockResolvedValue({
      updateAvailable: true,
      currentVersion: '1.0.0',
      latestVersion: '1.2.0',
      canUpdate: true,
      reason: null,
      channel: 'server',
    })

    renderHook(() => useServerUpdateCheck())

    await act(async () => {
      await vi.advanceTimersByTimeAsync(8_000)
    })

    expect(activeUpdate()).toEqual({
      latestVersion: '1.2.0',
      currentVersion: '1.0.0',
      canUpdate: true,
      reason: null,
      channel: 'server',
    })
  })

  it('opens the desktop update modal for desktop host channel (issue #509)', async () => {
    invokeMock.mockResolvedValue({
      updateAvailable: true,
      currentVersion: '1.0.0',
      latestVersion: '1.2.0',
      canUpdate: true,
      reason: 'Install runs on the host Jean desktop app (native updater)',
      channel: 'desktop',
    })

    renderHook(() => useServerUpdateCheck())

    await act(async () => {
      await vi.advanceTimersByTimeAsync(8_000)
    })

    expect(activeUpdate()).toBeNull()
    expect(useUIStore.getState().updateModalVersion).toBe('1.2.0')
    expect(useUIStore.getState().updateModalManual).toBe(false)
    expect(useUIStore.getState().pendingUpdateVersion).toBeNull()
  })

  it('opens the desktop update modal in download mode when the host cannot update itself', async () => {
    invokeMock.mockResolvedValue({
      updateAvailable: true,
      currentVersion: '1.0.0',
      latestVersion: '1.2.0',
      canUpdate: false,
      reason:
        'The host Jean desktop app cannot update itself. Download the new version from https://jean.build on the host.',
      channel: 'desktop',
    })

    renderHook(() => useServerUpdateCheck())

    await act(async () => {
      await vi.advanceTimersByTimeAsync(8_000)
    })

    expect(useUIStore.getState().updateModalVersion).toBe('1.2.0')
    expect(useUIStore.getState().updateModalManual).toBe(true)
  })

  it('passes host release notes to the desktop update modal', async () => {
    invokeMock.mockResolvedValue({
      update_available: true,
      current_version: '1.0.0',
      latest_version: '1.2.0',
      notes: '  ## Fixes\n- Faster startup\n',
      can_update: true,
      channel: 'desktop',
    })

    renderHook(() => useServerUpdateCheck())

    await act(async () => {
      await vi.advanceTimersByTimeAsync(8_000)
    })

    expect(useUIStore.getState().updateModalVersion).toBe('1.2.0')
    expect(useUIStore.getState().updateModalNotes).toBe(
      '## Fixes\n- Faster startup'
    )
  })

  it('clears sticky state after a successful apply', async () => {
    useUIStore.getState().setPendingServerUpdate(ACTIVE_SERVER_UPDATE_KEY, {
      latestVersion: '1.2.0',
      currentVersion: '1.0.0',
      canUpdate: true,
      reason: null,
    })
    useUIStore.getState().setPendingUpdateVersion('1.2.0')

    invokeMock.mockResolvedValue({
      success: true,
      version: '1.2.0',
      message: 'Installed jean-server 1.2.0; restart scheduled',
      restartScheduled: true,
    })

    await applyServerUpdate('1.2.0')

    expect(activeUpdate()).toBeNull()
    expect(useUIStore.getState().pendingUpdateVersion).toBeNull()
    expect(invokeMock).toHaveBeenCalledWith('apply_server_update')
  })

  it('keeps sticky state when apply fails so the user can retry', async () => {
    useUIStore.getState().setPendingServerUpdate(ACTIVE_SERVER_UPDATE_KEY, {
      latestVersion: '1.2.0',
      currentVersion: '1.0.0',
      canUpdate: true,
      reason: null,
    })

    invokeMock.mockRejectedValue(new Error('sessions still running'))

    await applyServerUpdate('1.2.0')

    expect(activeUpdate()).toEqual({
      latestVersion: '1.2.0',
      currentVersion: '1.0.0',
      canUpdate: true,
      reason: null,
    })
  })

  describe('native shells (desktop and phone app)', () => {
    const serverStatus = (latest: string, channel = 'server') => ({
      updateAvailable: latest !== '1.0.0',
      currentVersion: '1.0.0',
      latestVersion: latest,
      canUpdate: true,
      channel,
    })

    beforeEach(() => {
      isNativeAppMock.mockReturnValue(true)
    })

    it('checks each remote server when it comes online', async () => {
      invokeForServerMock.mockImplementation((serverId: string) =>
        Promise.resolve(
          serverId === 'devbox'
            ? serverStatus('1.2.0')
            : serverStatus('1.3.0', 'desktop')
        )
      )
      connections.set({ local: 'online', devbox: 'connecting', mac: 'online' })

      renderHook(() => useServerUpdateCheck())
      await act(async () => {
        connections.set({ local: 'online', devbox: 'online', mac: 'online' })
      })

      expect(invokeMock).not.toHaveBeenCalled()
      expect(invokeForServerMock).toHaveBeenCalledTimes(2)
      const updates = useUIStore.getState().pendingServerUpdates
      expect(updates.devbox?.latestVersion).toBe('1.2.0')
      // A remote desktop host gets a row, not the local app's update modal.
      expect(updates.mac?.channel).toBe('desktop')
      expect(useUIStore.getState().updateModalVersion).toBeNull()
    })

    it('rechecks a server after it reconnects and drops removed servers', async () => {
      invokeForServerMock.mockResolvedValue(serverStatus('1.2.0'))
      connections.set({ devbox: 'online' })
      renderHook(() => useServerUpdateCheck())
      await act(() => Promise.resolve())
      expect(useUIStore.getState().pendingServerUpdates.devbox).toBeDefined()

      // Restarted on the new version: the next check clears the offer.
      invokeForServerMock.mockResolvedValue(serverStatus('1.0.0'))
      await act(async () => {
        connections.set({ devbox: 'connecting' })
        connections.set({ devbox: 'online' })
      })
      expect(invokeForServerMock).toHaveBeenCalledTimes(2)
      expect(useUIStore.getState().pendingServerUpdates.devbox).toBeUndefined()

      useUIStore.getState().setPendingServerUpdate('devbox', {
        latestVersion: '1.2.0',
        currentVersion: '1.0.0',
        canUpdate: true,
      })
      await act(async () => {
        connections.set({})
      })
      expect(useUIStore.getState().pendingServerUpdates).toEqual({})
    })

    it('applies the update on the chosen server only', async () => {
      useUIStore.getState().setPendingServerUpdate('devbox', {
        latestVersion: '1.2.0',
        currentVersion: '1.0.0',
        canUpdate: true,
      })
      useUIStore.getState().setPendingServerUpdate('other', {
        latestVersion: '1.2.0',
        currentVersion: '1.1.0',
        canUpdate: true,
      })
      invokeForServerMock.mockResolvedValue({
        success: true,
        version: '1.2.0',
        message: 'ok',
        restartScheduled: true,
      })

      await applyServerUpdate('1.2.0', 'devbox')

      expect(invokeForServerMock).toHaveBeenCalledWith(
        'devbox',
        'apply_server_update'
      )
      expect(Object.keys(useUIStore.getState().pendingServerUpdates)).toEqual([
        'other',
      ])
    })
  })
})
