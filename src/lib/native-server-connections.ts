import { isNativeApp, isRemoteOnlyShell } from './environment'

export async function startNativeServerConnections(): Promise<() => void> {
  if (isRemoteOnlyShell()) return startRemoteOnlyServerConnection()
  if (!isNativeApp()) return () => undefined

  const [connections, managerModule, tunnels] = await Promise.all([
    import('./remote-connections'),
    import('./server-connections'),
    import('./ssh-tunnel'),
  ])
  const { serverConnectionManager } = managerModule

  const sync = () => {
    serverConnectionManager.sync(tunnels.getTransportConnections(), undefined)
  }

  try {
    await tunnels.hydrateSshSecrets()
    await tunnels.startSshTunnelEvents()
    await tunnels.refreshSshTunnelStatus()
  } catch {
    // SSH tunnel commands exist only in the desktop shell.
  }

  sync()
  const unsubscribeConnections = connections.subscribeRemoteConnections(() => {
    void tunnels.reconcileSshTunnels()
    sync()
  })
  const unsubscribeTunnels = tunnels.subscribeSshTunnels(sync)
  void tunnels.reconcileSshTunnels()
  return () => {
    unsubscribeConnections()
    unsubscribeTunnels()
    // React remounts must not kill ssh. The Rust supervisor owns the process.
    tunnels.stopSshTunnelEvents()
    serverConnectionManager.dispose()
  }
}

/** One live socket, the active remote. Other saved servers stay disconnected. */
async function startRemoteOnlyServerConnection(): Promise<() => void> {
  const [connections, managerModule, transport] = await Promise.all([
    import('./remote-connections'),
    import('./server-connections'),
    import('./transport'),
  ])
  const { serverConnectionManager } = managerModule
  let signature = ''

  const sync = () => {
    const active = connections.getActiveRemoteConnection()
    const next = active ? `${active.id}\n${active.url}\n${active.token}` : ''
    const changed = next !== signature
    signature = next
    // Close the previous socket before the manager probes capabilities, so the
    // probe cannot complete against the server we are leaving.
    if (changed) transport.retargetLegacyTransport()
    if (active) {
      serverConnectionManager.sync([active], {
        serverId: active.id,
        adapter: transport.getLegacyWsTransport(),
      })
    } else {
      serverConnectionManager.sync([])
    }
  }

  sync()
  const unsubscribe = connections.subscribeRemoteConnections(sync)
  return () => {
    unsubscribe()
    serverConnectionManager.dispose()
  }
}
