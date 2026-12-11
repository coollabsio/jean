export type GitProvider = 'github' | 'gitlab' | 'gitea' | 'custom'

type HostedProvider = Exclude<GitProvider, 'custom'>

const providerHosts: Record<HostedProvider, string> = {
  github: 'https://github.com',
  gitlab: 'https://gitlab.com',
  gitea: 'https://gitea.com',
}

/**
 * Removes a pasted provider host (`https://github.com/`, `git@github.com:`)
 * so the input keeps only `owner/repo`. Custom input stays unchanged.
 */
export function stripProviderHost(
  provider: GitProvider,
  value: string
): string {
  if (provider === 'custom') return value
  const host = new URL(providerHosts[provider]).hostname.replace(/\./g, '\\.')
  const prefix = new RegExp(
    `^\\s*(?:(?:https?|ssh|git)://)?(?:[^@/\\s]+@)?(?:www\\.)?${host}[/:]+`,
    'i'
  )
  return value.replace(prefix, '')
}

export function buildCloneUrl(provider: GitProvider, value: string): string {
  const repository = value.trim()
  if (provider === 'custom') return repository
  const path = stripProviderHost(provider, repository)
    .replace(/^\/+/, '')
    .replace(/\/+$/, '')
  return `${providerHosts[provider]}/${path}`
}

function trimTrailingSlash(url: string): string {
  return url.replace(/\/+$/, '')
}

/** Hostnames Jean treats as GitLab, including self-hosted `gitlab.example.com`. */
export function hostLooksLikeGitlab(host: string): boolean {
  const lower = host.trim().toLowerCase()
  return lower === 'gitlab.com' || lower.includes('gitlab')
}

export function webUrlLooksLikeGitlab(url: string): boolean {
  try {
    return hostLooksLikeGitlab(new URL(url).hostname)
  } catch {
    return false
  }
}

/** URL path segments for branches, issues, and pull requests per provider. */
const webPaths: Record<
  HostedProvider,
  { branch: string; issue: string; pullRequest: string }
> = {
  github: { branch: '/tree/', issue: '/issues/', pullRequest: '/pull/' },
  gitlab: {
    branch: '/-/tree/',
    issue: '/-/issues/',
    pullRequest: '/-/merge_requests/',
  },
  gitea: { branch: '/src/branch/', issue: '/issues/', pullRequest: '/pulls/' },
}

/**
 * The resolved provider picks the path style. Without one, a URL host that
 * looks like GitLab still gets GitLab paths; anything else gets GitHub paths.
 */
function webPathsFor(provider: GitProvider | undefined, url: string) {
  if (provider === 'gitlab' || provider === 'gitea') return webPaths[provider]
  if (webUrlLooksLikeGitlab(url)) return webPaths.gitlab
  return webUrlLooksLikeGitea(url) ? webPaths.gitea : webPaths.github
}

/** Hosts Jean treats as Gitea (matches DetectProviderFromURL in Go). */
function webUrlLooksLikeGitea(url: string): boolean {
  try {
    const host = new URL(url).hostname.toLowerCase()
    return ['gitea', 'forgejo', 'codeberg'].some(name => host.includes(name))
  } catch {
    return false
  }
}

/** `https://host/owner/repo`, keeping a nested GitLab group inside `owner`. */
export function hostedRepoWebUrl(
  host: string,
  owner: string,
  repo: string
): string {
  const bare = host
    .trim()
    .replace(/^https?:\/\//, '')
    .replace(/\/+$/, '')
  return `https://${bare}/${owner}/${repo}`
}

export function branchWebUrl(
  repoWebUrl: string,
  branch: string,
  provider?: GitProvider
): string {
  const base = trimTrailingSlash(repoWebUrl)
  return `${base}${webPathsFor(provider, repoWebUrl).branch}${branch}`
}

export function issueWebUrl(
  repoWebUrl: string,
  number: number,
  provider?: GitProvider
): string {
  const base = trimTrailingSlash(repoWebUrl)
  return `${base}${webPathsFor(provider, repoWebUrl).issue}${number}`
}

export function pullRequestWebUrl(
  repoWebUrl: string,
  number: number,
  provider?: GitProvider
): string {
  const base = trimTrailingSlash(repoWebUrl)
  return `${base}${webPathsFor(provider, repoWebUrl).pullRequest}${number}`
}
