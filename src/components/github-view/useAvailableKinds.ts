import { useMemo } from 'react'
import { useQueries, type UseQueryResult } from '@tanstack/react-query'
import { ghCliStatusQueryOptions } from '@/services/gh-cli'
import { gitProviderQueryOptions } from '@/services/git-provider'
import { glabCliStatusQueryOptions } from '@/services/glab-cli'
import { hasLinearAccess } from '@/services/linear'
import { hasOrbitAccess } from '@/services/orbit'
import { hasPlaneAccess } from '@/services/plane'
import { preferencesQueryOptions } from '@/services/preferences'
import { hasSentryAccess } from '@/services/sentry'
import { teaCliStatusQueryOptions } from '@/services/tea-cli'
import type { Project } from '@/types/projects'
import type { GitProvider } from '@/types/provider'
import { LOCAL_SERVER_ID } from '@/types/server-resource'
import {
  isGitHubOnly,
  type GitHubViewKind,
  type TrackerKind,
} from './github-view-items'

const CLI_STATUS_OPTIONS = {
  github: ghCliStatusQueryOptions,
  gitlab: glabCliStatusQueryOptions,
  gitea: teaCliStatusQueryOptions,
} satisfies Record<GitProvider, unknown>

const TRACKER_ACCESS = {
  linear: hasLinearAccess,
  sentry: hasSentryAccess,
  plane: hasPlaneAccess,
  orbit: hasOrbitAccess,
} satisfies Record<TrackerKind, unknown>

const combineData = <T>(results: UseQueryResult<T, Error>[]) =>
  results.map(result => result.data)

/**
 * What each project can list: items of a git provider need its CLI on the
 * server of the project, and a tracker needs its settings.
 */
export function useAvailableKinds(projects: Project[], enabled: boolean) {
  const providers = useQueries({
    queries: projects.map(project => ({
      ...gitProviderQueryOptions(project.path, { projectId: project.id }),
      enabled,
    })),
    combine: combineData,
  })
  const cliInstalled = useQueries({
    queries: projects.map((project, index) => {
      const provider = providers[index]?.provider
      return {
        ...CLI_STATUS_OPTIONS[provider ?? 'github'](project.serverId),
        enabled: enabled && provider !== undefined,
        select: (status: { installed: boolean }) => status.installed,
      }
    }),
    combine: combineData,
  })
  const preferences = useQueries({
    queries: projects.map(project => ({
      ...preferencesQueryOptions(project.serverId ?? LOCAL_SERVER_ID),
      enabled,
    })),
    combine: combineData,
  })

  return useMemo(
    () =>
      projects.map((project, index) => {
        const provider = providers[index]?.provider
        const isAvailable = (kind: GitHubViewKind): boolean => {
          switch (kind) {
            case 'linear':
            case 'sentry':
            case 'plane':
            case 'orbit':
              return TRACKER_ACCESS[kind](project, preferences[index])
            default:
              // Until the CLI check answers, the list shows that it loads.
              return (
                cliInstalled[index] !== false &&
                (!isGitHubOnly(kind) || provider === 'github')
              )
          }
        }
        return { provider: provider ?? ('github' as const), isAvailable }
      }),
    [cliInstalled, preferences, projects, providers]
  )
}
