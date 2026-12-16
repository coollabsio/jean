import { useSyncExternalStore } from 'react'
import { isNativeApp } from './environment'
import { hasLocalMachine, isJeanMobileShell } from './mobile-shell'
import {
  getLocalJeanVersion,
  warnRemoteVersionMismatch,
} from './remote-version'
import { adoptMachineName, type RemoteConnection } from './remote-connections'
import { WsTransport, type WsRecoveryHandlers } from './transport'
import { decorateServerEvent } from './server-command-routing'
import type { ServerId } from '@/types/server-resource'
import { LOCAL_SERVER_ID } from '@/types/server-resource'
import type { ServerCapabilitiesEnvelope } from '@/types/server-capabilities'

const CLIENT_API_PROTOCOL = 1

export type ServerConnectionStatus =
  | 'local'
  | 'connecting'
  | 'online'
  | 'offline'
  | 'auth-error'
  | 'incompatible'

export interface ServerConnectionSnapshot {
  serverId: ServerId
  name: string
  status: ServerConnectionStatus
  lastConnectedAt: number | null
  /** Online again after a drop, and still loading what changed in the gap. */
  syncing: boolean
  error: string | null
  appVersion: string | null
  capabilities: Readonly<Record<string, number>>
}

/**
 * True when the server's lists can show its data: it is online, or it was
 * connected and its socket is reconnecting (the phone app drops its sockets
 * in the background). Lists keep the last data while it reconnects, so they
 * do not empty and fill again. Actions still check the real status
 * (`blockWhileOffline`). A request sent now waits for the socket, and times
 * out if the server stays down.
 */
export function showsServerData(
  snapshot: ServerConnectionSnapshot | undefined
): boolean {
  if (!snapshot) return false
  return (
    snapshot.status === 'local' ||
    snapshot.status === 'online' ||
    (snapshot.status === 'connecting' && snapshot.lastConnectedAt !== null)
  )
}

export interface ServerAdapter {
  readonly connected: boolean
  readonly authError: string | null
  enableConnect(): void
  reconnect(): void
  invoke(command: string, args?: Record<string, unknown>): Promise<unknown>
  listen<T>(event: string, handler: (event: { payload: T }) => void): () => void
  subscribe(callback: () => void): () => void
  /** Present on adapters that reopen a dropped socket themselves. */
  onRecovery?(handlers: WsRecoveryHandlers): () => void
  dispose(): void
}

interface ManagerDependencies {
  isNative: () => boolean
  invokeLocal: (
    command: string,
    args?: Record<string, unknown>
  ) => Promise<unknown>
  createRemote: (connection: RemoteConnection) => ServerAdapter
  /** Keeps when each server last connected, across app starts. */
  storage?: Pick<Storage, 'getItem' | 'setItem'>
}

const LAST_CONNECTED_PREFIX = 'jean-server-last-connected:'

interface ManagedRemote {
  adapter: ServerAdapter
  signature: string
  connection: RemoteConnection
  unsubscribe: () => void
  lastConnectedAt: number | null
  wasConnected: boolean
  /** The socket was open at some point since this adapter was added. */
  connectedThisRun: boolean
  syncing: boolean
  /** Counts resyncs, so one that ends late does not clear a newer one. */
  resyncs: number
  externallyManaged: boolean
  compatibility: 'unchecked' | 'legacy' | 'compatible' | 'incompatible'
  capabilities: ServerCapabilitiesEnvelope | null
  probing: boolean
}

export interface ExistingServerAdapter {
  serverId: ServerId
  adapter: ServerAdapter
}

async function invokeLocalCore(
  command: string,
  args?: Record<string, unknown>
): Promise<unknown> {
  const { nativeInvoke } = await import('./native-bridge')
  return nativeInvoke(command, args)
}

function createRemoteAdapter(connection: RemoteConnection): ServerAdapter {
  return new WsTransport({
    serverId: connection.id,
    baseUrl: connection.url,
    getToken: () => connection.token,
    syncGlobalState: false,
  })
}

const defaultDependencies: ManagerDependencies = {
  isNative: () => isNativeApp(),
  invokeLocal: invokeLocalCore,
  createRemote: createRemoteAdapter,
  storage: typeof window === 'undefined' ? undefined : window.localStorage,
}

