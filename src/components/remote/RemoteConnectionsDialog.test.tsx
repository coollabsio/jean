import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { RemoteConnectionsDialog } from './RemoteConnectionsDialog'

const {
  addRemoteConnection,
  addSshRemoteConnection,
  selectConnection,
  markConnectionSwitch,
  fetchRemoteServerInfo,
  getLocalJeanVersion,
  warnRemoteVersionMismatch,
  invoke,
  isNativeApp,
  isRemoteOnlyShell,
  listenLocal,
  setRemoteConnectionEnabled,
  setLocalDashboardEnabled,
  remoteConnections,
} = vi.hoisted(() => ({
  addRemoteConnection: vi.fn(() => ({ id: 'remote-1' })),
  addSshRemoteConnection: vi.fn(() => ({ id: 'remote-1' })),
  selectConnection: vi.fn(),
  markConnectionSwitch: vi.fn(),
  isRemoteOnlyShell: vi.fn(() => false),
  fetchRemoteServerInfo: vi.fn(async () => ({
    ok: true,
    appVersion: '0.1.69',
    webBuildId: '0.1.69-test',
  })),
  getLocalJeanVersion: vi.fn(() => '0.1.69'),
  warnRemoteVersionMismatch: vi.fn(() => false),
  invoke: vi.fn(),
  isNativeApp: vi.fn(() => false),
  listenLocal: vi.fn(async () => () => {
    // no-op unsubscribe
  }),
  setRemoteConnectionEnabled: vi.fn(),
  setLocalDashboardEnabled: vi.fn(),
  remoteConnections: [] as {
    id: string
    name: string
    url: string
    token: string
    enabled: boolean
  }[],
}))

vi.mock('@/lib/remote-connections', () => ({
  LOCAL_CONNECTION_ID: 'local',
  addRemoteConnection,
  addSshRemoteConnection,
  getActiveConnectionId: () => 'local',
  removeRemoteConnection: vi.fn(),
  parseOptionalSshPort: (raw: string) => {
    const trimmed = raw.trim()
    if (!trimmed) return undefined
    const port = Number(trimmed)
    if (!Number.isInteger(port) || port < 1 || port > 65535) {
      throw new Error('SSH port must be an integer between 1 and 65535.')
    }
    return port
  },
  parseRemoteConnectionInput: (url: string, token: string) => {
    const parsed = new URL(url)
    const resolvedToken =
      token.trim() || parsed.searchParams.get('token')?.trim() || ''
    parsed.search = ''
    return {
      url: parsed.toString().replace(/\/$/, ''),
      token: resolvedToken,
    }
  },
  selectConnection,
  markConnectionSwitch,
  setRemoteConnectionEnabled,
  setLocalDashboardEnabled,
  useActiveConnectionId: () => 'local',
  useLocalDashboardEnabled: () => true,
  updateRemoteConnection: vi.fn(),
  useRemoteConnections: () => remoteConnections,
}))

vi.mock('@/lib/remote-version', () => ({
  checkRemoteVersionCompatibility: (remote: string | null | undefined) => ({
    compatible: !remote || remote === '0.1.69',
    localVersion: '0.1.69',
    remoteVersion: remote ?? null,
    message: remote
      ? `This Jean app is v0.1.69, but the remote server is v${remote}.`
      : undefined,
  }),
  fetchRemoteServerInfo,
  formatJeanVersionLabel: (version: string | null | undefined) =>
    version ? `v${version.replace(/^v/, '')}` : 'version unknown',
  getLocalJeanVersion,
  warnRemoteVersionMismatch,
}))

vi.mock('@/lib/environment', () => ({
  isNativeApp: () => isNativeApp(),
  isRemoteOnlyShell: () => isRemoteOnlyShell(),
}))

vi.mock('@/lib/transport', () => ({
  invoke,
  listenLocal,
}))

