import { isRemoteOnlyShell } from './environment'
import {
  addRemoteConnection,
  getRemoteConnections,
  markConnectionSwitch,
  selectConnection,
  updateRemoteConnection,
} from './remote-connections'

export interface MobileRemoteSeedConnection {
  name: string
  url: string
  token: string
}

/** Launch configuration for the iOS shell. `switchTo` is the CI hook that
 * selects another saved server after `switchAfterSecs`. */
export interface MobileRemoteSeed {
  connections: MobileRemoteSeedConnection[]
  active?: string
  switchTo?: string
  switchAfterSecs?: number
}

export function parseMobileRemoteSeed(value: unknown): MobileRemoteSeed | null {
  if (!value || typeof value !== 'object') return null
  const record = value as Record<string, unknown>
  if (!Array.isArray(record.connections)) return null
  const connections: MobileRemoteSeedConnection[] = []
  for (const item of record.connections) {
    if (!item || typeof item !== 'object') continue
    const row = item as Record<string, unknown>
    if (
      typeof row.name !== 'string' ||
      typeof row.url !== 'string' ||
      typeof row.token !== 'string'
    ) {
      continue
    }
    const name = row.name.trim()
    const url = row.url.trim()
    const token = row.token.trim()
    if (!name || !url || !token) continue
    connections.push({ name, url, token })
  }
  if (connections.length === 0) return null
  return {
    connections,
    active: typeof record.active === 'string' ? record.active : undefined,
    switchTo: typeof record.switchTo === 'string' ? record.switchTo : undefined,
    switchAfterSecs:
      typeof record.switchAfterSecs === 'number'
        ? record.switchAfterSecs
        : undefined,
  }
}

/** Upsert by name so a relaunch with the same seed replaces URL and token. */
export function applyMobileRemoteSeed(seed: MobileRemoteSeed): void {
  for (const input of seed.connections) {
    const existing = getRemoteConnections().find(
      connection => connection.name === input.name
    )
    if (existing) updateRemoteConnection(existing.id, input)
    else addRemoteConnection(input)
  }
  if (!seed.active) return
  const active = getRemoteConnections().find(
    connection => connection.name === seed.active
  )
  if (active) selectConnection(active.id)
}

export function scheduleMobileRemoteSwitch(seed: MobileRemoteSeed): void {
  if (!seed.switchTo || !seed.switchAfterSecs || seed.switchAfterSecs <= 0) {
    return
  }
  const name = seed.switchTo
  const delay = seed.switchAfterSecs * 1000
  const begin = () => {
    window.setTimeout(() => {
      const match = getRemoteConnections().find(
        connection => connection.name === name
      )
      if (!match) return
      markConnectionSwitch()
      selectConnection(match.id)
    }, delay)
  }
  // The delay starts after the first socket opens, so a slow launch still
  // reaches the first server before the switch.
  window.addEventListener('jean:remote-connected', begin, { once: true })
}

export async function bootstrapMobileRemotes(): Promise<void> {
  if (!isRemoteOnlyShell()) return
  const internals = (
    window as Window & { __TAURI_INTERNALS__?: { invoke?: unknown } }
  ).__TAURI_INTERNALS__
  if (typeof internals?.invoke !== 'function') return
  try {
    const { invoke } = await import('@tauri-apps/api/core')
    const raw = await invoke<unknown>('mobile_bootstrap_remotes')
    const seed = parseMobileRemoteSeed(raw)
    if (!seed) return
    applyMobileRemoteSeed(seed)
    scheduleMobileRemoteSwitch(seed)
    if (import.meta.env.VITE_JEAN_E2E === 'true') {
      const { installJeanE2ETour } = await import('./ios-e2e')
      installJeanE2ETour(raw)
    }
  } catch {
    // The command exists only in the Tauri shell.
  }
}
