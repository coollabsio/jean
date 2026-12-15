/**
 * Host update check for remote Jean servers (user-triggered install).
 *
 * - **Web Access**: checks the one server the page talks to, after connecting.
 * - **Native shells** (desktop and phone app): the active connection is always
 *   the local core, so each remote server is checked when it comes online, and
 *   again every few hours. Each one gets its own row in the updates indicator.
 *
 * Two channels from `check_server_update`:
 * - **desktop**: host is native Jean. In Web Access, present the same modal +
 *   sticky badge as the local desktop updater. Install asks the host desktop
 *   shell via `apply_server_update` → `host:install-desktop-update`.
 * - **server**: headless jean-server. Sticky updates indicator + toast; apply
 *   replaces the binary and restarts the server.
 *
 * Dismissing the toast/modal never loses the sticky indicator for the session.
 */

import { useEffect } from 'react'
import { toast } from 'sonner'
import { invoke, invokeForServer } from '@/lib/transport'
import { isNativeApp, updateTargetLabel } from '@/lib/environment'
import { logger } from '@/lib/logger'
import { normalizeReleaseNotes } from '@/lib/app-update'
import { serverConnectionManager } from '@/lib/server-connections'
import { LOCAL_SERVER_ID } from '@/types/server-resource'
import { ACTIVE_SERVER_UPDATE_KEY, useUIStore } from '@/store/ui-store'

export type HostUpdateChannel = 'server' | 'desktop'

export interface ServerUpdateStatus {
  updateAvailable: boolean
  currentVersion: string
  latestVersion?: string | null
  notes?: string | null
  canUpdate: boolean
  reason?: string | null
  channel?: HostUpdateChannel | null
}

interface ServerUpdateApplyResult {
  success: boolean
  version: string
  message: string
  restartScheduled: boolean
}

function normalizeChannel(raw: unknown): HostUpdateChannel {
  const value = String(raw ?? 'server').toLowerCase()
  return value === 'desktop' ? 'desktop' : 'server'
}

function normalizeStatus(raw: Record<string, unknown>): ServerUpdateStatus {
  return {
    updateAvailable: Boolean(raw.updateAvailable ?? raw.update_available),
    currentVersion: String(raw.currentVersion ?? raw.current_version ?? ''),
    latestVersion: (raw.latestVersion ?? raw.latest_version ?? null) as
      | string
      | null,
    notes: normalizeReleaseNotes(raw.notes),
    canUpdate: Boolean(raw.canUpdate ?? raw.can_update),
    reason: (raw.reason ?? null) as string | null,
    channel: normalizeChannel(raw.channel),
  }
}

/** Target label of a `pendingServerUpdates` key. */
export function serverUpdateTargetLabel(serverKey: string): string {
  return updateTargetLabel(serverKey || undefined)
}

function hostName(channel: HostUpdateChannel | null | undefined): string {
  return channel === 'desktop' ? 'Jean' : 'jean-server'
}

/** Apply a pending host update (updates indicator, modal, or toast action). */
export async function applyServerUpdate(
  version: string,
  serverKey: string = ACTIVE_SERVER_UPDATE_KEY
): Promise<void> {
  const target = serverUpdateTargetLabel(serverKey)
  const toastId = toast.loading(`Installing update ${version} (${target})...`)
  try {
    const result = serverKey
      ? await invokeForServer<ServerUpdateApplyResult>(
          serverKey,
          'apply_server_update'
        )
      : await invoke<ServerUpdateApplyResult>('apply_server_update')
    // Clear sticky indicators once install succeeded / already latest.
    const ui = useUIStore.getState()
    ui.setPendingServerUpdate(serverKey, null)
    if (!serverKey) {
      ui.setPendingUpdateVersion(null)
      ui.setUpdateModalVersion(null)
    }
    toast.dismiss(updateToastId(serverKey))
    toast.success(result.message || `Installed update ${result.version}`, {
      id: toastId,
      description: result.restartScheduled
        ? serverKey
          ? `${target} is restarting and reconnects automatically.`
          : 'The server is restarting. This page will reconnect automatically.'
        : undefined,
      duration: 12_000,
    })
  } catch (error) {
    logger.error('Failed to apply host update', { error, serverKey })
    // Keep sticky indicators so the updates indicator stays for retry.
    toast.error(`Update failed (${target}): ${String(error)}`, {
      id: toastId,
      duration: 10_000,
    })
  }
}

