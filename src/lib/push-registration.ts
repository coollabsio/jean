/**
 * Push notifications for the phone app (docs/developer/mobile-app.md).
 *
 * The phone core trades the APNs token for a sealed device blob at the push
 * relay (`get_push_device`, mobile/push.go). This page hands the blob to every
 * online machine (`register_push_device`), takes it back when the user turns
 * notifications off (`unregister_push_device`), and tells the machines while
 * the app is on screen (`set_push_presence`), so they do not push then.
 * Each machine also gets its id on this phone (`serverRef`), which comes back
 * in the push so a tap opens the session there (push-open.ts), and whether to
 * leave out the session name (`hideContent`), and which notification types
 * the user turned off (`mutedKinds`), and how long the user must be away from
 * desktop and web clients before it pushes (`awayMinutes`, desktop-activity.ts).
 *
 * It runs outside React: it follows the connection manager and the client
 * preferences through their subscriptions, so nothing re-renders.
 */
import { getClientId } from '@/lib/client-session'
import {
  readClientPreferences,
  subscribeToClientPreferences,
} from '@/lib/client-preferences'
import { logger } from '@/lib/logger'
import {
  invokeOnServer,
  serverConnectionManager,
  type ServerConnectionSnapshot,
} from '@/lib/server-connections'
import { invoke, listenLocal } from '@/lib/transport'
import type { PushNotificationKind } from '@/types/preferences'
import type { ServerId } from '@/types/server-resource'
import { LOCAL_SERVER_ID } from '@/types/server-resource'

export const PUSH_PRESENCE_INTERVAL_MS = 30_000
const PUSH_DEVICE_CHANGED_EVENT = 'mobile:push-device-changed'

/** What a machine was last told: the device it has, or that it has none. */
export type PushState =
  | {
      kind: 'registered'
      device: string
      hideContent: boolean
      /** Sorted, so equal lists compare equal. */
      mutedKinds: readonly PushNotificationKind[]
      awayMinutes: number
    }
  | { kind: 'unregistered' }

function sameState(a: PushState | undefined, b: PushState): boolean {
  if (!a || a.kind !== b.kind) return false
  return (
    a.kind === 'unregistered' ||
    (b.kind === 'registered' &&
      a.device === b.device &&
      a.hideContent === b.hideContent &&
      a.mutedKinds.join() === b.mutedKinds.join() &&
      a.awayMinutes === b.awayMinutes)
  )
}

/**
 * Which online machines need `desired`, and which machines to forget because
 * they are not online: they get told again when they come back.
 */
export function planPushSync(
  online: readonly ServerId[],
  applied: ReadonlyMap<ServerId, PushState>,
  desired: PushState
): { apply: ServerId[]; forget: ServerId[] } {
  const onlineSet = new Set(online)
  return {
    apply: online.filter(id => !sameState(applied.get(id), desired)),
    forget: [...applied.keys()].filter(id => !onlineSet.has(id)),
  }
}

export function onlineRemoteServers(
  snapshots: ReadonlyMap<ServerId, ServerConnectionSnapshot>
): ServerId[] {
  const ids: ServerId[] = []
  for (const [id, snapshot] of snapshots) {
    if (id !== LOCAL_SERVER_ID && snapshot.status === 'online') ids.push(id)
  }
  return ids
}

function isUnknownCommand(error: unknown): boolean {
  return String(error instanceof Error ? error.message : error).includes(
    'Unknown command'
  )
}

/** Logs a failed server call. Older servers lack the push commands. */
function logServerError(serverId: ServerId, command: string, error: unknown) {
  if (isUnknownCommand(error)) {
    logger.debug('Server has no push support', { serverId, command })
    return
  }
  logger.warn('Push call failed', { serverId, command, error })
}

function deviceLabel(): string {
  return typeof navigator !== 'undefined' &&
    /\biPad\b/.test(navigator.userAgent)
    ? 'iPad'
    : 'iPhone'
}

function notificationsEnabled(): boolean {
  return readClientPreferences().desktop_notifications_enabled !== false
}

function hideSessionNames(): boolean {
  return readClientPreferences().push_hide_session_names === true
}

function mutedKinds(): PushNotificationKind[] {
  const muted = readClientPreferences().push_muted_kinds
  return Array.isArray(muted) ? [...new Set(muted)].sort() : []
}

/** Minutes of desktop inactivity before a machine pushes (0 = always). */
function awayMinutes(): number {
  const minutes = Number(readClientPreferences().push_away_minutes ?? 5)
  return Number.isInteger(minutes) && minutes >= 0 && minutes <= 60
    ? minutes
    : 5
}

/** Changes when an option sent with register_push_device changes. */
function pushOptionsKey(): string {
  return `${hideSessionNames()}|${mutedKinds().join()}|${awayMinutes()}`
}