export class ServerConnectionManager {
  private readonly remotes = new Map<ServerId, ManagedRemote>()
  private readonly subscribers = new Set<() => void>()
  private snapshot: ReadonlyMap<ServerId, ServerConnectionSnapshot> = new Map()
  private readonly listenerRefreshers = new Set<() => void>()
  private readonly reconnectListeners = new Set<
    (serverId: ServerId) => Promise<void> | void
  >()

  constructor(private readonly dependencies = defaultDependencies) {}

  sync(
    connections: RemoteConnection[],
    existingAdapter?: ExistingServerAdapter
  ): void {
    if (!this.dependencies.isNative()) {
      this.dispose()
      return
    }

    const enabled = new Map(
      connections
        .filter(connection => connection.enabled !== false)
        .map(connection => [connection.id, connection])
    )
    for (const [serverId, managed] of this.remotes) {
      const connection = enabled.get(serverId)
      if (connection && managed.signature === this.signature(connection)) {
        // A rename keeps the socket; only the label changes.
        managed.connection = connection
        enabled.delete(serverId)
        continue
      }
      managed.unsubscribe()
      if (!managed.externallyManaged) managed.adapter.dispose()
      this.remotes.delete(serverId)
    }

    for (const connection of enabled.values()) {
      const externallyManaged = existingAdapter?.serverId === connection.id
      const adapter = externallyManaged
        ? existingAdapter.adapter
        : this.dependencies.createRemote(connection)
      const managed: ManagedRemote = {
        adapter,
        signature: this.signature(connection),
        connection,
        unsubscribe: () => undefined,
        // A server this device reached in an earlier run counts as connected
        // before: its cached lists stay visible while the socket connects.
        lastConnectedAt: adapter.connected
          ? Date.now()
          : this.loadLastConnected(connection.id),
        wasConnected: adapter.connected,
        connectedThisRun: adapter.connected,
        syncing: false,
        resyncs: 0,
        externallyManaged,
        compatibility: 'unchecked',
        capabilities: null,
        probing: false,
      }
      // An adapter that reopens its own socket holds live events while the
      // listeners resync, so they are not applied to state from before the gap.
      const unrecover = externallyManaged
        ? undefined
        : adapter.onRecovery?.({
            disconnected: () => undefined,
            reconnected: () => this.notifyReconnect(connection.id),
          })
      const recovers = !!unrecover
      const unsubscribe = adapter.subscribe(() => {
        // Events sent while the socket was down (chat:done, cache:invalidate)
        // are lost. Tell listeners so they can resync from the server.
        const reconnected =
          adapter.connected &&
          !managed.wasConnected &&
          managed.lastConnectedAt !== null
        const resyncedByAdapter = recovers && managed.connectedThisRun
        managed.wasConnected = adapter.connected
        if (adapter.connected) {
          managed.connectedThisRun = true
          managed.lastConnectedAt = Date.now()
          this.saveLastConnected(connection.id, managed.lastConnectedAt)
        }
        if (reconnected && !resyncedByAdapter)
          void this.notifyReconnect(connection.id)
        this.rebuildSnapshot()
        if (adapter.connected) void this.negotiate(connection.id, managed)
      })
      managed.unsubscribe = () => {
        unrecover?.()
        unsubscribe()
      }
      this.remotes.set(connection.id, managed)
      if (!externallyManaged) adapter.enableConnect()
      if (adapter.connected) void this.negotiate(connection.id, managed)
    }
    this.rebuildSnapshot()
    for (const refresh of this.listenerRefreshers) refresh()
  }

  async invoke<T>(
    serverId: ServerId,
    command: string,
    args?: Record<string, unknown>
  ): Promise<T> {
    if (serverId === LOCAL_SERVER_ID) {
      return this.dependencies.invokeLocal(command, args) as Promise<T>
    }
    const managed = this.remotes.get(serverId)
    if (!managed) throw new Error(`Jean server '${serverId}' is not connected`)
    if (managed.compatibility === 'incompatible') {
      throw new Error(
        `Jean server '${serverId}' uses an incompatible API protocol`
      )
    }
    return managed.adapter.invoke(command, args) as Promise<T>
  }

