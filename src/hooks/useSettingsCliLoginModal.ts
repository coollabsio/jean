import { useCallback } from 'react'
import { useOptionalSettingsTargetServerId } from '@/lib/settings-target'
import { useUIStore, type CliLoginModalType } from '@/store/ui-store'

/**
 * Open the CLI login/update terminal on the server that Settings targets.
 * CLI status in Settings comes from that server, so the binary path is a
 * path on that server; the terminal must run there too (issue #991).
 */
export function useSettingsCliLoginModal() {
  const serverId = useOptionalSettingsTargetServerId()
  const openCliLoginModal = useUIStore(state => state.openCliLoginModal)

  return useCallback(
    (
      type: Exclude<CliLoginModalType, null>,
      command: string,
      commandArgs?: string[],
      action?: 'login' | 'update' | 'install'
    ) =>
      openCliLoginModal(
        type,
        command,
        commandArgs,
        action,
        undefined,
        serverId
      ),
    [openCliLoginModal, serverId]
  )
}
