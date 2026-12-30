import { act, fireEvent, render, screen, waitFor } from '@/test/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { RemoteSetupStep } from './RemoteSetupStep'

const {
  addRemoteConnection,
  addSshRemoteConnection,
  selectConnection,
  fetchRemoteServerInfo,
  warnRemoteVersionMismatch,
  invoke,
  isNativeApp,
  listenLocal,
  markConnectionSwitch,
} = vi.hoisted(() => ({
  addRemoteConnection: vi.fn(() => ({ id: 'remote-1' })),
  addSshRemoteConnection: vi.fn(() => ({ id: 'remote-1' })),
  selectConnection: vi.fn(),
  fetchRemoteServerInfo: vi.fn(async () => ({
    ok: true,
    appVersion: '0.1.69',
    webBuildId: '0.1.69-test',
  })),
  warnRemoteVersionMismatch: vi.fn(() => false),
  invoke: vi.fn(),
  isNativeApp: vi.fn(() => true),
  listenLocal: vi.fn(
    async (
      _event: string,
      _handler: (event: { payload: { step: string; message: string } }) => void
    ) =>
      () => {
        // no-op unsubscribe
      }
  ),
  markConnectionSwitch: vi.fn(),
}))

vi.mock('@/lib/remote-connections', () => ({
  LOCAL_CONNECTION_ID: 'local',
  addRemoteConnection,
  addSshRemoteConnection,
  getRemoteConnections: () => [],
  updateSshRemoteConnection: vi.fn(),
  markConnectionSwitch,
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
}))

vi.mock('@/lib/remote-version', () => ({
  fetchRemoteServerInfo,
  warnRemoteVersionMismatch,
}))

vi.mock('@/lib/environment', () => ({
  isNativeApp: () => isNativeApp(),
}))

vi.mock('@/lib/transport', () => ({
  invoke,
  listenLocal,
}))

const HOST_KEY = {
  host: '192.168.1.50',
  canonicalHost: '192.168.1.50',
  port: 22,
  keyType: 'ssh-ed25519',
  publicKey: 'AAAAC3NzaC1lZDI1NTE5AAAAIFake',
  fingerprint: 'SHA256:abc',
}

