import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { renderHook, waitFor } from '@testing-library/react'
import type { ReactNode } from 'react'
import { describe, expect, it, vi } from 'vitest'
import {
  useCodeRabbitCliStatus,
  useCodeRabbitPathDetection,
} from './coderabbit-cli'
import { useAvailableDevinModels, useDevinCliStatus } from './devin-cli'
import {
  useAvailableKiroAgents,
  useAvailableKiroModels,
  useKiroCliStatus,
} from './kiro-cli'
import { useAvailableCopilotModels, useCopilotCliStatus } from './copilot-cli'
import { useServerCapabilities } from './server-capabilities'
import { SettingsTargetProvider } from '@/lib/settings-target'

vi.mock('@/lib/environment', () => ({
  hasBackend: () => true,
  hasBackendTransport: () => true,
}))

// Answers like a server: a one-item list for list commands, else an object.
vi.mock('@/lib/transport', () => ({
  invokeForOptionalServer: async (
    serverId: string | undefined,
    command: string
  ) => {
    const answer = { command, server: serverId ?? 'local' }
    return command.startsWith('list_') ? [answer] : answer
  },
  listen: vi.fn(),
  useWsConnectionStatus: () => true,
}))

// The phone app has no local machine, so Settings must read every CLI from
// the server picked in the Settings dialog.
describe('settings queries follow the settings target server', () => {
  it.each([
    ['devin status', useDevinCliStatus, 'check_devin_cli_installed'],
    ['devin models', useAvailableDevinModels, 'list_devin_models'],
    ['kiro status', useKiroCliStatus, 'check_kiro_cli_installed'],
    ['kiro models', useAvailableKiroModels, 'list_kiro_models'],
    ['kiro agents', useAvailableKiroAgents, 'list_kiro_agents'],
    ['copilot status', useCopilotCliStatus, 'check_copilot_cli_installed'],
    ['copilot models', useAvailableCopilotModels, 'list_copilot_models'],
    [
      'coderabbit status',
      useCodeRabbitCliStatus,
      'check_coderabbit_cli_installed',
    ],
    [
      'coderabbit path',
      useCodeRabbitPathDetection,
      'detect_coderabbit_in_path',
    ],
    ['server capabilities', useServerCapabilities, 'get_server_capabilities'],
  ] as const)('%s', async (_name, useHook, command) => {
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    let serverId = 'local'
    const wrapper = ({ children }: { children: ReactNode }) => (
      <QueryClientProvider client={queryClient}>
        <SettingsTargetProvider serverId={serverId}>
          {children}
        </SettingsTargetProvider>
      </QueryClientProvider>
    )
    const { result, rerender, unmount } = renderHook(() => useHook(), {
      wrapper,
    })
    const served = () => {
      const data = result.current.data as unknown
      return Array.isArray(data) ? data[0] : data
    }

    await waitFor(() => expect(served()).toEqual({ command, server: 'local' }))
    serverId = 'remote-a'
    rerender()
    await waitFor(() =>
      expect(served()).toEqual({ command, server: 'remote-a' })
    )
    unmount()
    queryClient.clear()
  })
})
