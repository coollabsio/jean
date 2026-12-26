import { useEffect } from 'react'
import { invokeForServer } from '@/lib/transport'
import { checkServersRegularly } from '@/lib/server-checks'
import { useUIStore, type PendingCliUpdate } from '@/store/ui-store'

const FIRST_CHECK_DELAY_MS = 10_000
const CHECK_INTERVAL_MS = 60 * 60_000

/** Updates already listed since the app started: a dismissed one stays away. */
const listed = new Set<string>()

/** Refresh the CLI updates of one server in the updates indicator. */
export async function checkCliUpdates(serverId: string): Promise<void> {
  const found = await invokeForServer<Omit<PendingCliUpdate, 'serverId'>[]>(
    serverId,
    'list_cli_updates'
  )
  const { availableCliUpdates, setAvailableCliUpdates } = useUIStore.getState()
  const shown = new Set(
    availableCliUpdates.filter(u => u.serverId === serverId).map(u => u.type)
  )
  const updates = found
    .map(update => ({ ...update, serverId }))
    .filter(update => {
      const key = `${serverId}:${update.type}:${update.currentVersion}→${update.latestVersion}`
      const isNew = !listed.has(key)
      listed.add(key)
      return isNew || shown.has(update.type)
    })
  if (updates.length === 0 && shown.size === 0) return
  setAvailableCliUpdates([
    ...availableCliUpdates.filter(u => u.serverId !== serverId),
    ...updates,
  ])
}

/**
 * Lists the CLI updates of each connected server in the updates indicator. The
 * user starts an update there. With `auto_update_ai_backends` on, a server
 * also updates its Jean-managed CLIs itself (internal/cliupdate/autoupdate.go);
 * useUpdateNotices then takes them off the list.
 */
export function useCliVersionCheck() {
  useEffect(
    () =>
      checkServersRegularly(
        checkCliUpdates,
        FIRST_CHECK_DELAY_MS,
        CHECK_INTERVAL_MS
      ),
    []
  )
}