  reconnect(serverId: ServerId): void {
    const managed = this.remotes.get(serverId)
    if (!managed) throw new Error(`Jean server '${serverId}' is not connected`)
    managed.compatibility = 'unchecked'
    managed.capabilities = null
    managed.adapter.reconnect()
    this.rebuildSnapshot()
  }

  listen<T>(
    serverId: ServerId,
    event: string,
    handler: (event: { payload: T }) => void
  ): () => void {
    const managed = this.remotes.get(serverId)
    if (!managed) throw new Error(`Jean server '${serverId}' is not connected`)
    return managed.adapter.listen(event, handler)
  }

  /** Listen on every current and future remote adapter. */
  listenAllRemotes<T>(
    event: string,
    handler: (event: { payload: T; serverId: ServerId }) => void
  ): () => void {
    const unlisteners = new Map<ServerId, () => void>()
    const refresh = () => {
      for (const [serverId, unlisten] of unlisteners) {
        if (!this.remotes.has(serverId)) {
          unlisten()
          unlisteners.delete(serverId)
        }
      }
      for (const [serverId, managed] of this.remotes) {
        if (unlisteners.has(serverId)) continue
        const unlisten = managed.adapter.listen<T>(event, incoming => {
          handler({
            serverId,
            payload: decorateServerEvent(serverId, incoming.payload, event),
          })
        })
        unlisteners.set(serverId, unlisten)
      }
    }
    refresh()
    this.listenerRefreshers.add(refresh)
    return () => {
      this.listenerRefreshers.delete(refresh)
      for (const unlisten of unlisteners.values()) unlisten()
      unlisteners.clear()
    }
  }

  /** Run after a remote socket reconnects. Events from the gap are lost. */
  onRemoteReconnect(
    callback: (serverId: ServerId) => Promise<void> | void
  ): () => void {
    this.reconnectListeners.add(callback)
    return () => this.reconnectListeners.delete(callback)
  }

  /** Runs the listeners and marks the server `syncing` until they settle. */
  private async notifyReconnect(serverId: ServerId): Promise<void> {
    const managed = this.remotes.get(serverId)
    const resync = managed ? ++managed.resyncs : 0
    if (managed) {
      managed.syncing = true
      this.rebuildSnapshot()
    }
    try {
      await Promise.all(
        [...this.reconnectListeners].map(async callback => {
          try {
            await callback(serverId)
          } catch (error) {
            console.error(
              '[ServerConnectionManager] Reconnect listener failed:',
              error
            )
          }
        })
      )
    } finally {
      if (
        managed &&
        managed.resyncs === resync &&
        this.remotes.get(serverId) === managed
      ) {
        managed.syncing = false
        this.rebuildSnapshot()
      }
    }
  }

  subscribe = (callback: () => void): (() => void) => {
    this.subscribers.add(callback)
    return () => this.subscribers.delete(callback)
  }

  getSnapshot = (): ReadonlyMap<ServerId, ServerConnectionSnapshot> =>
    this.snapshot

  dispose(): void {
    for (const managed of this.remotes.values()) {
      managed.unsubscribe()
      if (!managed.externallyManaged) managed.adapter.dispose()
    }
    this.remotes.clear()
    for (const refresh of this.listenerRefreshers) refresh()
    if (this.snapshot.size > 0) {
      this.snapshot = new Map()
      this.notify()
    }
  }

  private signature(connection: RemoteConnection): string {
    return JSON.stringify([
      connection.url,
      connection.token,
      connection.enabled !== false,
    ])
  }

  private loadLastConnected(serverId: ServerId): number | null {
    const raw = this.dependencies.storage?.getItem(
      LAST_CONNECTED_PREFIX + serverId
    )
    const at = Number(raw)
    return raw && Number.isFinite(at) && at > 0 ? at : null
  }

  private saveLastConnected(serverId: ServerId, at: number): void {
    try {
      this.dependencies.storage?.setItem(
        LAST_CONNECTED_PREFIX + serverId,
        String(at)
      )
    } catch {
      // Full or blocked storage only loses the cold-start shortcut.
    }
  }

