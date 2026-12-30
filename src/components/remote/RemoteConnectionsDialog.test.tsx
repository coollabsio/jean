import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  fireEvent,
  render as renderPlain,
  screen,
  waitFor,
} from '@testing-library/react'
import type { ReactElement } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { RemoteConnectionsDialog } from './RemoteConnectionsDialog'

const {
  addRemoteConnection,
  addSshRemoteConnection,
  updateSshRemoteConnection,
  selectConnection,
  fetchRemoteServerInfo,
  getLocalJeanVersion,
  warnRemoteVersionMismatch,
  invoke,
  isNativeApp,
  listenLocal,
  setRemoteConnectionEnabled,
  setLocalDashboardEnabled,
  remoteConnections,
} = vi.hoisted(() => ({
  addRemoteConnection: vi.fn(() => ({ id: 'remote-1' })),
  addSshRemoteConnection: vi.fn(() => ({ id: 'remote-1' })),
  updateSshRemoteConnection: vi.fn(),
  selectConnection: vi.fn(),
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
    transport?: string
    sshTunnel?: Record<string, unknown>
  }[],
}))

vi.mock('@/lib/remote-connections', () => ({
  LOCAL_CONNECTION_ID: 'local',
  addRemoteConnection,
  addSshRemoteConnection,
  getRemoteConnections: () => remoteConnections,
  isSshConnection: (item: { transport?: string }) => item.transport === 'ssh',
  updateSshRemoteConnection,
  getActiveConnectionId: () => 'local',
  removeRemoteConnection: vi.fn(),
  markConnectionSwitch: vi.fn(),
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
  setRemoteConnectionEnabled,
  setLocalDashboardEnabled,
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
}))

vi.mock('@/lib/transport', () => ({
  invoke,
  listenLocal,
}))

const render = (ui: ReactElement) =>
  renderPlain(
    <QueryClientProvider client={new QueryClient()}>{ui}</QueryClientProvider>
  )

const HOST_KEY = {
  host: '192.168.1.50',
  canonicalHost: '192.168.1.50',
  port: 22,
  keyType: 'ssh-ed25519',
  publicKey: 'AAAAC3NzaC1lZDI1NTE5AAAAIFake',
  fingerprint: 'SHA256:abc',
}

function mockCommands(results: Record<string, unknown>) {
  invoke.mockImplementation(async (command: string) => {
    if (command === 'list_ssh_tunnel_status') return []
    if (command === 'list_ssh_config_hosts') return []
    if (command === 'preview_ssh_host_key') return HOST_KEY
    const result = results[command] ?? null
    if (result instanceof Error) throw result
    return result
  })
}

function openAddRemote() {
  render(<RemoteConnectionsDialog />)
  fireEvent.click(screen.getByRole('button', { name: 'Connections' }))
  fireEvent.click(screen.getByRole('button', { name: 'Add remote' }))
}

const typeAddress = (value: string) =>
  fireEvent.change(screen.getByRole('combobox', { name: 'Server address' }), {
    target: { value },
  })

const openAdvanced = () =>
  fireEvent.click(screen.getByRole('button', { name: /Advanced/ }))

