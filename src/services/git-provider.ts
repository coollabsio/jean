/**
 * Git host provider resolution for the frontend.
 *
 * Wraps the `get_git_provider` command (which resolves a project's
 * provider from its `jean.json` + origin remote) and exposes provider-aware
 * labels so the UI can say "Merge Request" vs "Pull Request", pick the right
 * CLI-auth state, etc.
 */

import { queryOptions, useQuery } from '@tanstack/react-query'
import { invoke } from '@/lib/transport'
import { hasBackendTransport } from '@/lib/environment'
import type { GitProvider } from '@/types/provider'

export interface GitProviderInfo {
  provider: GitProvider
  host: string
}

/** Worktree or project that owns the path; routes to its Jean server. */
export interface GitProviderOwner {
  worktreeId?: string | null
  projectId?: string | null
}

export const gitProviderQueryKeys = {
  all: ['git-provider'] as const,
  forPath: (projectPath: string | null | undefined, owner: GitProviderOwner) =>
    [
      ...gitProviderQueryKeys.all,
      projectPath,
      owner.worktreeId ?? owner.projectId ?? '',
    ] as const,
}

/** Treats a provider this frontend does not know as GitHub. */
export function parseGitProviderInfo(info: GitProviderInfo): GitProviderInfo {
  return Object.hasOwn(PROVIDER_LABELS, info.provider)
    ? info
    : { ...info, provider: 'github' }
}

/**
 * Resolve a project's git host provider. Defaults to GitHub when unknown or
 * without a backend connection, matching the backend's fallback.
 */
export function gitProviderQueryOptions(
  projectPath: string | null | undefined,
  owner: GitProviderOwner
) {
  return queryOptions<GitProviderInfo>({
    queryKey: gitProviderQueryKeys.forPath(projectPath, owner),
    queryFn: async () => {
      if (!hasBackendTransport() || !projectPath) {
        return { provider: 'github', host: 'github.com' }
      }
      try {
        const info = await invoke<GitProviderInfo>('get_git_provider', {
          worktreeId: owner.worktreeId ?? undefined,
          projectId: owner.projectId ?? undefined,
          projectPath,
        })
        return parseGitProviderInfo(info)
      } catch {
        return { provider: 'github', host: 'github.com' }
      }
    },
    enabled: !!projectPath,
    staleTime: 1000 * 60 * 5,
    gcTime: 1000 * 60 * 30,
  })
}

export function useProjectGitProvider(
  projectPath: string | null | undefined,
  owner: GitProviderOwner
) {
  return useQuery(gitProviderQueryOptions(projectPath, owner))
}

/** Provider-specific wording and defaults used across issue/PR UI. */
export interface ProviderLabels {
  /** "GitHub" | "GitLab" | "Gitea" */
  name: string
  /** "Pull Request" | "Merge Request" */
  pullRequest: string
  /** "PR" | "MR" */
  pullRequestShort: string
  /** "PRs" | "MRs" */
  pullRequestsShort: string
  /** "Sign in to GitHub" | "Sign in to GitLab" | "Sign in to Gitea" */
  signIn: string
  /** Web host used when the project's host is unknown. */
  defaultHost: string
}

const PROVIDER_LABELS: Record<GitProvider, ProviderLabels> = {
  github: {
    name: 'GitHub',
    pullRequest: 'Pull Request',
    pullRequestShort: 'PR',
    pullRequestsShort: 'PRs',
    signIn: 'Sign in to GitHub',
    defaultHost: 'github.com',
  },
  gitlab: {
    name: 'GitLab',
    pullRequest: 'Merge Request',
    pullRequestShort: 'MR',
    pullRequestsShort: 'MRs',
    signIn: 'Sign in to GitLab',
    defaultHost: 'gitlab.com',
  },
  gitea: {
    name: 'Gitea',
    pullRequest: 'Pull Request',
    pullRequestShort: 'PR',
    pullRequestsShort: 'PRs',
    signIn: 'Sign in to Gitea',
    defaultHost: 'gitea.com',
  },
}

export function providerLabels(provider: GitProvider): ProviderLabels {
  return PROVIDER_LABELS[provider]
}
