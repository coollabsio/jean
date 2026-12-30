import { githubRepoFromUrl, type GitHubRemote } from '@/services/projects'
import type { GitProvider } from '@/types/provider'
import { normalizeRepoKey } from './repo-key'

/** A GitHub issue or pull request named by its web URL. */
export interface GitHubItemLink {
  /** `owner/name` */
  repo: string
  kind: 'issue' | 'pr'
  number: number
}

/** The URL form a forge link used. */
export type ForgeItemForm = 'github' | 'gitlab' | 'gitea' | 'issues'

/** A GitHub, GitLab or Gitea/Forgejo/Codeberg issue or PR named by its URL. */
export interface ForgeItemLink extends GitHubItemLink {
  /** Lowercase host, with a non-default port when the link has one. */
  host: string
  form: ForgeItemForm
}

const ITEM_PATH = /^\/([^/]+)\/([^/]+)\/(issues|pull)\/(\d+)(?:\/|$)/
const GITHUB_HOST = /^(www\.)?github\.com$/i
const GITLAB_ITEM_PATH =
  /^\/(.+?)\/-\/(issues|work_items|merge_requests)\/(\d+)(?:\/|$)/
const GITEA_ITEM_PATH = /^\/([^/]+)\/([^/]+)\/(issues|pulls)\/(\d+)(?:\/|$)/

/** Parse `https://github.com/owner/name/(issues|pull)/N[/...]`. */
export function parseGitHubItemUrl(url: string): GitHubItemLink | null {
  let parsed: URL
  try {
    parsed = new URL(url)
  } catch {
    return null
  }
  if (!GITHUB_HOST.test(parsed.hostname)) return null
  const match = ITEM_PATH.exec(parsed.pathname)
  if (!match) return null
  return {
    repo: `${match[1]}/${match[2]}`,
    kind: match[3] === 'pull' ? 'pr' : 'issue',
    number: Number(match[4]),
  }
}

function isRepoPath(path: string): boolean {
  const parts = path.split('/')
  return (
    parts.length >= 2 &&
    parts.every(
      part => part.length > 0 && part !== '.' && part !== '..' && part !== '-'
    )
  )
}

/**
 * Parse a GitHub, GitLab or Gitea/Forgejo/Codeberg item link. The link alone
 * cannot tell a self-hosted GitLab from a self-hosted Gitea; the menu matches
 * the returned host and form against the project's provider.
 */
export function parseForgeItemUrl(url: string): ForgeItemLink | null {
  let parsed: URL
  try {
    parsed = new URL(url)
  } catch {
    return null
  }
  if (GITHUB_HOST.test(parsed.hostname)) {
    const github = parseGitHubItemUrl(url)
    return github
      ? { ...github, host: parsed.host.toLowerCase(), form: 'github' }
      : null
  }
  if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') return null
  const host = parsed.host.toLowerCase()

  const gitlab = GITLAB_ITEM_PATH.exec(parsed.pathname)
  const gitlabRepo = gitlab?.[1]
  if (gitlab && gitlabRepo && isRepoPath(gitlabRepo)) {
    return {
      host,
      repo: gitlabRepo,
      kind: gitlab[2] === 'merge_requests' ? 'pr' : 'issue',
      number: Number(gitlab[3]),
      form: 'gitlab',
    }
  }

  const gitea = GITEA_ITEM_PATH.exec(parsed.pathname)
  const giteaRepo = gitea ? `${gitea[1]}/${gitea[2]}` : ''
  if (gitea && isRepoPath(giteaRepo)) {
    return {
      host,
      repo: giteaRepo,
      kind: gitea[3] === 'pulls' ? 'pr' : 'issue',
      number: Number(gitea[4]),
      form: gitea[3] === 'pulls' ? 'gitea' : 'issues',
    }
  }
  return null
}

/** Split a host (with an optional scheme or port) into hostname and port. */
function splitHost(raw: string): { hostname: string; port: string } | null {
  const trimmed = raw.trim()
  if (!trimmed) return null
  try {
    const parsed = new URL(
      /^[a-z][a-z0-9+.-]*:\/\//i.test(trimmed) ? trimmed : `https://${trimmed}`
    )
    if (!parsed.hostname) return null
    return { hostname: parsed.hostname.toLowerCase(), port: parsed.port }
  } catch {
    return null
  }
}

function httpURL(raw: string): URL | null {
  try {
    const parsed = new URL(raw.trim())
    return parsed.protocol === 'http:' || parsed.protocol === 'https:'
      ? parsed
      : null
  } catch {
    return null
  }
}

/**
 * The `repo` argument for forge commands about `link`: undefined when the
 * link belongs to the project's origin repository, a remote's `owner/name`
 * for another GitHub remote, or null when the link does not belong to the
 * project. GitLab and Gitea commands always read the origin repository, so
 * only links to the origin repository match those providers.
 */
export function forgeLinkRepoArg(
  link: ForgeItemLink,
  provider: GitProvider,
  host: string,
  remotes: GitHubRemote[]
): string | undefined | null {
  const linkHost = splitHost(link.host)
  if (!linkHost) return null

  // GitHub keeps its existing behavior: any matching remote, including
  // non-primary remotes, can serve as the repo argument.
  if (GITHUB_HOST.test(linkHost.hostname)) {
    return githubLinkRepoArg(link, remotes)
  }

  if (provider === 'gitlab') {
    if (link.form !== 'gitlab') return null
  } else if (provider === 'gitea') {
    if (link.form !== 'gitea' && link.form !== 'issues') return null
  } else {
    return null
  }

  const providerHost = splitHost(host)
  if (!providerHost || linkHost.hostname !== providerHost.hostname) return null

  const origin = remotes.find(remote => remote.name === 'origin')
  if (!origin) return null
  const originKey = normalizeRepoKey(origin.url)
  const linkKey = normalizeRepoKey(`https://${link.host}/${link.repo}`)
  if (
    !originKey ||
    !linkKey ||
    originKey.toLowerCase() !== linkKey.toLowerCase()
  ) {
    return null
  }

  const originPort = httpURL(origin.url)?.port ?? ''
  const expectedPort = providerHost.port || originPort
  if (expectedPort && linkHost.port !== expectedPort) return null
  return undefined
}

/**
 * The `repo` argument for GitHub commands about `link`: undefined when the
 * link is on the primary remote (origin, else the first), the remote's
 * `owner/name` for another remote, or null when no remote points at it.
 */
export function githubLinkRepoArg(
  link: GitHubItemLink,
  remotes: GitHubRemote[]
): string | undefined | null {
  const repos = remotes.map(remote => ({
    name: remote.name,
    repo: githubRepoFromUrl(remote.url),
  }))
  const primary = repos.find(r => r.name === 'origin') ?? repos[0]
  const match = repos.find(
    r => r.repo?.toLowerCase() === link.repo.toLowerCase()
  )
  if (!match?.repo) return null
  return match === primary ? undefined : match.repo
}