const INSTALL_RESULT = {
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

/** Type the address, connect, and trust the host key. */
async function connectOverSsh() {
  typeAddress('ubuntu@192.168.1.50')
  fireEvent.click(screen.getByRole('option', { name: /192.168.1.50/ }))
  expect(await screen.findByText(/SHA256:abc/)).toBeInTheDocument()
  fireEvent.click(screen.getByRole('button', { name: 'Trust and connect' }))
}

/** Route mocked invoke calls by command name. */
function mockCommands(handlers: Record<string, (args?: unknown) => unknown>) {
  invoke.mockImplementation(async (command: string, args?: unknown) => {
    const handler = handlers[command]
    if (!handler) throw new Error(`Unexpected command: ${command}`)
    return handler(args)
  })
}

const typeAddress = (value: string) =>
  fireEvent.change(screen.getByRole('combobox', { name: 'Server address' }), {
    target: { value },
  })

function stepState(step: string) {
  return document
    .querySelector(`[data-step="${step}"]`)
    ?.getAttribute('data-state')
}

describe('RemoteSetupStep', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    isNativeApp.mockReturnValue(true)
    fetchRemoteServerInfo.mockResolvedValue({
      ok: true,
      appVersion: '0.1.69',
      webBuildId: '0.1.69-test',
    })
  })

  it('installs jean-server via SSH and connects', async () => {
    mockCommands({
      list_ssh_config_hosts: () => [],
      preview_ssh_host_key: () => HOST_KEY,
      trust_ssh_host_key: () => null,
      install_remote_jean_server: () => INSTALL_RESULT,
    })
    const onComplete = vi.fn()
    render(<RemoteSetupStep onComplete={onComplete} />)

    await connectOverSsh()

    await waitFor(() => {
      expect(invoke).toHaveBeenCalledWith('install_remote_jean_server', {
        name: null,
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
      expect(addSshRemoteConnection).toHaveBeenCalled()
      expect(addRemoteConnection).not.toHaveBeenCalled()
      expect(selectConnection).not.toHaveBeenCalled()
      expect(onComplete).toHaveBeenCalledExactlyOnceWith('remote-1')
    })
  })

  it('connects to a web address', async () => {
    mockCommands({ list_ssh_config_hosts: () => [] })
    const onComplete = vi.fn()
    render(<RemoteSetupStep onComplete={onComplete} />)

    typeAddress('https://jean.example.com/?token=secret')
    fireEvent.click(screen.getByRole('option', { name: /jean.example.com/ }))

    await waitFor(() =>
      expect(onComplete).toHaveBeenCalledExactlyOnceWith('remote-1')
    )
    expect(addRemoteConnection).toHaveBeenCalledWith(
      expect.objectContaining({
        url: 'https://jean.example.com',
        token: 'secret',
      })
    )
    expect(selectConnection).not.toHaveBeenCalled()
  })

  it('does not offer SSH outside the native app', () => {
    isNativeApp.mockReturnValue(false)
    render(<RemoteSetupStep onComplete={vi.fn()} />)
    typeAddress('ubuntu@192.168.1.50')
    expect(screen.queryByRole('option')).not.toBeInTheDocument()
    expect(invoke).not.toHaveBeenCalled()
  })

  it('shows the tunnel step and skips the install for an existing server', async () => {
    let emit:
      | ((event: { payload: { step: string; message: string } }) => void)
      | undefined
    listenLocal.mockImplementation(async (_event, handler) => {
      emit = handler
      return () => {
        // no-op unsubscribe
      }
    })
    let finishInstall: (value: typeof INSTALL_RESULT) => void = () => {
      // replaced below
    }
    mockCommands({
      list_ssh_config_hosts: () => [],
      preview_ssh_host_key: () => HOST_KEY,
      trust_ssh_host_key: () => null,
      install_remote_jean_server: () =>
        new Promise(resolve => {
          finishInstall = resolve
        }),
    })
    const onComplete = vi.fn()
    render(<RemoteSetupStep onComplete={onComplete} />)

    await connectOverSsh()

    await waitFor(() => expect(emit).toBeDefined())
    expect(stepState('ssh')).toBe('active')
    expect(stepState('probe')).toBe('pending')

    act(() => {
      emit?.({ payload: { step: 'probe', message: 'Checking…' } })
    })
    expect(stepState('ssh')).toBe('done')
    expect(stepState('probe')).toBe('active')

    // Existing server: install is skipped.
    act(() => {
      emit?.({
        payload: { step: 'tunnel', message: 'Opening the SSH tunnel…' },
      })
    })
    expect(stepState('install')).toBe('skipped')
    expect(stepState('tunnel')).toBe('active')

    await act(async () => {
      finishInstall(INSTALL_RESULT)
    })
    await waitFor(() =>
      expect(onComplete).toHaveBeenCalledExactlyOnceWith('remote-1')
    )
  })

  it('marks the active phase failed and retries the install', async () => {
    let emit:
      | ((event: { payload: { step: string; message: string } }) => void)
      | undefined
    listenLocal.mockImplementation(async (_event, handler) => {
      emit = handler
      return () => {
        // no-op unsubscribe
      }
    })
    let failInstall: (reason: unknown) => void = () => {
      // replaced below
    }
    const install = vi
      .fn()
      .mockImplementationOnce(
        () =>
          new Promise((_resolve, reject) => {
            failInstall = reject
          })
      )
      .mockResolvedValueOnce(INSTALL_RESULT)
    mockCommands({
      list_ssh_config_hosts: () => [],
      preview_ssh_host_key: () => HOST_KEY,
      trust_ssh_host_key: () => null,
      install_remote_jean_server: install,
    })
    const onComplete = vi.fn()
    render(<RemoteSetupStep onComplete={onComplete} />)

    await connectOverSsh()
    await waitFor(() => expect(emit).toBeDefined())
    act(() => {
      emit?.({ payload: { step: 'install', message: 'Installing…' } })
    })

    await act(async () => {
      failInstall('system install failed (exit 1): curl missing\n\nfull log')
    })

    expect(stepState('install')).toBe('failed')
    expect(stepState('probe')).toBe('skipped')
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'system install failed (exit 1): curl missing'
    )

    fireEvent.click(screen.getByRole('button', { name: /Retry/i }))
    await waitFor(() =>
      expect(onComplete).toHaveBeenCalledExactlyOnceWith('remote-1')
    )
    expect(install).toHaveBeenCalledTimes(2)
  })
})