function updateToastId(serverKey: string): string {
  return serverKey
    ? `server-update-available:${serverKey}`
    : 'server-update-available'
}

/** Recheck interval for remote servers that stay online (native shells). */
export const REMOTE_UPDATE_RECHECK_MS = 6 * 60 * 60 * 1000

// One-shot toast per server and version (optional nudge).
const toastShownFor = new Set<string>()

function presentUpdate(serverKey: string, status: ServerUpdateStatus) {
  const ui = useUIStore.getState()
  if (!status.updateAvailable || !status.latestVersion) {
    ui.setPendingServerUpdate(serverKey, null)
    return
  }

  const version = status.latestVersion
  const channel = status.channel ?? 'server'

  // Web Access on a desktop host: reuse native update modal + badge.
  if (channel === 'desktop' && !serverKey) {
    ui.setPendingServerUpdate(serverKey, null)
    // Modal on first offer; sticky badge when user dismisses (handleLater).
    if (!ui.pendingUpdateVersion && ui.updateModalVersion !== version) {
      // canUpdate is false when the host cannot update itself (deb/rpm).
      ui.setUpdateModalVersion(version, status.notes, !status.canUpdate)
    }
    return
  }

  ui.setPendingServerUpdate(serverKey, {
    latestVersion: version,
    currentVersion: status.currentVersion,
    canUpdate: status.canUpdate,
    reason: status.reason,
    channel,
  })

  // Closing the toast does not clear the pending update: the indicator stays.
  const shownKey = `${serverKey}@${version}`
  if (toastShownFor.has(shownKey)) return
  toastShownFor.add(shownKey)
  const title = `${hostName(channel)} ${version} is available (${serverUpdateTargetLabel(serverKey)})`

  if (!status.canUpdate) {
    toast.info(title, {
      id: updateToastId(serverKey),
      description:
        status.reason ||
        'This host cannot self-update. Replace the binary or image manually.',
      duration: 12_000,
    })
    return
  }

  toast.info(title, {
    id: updateToastId(serverKey),
    description: `You are on ${status.currentVersion}. The updates indicator keeps this offer if you dismiss it.`,
    duration: 12_000,
    action: {
      label: 'Update & restart',
      onClick: () => {
        void applyServerUpdate(version, serverKey)
      },
    },
  })
}

async function checkServer(serverKey: string): Promise<void> {
  try {
    const raw = serverKey
      ? await invokeForServer<Record<string, unknown>>(
          serverKey,
          'check_server_update'
        )
      : await invoke<Record<string, unknown>>('check_server_update')
    presentUpdate(serverKey, normalizeStatus(raw ?? {}))
  } catch (error) {
    // Silent: offline / unsupported hosts / older servers without the command
    logger.debug('Server update check skipped', {
      serverKey,
      error: String(error),
    })
  }
}

/** Native shells: check each remote server when it comes online. */
function watchRemoteServerUpdates(): () => void {
  const checked = new Set<string>()

  const sync = () => {
    const snapshots = serverConnectionManager.getSnapshot()
    const ui = useUIStore.getState()
    // Forget servers that were removed or disabled.
    for (const key of Object.keys(ui.pendingServerUpdates)) {
      if (key && !snapshots.has(key)) ui.setPendingServerUpdate(key, null)
    }
    for (const [id, snapshot] of snapshots) {
      if (id === LOCAL_SERVER_ID) continue
      if (snapshot.status !== 'online') {
        // Check again when it reconnects (e.g. after it restarted to update).
        checked.delete(id)
        continue
      }
      if (checked.has(id)) continue
      checked.add(id)
      void checkServer(id)
    }
  }

  const unsubscribe = serverConnectionManager.subscribe(sync)
  const interval = setInterval(() => {
    checked.clear()
    sync()
  }, REMOTE_UPDATE_RECHECK_MS)
  sync()
  return () => {
    unsubscribe()
    clearInterval(interval)
  }
}

export function useServerUpdateCheck() {
  useEffect(() => {
    if (isNativeApp()) return watchRemoteServerUpdates()

    let cancelled = false
    // Wait for the WebSocket backend to be ready.
    const timer = setTimeout(() => {
      if (!cancelled) void checkServer(ACTIVE_SERVER_UPDATE_KEY)
    }, 8_000)
    return () => {
      cancelled = true
      clearTimeout(timer)
    }
  }, [])
}
