import { useCallback } from 'react'
import { useGhCliStatus } from '@/services/gh-cli'
import { useGlabCliStatus } from '@/services/glab-cli'
import { useTeaCliStatus } from '@/services/tea-cli'
import { FORGE_CLIS, PROVIDER_CLI } from '@/services/forge-cli'
import { useUIStore } from '@/store/ui-store'
import type { GitProvider } from '@/types/provider'

/**
 * Login trigger for the CLI that serves `provider` (gh, glab, or tea).
 * glab and tea are only checked when the project uses their provider.
 */
export function useForgeLogin(provider: GitProvider) {
  const { data: ghStatus } = useGhCliStatus()
  const { data: glabStatus } = useGlabCliStatus({
    enabled: provider === 'gitlab',
  })
  const { data: teaStatus } = useTeaCliStatus({
    enabled: provider === 'gitea',
  })
  const status = { github: ghStatus, gitlab: glabStatus, gitea: teaStatus }[
    provider
  ]
  const cli = PROVIDER_CLI[provider]
  const openCliLoginModal = useUIStore(state => state.openCliLoginModal)

  // eslint-disable-next-line react-hooks/preserve-manual-memoization
  const triggerLogin = useCallback(() => {
    if (!status?.path) return
    openCliLoginModal(cli, status.path, FORGE_CLIS[cli].loginArgs)
  }, [cli, status?.path, openCliLoginModal])

  return { triggerLogin, isCliInstalled: !!status?.installed }
}