describe('RemoteConnectionsDialog', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    fetchRemoteServerInfo.mockResolvedValue({
      ok: true,
      appVersion: '0.1.69',
      webBuildId: '0.1.69-test',
    })
    warnRemoteVersionMismatch.mockReturnValue(false)
    isNativeApp.mockReturnValue(false)
    isRemoteOnlyShell.mockReturnValue(false)
    remoteConnections.length = 0
  })

  it('changes combined dashboard inclusion without reloading', async () => {
    isNativeApp.mockReturnValue(true)
    remoteConnections.push({
      id: 'remote-1',
      name: 'Build server',
      url: 'https://jean.example.com',
      token: 'secret',
      enabled: true,
    })
    const reloadApp = vi.fn()
    render(<RemoteConnectionsDialog />)

    fireEvent.click(screen.getByRole('button', { name: 'Connections' }))
    await waitFor(() => expect(fetchRemoteServerInfo).toHaveBeenCalled())
    fireEvent.click(
      screen.getByRole('checkbox', {
        name: 'Show Build server in dashboard',
      })
    )

    expect(setRemoteConnectionEnabled).toHaveBeenCalledWith('remote-1', false)
    expect(reloadApp).not.toHaveBeenCalled()
  })

  it('can exclude Local from the combined dashboard without switching it', () => {
    isNativeApp.mockReturnValue(true)
    const reloadApp = vi.fn()
    render(<RemoteConnectionsDialog />)

    fireEvent.click(screen.getByRole('button', { name: 'Connections' }))
    fireEvent.click(
      screen.getByRole('checkbox', {
        name: 'Show Local in dashboard',
      })
    )

    expect(setLocalDashboardEnabled).toHaveBeenCalledWith(false)
    expect(selectConnection).not.toHaveBeenCalled()
    expect(reloadApp).not.toHaveBeenCalled()
  })

  it('does not expose multi-server dashboard controls in Web Access', async () => {
    remoteConnections.push({
      id: 'remote-1',
      name: 'Build server',
      url: 'https://jean.example.com',
      token: 'secret',
      enabled: true,
    })
    render(<RemoteConnectionsDialog />)

    fireEvent.click(screen.getByRole('button', { name: 'Connections' }))
    await waitFor(() => expect(fetchRemoteServerInfo).toHaveBeenCalled())

    expect(
      screen.queryByRole('checkbox', {
        name: 'Show Build server in dashboard',
      })
    ).not.toBeInTheDocument()
  })

  it('adds a remote without changing the client backend', async () => {
    const reloadApp = vi.fn()
    render(<RemoteConnectionsDialog />)

    fireEvent.click(screen.getByRole('button', { name: 'Connections' }))
    fireEvent.click(screen.getByRole('button', { name: 'Add remote' }))
    fireEvent.change(screen.getByLabelText('Name'), {
      target: { value: 'Build server' },
    })
    fireEvent.change(screen.getByLabelText('Web Access URL'), {
      target: { value: 'https://jean.example.com/?token=secret' },
    })
    fireEvent.click(screen.getByRole('button', { name: 'Save & Connect' }))

    await waitFor(() => {
      expect(fetchRemoteServerInfo).toHaveBeenCalledWith(
        'https://jean.example.com',
        'secret'
      )
      expect(addRemoteConnection).toHaveBeenCalledWith({
        name: 'Build server',
        url: 'https://jean.example.com/?token=secret',
        token: '',
        sshUser: undefined,
        sshHost: undefined,
        sshPort: 22,
      })
      expect(selectConnection).not.toHaveBeenCalled()
      expect(reloadApp).not.toHaveBeenCalled()
    })
  })

  it('shows local version and still connects when remote mismatches', async () => {
    fetchRemoteServerInfo.mockResolvedValueOnce({
      ok: true,
      appVersion: '0.2.0',
      webBuildId: '0.2.0-test',
    })
    warnRemoteVersionMismatch.mockReturnValueOnce(true)

    const reloadApp = vi.fn()
    render(<RemoteConnectionsDialog />)

    fireEvent.click(screen.getByRole('button', { name: 'Connections' }))
    expect(screen.getByText('v0.1.69')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'Add remote' }))
    fireEvent.change(screen.getByLabelText('Web Access URL'), {
      target: { value: 'https://jean.example.com/?token=secret' },
    })
    fireEvent.click(screen.getByRole('button', { name: 'Save & Connect' }))

    await waitFor(() => {
      expect(warnRemoteVersionMismatch).toHaveBeenCalledWith('0.2.0')
      expect(addRemoteConnection).toHaveBeenCalled()
      expect(selectConnection).not.toHaveBeenCalled()
      expect(reloadApp).not.toHaveBeenCalled()
    })
  })

  it('saves optional SSH fields when adding a remote URL', async () => {
    render(<RemoteConnectionsDialog />)

    fireEvent.click(screen.getByRole('button', { name: 'Connections' }))
    fireEvent.click(screen.getByRole('button', { name: 'Add remote' }))
    fireEvent.change(screen.getByLabelText('Name'), {
      target: { value: 'Build server' },
    })
    fireEvent.change(screen.getByLabelText('Web Access URL'), {
      target: { value: 'https://jean.example.com/?token=secret' },
    })
    fireEvent.change(screen.getByLabelText('SSH user'), {
      target: { value: 'ubuntu' },
    })
    fireEvent.change(screen.getByLabelText('SSH host'), {
      target: { value: '192.168.1.50' },
    })
    fireEvent.change(screen.getByLabelText('SSH port'), {
      target: { value: '2222' },
    })
    fireEvent.click(screen.getByRole('button', { name: 'Save & Connect' }))

    await waitFor(() => {
      expect(addRemoteConnection).toHaveBeenCalledWith({
        name: 'Build server',
        url: 'https://jean.example.com/?token=secret',
        token: '',
        sshUser: 'ubuntu',
        sshHost: '192.168.1.50',
        sshPort: 2222,
      })
    })
  })

  it('installs jean-server via SSH user and host in the native app', async () => {
    isNativeApp.mockReturnValue(true)
    invoke.mockImplementation(async (command: string) => {
      if (command === 'list_ssh_tunnel_status') return []
      if (command === 'preview_ssh_host_key') {
        return {
          host: '192.168.1.50',
          canonicalHost: '192.168.1.50',
          port: 22,
          keyType: 'ssh-ed25519',
          publicKey: 'AAAAC3NzaC1lZDI1NTE5AAAAIFake',
          fingerprint: 'SHA256:abc',
        }
      }
      if (command === 'trust_ssh_host_key') return null
      if (command === 'install_remote_jean_server') {
        return {
          name: 'build-box',
          url: 'http://192.168.1.50:3456',
          token: '',
          alreadyInstalled: false,
          installMode: 'system',
          ready: true,
          log: 'ok',
          transport: 'ssh',
          localUrl: 'http://127.0.0.1:4567',
          hostKeyFingerprint: 'SHA256:abc',
          tokenStored: true,
          profileId: 'profile-1',
          pendingTunnel: false,
        }
      }
      return null
    })
    const reloadApp = vi.fn()

    render(<RemoteConnectionsDialog />)

    fireEvent.click(screen.getByRole('button', { name: 'Connections' }))
    fireEvent.click(screen.getByRole('button', { name: 'Add remote' }))

    expect(
      screen.getByRole('tab', { name: /Install via SSH/i })
    ).toBeInTheDocument()
    expect(
      screen.getByRole('tab', { name: /Existing URL/i })
    ).toBeInTheDocument()

    fireEvent.change(screen.getByLabelText('Name'), {
      target: { value: 'build-box' },
    })
    fireEvent.change(screen.getByLabelText('SSH user'), {
      target: { value: 'ubuntu' },
    })
    fireEvent.change(screen.getByLabelText('Host / IP'), {
      target: { value: '192.168.1.50' },
    })
    fireEvent.click(screen.getByRole('button', { name: /Install & Connect/i }))
    expect(await screen.findByText(/SHA256:abc/)).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: /Trust and install/i }))

    await waitFor(() => {
      expect(invoke).toHaveBeenCalledWith('install_remote_jean_server', {
        name: 'build-box',
        user: 'ubuntu',
        host: '192.168.1.50',
        sshPort: 22,
        jeanPort: 3456,
        userInstall: null,
        viaTunnel: true,
        hostKeyFingerprint: 'SHA256:abc',
        identityFile: null,
        profileId: expect.any(String),
      })
    })

    await waitFor(() => {
      expect(addSshRemoteConnection).toHaveBeenCalledWith(
        expect.objectContaining({
          id: 'profile-1',
          name: 'build-box',
          user: 'ubuntu',
          host: '192.168.1.50',
          sshPort: 22,
          remotePort: 3456,
          hostKeyFingerprint: 'SHA256:abc',
          localPort: 4567,
        })
      )
      expect(addRemoteConnection).not.toHaveBeenCalled()
      expect(selectConnection).not.toHaveBeenCalled()
      expect(reloadApp).not.toHaveBeenCalled()
    })
  })

  it('can switch from install mode to existing URL mode', () => {
    isNativeApp.mockReturnValue(true)
    render(<RemoteConnectionsDialog />)

    fireEvent.click(screen.getByRole('button', { name: 'Connections' }))
    fireEvent.click(screen.getByRole('button', { name: 'Add remote' }))
    fireEvent.click(screen.getByRole('tab', { name: /Existing URL/i }))

    expect(screen.getByLabelText('Web Access URL')).toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: 'Save & Connect' })
    ).toBeInTheDocument()
  })

  it('saves and selects a server on the remote-only shell', async () => {
    isRemoteOnlyShell.mockReturnValue(true)
    render(<RemoteConnectionsDialog open showTrigger={false} />)

    expect(screen.queryByText('This computer')).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Add remote' }))
    fireEvent.change(screen.getByLabelText('Name'), {
      target: { value: 'One' },
    })
    fireEvent.change(screen.getByLabelText('Web Access URL'), {
      target: { value: 'http://127.0.0.1:18761' },
    })
    fireEvent.change(screen.getByLabelText('Access token'), {
      target: { value: 'token-one' },
    })
    fireEvent.click(screen.getByRole('button', { name: 'Save & Connect' }))

    await waitFor(() => {
      expect(addRemoteConnection).toHaveBeenCalled()
      expect(markConnectionSwitch).toHaveBeenCalled()
      expect(selectConnection).toHaveBeenCalledWith('remote-1')
    })
  })

  it('switches the active server from the saved list', () => {
    isRemoteOnlyShell.mockReturnValue(true)
    remoteConnections.push(
      {
        id: 'a',
        name: 'One',
        url: 'http://127.0.0.1:1',
        token: 't1',
        enabled: true,
      },
      {
        id: 'b',
        name: 'Two',
        url: 'http://127.0.0.1:2',
        token: 't2',
        enabled: true,
      }
    )
    render(<RemoteConnectionsDialog open showTrigger={false} />)

    const connectButtons = screen.getAllByRole('button', { name: 'Connect' })
    const second = connectButtons[1]
    if (!second) throw new Error('expected a Connect button for the second server')
    fireEvent.click(second)

    expect(markConnectionSwitch).toHaveBeenCalled()
    expect(selectConnection).toHaveBeenCalledWith('b')
  })
})
