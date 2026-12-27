import { useEffect } from 'react'
import { toast } from 'sonner'
import { invokeForServer } from '@/lib/transport'
import { updateTargetLabel } from '@/lib/environment'
import { queryClient } from '@/lib/query-client'
import { checkServersRegularly } from '@/lib/server-checks'
import { invalidateAllMcpServers } from '@/services/mcp'
import type { AppPreferences } from '@/types/preferences'

interface AgentBrowserUpdateStatus {
  managedInstall: boolean
  installed: boolean
  currentVersion: string | null
  latestVersion: string | null
  updateAvailable: boolean
}

const FIRST_CHECK_DELAY_MS = 15_000
const CHECK_INTERVAL_MS = 30 * 60_000

/**
 * Offers the Agent Browser updates that a connected server does not install
 * itself: an install on PATH, or any install with auto-update off. The other
 * updates run in the server (internal/cliupdate/autoupdate.go, see
 * useUpdateNotices). The server's own preferences decide.
 */
export function useAgentBrowserUpdateCheck() {
  useEffect(() => {
    const updating = new Set<string>()

    const update = async (server: string, version: string) => {
      const name = `Agent Browser (${updateTargetLabel(server)})`
      updating.add(server)
      const toastId = toast.loading(`Updating ${name}…`, {
        id: `agent-browser-update-progress-${server}`,
        duration: Infinity,
      })
      try {
        await invokeForServer(server, 'install_agent_browser')
        await invokeForServer(server, 'install_agent_browser_mcp')
        queryClient.invalidateQueries({ queryKey: ['agentBrowserStatus'] })
        invalidateAllMcpServers()
        toast.success(`${name} updated to ${version}`, {
          id: toastId,
          duration: 5000,
        })
      } catch (error) {
        toast.error(`${name} update failed: ${error}`, {
          id: toastId,
          duration: 8000,
        })
      } finally {
        updating.delete(server)
      }
    }

    const check = async (server: string) => {
      if (updating.has(server)) return
      const { preferences } = await invokeForServer<{
        preferences: Partial<AppPreferences>
      }>(server, 'get_server_preferences')
      if (!preferences.agent_browser_enabled) return
      const status = await invokeForServer<AgentBrowserUpdateStatus>(
        server,
        'check_agent_browser_update'
      )
      const toastId = `agent-browser-update-${server}`
      const version = status.latestVersion
      if (!status.updateAvailable || !version) {
        // Another app may have updated this server.
        toast.dismiss(toastId)
        return
      }
      const autoUpdate = preferences.auto_update_ai_backends ?? true
      if ((autoUpdate && status.managedInstall) || updating.has(server)) return

      // "Later" only closes the toast, so it shows again at the next check.
      toast.info(
        `Agent Browser (${updateTargetLabel(server)}) update available`,
        {
          id: toastId,
          description: `${status.currentVersion ?? 'Installed version'} → ${version}`,
          duration: Infinity,
          action: {
            label: 'Update',
            onClick: () => {
              // Sonner keeps old action buttons on a same-id update, so use a
              // separate progress toast.
              toast.dismiss(toastId)
              void update(server, version)
            },
          },
          cancel: {
            label: 'Later',
            onClick: () => toast.dismiss(toastId),
          },
        }
      )
    }

    return checkServersRegularly(check, FIRST_CHECK_DELAY_MS, CHECK_INTERVAL_MS)
  }, [])
}
