import { useEffect, useRef } from 'react'
import { toast } from 'sonner'
import { invoke, listen } from '@/lib/transport'
import { updateTargetLabel } from '@/lib/environment'
import { hasLocalMachine } from '@/lib/mobile-shell'
import { isNewerVersion } from '@/lib/version-utils'
import { usePreferences } from '@/services/preferences'
import { DEFAULT_OPINIONATED_AUTO_UPDATE } from '@/types/preferences'

interface AutoUpdatedEvent {
  pluginId: string
  message: string
}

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

/**
 * Shows an update toast for installed pstack and Caveman packs. The user
 * starts the update with the toast button. Packs with auto-update on
 * (`opinionated_auto_update`) are updated by the backend instead, which
 * sends `opinionated:auto-updated` when it is done.
 */
export function useSkillPackUpdateCheck() {
  const { data: preferences } = usePreferences()
  const autoUpdateRef = useRef<string[]>([])
  autoUpdateRef.current =
    preferences?.opinionated_auto_update ?? DEFAULT_OPINIONATED_AUTO_UPDATE

  useEffect(() => {
    const unlisten = listen<AutoUpdatedEvent>(
      'opinionated:auto-updated',
      event => {
        // Remote servers send this event too, so it has no target label.
        toast.success(`Auto-update: ${event.payload.message}`, {
          id: `opinionated-auto-updated-${event.payload.pluginId}`,
          duration: 5000,
        })
      }
    )
    return () => {
      void unlisten.then(stop => stop())
    }
  }, [])

  useEffect(() => {
    // The phone app has no local machine to update.
    if (!hasLocalMachine()) return
    // "Later" hides a version until the next app start.
    const postponed = new Map<string, string>()
    const updating = new Set<string>()

    const update = async (pack: (typeof SKILL_PACKS)[number]) => {
      const name = `${pack.name} (${updateTargetLabel()})`
      updating.add(pack.id)
      const toastId = toast.loading(`Updating ${name}…`, {
        id: `skill-pack-update-progress-${pack.id}`,
        duration: Infinity,
      })
      try {
        const message = await invoke<string>('install_opinionated_plugin', {
          pluginName: pack.id,
        })
        toast.success(message, { id: toastId, duration: 5000 })
      } catch (error) {
        toast.error(`${name} update failed: ${error}`, {
          id: toastId,
          duration: 8000,
        })
      } finally {
        updating.delete(pack.id)
      }
    }

    const checkPack = async (pack: (typeof SKILL_PACKS)[number]) => {
      if (updating.has(pack.id) || autoUpdateRef.current.includes(pack.id))
        return
      const status = await invoke<SkillPackStatus>(
        'check_opinionated_plugin_status',
        { pluginName: pack.id }
      )
      const current = status.installed_version
      const latest = status.latest_version
      if (!current || !latest || !isNewerVersion(latest, current)) return
      if (postponed.get(pack.id) === latest) return

      const toastId = `skill-pack-update-${pack.id}`
      toast.info(`${pack.name} (${updateTargetLabel()}) update available`, {
        id: toastId,
        description: `v${current} → v${latest}`,
        duration: Infinity,
        action: {
          label: 'Update',
          onClick: () => {
            // Sonner keeps old action buttons on a same-id update, so use a
            // separate progress toast.
            toast.dismiss(toastId)
            void update(pack)
          },
        },
        cancel: {
          label: 'Later',
          onClick: () => {
            postponed.set(pack.id, latest)
            toast.dismiss(toastId)
          },
        },
      })
    }

    const check = async () => {
      for (const pack of SKILL_PACKS) {
        try {
          await checkPack(pack)
        } catch (error) {
          console.warn(`Failed to check ${pack.name} updates`, error)
        }
      }
    }

    let interval: number | undefined
    const timer = window.setTimeout(() => {
      void check()
      interval = window.setInterval(() => void check(), CHECK_INTERVAL_MS)
    }, FIRST_CHECK_DELAY_MS)

    return () => {
      window.clearTimeout(timer)
      window.clearInterval(interval)
    }
  }, [])
}
