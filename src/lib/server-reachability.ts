import { toast } from 'sonner'
import {
  serverConnectionManager,
  useServerConnectionSnapshots,
} from '@/lib/server-connections'
import { parseServerResourceKey } from '@/lib/server-resource'
import {
  isTransportChecking,
  isTransportConnected,
  useWsConnectionChecking,
  useWsConnectionStatus,
} from '@/lib/transport'

/**
 * The name of the server that owns `resourceKey` (a worktree or project id)
 * when it is not connected, else null. A phone shows the last data while it
 * reconnects (ReconnectingPill), so actions must check this first: a request
 * sent now waits for the socket, and the data it is based on can be old.
 */
export function offlineServerName(
  resourceKey: string | null | undefined
): string | null {
  const serverId = resourceKey
    ? parseServerResourceKey(resourceKey)?.serverId
    : undefined
  const server = serverId
    ? serverConnectionManager.getSnapshot().get(serverId)
    : undefined
  if (server) {
    return server.status === 'online' || server.status === 'local'
      ? null
      : server.name
  }
  // Web access: the page's own server.
  return isTransportConnected() && !isTransportChecking() ? null : 'the server'
}

/** offlineServerName, as a value that renders again when it changes. */
export function useOfflineServerName(
  resourceKey: string | null | undefined
): string | null {
  // Subscribe to every source offlineServerName reads.
  useServerConnectionSnapshots()
  useWsConnectionStatus()
  useWsConnectionChecking()
  return offlineServerName(resourceKey)
}

/** Shows why an action cannot run now and returns true when the server is offline. */
export function blockWhileOffline(
  resourceKey: string | null | undefined
): boolean {
  const name = offlineServerName(resourceKey)
  if (!name) return false
  toast.error(`Not connected to ${name}. Try again when it reconnects.`)
  return true
}
