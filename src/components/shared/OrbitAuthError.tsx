import { KeyRound } from '@/components/icons/reicon'
import { useUIStore } from '@/store/ui-store'
import { IntegrationNotice } from './IntegrationNotice'

/** Shown when the Orbit API token is missing, invalid, or has no access. */
export function OrbitAuthError() {
  const openPreferencesPane = useUIStore(state => state.openPreferencesPane)

  return (
    <IntegrationNotice
      icon={KeyRound}
      title="Orbit access is not configured"
      description={
        <>
          Add an Orbit API token in Settings &rarr; Integrations, and check that
          it can use the selected workspace and projects. Self-hosted Orbit also
          needs its instance URL.
        </>
      }
      actionLabel="Open Integrations"
      onAction={() => openPreferencesPane('integrations')}
    />
  )
}
