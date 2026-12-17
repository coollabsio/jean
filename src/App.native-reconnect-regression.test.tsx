import { render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { describe, expect, it, vi } from 'vitest'
import type * as Environment from '@/lib/environment'
import type * as RemoteConnections from '@/lib/remote-connections'
import type * as Transport from '@/lib/transport'
import App from './App'

const ws = vi.hoisted(() => ({ connected: true }))

vi.mock('@/lib/remote-connections', async importOriginal => ({
  ...(await importOriginal<typeof RemoteConnections>()),
  getActiveRemoteConnection: () => ({
    id: 'remote-1',
    name: 'Build server',
    url: 'https://jean.example.com',
    token: 'secret',
  }),
}))

vi.mock('@/lib/build-info', () => ({
  CLIENT_BUILD_INFO: { appVersion: 'test' },
  CLIENT_WEB_BUILD_ID: 'test',
}))

vi.mock('@/lib/environment', async importOriginal => ({
  ...(await importOriginal<typeof Environment>()),
  isNativeApp: () => true,
}))

vi.mock('@/lib/transport', async importOriginal => ({
  ...(await importOriginal<typeof Transport>()),
  connectTransport: vi.fn(),
  invoke: vi.fn(async (command: string) =>
    command === 'get_server_platform' ? 'linux' : null
  ),
  invokeForServer: vi.fn(async (_serverId: string, command: string) =>
    command === 'get_run_states' ? [] : null
  ),
  listen: vi.fn(async () => () => undefined),
  listenLocal: vi.fn(async () => () => undefined),
  preloadInitialData: vi.fn(async () => null),
  useWsConnectionStatus: () => ws.connected,
  hasPreloadedData: () => true,
}))

vi.mock('./components/layout/MainWindow', () => ({
  default: () => <div>Local Jean UI</div>,
}))

vi.mock('./hooks/use-zoom', () => ({ useZoom: vi.fn() }))
vi.mock('./hooks/use-external-display-zoom-tip', () => ({
  useExternalDisplayZoomTip: vi.fn(),
}))

describe('App native reconnect', () => {
  it('refetches preferences after a reconnect, not on the first connect', async () => {
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    queryClient.setQueryData(['preferences'], { selected_model: 'old' })
    const isStale = () =>
      queryClient.getQueryState(['preferences'])?.isInvalidated ?? false
    const ui = () => (
      <QueryClientProvider client={queryClient}>
        <App />
      </QueryClientProvider>
    )

    const { rerender } = render(ui())
    expect(await screen.findByText('Local Jean UI')).toBeInTheDocument()
    // The first connect keeps the preloaded preferences.
    expect(isStale()).toBe(false)

    ws.connected = false
    rerender(ui())
    ws.connected = true
    rerender(ui())

    // Changes made on the server during the gap must be loaded.
    await waitFor(() => expect(isStale()).toBe(true))
  })
})
