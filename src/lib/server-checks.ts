import { isNativeApp } from '@/lib/environment'
import { logger } from '@/lib/logger'
import { hasLocalMachine } from '@/lib/mobile-shell'
import { serverConnectionManager } from '@/lib/server-connections'
import { LOCAL_SERVER_ID } from '@/types/server-resource'

/** How often to look for servers whose last check is older than the interval. */
const TICK_MS = 5 * 60_000

/**
 * Servers that can be asked now. The phone app has no local machine. In web
 * access, "local" is the server of the page (`invokeForServer` does the same).
 */
function reachableServers(): string[] {
  if (!isNativeApp()) return [LOCAL_SERVER_ID]
  const remotes = [...serverConnectionManager.getSnapshot()]
    .filter(([id, { status }]) => id !== LOCAL_SERVER_ID && status === 'online')
    .map(([id]) => id)
  return hasLocalMachine() ? [LOCAL_SERVER_ID, ...remotes] : remotes
}

/**
 * Runs `check` for each reachable server: after `firstDelayMs`, when a server
 * comes online, and again after `intervalMs`. A server that reconnects often
 * (phone) is not checked more often than that, but a check that throws is
 * tried again soon. Returns the function that stops the checks.
 */
export function checkServersRegularly(
  check: (server: string) => Promise<void>,
  firstDelayMs: number,
  intervalMs: number
): () => void {
  const checkedAt = new Map<string, number>()

  const run = async (server: string) => {
    try {
      await check(server)
    } catch (error) {
      // Offline, or an older server without the command.
      checkedAt.delete(server)
      logger.debug('Update check failed', { server, error: String(error) })
    }
  }

  const checkDueServers = () => {
    const now = Date.now()
    for (const server of reachableServers()) {
      const last = checkedAt.get(server)
      if (last !== undefined && now - last < intervalMs) continue
      checkedAt.set(server, now)
      void run(server)
    }
  }

  let interval: number | undefined
  let unsubscribe: (() => void) | undefined
  const timer = window.setTimeout(() => {
    checkDueServers()
    interval = window.setInterval(checkDueServers, TICK_MS)
    if (isNativeApp())
      unsubscribe = serverConnectionManager.subscribe(checkDueServers)
  }, firstDelayMs)

  return () => {
    window.clearTimeout(timer)
    window.clearInterval(interval)
    unsubscribe?.()
  }
}
