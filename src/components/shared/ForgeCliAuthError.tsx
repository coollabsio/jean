import { LogIn, Download } from '@/components/icons/reicon'
import { useUIStore } from '@/store/ui-store'
import { providerLabels } from '@/services/git-provider'
import { forgeCliFor } from '@/services/forge-cli'
import type { GitProvider } from '@/types/provider'
import { IntegrationNotice } from './IntegrationNotice'

interface ForgeCliAuthErrorProps {
  provider: GitProvider
  onLogin: () => void
  isCliInstalled: boolean
}

/**
 * Shown when the provider's CLI (gh, glab, or tea) fails because it is not
 * installed or not signed in.
 */
export function ForgeCliAuthError({
  provider,
  onLogin,
  isCliInstalled,
}: ForgeCliAuthErrorProps) {
  const openPreferences = useUIStore(state => state.setPreferencesOpen)
  const labels = providerLabels(provider)
  const cliName = forgeCliFor(provider).name
  const items = `issues and ${labels.pullRequest.toLowerCase()}s`

  if (!isCliInstalled) {
    return (
      <IntegrationNotice
        icon={Download}
        title={`${cliName} not installed`}
        description={`Install the ${cliName} to access ${items}`}
        actionLabel="Open Settings"
        onAction={() => openPreferences(true)}
      />
    )
  }

  return (
    <IntegrationNotice
      icon={LogIn}
      title={`${cliName} not authenticated`}
      description={`Sign in to access ${items}`}
      actionLabel={labels.signIn}
      onAction={onLogin}
    />
  )
}
