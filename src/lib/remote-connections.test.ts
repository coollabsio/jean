import { beforeEach, describe, expect, it, vi } from 'vitest'
import {
  addRemoteConnection,
  adoptMachineName,
  addSshRemoteConnection,
  SSH_TUNNEL_PLACEHOLDER_URL,
  clearConnectionSwitch,
  getActiveConnectionId,
  getActiveRemoteConnection,
  getEnabledServerConnections,
  getRemoteConnections,
  isConnectionSwitchPending,
  markConnectionSwitch,
  parseRemoteConnectionInput,
  removeRemoteConnection,
  selectConnection,
  setRemoteConnectionEnabled,
  setLocalDashboardEnabled,
  selectLocalConnectionForNativeClient,
  getLocalDashboardEnabled,
  subscribeRemoteConnections,
  updateRemoteConnection,
} from './remote-connections'
import {
  clearServerResourcePaths,
  registerServerResourcePath,
  resolveServerCommand,
} from './server-command-routing'

describe('remote connections', () => {
  beforeEach(() => {
    for (const connection of getRemoteConnections()) {
      removeRemoteConnection(connection.id)
    }
    localStorage.clear()
    sessionStorage.clear()
    setLocalDashboardEnabled(true)
  })

  it('replaces an address name with the machine name, never a typed name', () => {
    const byIp = addRemoteConnection({
      name: '',
      url: 'http://100.64.0.2:3456',
      token: 't',
    })
    const typed = addRemoteConnection({
      name: 'Build box',
      url: 'http://100.64.0.3:3456',
      token: 't',
    })
    expect(byIp.name).toBe('100.64.0.2')

    adoptMachineName(byIp.id, ' devbox ')
    adoptMachineName(typed.id, 'devbox2')

    const names = getRemoteConnections().map(connection => connection.name)
    expect(names).toEqual(['devbox', 'Build box'])
  })

  it('extracts a token from a complete Web Access URL', () => {
    expect(
      parseRemoteConnectionInput('https://jean.example.com/?token=secret', '')
    ).toEqual({ url: 'https://jean.example.com', token: 'secret' })
  })

  it('accepts a separate token and normalizes the URL', () => {
    expect(
      parseRemoteConnectionInput('http://server.local:3456///', ' token ')
    ).toEqual({ url: 'http://server.local:3456', token: 'token' })
  })

  it('rejects unsupported URL schemes', () => {
    expect(() => parseRemoteConnectionInput('ftp://server', 'token')).toThrow(
      'HTTP or HTTPS'
    )
  })

  it('persists CRUD operations and the active selection', () => {
    const remote = addRemoteConnection({
      name: 'Build server',
      url: 'https://jean.example.com?token=first',
      token: '',
    })

    expect(getRemoteConnections()).toEqual([remote])

    selectConnection(remote.id)
    expect(getActiveConnectionId()).toBe(remote.id)
    expect(getActiveRemoteConnection()).toEqual(remote)

    const updated = updateRemoteConnection(remote.id, {
      name: 'Production',
      url: remote.url,
      token: 'second',
    })
    expect(getRemoteConnections()).toEqual([updated])

    removeRemoteConnection(remote.id)
    expect(getRemoteConnections()).toEqual([])
    expect(getActiveConnectionId()).toBe('local')
  })

  it('enables new connections by default and can exclude them', () => {
    const remote = addRemoteConnection({
      name: 'Build server',
      url: 'https://jean.example.com',
      token: 'token',
    })

    expect(remote.enabled).toBe(true)
    expect(getEnabledServerConnections()).toEqual([remote])

    selectConnection(remote.id)
    setRemoteConnectionEnabled(remote.id, false)

    expect(getEnabledServerConnections()).toEqual([])
    expect(getActiveConnectionId()).toBe('local')
  })

  it('stops a disabled or removed server from sharing repository paths', () => {
    clearServerResourcePaths()
    const remote = addRemoteConnection({
      name: 'Build server',
      url: 'https://jean.example.com',
      token: 'token',
    })
    registerServerResourcePath('local', '/srv/project')
    registerServerResourcePath(remote.id, '/srv/project')
    registerServerResourcePath(remote.id, '/srv/remote-only')
    expect(() => resolveServerCommand({ repoPath: '/srv/project' })).toThrow(
      'ambiguous'
    )

    setRemoteConnectionEnabled(remote.id, false)
    expect(resolveServerCommand({ repoPath: '/srv/project' })?.serverId).toBe(
      'local'
    )
    expect(resolveServerCommand({ repoPath: '/srv/remote-only' })).toBeNull()

    setRemoteConnectionEnabled(remote.id, true)
    registerServerResourcePath(remote.id, '/srv/project')
    removeRemoteConnection(remote.id)
    expect(resolveServerCommand({ repoPath: '/srv/project' })?.serverId).toBe(
      'local'
    )
  })

  it('can exclude local from the dashboard without changing selection', () => {
    selectConnection('local')

    setLocalDashboardEnabled(false)

    expect(getLocalDashboardEnabled()).toBe(false)
    expect(getActiveConnectionId()).toBe('local')
  })

  it('migrates the native client backend to Local but leaves Web Access unchanged', () => {
    const remote = addRemoteConnection({
      name: 'Build server',
      url: 'https://jean.example.com',
      token: 'token',
    })
    selectConnection(remote.id)

    selectLocalConnectionForNativeClient(false)
    expect(getActiveConnectionId()).toBe(remote.id)

    selectLocalConnectionForNativeClient(true)
    expect(getActiveConnectionId()).toBe('local')
  })

  it('keeps enabled state when editing a connection', () => {
    const remote = addRemoteConnection({
      name: 'Build server',
      url: 'https://jean.example.com',
      token: 'token',
    })
    setRemoteConnectionEnabled(remote.id, false)

    const updated = updateRemoteConnection(remote.id, {
      name: 'Renamed server',
      url: remote.url,
      token: remote.token,
    })

    expect(updated.enabled).toBe(false)
  })

  it('notifies an imperative connection subscriber', () => {
    const subscriber = vi.fn()
    const unsubscribe = subscribeRemoteConnections(subscriber)

    const remote = addRemoteConnection({
      name: 'Build server',
      url: 'https://jean.example.com',
      token: 'token',
    })

    expect(subscriber).toHaveBeenCalledOnce()
    unsubscribe()
    removeRemoteConnection(remote.id)
    expect(subscriber).toHaveBeenCalledOnce()
  })

  it('marks an intentional switch so unload cleanup can be skipped', () => {
    markConnectionSwitch()
    expect(isConnectionSwitchPending()).toBe(true)

    clearConnectionSwitch()
    expect(isConnectionSwitchPending()).toBe(false)
  })

  it('persists optional SSH fields for remote editor open', () => {
    const remote = addRemoteConnection({
      name: 'Build server',
      url: 'https://jean.example.com?token=first',
      token: '',
      sshUser: 'ubuntu',
      sshHost: '192.168.1.50',
      sshPort: 2222,
    })

    expect(remote).toMatchObject({
      sshUser: 'ubuntu',
      sshHost: '192.168.1.50',
      sshPort: 2222,
    })
    expect(getRemoteConnections()[0]).toMatchObject({
      sshUser: 'ubuntu',
      sshHost: '192.168.1.50',
      sshPort: 2222,
    })

    const updated = updateRemoteConnection(remote.id, {
      name: remote.name,
      url: remote.url,
      token: 'second',
      sshUser: 'deploy',
      sshHost: '192.168.1.50',
      sshPort: 22,
    })
    expect(updated.sshUser).toBe('deploy')
    // Default SSH port is not stored.
    expect(updated.sshPort).toBeUndefined()
  })

  it('keeps SSH tunnel tokens out of localStorage', () => {
    const remote = addSshRemoteConnection({
      id: 'ssh-profile-1',
      name: 'Loopback',
      token: 'secret-token',
      user: 'ubuntu',
      host: '10.0.0.8',
      sshPort: 22,
      remotePort: 3456,
      hostKeyFingerprint: 'SHA256:abc',
    })

    expect(remote.transport).toBe('ssh')
    expect(remote.token).toBe('secret-token')
    expect(remote.url).toBe(SSH_TUNNEL_PLACEHOLDER_URL)
    expect(remote.sshUser).toBe('ubuntu')
    expect(remote.sshHost).toBe('10.0.0.8')

    const calls = vi.mocked(localStorage.setItem).mock.calls
    const write = [...calls]
      .reverse()
      .find(([key]) => key === 'jean-remote-connections')
    const stored = JSON.parse(String(write?.[1])) as {
      token: string
      url: string
      transport: string
    }[]
    expect(stored[0]?.token).toBe('')
    expect(stored[0]?.url).toBe(SSH_TUNNEL_PLACEHOLDER_URL)
    expect(stored[0]?.transport).toBe('ssh')
    expect(JSON.stringify(stored)).not.toContain('secret-token')
  })

  it('keeps the local dashboard off in the phone app, which has no local machine', async () => {
    const ua = vi
      .spyOn(navigator, 'userAgent', 'get')
      .mockReturnValue('Mozilla/5.0 (iPhone) JeanMobile/0.1.0')
    try {
      localStorage.setItem('jean-local-dashboard-enabled', 'true')
      vi.resetModules()
      const phone = await import('./remote-connections')
      expect(phone.getLocalDashboardEnabled()).toBe(false)
      phone.setLocalDashboardEnabled(true)
      expect(phone.getLocalDashboardEnabled()).toBe(false)
    } finally {
      ua.mockRestore()
    }
  })
})
