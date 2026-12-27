import { useEffect } from 'react'
import { toast } from 'sonner'
import { invokeForServer } from '@/lib/transport'
import { updateTargetLabel } from '@/lib/environment'
import { checkServersRegularly } from '@/lib/server-checks'
import { isNewerVersion } from '@/lib/version-utils'
import {
  DEFAULT_OPINIONATED_AUTO_UPDATE,
  type AppPreferences,
} from '@/types/preferences'

interface SkillPackStatus {
  installed_version?: string | null
  latest_version?: string | null
}

const SKILL_PACKS = [
  { id: 'pstack', name: 'pstack' },
  { id: 'caveman', name: 'Caveman' },
] as const

const FIRST_CHECK_DELAY_MS = 20_000
const CHECK_INTERVAL_MS = 60 * 60_000
type SkillPack = (typeof SKILL_PACKS)[number]

/**
 * Shows an update toast for the pstack and Caveman packs installed on each
 * connected server. The user starts the update with the toast button; it runs
 * on that server. Packs that the server's own `opinionated_auto_update` lists
 * are updated by the server instead (see useUpdateNotices).
 */
export function useSkillPackUpdateCheck() {
  useEffect(() => {
    // Maps and sets by pack are keyed by `<server>:<pack>`.
    // "Later" hides a version until the next app start.
    const postponed = new Map<string, string>()
    const updating = new Set<string>()

    const update = async (server: string, pack: SkillPack) => {
      const key = `${server}:${pack.id}`
      const name = `${pack.name} (${updateTargetLabel(server)})`
      updating.add(key)
      const toastId = toast.loading(`Updating ${name}…`, {
        id: `skill-pack-update-progress-${key}`,
        duration: Infinity,
      })
      try {
        const message = await invokeForServer<string>(
          server,
          'install_opinionated_plugin',
          { pluginName: pack.id }
        )
        toast.success(`${message} (${updateTargetLabel(server)})`, {
          id: toastId,
          duration: 5000,
        })
      } catch (error) {
        toast.error(`${name} update failed: ${error}`, {
          id: toastId,
          duration: 8000,
        })
      } finally {
        updating.delete(key)
      }
    }

    const checkPack = async (server: string, pack: SkillPack) => {
      const key = `${server}:${pack.id}`
      const toastId = `skill-pack-update-${key}`
      if (updating.has(key)) return
      const status = await invokeForServer<SkillPackStatus>(
        server,
        'check_opinionated_plugin_status',
        { pluginName: pack.id }
      )
      const current = status.installed_version
      const latest = status.latest_version
      if (!current || !latest) return
      if (!isNewerVersion(latest, current)) {
        // Another app may have updated this server.
        toast.dismiss(toastId)
        return
      }
      if (updating.has(key) || postponed.get(key) === latest) return

      const name = `${pack.name} (${updateTargetLabel(server)})`
      toast.info(`${name} update available`, {
        id: toastId,
        description: `v${current} → v${latest}`,
        duration: Infinity,
        action: {
          label: 'Update',
          onClick: () => {
            // Sonner keeps old action buttons on a same-id update, so use a
            // separate progress toast.
            toast.dismiss(toastId)
            void update(server, pack)
          },
        },
        cancel: {
          label: 'Later',
          onClick: () => {
            postponed.set(key, latest)
            toast.dismiss(toastId)
          },
        },
      })
    }

    const checkServer = async (server: string) => {
      const { preferences } = await invokeForServer<{
        preferences: Partial<AppPreferences>
      }>(server, 'get_server_preferences')
      const autoUpdated: readonly string[] =
        preferences.opinionated_auto_update ?? DEFAULT_OPINIONATED_AUTO_UPDATE
      for (const pack of SKILL_PACKS) {
        if (!autoUpdated.includes(pack.id)) await checkPack(server, pack)
      }
    }

    return checkServersRegularly(
      checkServer,
      FIRST_CHECK_DELAY_MS,
      CHECK_INTERVAL_MS
    )
  }, [])
}