const setField = (label: string, value: string) =>
  fireEvent.change(screen.getByLabelText(label), { target: { value } })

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
    remoteConnections.length = 0
    mockCommands({})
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

  it('adds a web address and takes the token out of the pasted URL', async () => {
    openAddRemote()
    typeAddress('https://jean.example.com/?token=secret')
    expect(screen.getByLabelText('Access token')).toHaveValue('secret')
    openAdvanced()
    setField('Name', 'Build server')
    setField('SSH user', 'ubuntu')
    setField('SSH host', '192.168.1.50')
    setField('Port', '2222')
    fireEvent.click(screen.getByRole('option', { name: /jean.example.com/ }))

    await waitFor(() =>
      expect(addRemoteConnection).toHaveBeenCalledWith({
        name: 'Build server',
        url: 'https://jean.example.com',
        token: 'secret',
        sshUser: 'ubuntu',
        sshHost: '192.168.1.50',
        sshPort: 2222,
      })
    )
    expect(fetchRemoteServerInfo).toHaveBeenCalledWith(
      'https://jean.example.com',
      'secret'
    )
    expect(selectConnection).not.toHaveBeenCalled()
    expect(
      await screen.findByRole('button', { name: 'Add remote' })
    ).toBeInTheDocument()
  })

  it('still adds a server with another version, and warns', async () => {
    fetchRemoteServerInfo.mockResolvedValue({
      ok: true,
      appVersion: '0.2.0',
      webBuildId: '0.2.0-test',
    })
    openAddRemote()
    typeAddress('https://jean.example.com')
    fireEvent.submit(screen.getByRole('combobox', { name: 'Server address' }))

    await waitFor(() => expect(addRemoteConnection).toHaveBeenCalled())
    expect(warnRemoteVersionMismatch).toHaveBeenCalledWith('0.2.0')
  })

  it('does not save a web address with a wrong token', async () => {
    fetchRemoteServerInfo.mockRejectedValue(new Error('Invalid access token'))
    openAddRemote()
    typeAddress('https://jean.example.com')
    fireEvent.click(screen.getByRole('option', { name: /jean.example.com/ }))

    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Invalid access token'
    )
    expect(addRemoteConnection).not.toHaveBeenCalled()
  })

  it('does not offer SSH in Web Access', () => {
    openAddRemote()
    typeAddress('ubuntu@192.168.1.50')
    expect(screen.queryByRole('option')).not.toBeInTheDocument()
    expect(invoke).not.toHaveBeenCalledWith('list_ssh_config_hosts')
  })

  it('installs Jean over SSH after the host key is trusted', async () => {
    isNativeApp.mockReturnValue(true)
    mockCommands({
      install_remote_jean_server: {
        name: 'build-box',
        ready: true,
        log: 'ok',
        localUrl: 'http://127.0.0.1:4567',
        hostKeyFingerprint: 'SHA256:abc',
        profileId: 'profile-1',
      },
    })
    openAddRemote()
    typeAddress('ubuntu@192.168.1.50')
    openAdvanced()
    setField('Name', 'build-box')
    fireEvent.click(screen.getByRole('option', { name: /192.168.1.50/ }))

    expect(await screen.findByText(/SHA256:abc/)).toBeInTheDocument()
    expect(invoke).not.toHaveBeenCalledWith(
      'trust_ssh_host_key',
      expect.anything()
    )
    fireEvent.click(screen.getByRole('button', { name: 'Trust and connect' }))

    await waitFor(() =>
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
    )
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

  it('only opens a tunnel when an access token is set', async () => {
    isNativeApp.mockReturnValue(true)
    openAddRemote()
    typeAddress('ubuntu@192.168.1.50:2222')
    openAdvanced()
    setField('Access token', 'secret')
    fireEvent.click(screen.getByRole('option', { name: /192.168.1.50/ }))
    fireEvent.click(
      await screen.findByRole('button', { name: 'Trust and connect' })
    )

    await waitFor(() =>
      expect(invoke).toHaveBeenCalledWith(
        'start_ssh_tunnel',
        expect.objectContaining({ host: '192.168.1.50', sshPort: 2222 })
      )
    )
    expect(invoke).toHaveBeenCalledWith('store_ssh_profile_secret', {
      profileId: expect.any(String),
      token: 'secret',
    })
    expect(invoke).not.toHaveBeenCalledWith(
      'install_remote_jean_server',
      expect.anything()
    )
  })

  it('does not use the token of a web address for an SSH machine', async () => {
    isNativeApp.mockReturnValue(true)
    openAddRemote()
    typeAddress('https://jean.example.com/?token=secret')
    typeAddress('ubuntu@192.168.1.50')
    fireEvent.click(screen.getByRole('option', { name: /192.168.1.50/ }))
    fireEvent.click(
      await screen.findByRole('button', { name: 'Trust and connect' })
    )

    await waitFor(() =>
      expect(invoke).toHaveBeenCalledWith(
        'install_remote_jean_server',
        expect.anything()
      )
    )
    expect(invoke).not.toHaveBeenCalledWith(
      'store_ssh_profile_secret',
      expect.anything()
    )
  })

  it('picks a host from the SSH config with the keyboard', async () => {
    isNativeApp.mockReturnValue(true)
    const hosts = [
      { alias: 'devserver', hostName: '10.0.0.1', user: 'root', port: null },
      { alias: 'homelab', hostName: '10.0.0.2', user: 'me', port: 2222 },
      { alias: 'nouser', hostName: null, user: null, port: null },
    ]
    mockCommands({})
    const fallback = invoke.getMockImplementation()
    invoke.mockImplementation(async (command: string) =>
      command === 'list_ssh_config_hosts' ? hosts : fallback?.(command)
    )
    openAddRemote()
    expect(await screen.findAllByRole('option')).toHaveLength(3)

    // No user in the SSH config: ask for one, do not connect.
    fireEvent.click(screen.getByRole('option', { name: /nouser/ }))
    const input = screen.getByRole('combobox', { name: 'Server address' })
    expect(input).toHaveValue('root@nouser')

    typeAddress('')
    fireEvent.keyDown(input, { key: 'ArrowDown' })
    fireEvent.submit(input)
    await waitFor(() =>
      expect(invoke).toHaveBeenCalledWith('preview_ssh_host_key', {
        user: 'me',
        host: 'homelab',
        sshPort: 2222,
      })
    )
  })

  it('shows a failed install and goes back to the typed address', async () => {
    isNativeApp.mockReturnValue(true)
    mockCommands({ install_remote_jean_server: new Error('No space left') })
    openAddRemote()
    typeAddress('ubuntu@192.168.1.50')
    fireEvent.click(screen.getByRole('option', { name: /192.168.1.50/ }))
    fireEvent.click(
      await screen.findByRole('button', { name: 'Trust and connect' })
    )

    expect(await screen.findByRole('alert')).toHaveTextContent('No space left')
    expect(addSshRemoteConnection).not.toHaveBeenCalled()
    fireEvent.click(screen.getByRole('button', { name: 'Back' }))
    expect(
      screen.getByRole('combobox', { name: 'Server address' })
    ).toHaveValue('ubuntu@192.168.1.50')
  })

  it('renames an SSH connection without a new trust step', () => {
    isNativeApp.mockReturnValue(true)
    remoteConnections.push({
      id: 'ssh-1',
      name: 'Old name',
      url: 'http://127.0.0.1',
      token: '',
      enabled: true,
      transport: 'ssh',
      sshTunnel: {
        user: 'me',
        host: 'box',
        port: 2222,
        localPort: 4567,
        hostKeyFingerprint: 'SHA256:abc',
      },
    })
    render(<RemoteConnectionsDialog />)
    fireEvent.click(screen.getByRole('button', { name: 'Connections' }))
    fireEvent.click(screen.getByRole('button', { name: 'Edit Old name' }))
    setField('Name', 'New name')
    fireEvent.click(screen.getByRole('button', { name: 'Save' }))

    expect(updateSshRemoteConnection).toHaveBeenCalledWith(
      'ssh-1',
      expect.objectContaining({
        name: 'New name',
        sshPort: 2222,
        localPort: 4567,
        hostKeyFingerprint: 'SHA256:abc',
      })
    )
    expect(invoke).not.toHaveBeenCalledWith(
      'preview_ssh_host_key',
      expect.anything()
    )
  })
})
