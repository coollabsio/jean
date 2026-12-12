import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { renderHook, waitFor } from '@testing-library/react'
import type { ReactNode } from 'react'
import { describe, expect, it, vi } from 'vitest'
import { useClaudeCliAuth, useClaudeCliStatus } from './claude-cli'
import { useCodexCliAuth } from './codex-cli'
import { useCopilotCliAuth } from './copilot-cli'
import { refetchAfterReconnect } from './reconnect-resync'

const invokeMock = vi.hoisted(() => vi.fn())

vi.mock('@/lib/environment', () => ({
  hasBackend: () => true,
  hasBackendTransport: () => true,
  isTauri: () => true,
}))

vi.mock('@/lib/transport', () => ({
  invoke: vi.fn(),
  invokeForOptionalServer: (_serverId: string | undefined, command: string) =>
    invokeMock(command),
  listen: vi.fn(),
  useWsConnectionStatus: () => true,
}))

function setup<T>(useHook: () => T) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  )
  return { queryClient, ...renderHook(useHook, { wrapper }) }
}

describe('CLI status queries when a request fails (socket dropped)', () => {
  it.each([
    ['claude auth', useClaudeCliAuth, { authenticated: true, error: null }],
    ['codex auth', useCodexCliAuth, { authenticated: true, error: null }],
    [
      'claude status',
      useClaudeCliStatus,
      { installed: true, version: '1', path: '/bin/claude' },
    ],
  ] as const)('%s keeps the last known result', async (_name, useHook, ok) => {
    invokeMock.mockReset().mockResolvedValue(ok)
    const { result } = setup(() => useHook())
    await waitFor(() => expect(result.current.data).toEqual(ok))

    invokeMock.mockRejectedValue(new Error('WebSocket not connected'))
    const refetched = await result.current.refetch()

    expect(refetched.status).toBe('error')
    expect(refetched.data).toEqual(ok)
  })

  it('copilot auth keeps the last known result', async () => {
    invokeMock.mockReset().mockResolvedValue({ installed: true })
    const { result } = setup(() => useCopilotCliAuth())
    await waitFor(() => expect(result.current.data?.authenticated).toBe(true))

    invokeMock.mockRejectedValue(new Error('WebSocket not connected'))
    const refetched = await result.current.refetch()

    expect(refetched.status).toBe('error')
    expect(refetched.data?.authenticated).toBe(true)
  })

  it('refetches a failed auth check after reconnect', async () => {
    invokeMock
      .mockReset()
      .mockRejectedValue(new Error('WebSocket not connected'))
    const { result, queryClient } = setup(() => useClaudeCliAuth())
    await waitFor(() => expect(result.current.isError).toBe(true))

    invokeMock.mockResolvedValue({ authenticated: true, error: null })
    refetchAfterReconnect(queryClient)

    await waitFor(() => expect(result.current.data?.authenticated).toBe(true))
  })
})
