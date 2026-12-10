import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { renderHook, waitFor } from '@testing-library/react'
import type { ReactNode } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

const mocks = vi.hoisted(() => ({
  remoteStatus: 'online',
  invokeForServer: vi.fn(),
}))

vi.mock('@/lib/environment', () => ({ isNativeApp: () => true }))
vi.mock('@/lib/mobile-shell', () => ({ hasLocalMachine: () => true }))
vi.mock('@/lib/remote-connections', () => ({
  useRemoteConnections: () => [{ id: 'remote-1', name: 'Build box' }],
}))
vi.mock('@/lib/server-connections', () => ({
  useServerConnectionSnapshots: () =>
    new Map([['remote-1', { status: mocks.remoteStatus }]]),
}))
vi.mock('@/lib/transport', () => ({
  invoke: vi.fn(),
  invokeForServer: mocks.invokeForServer,
}))

import { useConsolidatedUnreadSessionCount } from './multi-server-sessions'

describe('useConsolidatedUnreadSessionCount', () => {
  beforeEach(() => {
    mocks.remoteStatus = 'online'
    mocks.invokeForServer.mockReset()
  })

  it('keeps the last count while a server reconnects', async () => {
    const queryClient = new QueryClient()
    const wrapper = ({ children }: { children: ReactNode }) => (
      <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
    )
    mocks.invokeForServer.mockResolvedValue(2)
    const { result, rerender } = renderHook(
      () => useConsolidatedUnreadSessionCount(),
      { wrapper }
    )
    await waitFor(() => expect(result.current.data).toBe(4))

    // The remote server drops; the new fetch has not ended yet.
    let finish: (count: number) => void = () => undefined
    mocks.invokeForServer.mockImplementation(
      () => new Promise<number>(resolve => (finish = resolve))
    )
    mocks.remoteStatus = 'connecting'
    rerender()

    expect(result.current.data).toBe(4)
    finish(3)
    await waitFor(() => expect(result.current.data).toBe(3))
  })
})
