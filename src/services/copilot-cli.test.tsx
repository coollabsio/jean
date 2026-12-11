import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, renderHook, waitFor } from '@testing-library/react'
import type { ReactNode } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { useCopilotCliAuth, useInstallCopilotCli } from './copilot-cli'

const invokeMock = vi.fn()

vi.mock('@/lib/environment', () => ({
  hasBackend: () => true,
  hasBackendTransport: () => true,
}))

vi.mock('@/lib/transport', () => ({
  invokeForOptionalServer: (...args: unknown[]) => invokeMock(...args),
  listen: vi.fn(async () => () => undefined),
  useWsConnectionStatus: () => true,
}))

vi.mock('sonner', () => ({ toast: { success: vi.fn(), error: vi.fn() } }))

function wrapper({ children }: { children: ReactNode }) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  return (
    <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  )
}

describe('useCopilotCliAuth', () => {
  beforeEach(() => invokeMock.mockReset())

  it('reports an installed CLI as signed in without an auth command', async () => {
    invokeMock.mockResolvedValue({
      installed: true,
      version: '1.0.0',
      path: '/x',
    })
    const { result } = renderHook(() => useCopilotCliAuth(), { wrapper })

    await waitFor(() =>
      expect(result.current.data).toEqual({ authenticated: true, error: null })
    )
    const commands = invokeMock.mock.calls.map(call => call[1])
    expect(commands).toEqual(['check_copilot_cli_installed'])
  })

  it('reports a missing CLI as not signed in', async () => {
    invokeMock.mockResolvedValue({
      installed: false,
      version: null,
      path: null,
    })
    const { result } = renderHook(() => useCopilotCliAuth(), { wrapper })

    await waitFor(() =>
      expect(result.current.data).toEqual({ authenticated: false, error: null })
    )
  })
})

describe('useInstallCopilotCli', () => {
  beforeEach(() => invokeMock.mockReset())

  it('installs the latest release when asked for latest', async () => {
    invokeMock.mockResolvedValue(null)
    const { result } = renderHook(() => useInstallCopilotCli(), { wrapper })

    await act(() => result.current.mutateAsync('latest'))

    expect(invokeMock).toHaveBeenCalledWith(undefined, 'install_copilot_cli', {
      version: null,
    })
  })

  it('installs a pinned version', async () => {
    invokeMock.mockResolvedValue(null)
    const { result } = renderHook(() => useInstallCopilotCli(), { wrapper })

    await act(() => result.current.mutateAsync('1.0.4'))

    expect(invokeMock).toHaveBeenCalledWith(undefined, 'install_copilot_cli', {
      version: '1.0.4',
    })
  })
})
