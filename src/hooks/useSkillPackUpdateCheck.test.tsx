import { act, renderHook } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { toast } from 'sonner'
import { invoke } from '@/lib/transport'
import { useSkillPackUpdateCheck } from './useSkillPackUpdateCheck'

vi.mock('@/lib/transport', () => ({ invoke: vi.fn() }))
vi.mock('@/lib/environment', () => ({ updateTargetLabel: () => 'Local' }))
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
  vi.mocked(invoke).mockImplementation(async (command, args) => {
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
    mockBackend()
  })

  afterEach(() => vi.useRealTimers())

  it('offers an update only for packs with a newer release and never installs by itself', async () => {
    renderHook(() => useSkillPackUpdateCheck())
    await firstCheck()

    expect(toast.info).toHaveBeenCalledTimes(1)
    expect(toast.info).toHaveBeenCalledWith(
      'pstack (Local) update available',
      expect.objectContaining({ description: 'v0.9.84 → v0.9.162' })
    )
    expect(invoke).not.toHaveBeenCalledWith(
      'install_opinionated_plugin',
      expect.anything()
    )
  })

  it('installs the pack when the user clicks Update', async () => {
    renderHook(() => useSkillPackUpdateCheck())
    await firstCheck()

    const options = vi.mocked(toast.info).mock.calls[0]?.[1] as unknown as ToastOptions
    await act(async () => options.action.onClick())

    expect(invoke).toHaveBeenCalledWith('install_opinionated_plugin', {
      pluginName: 'pstack',
    })
    expect(toast.success).toHaveBeenCalledWith(
      'pstack installed',
      expect.objectContaining({ id: 'progress' })
    )
  })

  it('does not show the same version again after Later', async () => {
    renderHook(() => useSkillPackUpdateCheck())
    await firstCheck()
    const options = vi.mocked(toast.info).mock.calls[0]?.[1] as unknown as ToastOptions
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
})