/** Starts the push registration; returns its stop function. */
export function startPushRegistration(): () => void {
  const applied = new Map<ServerId, PushState>()
  const presenceSent = new Set<ServerId>()
  let device: string | null = null
  // A failed get_push_device (permission denied) is not retried on every
  // connection change, only when the preference or the token changes.
  let deviceFailed = false
  let running = false
  let rerun = false
  let stopped = false
  let lastEnabled = notificationsEnabled()
  let lastOptions = pushOptionsKey()

  const isVisible = () =>
    typeof document === 'undefined' || document.visibilityState === 'visible'

  const sendPresence = async (serverIds: ServerId[], active: boolean) => {
    if (serverIds.length === 0) return
    const installationId = await getClientId()
    await Promise.all(
      serverIds.map(serverId =>
        invokeOnServer(serverId, 'set_push_presence', {
          installationId,
          active,
        }).catch(error => logServerError(serverId, 'set_push_presence', error))
      )
    )
  }

  const syncOnce = async () => {
    const online = onlineRemoteServers(serverConnectionManager.getSnapshot())
    const enabled = notificationsEnabled()

    for (const id of presenceSent) {
      if (!online.includes(id)) presenceSent.delete(id)
    }

    let desired: PushState = { kind: 'unregistered' }
    if (enabled) {
      if (!device && !deviceFailed && online.length > 0) {
        try {
          device = (await invoke<{ device: string }>('get_push_device')).device
        } catch (error) {
          deviceFailed = true
          logger.warn('Push registration unavailable', { error })
        }
      }
      if (!device) return
      desired = {
        kind: 'registered',
        device,
        hideContent: hideSessionNames(),
        mutedKinds: mutedKinds(),
        awayMinutes: awayMinutes(),
      }
    }

    const plan = planPushSync(online, applied, desired)
    for (const id of plan.forget) applied.delete(id)
    if (plan.apply.length > 0) {
      const installationId = await getClientId()
      await Promise.all(
        plan.apply.map(async serverId => {
          const command =
            desired.kind === 'registered'
              ? 'register_push_device'
              : 'unregister_push_device'
          const args =
            desired.kind === 'registered'
              ? {
                  installationId,
                  device: desired.device,
                  label: deviceLabel(),
                  serverRef: serverId,
                  hideContent: desired.hideContent,
                  mutedKinds: desired.mutedKinds,
                  awayMinutes: desired.awayMinutes,
                }
              : { installationId }
          try {
            await invokeOnServer(serverId, command, args)
          } catch (error) {
            logServerError(serverId, command, error)
          }
          // Also after an error: the machine is asked again when it reconnects,
          // not on every connection change.
          applied.set(serverId, desired)
        })
      )
    }

    if (enabled && isVisible()) {
      const fresh = online.filter(id => !presenceSent.has(id))
      for (const id of fresh) presenceSent.add(id)
      await sendPresence(fresh, true)
    }
  }

  const sync = async () => {
    if (running) {
      rerun = true
      return
    }
    running = true
    try {
      do {
        rerun = false
        if (stopped) return
        await syncOnce()
      } while (rerun)
    } catch (error) {
      logger.warn('Push sync failed', { error })
    } finally {
      running = false
    }
  }

  const unsubscribeConnections = serverConnectionManager.subscribe(() => {
    void sync()
  })
  const unsubscribePreferences = subscribeToClientPreferences(() => {
    const enabled = notificationsEnabled()
    const options = pushOptionsKey()
    if (enabled === lastEnabled && options === lastOptions) return
    lastOptions = options
    if (enabled === lastEnabled) {
      // Only the push options changed: the plan registers again where needed.
      void sync()
      return
    }
    lastEnabled = enabled
    deviceFailed = false
    presenceSent.clear()
    void sync()
  })
  const unlistenDevice = listenLocal(PUSH_DEVICE_CHANGED_EVENT, () => {
    device = null
    deviceFailed = false
    void sync()
  })

  const heartbeat = setInterval(() => {
    if (!isVisible() || !notificationsEnabled()) return
    void sendPresence(
      onlineRemoteServers(serverConnectionManager.getSnapshot()),
      true
    )
  }, PUSH_PRESENCE_INTERVAL_MS)

  const onVisibilityChange = () => {
    if (isVisible()) {
      // Back on screen: a denied permission may have been allowed meanwhile.
      deviceFailed = false
      presenceSent.clear()
      void sync()
      return
    }
    presenceSent.clear()
    if (!notificationsEnabled()) return
    void sendPresence(
      onlineRemoteServers(serverConnectionManager.getSnapshot()),
      false
    )
  }
  document.addEventListener('visibilitychange', onVisibilityChange)

  void sync()

  return () => {
    stopped = true
    unsubscribeConnections()
    unsubscribePreferences()
    void unlistenDevice.then(unlisten => unlisten())
    clearInterval(heartbeat)
    document.removeEventListener('visibilitychange', onVisibilityChange)
  }
}
