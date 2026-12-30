import type { ReactNode } from 'react'
import { AlertCircle } from '@/components/icons/reicon'
import { Button } from '@/components/ui/button'
import { useForgeLogin } from '@/hooks/useForgeLogin'
import { SettingsTargetProvider } from '@/lib/settings-target'
import { isForgeCliAuthError } from '@/services/forge-cli'
import { providerLabels } from '@/services/git-provider'
import { isLinearAuthError } from '@/services/linear'
import { isOrbitAuthError } from '@/services/orbit'
import { isPlaneAuthError } from '@/services/plane'
import { isSentryAuthError } from '@/services/sentry'
import { useProjectsStore } from '@/store/projects-store'
import { useUIStore } from '@/store/ui-store'
import type { GitProvider } from '@/types/provider'
import { LOCAL_SERVER_ID } from '@/types/server-resource'
import {
  isTracker,
  type GitHubViewGroup,
  type GitHubViewTab,
  type TrackerKind,
} from './github-view-items'

const TRACKER_AUTH_ERROR: Record<TrackerKind, (error: unknown) => boolean> = {
  linear: isLinearAuthError,
  sentry: isSentryAuthError,
  plane: isPlaneAuthError,
  orbit: isOrbitAuthError,
}

const openIntegrations = () =>
  useUIStore.getState().openPreferencesPane('integrations')

interface GroupNoteProps {
  group: GitHubViewGroup
  tab: GitHubViewTab
  hasQuery: boolean
}

/** Why a project has no rows, or that its list is not complete. */
export function GroupNote({ group, tab, hasQuery }: GroupNoteProps) {
  const { error, entries, isLoading, hasMore } = group
  if (error) return <ErrorNote group={group} tab={tab} error={error} />
  if (isLoading) return null
  if (entries.length === 0)
    return (
      <Note>{hasQuery ? 'No items match your search' : 'No open items'}</Note>
    )
  if (hasMore && !hasQuery)
    return (
      <Note>Only the newest items are shown. Search to find older ones.</Note>
    )
  return null
}

function ErrorNote({
  group: { project, provider },
  tab,
  error,
}: {
  group: GitHubViewGroup
  tab: GitHubViewTab
  error: Error
}) {
  const message = String(error.message || error)
  if (isTracker(tab)) {
    if (!TRACKER_AUTH_ERROR[tab](error)) return <Note isError>{message}</Note>
    // The tracker is set up, but it refuses the key or the linked project.
    const isProjectLink =
      tab === 'sentry' && !message.toLowerCase().includes('auth token')
    return (
      <Note
        isError
        actionLabel={isProjectLink ? 'Project settings' : 'Open Integrations'}
        onAction={() =>
          isProjectLink
            ? useProjectsStore
                .getState()
                .openProjectSettings(project.id, 'integrations')
            : openIntegrations()
        }
      >
        {message}
      </Note>
    )
  }
  if (isForgeCliAuthError(provider, error))
    return (
      // The CLI and its login are on the server of the project.
      <SettingsTargetProvider serverId={project.serverId ?? LOCAL_SERVER_ID}>
        <SignInNote provider={provider} />
      </SettingsTargetProvider>
    )
  return <Note isError>{message}</Note>
}

function SignInNote({ provider }: { provider: GitProvider }) {
  const { triggerLogin } = useForgeLogin(provider)
  const { name, signIn } = providerLabels(provider)
  return (
    <Note isError actionLabel={signIn} onAction={triggerLogin}>
      You are not signed in to {name}
    </Note>
  )
}

/** The view hides what is not set up, and here that is everything. */
export function NoSourceNote() {
  return (
    <Note actionLabel="Open Integrations" onAction={openIntegrations}>
      These projects have no source of issues. Install the CLI of their git
      provider, or set up an integration.
    </Note>
  )
}

function Note({
  isError = false,
  actionLabel,
  onAction,
  children,
}: {
  isError?: boolean
  actionLabel?: string
  onAction?: () => void
  children: ReactNode
}) {
  return (
    <div className="flex min-h-8 items-center gap-2 px-2 py-1 text-xs text-muted-foreground">
      {isError && (
        <AlertCircle className="size-3.5 shrink-0 text-destructive" />
      )}
      <span className="min-w-0 break-words">{children}</span>
      {actionLabel && (
        <Button
          variant="outline"
          size="sm"
          className="h-6 shrink-0 px-2 text-xs"
          onClick={onAction}
        >
          {actionLabel}
        </Button>
      )}
    </div>
  )
}