  private rebuildSnapshot(): void {
    const next = new Map<ServerId, ServerConnectionSnapshot>()
    if (hasLocalMachine()) {
      next.set(LOCAL_SERVER_ID, {
        serverId: LOCAL_SERVER_ID,
        name: 'Local',
        status: 'local',
        lastConnectedAt: null,
        syncing: false,
        error: null,
        appVersion: null,
        capabilities: {},
      })
    }
    for (const [serverId, managed] of this.remotes) {
      const error = managed.adapter.authError
      next.set(serverId, {
        serverId,
        name: managed.connection.name,
        status:
          managed.compatibility === 'incompatible'
            ? 'incompatible'
            : managed.adapter.connected
              ? 'online'
              : error
                ? 'auth-error'
                : 'connecting',
        lastConnectedAt: managed.lastConnectedAt,
        syncing: managed.syncing,
        error,
        appVersion: managed.capabilities?.appVersion ?? null,
        capabilities: managed.capabilities?.capabilities ?? {},
      })
    }
    if (JSON.stringify([...this.snapshot]) === JSON.stringify([...next])) return
    this.snapshot = next
    this.notify()
  }

  private notify(): void {
    for (const subscriber of this.subscribers) subscriber()
  }

  private async negotiate(
    serverId: ServerId,
    managed: ManagedRemote
  ): Promise<void> {
    if (managed.probing || managed.compatibility !== 'unchecked') return
    managed.probing = true
    try {
      const value = (await managed.adapter.invoke(
        'get_server_capabilities'
      )) as Partial<ServerCapabilitiesEnvelope>
      if (
        !value ||
        typeof value !== 'object' ||
        typeof value.apiProtocol !== 'number' ||
        typeof value.apiProtocolMin !== 'number'
      ) {
        managed.compatibility = 'legacy'
      } else {
        managed.capabilities = {
          schemaVersion: value.schemaVersion ?? 1,
          appVersion: value.appVersion ?? '',
          apiProtocol: value.apiProtocol,
          apiProtocolMin: value.apiProtocolMin,
          capabilities: value.capabilities ?? {},
          magicPrompts: value.magicPrompts ?? [],
        }
        if (value.machineName) {
          adoptMachineName(serverId, value.machineName)
        }
        // The phone app updates through the App Store, so it can stay
        // behind (or get ahead of) its servers: warn on each connect.
        if (isJeanMobileShell()) {
          warnRemoteVersionMismatch(
            value.appVersion,
            getLocalJeanVersion(),
            managed.connection.name
          )
        }
        managed.compatibility =
          CLIENT_API_PROTOCOL >= value.apiProtocolMin &&
          CLIENT_API_PROTOCOL <= value.apiProtocol
            ? 'compatible'
            : 'incompatible'
      }
    } catch {
      // Servers before the capability contract continue through the legacy path.
      managed.compatibility = 'legacy'
    } finally {
      managed.probing = false
      if (this.remotes.get(serverId) === managed) this.rebuildSnapshot()
    }
  }
}

export const serverConnectionManager = new ServerConnectionManager()

export function invokeOnServer<T>(
  serverId: ServerId,
  command: string,
  args?: Record<string, unknown>
): Promise<T> {
  return serverConnectionManager.invoke<T>(serverId, command, args)
}

export function reconnectRemoteServer(serverId: ServerId): void {
  serverConnectionManager.reconnect(serverId)
}

export function listenOnServer<T>(
  serverId: ServerId,
  event: string,
  handler: (event: { payload: T }) => void
): () => void {
  return serverConnectionManager.listen(serverId, event, handler)
}

export function listenOnRemoteServers<T>(
  event: string,
  handler: (event: { payload: T; serverId: ServerId }) => void
): () => void {
  return serverConnectionManager.listenAllRemotes(event, handler)
}

export function useServerConnectionSnapshots(): ReadonlyMap<
  ServerId,
  ServerConnectionSnapshot
> {
  return useSyncExternalStore(
    serverConnectionManager.subscribe,
    serverConnectionManager.getSnapshot,
    serverConnectionManager.getSnapshot
  )
}
