import { describe, it, expect, beforeEach, vi } from 'vitest'
import { render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { useUIStore } from '@/store/ui-store'
import { useOptionalSettingsTargetServerId } from '@/lib/settings-target'
import { CliUpdateModal } from './CliUpdateModal'

// Each reinstall modal reports the server its install commands would target.
vi.mock('@/components/preferences/CliReinstallModal', () => {
  const Probe = ({ open }: { open: boolean }) => {
    const serverId = useOptionalSettingsTargetServerId()
    return open ? <div data-testid="target">{serverId ?? 'local'}</div> : null
  }
  return {
    ClaudeCliReinstallModal: Probe,
    GhCliReinstallModal: Probe,
    GlabCliReinstallModal: Probe,
    TeaCliReinstallModal: Probe,
    CodexCliReinstallModal: Probe,
    OpenCodeCliReinstallModal: Probe,
    PiCliReinstallModal: Probe,
    CodeRabbitCliReinstallModal: Probe,
    CommandCodeCliReinstallModal: Probe,
    GrokCliReinstallModal: Probe,
    KimiCliReinstallModal: Probe,
    DevinCliReinstallModal: Probe,
  }
})

function renderModal() {
  return render(
    <QueryClientProvider client={new QueryClient()}>
      <CliUpdateModal />
    </QueryClientProvider>
  )
}

describe('CliUpdateModal server target', () => {
  beforeEach(() => {
    useUIStore.getState().closeCliUpdateModal()
  })

  it('installs on the server Settings targeted when it opened the modal', () => {
    useUIStore.getState().openCliUpdateModal('grok', 'wsl-server')
    renderModal()
    expect(screen.getByTestId('target').textContent).toBe('wsl-server')
  })

  it('installs locally when opened without a server', () => {
    useUIStore.getState().openCliUpdateModal('claude')
    renderModal()
    expect(screen.getByTestId('target').textContent).toBe('local')
  })

  it('forgets the server when the modal closes', () => {
    useUIStore.getState().openCliUpdateModal('grok', 'wsl-server')
    useUIStore.getState().closeCliUpdateModal()
    expect(useUIStore.getState().cliUpdateModalServerId).toBeNull()
  })
})
