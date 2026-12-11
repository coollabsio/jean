/**
 * The CLI that serves each git provider's issues and pull requests.
 *
 * `gh` serves GitHub, `glab` serves GitLab, `tea` serves Gitea (and
 * Forgejo/Codeberg). The backend routes the `github_*` issue/PR commands to
 * the provider's CLI; the frontend only needs each CLI's name, login command,
 * and auth-error shape.
 */

import { isGhAuthError } from '@/services/github'
import { isGlabAuthError } from '@/services/glab-cli'
import { isTeaAuthError } from '@/services/tea-cli'
import type { GitProvider } from '@/types/provider'

export type ForgeCli = 'gh' | 'glab' | 'tea'

export interface ForgeCliInfo {
  /** "GitHub CLI" | "GitLab CLI" | "Gitea CLI" */
  name: string
  provider: GitProvider
  /** Arguments that start the CLI's interactive login. */
  loginArgs: string[]
}

export const FORGE_CLIS: Record<ForgeCli, ForgeCliInfo> = {
  gh: {
    name: 'GitHub CLI',
    provider: 'github',
    loginArgs: ['auth', 'login'],
  },
  glab: {
    name: 'GitLab CLI',
    provider: 'gitlab',
    loginArgs: ['auth', 'login'],
  },
  tea: {
    name: 'Gitea CLI',
    provider: 'gitea',
    // tea prompts for the instance URL and an access token.
    loginArgs: ['login', 'add'],
  },
}

/** Display order: GitHub first, then GitLab and Gitea. */
export const FORGE_CLI_IDS: ForgeCli[] = ['gh', 'glab', 'tea']

export const PROVIDER_CLI: Record<GitProvider, ForgeCli> = {
  github: 'gh',
  gitlab: 'glab',
  gitea: 'tea',
}

export function isForgeCli(cli: string): cli is ForgeCli {
  return Object.hasOwn(FORGE_CLIS, cli)
}

export function forgeCliFor(provider: GitProvider): ForgeCliInfo {
  return FORGE_CLIS[PROVIDER_CLI[provider]]
}

/** Whether a command error means the provider's CLI is missing or signed out. */
export function isForgeCliAuthError(
  provider: GitProvider,
  error: unknown
): boolean {
  const checks = {
    github: isGhAuthError,
    gitlab: isGlabAuthError,
    gitea: isTeaAuthError,
  } satisfies Record<GitProvider, (error: unknown) => boolean>
  return checks[provider](error)
}
