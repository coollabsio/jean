import { useEffect } from 'react'
import { toast } from 'sonner'
import { invokeForServer, listen, useWsConnectionStatus } from '@/lib/transport'
import { isNativeApp, updateTargetLabel } from '@/lib/environment'
import { CLI_DISPLAY_NAMES, type CliType } from '@/lib/cli-update'
import { logger } from '@/lib/logger'
import { hasLocalMachine } from '@/lib/mobile-shell'
import { queryClient } from '@/lib/query-client'
import { serverConnectionManager } from '@/lib/server-connections'
import { claudeCliQueryKeys } from '@/services/claude-cli'
import { coderabbitCliQueryKeys } from '@/services/coderabbit-cli'
import { codexCliQueryKeys } from '@/services/codex-cli'
import { commandcodeCliQueryKeys } from '@/services/commandcode-cli'
import { devinCliQueryKeys } from '@/services/devin-cli'
import { ghCliQueryKeys } from '@/services/gh-cli'
import { grokCliQueryKeys } from '@/services/grok-cli'
import { invalidateAllMcpServers } from '@/services/mcp'
import { opencodeCliQueryKeys } from '@/services/opencode-cli'
import { piCliQueryKeys } from '@/services/pi-cli'
import { useUIStore } from '@/store/ui-store'
import { LOCAL_SERVER_ID } from '@/types/server-resource'

/** Result of one background tool update (internal/updatenotice). */
interface UpdateNotice {
  id: number
  pluginId: string
  message: string
  failed: boolean
}

interface UpdateNoticeList {
  latestId: number
  notices: UpdateNotice[]
}

/** Servers before `list_update_notices` send no id. */
type UpdateNoticeEvent = Pick<UpdateNotice, 'pluginId' | 'message'> &
  Partial<UpdateNotice>

const cursorKey = (server: string) => `jean-update-notice-cursor:${server}`

function readCursor(server: string): number | null {
  const raw = localStorage.getItem(cursorKey(server))
  const cursor = raw === null ? NaN : Number(raw)
  return Number.isFinite(cursor) ? cursor : null
}

const isCliType = (id: string): id is CliType => id in CLI_DISPLAY_NAMES

const CLI_QUERY_KEY_GETTERS: Record<CliType, () => readonly unknown[]> = {
  claude: () => claudeCliQueryKeys.all,
  codex: () => codexCliQueryKeys.all,
  opencode: () => opencodeCliQueryKeys.all,
  pi: () => piCliQueryKeys.all,
  gh: () => ghCliQueryKeys.all,
  coderabbit: () => coderabbitCliQueryKeys.all,
  commandcode: () => commandcodeCliQueryKeys.all,
  grok: () => grokCliQueryKeys.all,
  devin: () => devinCliQueryKeys.all,
}

function refreshTool(server: string, { pluginId, failed }: UpdateNotice) {
  if (isCliType(pluginId)) {
    if (!failed) useUIStore.getState().dismissCliUpdateNotice(pluginId, server)
    void queryClient.invalidateQueries({
      queryKey: CLI_QUERY_KEY_GETTERS[pluginId](),
    })
  } else if (pluginId === 'agent-browser') {
    void queryClient.invalidateQueries({ queryKey: ['agentBrowserStatus'] })
    invalidateAllMcpServers()
  }
}

function showNotices(server: string, notices: UpdateNotice[]) {
  const target = updateTargetLabel(server)
  // One toast per tool: only its last result matters.
  const latest = [...new Map(notices.map(n => [n.pluginId, n])).values()]
  const updated = latest.filter(n => !n.failed)
  const [first] = updated
  if (updated.length === 1 && first) {
    toast.success(`Auto-update (${target}): ${first.message}`, {
      id: `update-notice-${server}-${first.pluginId}`,
      duration: 5000,
    })
  } else if (updated.length > 1) {
    toast.success(`${updated.length} tools were updated (${target})`, {
      id: `update-notice-${server}`,
      description: updated.map(n => n.message).join(', '),
      duration: 8000,
    })
  }
  for (const { pluginId, message } of latest.filter(n => n.failed)) {
    const id = `update-notice-${server}-${pluginId}`
    toast.error(`Auto-update (${target})`, {
      id,
      description: message,
      duration: Infinity,
      action: isCliType(pluginId)
        ? {
            label: 'Open installer',
            onClick: () => {
              useUIStore.getState().openCliUpdateModal(pluginId, server)
              toast.dismiss(id)
            },
          }
        : undefined,
    })
  }
}

async function pullNotices(server: string): Promise<void> {
  const since = readCursor(server)
  const args = since === null ? {} : { since }
  try {
    const list = await invokeForServer<UpdateNoticeList>(
      server,
      'list_update_notices',
      args
    )
    if (list.latestId !== since) {
      localStorage.setItem(cursorKey(server), String(list.latestId))
    }
    if (list.notices.length === 0) return
    for (const notice of list.notices) refreshTool(server, notice)
    showNotices(server, list.notices)
  } catch (error) {
    // Offline, or an older server without the command.
    logger.debug('Update notices skipped', { server, error: String(error) })
  }
}

/** Pulls of one server run in turn, so that no notice shows twice. */
const pulls = new Map<string, Promise<void>>()
function pull(server: string) {
  const next = (pulls.get(server) ?? Promise.resolve()).then(() =>
    pullNotices(server)
  )
  pulls.set(server, next)
}

/** Native apps: pull from each machine when it comes online. */
function pullFromOnlineServers(): () => void {
  const online = new Set<string>()
  const sync = () => {
    const snapshots = serverConnectionManager.getSnapshot()
    for (const id of online) {
      if (snapshots.get(id)?.status !== 'online') online.delete(id)
    }
    for (const [id, { status }] of snapshots) {
      if (id === LOCAL_SERVER_ID || status !== 'online' || online.has(id))
        continue
      online.add(id)
      pull(id)
    }
  }
  sync()
  return serverConnectionManager.subscribe(sync)
}

/**
 * Shows the results of the background tool updates that each server runs.
 * The app remembers the last notice it got from each server and pulls the
 * newer ones at each connect, so an update that ran while the app was closed
 * or suspended (iOS) still shows. A live event only starts a pull.
 */
export function useUpdateNotices() {
  const pageConnected = useWsConnectionStatus()

  useEffect(() => {
    const unlisten = listen<UpdateNoticeEvent>(
      'opinionated:auto-updated',
      event => {
        // `listen` adds the server id to events of remote servers. In web
        // access, "local" is the server of the page.
        const { serverId } = event as { serverId?: string }
        const server = serverId ?? LOCAL_SERVER_ID
        const { id, pluginId, message } = event.payload
        if (id === undefined) {
          showNotices(server, [{ id: 0, pluginId, message, failed: false }])
          return
        }
        pull(server)
      }
    )
    return () => {
      void unlisten.then(stop => stop())
    }
  }, [])

  useEffect(() => {
    if (!isNativeApp()) return
    if (hasLocalMachine()) pull(LOCAL_SERVER_ID)
    return pullFromOnlineServers()
  }, [])

  useEffect(() => {
    if (!isNativeApp() && pageConnected) pull(LOCAL_SERVER_ID)
  }, [pageConnected])
}
