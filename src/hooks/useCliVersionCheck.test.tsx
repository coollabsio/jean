import { act, renderHook } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { useUIStore } from '@/store/ui-store'
import { checkCliUpdates, useCliVersionCheck } from './useCliVersionCheck'

const fake = vi.hoisted(() => ({
  updates: {} as Record<string, unknown[]>,
  asked: [] as string[],
}))

vi.mock('@/lib/transport', () => ({
  invokeForServer: async (server: string) => {
    fake.asked.push(server)
    const updates = fake.updates[server]
    if (!updates) throw new Error('Unknown command: list_cli_updates')
    return updates
  },
}))
vi.mock('@/lib/server-connections', () => ({
  serverConnectionManager: {
    getSnapshot: () =>
      new Map([
        ['box', { status: 'online' }],
        ['old', { status: 'online' }],
        ['off', { status: 'offline' }],
      ]),
    subscribe: () => () => undefined,
  },
}))
vi.mock('@/lib/environment', () => ({ isNativeApp: () => true }))

const update = (type: string, latestVersion: string) => ({
  type,
  currentVersion: '1.0.0',
  latestVersion,
  cliSource: 'path',
})
const listedUpdates = () =>
  useUIStore
    .getState()
    .availableCliUpdates.map(u => `${u.serverId} ${u.type} ${u.latestVersion}`)

describe('useCliVersionCheck', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    fake.asked = []
    useUIStore.setState({ availableCliUpdates: [] })
  })

  afterEach(() => vi.useRealTimers())

  it('lists the updates of every connected server', async () => {
    fake.updates = {
      local: [update('claude', '1.1.0')],
      box: [update('claude', '1.1.0'), update('gh', '2.0.0')],
    }
    renderHook(() => useCliVersionCheck())
    await act(async () => vi.advanceTimersByTimeAsync(10_000))

    expect(fake.asked).toEqual(['local', 'box', 'old'])
    expect(listedUpdates().sort()).toEqual([
      'box claude 1.1.0',
      'box gh 2.0.0',
      'local claude 1.1.0',
    ])
  })

  it('drops finished updates and does not show a dismissed one again', async () => {
    fake.updates = { srv: [update('pi', '1.1.0'), update('codex', '1.1.0')] }
    await checkCliUpdates('srv')
    useUIStore.getState().dismissCliUpdateNotice('pi', 'srv')
    await checkCliUpdates('srv')
    expect(listedUpdates()).toEqual(['srv codex 1.1.0'])

    fake.updates = { srv: [update('pi', '1.2.0')] }
    await checkCliUpdates('srv')
    expect(listedUpdates()).toEqual(['srv pi 1.2.0'])
  })
})
