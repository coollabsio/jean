import {
  queryOptions,
  useInfiniteQuery,
  useMutation,
  useQuery,
  useQueryClient,
} from '@tanstack/react-query'
import { invoke } from '@/lib/transport'
import { logger } from '@/lib/logger'
import type {
  GitHubLabel,
  GitHubIssue,
  GitHubIssueDetail,
  GitHubIssueListResult,
  GitHubPullRequest,
  GitHubPullRequestDetail,
  IssueContext,
  LoadedIssueContext,
  LoadedPullRequestContext,
  PullRequestContext,
  AdvisoryContext,
  DependabotAlert,
  SecurityAlertContext,
  LoadedSecurityAlertContext,
  RepositoryAdvisory,
  LoadedAdvisoryContext,
  GitHubDiscussion,
  GitHubDiscussionPage,
  GitHubDiscussionDetail,
  LoadedDiscussionContext,
  AttachedSavedContext,
  WorkflowRunsResult,
} from '@/types/github'
import { isTauri } from './projects'

function getErrorMessage(error: unknown): string {
  if (!error) return ''
  return error instanceof Error ? error.message : String(error)
}

/**
 * GitHub CLI can suggest `gh auth login` for repositories whose remotes are
 * not hosted on a known GitHub host. Those are repository eligibility errors,
 * not authentication failures.
 */
export function isUnsupportedGitHubRepoError(error: unknown): boolean {
  const lower = getErrorMessage(error).toLowerCase()
  if (!lower) return false

  return (
    lower.includes('none of the git remotes configured') ||
    lower.includes('no git remotes found') ||
    lower.includes('known github host') ||
    lower.includes('not a github repository') ||
    lower.includes('remote url is not a github repository') ||
    lower.includes('could not resolve repository') ||
    lower.includes('not a git repository')
  )
}

/**
 * Check if an error is a GitHub CLI authentication or installation error.
 *
 * Repository eligibility errors (GitLab/no remote/unknown host) are explicitly
 * excluded even if the gh stderr suggests running `gh auth login`.
 */
export function isGhAuthError(error: unknown): boolean {
  if (!error || isUnsupportedGitHubRepoError(error)) return false
  const message = getErrorMessage(error)
  const lower = message.toLowerCase()

  return (
    lower.includes('github cli not authenticated') ||
    lower.includes('gh auth login') ||
    lower.includes('not logged into any github hosts') ||
    lower.includes('you are not logged into any github hosts') ||
    lower.includes('requires authentication') ||
    lower.includes('authentication required') ||
    lower.includes('bad credentials') ||
    lower.includes('the system cannot find the file specified')
  )
}

// Query keys for GitHub
export const githubQueryKeys = {
  all: ['github'] as const,
  labels: (projectPath: string) =>
    [...githubQueryKeys.all, 'labels', projectPath] as const,
  issues: (projectPath: string, state: string) =>
    [...githubQueryKeys.all, 'issues', projectPath, state] as const,
  issue: (projectPath: string, issueNumber: number, repo?: string) =>
    [
      ...githubQueryKeys.all,
      'issue',
      projectPath,
      issueNumber,
      repo ?? '',
    ] as const,
  loadedContexts: (sessionId: string, worktreeId?: string | null) =>
    worktreeId
      ? ([
          ...githubQueryKeys.all,
          'loaded-contexts',
          sessionId,
          worktreeId,
        ] as const)
      : ([...githubQueryKeys.all, 'loaded-contexts', sessionId] as const),
  prs: (projectPath: string, state: string) =>
    [...githubQueryKeys.all, 'prs', projectPath, state] as const,
  pr: (projectPath: string, prNumber: number, repo?: string) =>
    [...githubQueryKeys.all, 'pr', projectPath, prNumber, repo ?? ''] as const,
  loadedPrContexts: (sessionId: string, worktreeId?: string | null) =>
    worktreeId
      ? ([
          ...githubQueryKeys.all,
          'loaded-pr-contexts',
          sessionId,
          worktreeId,
        ] as const)
      : ([...githubQueryKeys.all, 'loaded-pr-contexts', sessionId] as const),
  attachedContexts: (sessionId: string) =>
    [...githubQueryKeys.all, 'attached-contexts', sessionId] as const,
  issueSearch: (projectPath: string, query: string) =>
    [...githubQueryKeys.all, 'issue-search', projectPath, query] as const,
  prSearch: (projectPath: string, query: string) =>
    [...githubQueryKeys.all, 'pr-search', projectPath, query] as const,
  issueByNumber: (projectPath: string, number: number) =>
    [...githubQueryKeys.all, 'issue-by-number', projectPath, number] as const,
  prByNumber: (projectPath: string, number: number) =>
    [...githubQueryKeys.all, 'pr-by-number', projectPath, number] as const,
  workflowRuns: (projectPath: string, branch?: string) =>
    [
      ...githubQueryKeys.all,
      'workflow-runs',
      projectPath,
      branch ?? '',
    ] as const,
  securityAlerts: (projectPath: string, state: string) =>
    [...githubQueryKeys.all, 'security-alerts', projectPath, state] as const,
  securityAlert: (projectPath: string, alertNumber: number) =>
    [
      ...githubQueryKeys.all,
      'security-alert',
      projectPath,
      alertNumber,
    ] as const,
  loadedSecurityContexts: (sessionId: string, worktreeId?: string | null) =>
    worktreeId
      ? ([
          ...githubQueryKeys.all,
          'loaded-security-contexts',
          sessionId,
          worktreeId,
        ] as const)
      : ([
          ...githubQueryKeys.all,
          'loaded-security-contexts',
          sessionId,
        ] as const),
  advisories: (projectPath: string, state: string) =>
    [...githubQueryKeys.all, 'advisories', projectPath, state] as const,
  advisory: (projectPath: string, ghsaId: string) =>
    [...githubQueryKeys.all, 'advisory', projectPath, ghsaId] as const,
  loadedAdvisoryContexts: (sessionId: string, worktreeId?: string | null) =>
    worktreeId
      ? ([
          ...githubQueryKeys.all,
          'loaded-advisory-contexts',
          sessionId,
          worktreeId,
        ] as const)
      : ([
          ...githubQueryKeys.all,
          'loaded-advisory-contexts',
          sessionId,
        ] as const),
  discussions: (projectPath: string, state: string) =>
    [...githubQueryKeys.all, 'discussions', projectPath, state] as const,
  discussionSearch: (projectPath: string, query: string) =>
    [...githubQueryKeys.all, 'discussion-search', projectPath, query] as const,
  discussion: (projectPath: string, discussionNumber: number) =>
    [
      ...githubQueryKeys.all,
      'discussion',
      projectPath,
      discussionNumber,
    ] as const,
  loadedDiscussionContexts: (sessionId: string, worktreeId?: string | null) =>
    worktreeId
      ? ([
          ...githubQueryKeys.all,
          'loaded-discussion-contexts',
          sessionId,
          worktreeId,
        ] as const)
      : ([
          ...githubQueryKeys.all,
          'loaded-discussion-contexts',
          sessionId,
        ] as const),
}

export function useGitHubLabels(
  projectPath: string | null,
  projectId: string | null | undefined,
  options?: { enabled?: boolean; staleTime?: number }
) {
  return useQuery({
    queryKey: githubQueryKeys.labels(projectPath ?? ''),
    queryFn: async (): Promise<GitHubLabel[]> => {
      if (!isTauri() || !projectPath) return []

      try {
        logger.debug('Fetching GitHub labels', { projectPath })
        return await invoke<GitHubLabel[]>('list_github_labels', {
          projectPath,
          projectId,
        })
      } catch (error) {
        logger.error('Failed to load GitHub labels', { error, projectPath })
        throw error
      }
    },
    enabled: (options?.enabled ?? true) && !!projectPath,
    staleTime: options?.staleTime ?? 1000 * 60 * 10,
    gcTime: 1000 * 60 * 30,
    retry: 1,
  })
}

/**
 * Hook to list GitHub issues for a project
 *
 * @param projectPath - Path to the git repository
 * @param state - Issue state: "open", "closed", or "all"
 */
export function githubIssuesQueryOptions(
  projectPath: string | null,
  state: 'open' | 'closed' | 'all' = 'open',
  options?: { enabled?: boolean; staleTime?: number; ownerId?: string }
) {
  return queryOptions({
    queryKey: [
      ...githubQueryKeys.issues(projectPath ?? '', state),
      options?.ownerId ?? '',
    ],
    queryFn: async (): Promise<GitHubIssueListResult> => {
      if (!isTauri() || !projectPath) {
        return { issues: [], totalCount: 0 }
      }

      try {
        logger.debug('Fetching GitHub issues', { projectPath, state })
        const result = await invoke<GitHubIssueListResult>(
          'list_github_issues',
          {
            projectPath,
            state,
            projectId: options?.ownerId,
          }
        )
        logger.info('GitHub issues loaded', {
          count: result.issues.length,
          totalCount: result.totalCount,
        })
        return result
      } catch (error) {
        logger.error('Failed to load GitHub issues', { error, projectPath })
        throw error
      }
    },
    enabled: (options?.enabled ?? true) && !!projectPath,
    staleTime: options?.staleTime ?? 1000 * 60 * 2, // default 2 minutes
    gcTime: 1000 * 60 * 10, // 10 minutes
    retry: 1, // Only retry once for API errors
  })
}

export function useGitHubIssues(
  ...args: Parameters<typeof githubIssuesQueryOptions>
) {
  return useQuery(githubIssuesQueryOptions(...args))
}

/**
 * Hook to get detailed information about a specific GitHub issue
 *
 * @param projectPath - Path to the git repository
 * @param issueNumber - Issue number to fetch
 */
export function useGitHubIssue(
  projectPath: string | null,
  projectId: string | null | undefined,
  issueNumber: number | null,
  repo?: string | null
) {
  return useQuery({
    queryKey: githubQueryKeys.issue(
      projectPath ?? '',
      issueNumber ?? 0,
      repo ?? undefined
    ),
    queryFn: async (): Promise<GitHubIssueDetail> => {
      if (!isTauri() || !projectPath || !issueNumber) {
        throw new Error('Missing required parameters')
      }

      try {
        logger.debug('Fetching GitHub issue details', {
          projectPath,
          issueNumber,
          repo,
        })
        const issue = await invoke<GitHubIssueDetail>('get_github_issue', {
          projectPath,
          projectId,
          issueNumber,
          ...(repo ? { repo } : {}),
        })
        logger.info('GitHub issue loaded', {
          number: issue.number,
          title: issue.title,
        })
        return issue
      } catch (error) {
        logger.error('Failed to load GitHub issue', {
          error,
          projectPath,
          issueNumber,
        })
        throw error
      }
    },
    enabled: !!projectPath && !!issueNumber,
    staleTime: 1000 * 60 * 5, // 5 minutes
    gcTime: 1000 * 60 * 15, // 15 minutes
  })
}

interface AddGitHubCommentArgs {
  projectPath: string
  projectId: string | null | undefined
  kind: 'issue' | 'pr'
  number: number
  body: string
  repo?: string
}

/** Comment on an issue or PR as the `gh` user, then refetch the item. */
export function useAddGitHubComment() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: ({ repo, ...args }: AddGitHubCommentArgs) =>
      invoke<null>('add_github_comment', {
        ...args,
        ...(repo ? { repo } : {}),
      }),
    onSuccess: (_, { kind, projectPath, number, repo }) =>
      queryClient.invalidateQueries({
        queryKey:
          kind === 'issue'
            ? githubQueryKeys.issue(projectPath, number, repo)
            : githubQueryKeys.pr(projectPath, number, repo),
      }),
  })
}

const NEW_ISSUE_CUTOFF_MS = 24 * 60 * 60 * 1000

/** Check if an issue was created within the last 24 hours */
export function isNewIssue(createdAt: string): boolean {
  return Date.now() - new Date(createdAt).getTime() < NEW_ISSUE_CUTOFF_MS
}

/** Count issues created within the last 24 hours */
export function countNewIssues(issues: GitHubIssue[]): number {
  const cutoff = Date.now() - NEW_ISSUE_CUTOFF_MS
  return issues.filter(i => new Date(i.createdAt).getTime() > cutoff).length
}

/**
 * Filter issues by search query (number, title, or body)
 *
 * Used for local filtering in the modal component
 */

/**
 * Parse a search query for `label:"name"` directives.
 * Returns required labels (all must match) and the remaining free-text query.
 *
 * Examples:
 *   'label:"bug" crash'  → { labels: ['bug'], textQuery: 'crash' }
 *   'label:"bug" label:"high priority"' → { labels: ['bug', 'high priority'], textQuery: '' }
 */
export function parseLabelQuery(query: string): {
  labels: string[]
  textQuery: string
} {
  const labels: string[] = []
  const textQuery = query
    .replace(/label:"([^"]+)"/gi, (_, name) => {
      labels.push(name.toLowerCase())
      return ''
    })
    .replace(/\s+/g, ' ')
    .trim()
  return { labels, textQuery }
}

export function filterIssues(
  issues: GitHubIssue[],
  query: string
): GitHubIssue[] {
  if (!query.trim()) {
    return issues
  }

  const { labels, textQuery } = parseLabelQuery(query)
  const lowerQuery = textQuery.toLowerCase()

  return issues.filter(issue => {
    // All specified labels must be present
    if (labels.length > 0) {
      const issueLabels = issue.labels.map(l => l.name.toLowerCase())
      if (!labels.every(l => issueLabels.some(il => il.includes(l)))) {
        return false
      }
    }

    // If no text query remains, label match is enough
    if (!lowerQuery) return true

    // Match by issue number (e.g., "123" or "#123")
    const numberQuery = lowerQuery.replace(/^#/, '')
    if (issue.number.toString().includes(numberQuery)) {
      return true
    }

    // Match by title
    if (issue.title.toLowerCase().includes(lowerQuery)) {
      return true
    }

    // Match by body
    if (issue.body?.toLowerCase().includes(lowerQuery)) {
      return true
    }

    // Match by label name
    if (issue.labels.some(l => l.name.toLowerCase().includes(lowerQuery))) {
      return true
    }

    if (issue.repo?.toLowerCase().includes(lowerQuery)) {
      return true
    }
    if (issue.remote?.toLowerCase().includes(lowerQuery)) {
      return true
    }

    return false
  })
}

/**
 * Hook to search GitHub issues using GitHub's search API
 *
 * Queries GitHub directly via `gh issue list --search`, which finds
 * issues beyond the default list limit of 100.
 *
 * @param projectPath - Path to the git repository
 * @param query - Search query (should be debounced by caller)
 */
export function useSearchGitHubIssues(
  projectPath: string | null,
  projectId: string | null | undefined,
  query: string
) {
  return useQuery({
    queryKey: githubQueryKeys.issueSearch(projectPath ?? '', query),
    queryFn: async (): Promise<GitHubIssue[]> => {
      if (!isTauri() || !projectPath || !query) {
        return []
      }

      try {
        logger.debug('Searching GitHub issues', { projectPath, query })
        const issues = await invoke<GitHubIssue[]>('search_github_issues', {
          projectPath,
          projectId,
          query,
        })
        logger.info('GitHub issue search results', {
          count: issues.length,
          query,
        })
        return issues
      } catch (error) {
        logger.error('Failed to search GitHub issues', {
          error,
          projectPath,
          query,
        })
        throw error
      }
    },
    enabled: !!projectPath && query.length >= 2,
    staleTime: 1000 * 30, // 30 seconds
    gcTime: 1000 * 60 * 5, // 5 minutes
    retry: 0,
  })
}

/**
 * Hook to list loaded issue contexts for a session
 *
 * @param sessionId - The session ID
 */
export function useLoadedIssueContexts(
  sessionId: string | null,
  worktreeId?: string | null
) {
  return useQuery({
    queryKey: githubQueryKeys.loadedContexts(sessionId ?? '', worktreeId),
    queryFn: async (): Promise<LoadedIssueContext[]> => {
      if (!isTauri() || !sessionId) {
        return []
      }

      try {
        logger.debug('Fetching loaded issue contexts', { sessionId })
        const contexts = await invoke<LoadedIssueContext[]>(
          'list_loaded_issue_contexts',
          {
            sessionId,
            worktreeId: worktreeId ?? undefined,
          }
        )
        logger.info('Loaded issue contexts fetched', { count: contexts.length })
        return contexts
      } catch (error) {
        logger.error('Failed to load issue contexts', { error, sessionId })
        throw error
      }
    },
    enabled: !!sessionId,
    staleTime: 1000 * 60, // 1 minute
    gcTime: 1000 * 60 * 5, // 5 minutes
  })
}

/**
 * Load issue context for a session (fetch from GitHub and save)
 */
export async function loadIssueContext(
  sessionId: string,
  issueNumber: number,
  projectPath: string
): Promise<LoadedIssueContext> {
  return invoke<LoadedIssueContext>('load_issue_context', {
    sessionId,
    issueNumber,
    projectPath,
  })
}

/**
 * Remove a loaded issue context from a session
 */
export async function removeIssueContext(
  sessionId: string,
  issueNumber: number,
  projectPath: string,
  worktreeId?: string | null
): Promise<void> {
  return invoke('remove_issue_context', {
    sessionId,
    issueNumber,
    projectPath,
    worktreeId,
  })
}

// =============================================================================
// GitHub Pull Request Hooks and Functions
// =============================================================================

/**
 * Hook to list GitHub pull requests for a project
 *
 * @param projectPath - Path to the git repository
 * @param state - PR state: "open", "closed", "merged", or "all"
 */
export function githubPRsQueryOptions(
  projectPath: string | null,
  state: 'open' | 'closed' | 'merged' | 'all' = 'open',
  options?: { enabled?: boolean; staleTime?: number; ownerId?: string }
) {
  return queryOptions({
    queryKey: [
      ...githubQueryKeys.prs(projectPath ?? '', state),
      options?.ownerId ?? '',
    ],
    queryFn: async (): Promise<GitHubPullRequest[]> => {
      if (!isTauri() || !projectPath) {
        return []
      }

      try {
        logger.debug('Fetching GitHub PRs', { projectPath, state })
        const prs = await invoke<GitHubPullRequest[]>('list_github_prs', {
          projectPath,
          state,
          projectId: options?.ownerId,
        })
        logger.info('GitHub PRs loaded', { count: prs.length })
        return prs
      } catch (error) {
        logger.error('Failed to load GitHub PRs', { error, projectPath })
        throw error
      }
    },
    enabled: (options?.enabled ?? true) && !!projectPath,
    staleTime: options?.staleTime ?? 1000 * 60 * 2, // default 2 minutes
    gcTime: 1000 * 60 * 10, // 10 minutes
    retry: 1, // Only retry once for API errors
  })
}

export function useGitHubPRs(
  ...args: Parameters<typeof githubPRsQueryOptions>
) {
  return useQuery(githubPRsQueryOptions(...args))
}

/**
 * Hook to get detailed information about a specific GitHub PR
 *
 * @param projectPath - Path to the git repository
 * @param prNumber - PR number to fetch
 */
export function useGitHubPR(
  projectPath: string | null,
  projectId: string | null | undefined,
  prNumber: number | null,
  repo?: string | null
) {
  return useQuery({
    queryKey: githubQueryKeys.pr(
      projectPath ?? '',
      prNumber ?? 0,
      repo ?? undefined
    ),
    queryFn: async (): Promise<GitHubPullRequestDetail> => {
      if (!isTauri() || !projectPath || !prNumber) {
        throw new Error('Missing required parameters')
      }

      try {
        logger.debug('Fetching GitHub PR details', {
          projectPath,
          prNumber,
          repo,
        })
        const pr = await invoke<GitHubPullRequestDetail>('get_github_pr', {
          projectPath,
          projectId,
          prNumber,
          ...(repo ? { repo } : {}),
        })
        logger.info('GitHub PR loaded', { number: pr.number, title: pr.title })
        return pr
      } catch (error) {
        logger.error('Failed to load GitHub PR', {
          error,
          projectPath,
          prNumber,
        })
        throw error
      }
    },
    enabled: !!projectPath && !!prNumber,
    staleTime: 1000 * 60 * 5, // 5 minutes
    gcTime: 1000 * 60 * 15, // 15 minutes
  })
}

/**
 * Hook to list loaded PR contexts for a session
 *
 * @param sessionId - The session ID
 */
export function useLoadedPRContexts(
  sessionId: string | null,
  worktreeId?: string | null
) {
  return useQuery({
    queryKey: githubQueryKeys.loadedPrContexts(sessionId ?? '', worktreeId),
    queryFn: async (): Promise<LoadedPullRequestContext[]> => {
      if (!isTauri() || !sessionId) {
        return []
      }

      try {
        logger.debug('Fetching loaded PR contexts', { sessionId })
        const contexts = await invoke<LoadedPullRequestContext[]>(
          'list_loaded_pr_contexts',
          {
            sessionId,
            worktreeId: worktreeId ?? undefined,
          }
        )
        logger.info('Loaded PR contexts fetched', { count: contexts.length })
        return contexts
      } catch (error) {
        logger.error('Failed to load PR contexts', { error, sessionId })
        throw error
      }
    },
    enabled: !!sessionId,
    staleTime: 1000 * 60, // 1 minute
    gcTime: 1000 * 60 * 5, // 5 minutes
  })
}

/**
 * Fetch an issue with its comments as the context for a new worktree
 */
export async function fetchIssueContext(
  projectPath: string,
  projectId: string,
  issue: Pick<GitHubIssue, 'number' | 'repo'>
): Promise<IssueContext> {
  const repoArgs = issue.repo ? { repo: issue.repo } : {}
  const issueDetail = await invoke<GitHubIssueDetail>('get_github_issue', {
    projectPath,
    projectId,
    issueNumber: issue.number,
    ...repoArgs,
  })

  return {
    number: issueDetail.number,
    title: issueDetail.title,
    body: issueDetail.body,
    comments: (issueDetail.comments ?? []).flatMap(c =>
      c && c.createdAt && c.author
        ? [
            {
              body: c.body ?? '',
              author: { login: c.author.login ?? '' },
              createdAt: c.createdAt,
            },
          ]
        : []
    ),
    ...repoArgs,
  }
}

/**
 * Fetch a PR with its comments and reviews as the context for a new worktree
 */
export async function fetchPullRequestContext(
  projectPath: string,
  projectId: string,
  pr: Pick<GitHubPullRequest, 'number' | 'repo'>
): Promise<PullRequestContext> {
  const repoArgs = pr.repo ? { repo: pr.repo } : {}
  const prDetail = await invoke<
    GitHubPullRequest & {
      comments: {
        body: string
        author: { login: string }
        createdAt: string
      }[]
      reviews: {
        body: string
        state: string
        author: { login: string }
        submittedAt?: string
      }[]
    }
  >('get_github_pr', {
    projectPath,
    projectId,
    prNumber: pr.number,
    ...repoArgs,
  })

  return {
    number: prDetail.number,
    title: prDetail.title,
    body: prDetail.body,
    headRefName: prDetail.headRefName,
    baseRefName: prDetail.baseRefName,
    comments: (prDetail.comments ?? []).flatMap(c =>
      c && c.createdAt && c.author
        ? [
            {
              body: c.body ?? '',
              author: { login: c.author.login ?? '' },
              createdAt: c.createdAt,
            },
          ]
        : []
    ),
    reviews: (prDetail.reviews ?? []).flatMap(r =>
      r && r.author
        ? [
            {
              body: r.body ?? '',
              state: r.state,
              author: { login: r.author.login ?? '' },
              submittedAt: r.submittedAt,
            },
          ]
        : []
    ),
    ...repoArgs,
  }
}

/** Fetch a Dependabot alert as the context for a new worktree */
export async function fetchSecurityAlertContext(
  projectPath: string,
  projectId: string,
  alertNumber: number
): Promise<SecurityAlertContext> {
  const alert = await invoke<DependabotAlert>('get_dependabot_alert', {
    projectPath,
    projectId,
    alertNumber,
  })
  return {
    number: alert.number,
    packageName: alert.packageName,
    packageEcosystem: alert.packageEcosystem,
    severity: alert.severity,
    summary: alert.summary,
    description: alert.description,
    ghsaId: alert.ghsaId,
    cveId: alert.cveId,
    manifestPath: alert.manifestPath,
    htmlUrl: alert.htmlUrl,
  }
}

/** Fetch a repository advisory as the context for a new worktree */
export async function fetchAdvisoryContext(
  projectPath: string,
  projectId: string,
  ghsaId: string
): Promise<AdvisoryContext> {
  const advisory = await invoke<RepositoryAdvisory>('get_repository_advisory', {
    projectPath,
    projectId,
    ghsaId,
  })
  return {
    ghsaId: advisory.ghsaId,
    severity: advisory.severity,
    summary: advisory.summary,
    description: advisory.description,
    cveId: advisory.cveId,
    vulnerabilities: advisory.vulnerabilities.map(v => ({
      packageName: v.packageName,
      packageEcosystem: v.packageEcosystem,
      vulnerableVersionRange: v.vulnerableVersionRange,
      patchedVersions: v.patchedVersions,
    })),
    htmlUrl: advisory.htmlUrl,
  }
}

/**
 * Load PR context for a session (fetch from GitHub and save)
 */
export async function loadPRContext(
  sessionId: string,
  prNumber: number,
  projectPath: string
): Promise<LoadedPullRequestContext> {
  return invoke<LoadedPullRequestContext>('load_pr_context', {
    sessionId,
    prNumber,
    projectPath,
  })
}

/**
 * Remove a loaded PR context from a session
 */
export async function removePRContext(
  sessionId: string,
  prNumber: number,
  projectPath: string
): Promise<void> {
  return invoke('remove_pr_context', {
    sessionId,
    prNumber,
    projectPath,
  })
}

/**
 * Filter PRs by search query (number, title, or body)
 *
 * Used for local filtering in the modal component
 */
export function filterPRs(
  prs: GitHubPullRequest[],
  query: string
): GitHubPullRequest[] {
  if (!query.trim()) {
    return prs
  }

  const { labels, textQuery } = parseLabelQuery(query)
  const lowerQuery = textQuery.toLowerCase()

  return prs.filter(pr => {
    // All specified labels must be present
    if (labels.length > 0) {
      const prLabels = pr.labels.map(l => l.name.toLowerCase())
      if (!labels.every(l => prLabels.some(pl => pl.includes(l)))) {
        return false
      }
    }

    // If no text query remains, label match is enough
    if (!lowerQuery) return true

    // Match by PR number (e.g., "123" or "#123")
    const numberQuery = lowerQuery.replace(/^#/, '')
    if (pr.number.toString().includes(numberQuery)) {
      return true
    }

    // Match by title
    if (pr.title.toLowerCase().includes(lowerQuery)) {
      return true
    }

    // Match by body
    if (pr.body?.toLowerCase().includes(lowerQuery)) {
      return true
    }

    // Match by branch name
    if (pr.headRefName.toLowerCase().includes(lowerQuery)) {
      return true
    }

    // Match by label name
    if (pr.labels.some(l => l.name.toLowerCase().includes(lowerQuery))) {
      return true
    }

    if (pr.repo?.toLowerCase().includes(lowerQuery)) {
      return true
    }
    if (pr.remote?.toLowerCase().includes(lowerQuery)) {
      return true
    }

    return false
  })
}

/**
 * Hook to search GitHub PRs using GitHub's search API
 *
 * Queries GitHub directly via `gh pr list --search`, which finds
 * PRs beyond the default list limit of 100.
 *
 * @param projectPath - Path to the git repository
 * @param query - Search query (should be debounced by caller)
 */
export function useSearchGitHubPRs(
  projectPath: string | null,
  projectId: string | null | undefined,
  query: string
) {
  return useQuery({
    queryKey: githubQueryKeys.prSearch(projectPath ?? '', query),
    queryFn: async (): Promise<GitHubPullRequest[]> => {
      if (!isTauri() || !projectPath || !query) {
        return []
      }

      try {
        logger.debug('Searching GitHub PRs', { projectPath, query })
        const prs = await invoke<GitHubPullRequest[]>('search_github_prs', {
          projectPath,
          projectId,
          query,
        })
        logger.info('GitHub PR search results', { count: prs.length, query })
        return prs
      } catch (error) {
        logger.error('Failed to search GitHub PRs', {
          error,
          projectPath,
          query,
        })
        throw error
      }
    },
    enabled: !!projectPath && query.length >= 2,
    staleTime: 1000 * 30, // 30 seconds
    gcTime: 1000 * 60 * 5, // 5 minutes
    retry: 0,
  })
}

interface NumberedGitHubItem {
  number: number
  repo?: string | null
}

/** Keeps issue/PR #12 on two repositories distinct. */
export function githubItemKey(item: NumberedGitHubItem): string {
  const repo = item.repo?.trim()
  return repo ? `${repo}#${item.number}` : `#${item.number}`
}

/**
 * Merge local-filtered results with remote search results.
 * Items are distinct by repository and number, so the same number on two
 * remotes is kept. Local results appear first.
 */
export function mergeWithSearchResults<T extends NumberedGitHubItem>(
  localResults: T[],
  searchResults: T[] | undefined
): T[] {
  if (!searchResults?.length) return localResults

  const localKeys = new Set(localResults.map(githubItemKey))
  const remoteOnly = searchResults.filter(
    item => !localKeys.has(githubItemKey(item))
  )

  if (remoteOnly.length === 0) return localResults
  return [...localResults, ...remoteOnly]
}

/**
 * Parse a search query as a GitHub item number.
 * Accepts "123" or "#123", returns the number or null.
 */
export function parseItemNumber(query: string): number | null {
  const trimmed = query.trim().replace(/^#/, '')
  if (!trimmed || !/^\d+$/.test(trimmed)) return null
  const num = parseInt(trimmed, 10)
  return num > 0 ? num : null
}

/**
 * Prepend exact-match items, deduplicating by repository and number.
 */
export function prependExactMatches<T extends NumberedGitHubItem>(
  items: T[],
  exactMatches: T[] | undefined | null
): T[] {
  if (!exactMatches?.length) return items
  const exactKeys = new Set(exactMatches.map(githubItemKey))
  return [
    ...exactMatches,
    ...items.filter(item => !exactKeys.has(githubItemKey(item))),
  ]
}

/**
 * Prepend an exact-match item to an array, deduplicating by repository and number.
 */
export function prependExactMatch<T extends NumberedGitHubItem>(
  items: T[],
  exactMatch: T | undefined | null
): T[] {
  return prependExactMatches(items, exactMatch ? [exactMatch] : [])
}

/**
 * Hook to fetch a single GitHub issue by exact number.
 * Returns the same GitHubIssue type as list_github_issues.
 */
/**
 * Exact-number lookup across every linked GitHub repository.
 * The same number on two remotes is returned as two issues.
 */
export function useListGitHubIssuesByNumber(
  projectPath: string | null,
  projectId: string | null | undefined,
  query: string
) {
  const itemNumber = parseItemNumber(query)
  return useQuery({
    queryKey: [
      ...githubQueryKeys.issueByNumber(projectPath ?? '', itemNumber ?? 0),
      'all-remotes',
    ],
    queryFn: async (): Promise<GitHubIssue[]> => {
      if (!isTauri() || !projectPath || !itemNumber) return []
      try {
        return await invoke<GitHubIssue[]>('list_github_issues_by_number', {
          projectPath,
          projectId,
          issueNumber: itemNumber,
        })
      } catch {
        return []
      }
    },
    enabled: !!projectPath && itemNumber !== null,
    staleTime: 1000 * 30,
    gcTime: 1000 * 60 * 5,
    retry: 0,
  })
}

export function useGetGitHubIssueByNumber(
  projectPath: string | null,
  projectId: string | null | undefined,
  query: string
) {
  const itemNumber = parseItemNumber(query)
  return useQuery({
    queryKey: githubQueryKeys.issueByNumber(projectPath ?? '', itemNumber ?? 0),
    queryFn: async (): Promise<GitHubIssue | null> => {
      if (!isTauri() || !projectPath || !itemNumber) return null
      try {
        return await invoke<GitHubIssue>('get_github_issue_by_number', {
          projectPath,
          projectId,
          issueNumber: itemNumber,
        })
      } catch {
        return null
      }
    },
    enabled: !!projectPath && itemNumber !== null,
    staleTime: 1000 * 30,
    gcTime: 1000 * 60 * 5,
    retry: 0,
  })
}

/**
 * Hook to fetch a single GitHub PR by exact number.
 * Returns the same GitHubPullRequest type as list_github_prs.
 */
/**
 * Exact-number lookup across every linked GitHub repository.
 * The same number on two remotes is returned as two pull requests.
 */
export function useListGitHubPRsByNumber(
  projectPath: string | null,
  projectId: string | null | undefined,
  query: string
) {
  const itemNumber = parseItemNumber(query)
  return useQuery({
    queryKey: [
      ...githubQueryKeys.prByNumber(projectPath ?? '', itemNumber ?? 0),
      'all-remotes',
    ],
    queryFn: async (): Promise<GitHubPullRequest[]> => {
      if (!isTauri() || !projectPath || !itemNumber) return []
      try {
        return await invoke<GitHubPullRequest[]>('list_github_prs_by_number', {
          projectPath,
          projectId,
          prNumber: itemNumber,
        })
      } catch {
        return []
      }
    },
    enabled: !!projectPath && itemNumber !== null,
    staleTime: 1000 * 30,
    gcTime: 1000 * 60 * 5,
    retry: 0,
  })
}

export function useGetGitHubPRByNumber(
  projectPath: string | null,
  projectId: string | null | undefined,
  query: string
) {
  const itemNumber = parseItemNumber(query)
  return useQuery({
    queryKey: githubQueryKeys.prByNumber(projectPath ?? '', itemNumber ?? 0),
    queryFn: async (): Promise<GitHubPullRequest | null> => {
      if (!isTauri() || !projectPath || !itemNumber) return null
      try {
        return await invoke<GitHubPullRequest>('get_github_pr_by_number', {
          projectPath,
          projectId,
          prNumber: itemNumber,
        })
      } catch {
        return null
      }
    },
    enabled: !!projectPath && itemNumber !== null,
    staleTime: 1000 * 30,
    gcTime: 1000 * 60 * 5,
    retry: 0,
  })
}

// =============================================================================
// GitHub Discussion Hooks and Functions
// =============================================================================

/**
 * Hook to list GitHub discussions for a project.
 * Returns an empty list when discussions are disabled for the repository.
 */
export function useGitHubDiscussions(
  projectPath: string | null,
  projectId: string | null | undefined,
  state: 'open' | 'closed' | 'all' = 'open',
  options?: { enabled?: boolean; staleTime?: number }
) {
  return useInfiniteQuery({
    queryKey: githubQueryKeys.discussions(projectPath ?? '', state),
    queryFn: async ({ pageParam }): Promise<GitHubDiscussionPage> => {
      if (!isTauri() || !projectPath) {
        return {
          discussions: [],
          totalCount: 0,
          endCursor: null,
          hasNextPage: false,
        }
      }

      try {
        logger.debug('Fetching GitHub discussions', { projectPath, state })
        const page = await invoke<GitHubDiscussionPage>(
          'list_github_discussions',
          { projectPath, projectId, state, after: pageParam }
        )
        logger.info('GitHub discussions loaded', {
          count: page.discussions.length,
          totalCount: page.totalCount,
        })
        return page
      } catch (error) {
        logger.error('Failed to load GitHub discussions', {
          error,
          projectPath,
        })
        throw error
      }
    },
    initialPageParam: null as string | null,
    getNextPageParam: lastPage =>
      lastPage.hasNextPage ? lastPage.endCursor : undefined,
    select: data => data.pages.flatMap(page => page.discussions),
    enabled: (options?.enabled ?? true) && !!projectPath,
    staleTime: options?.staleTime ?? 1000 * 60 * 2,
    gcTime: 1000 * 60 * 10,
    retry: 1,
  })
}

/**
 * Hook to search GitHub discussions remotely
 *
 * @param query - Search query (should be debounced by caller)
 */
export function useSearchGitHubDiscussions(
  projectPath: string | null,
  projectId: string | null | undefined,
  query: string
) {
  return useQuery({
    queryKey: githubQueryKeys.discussionSearch(projectPath ?? '', query),
    queryFn: async (): Promise<GitHubDiscussion[]> => {
      if (!isTauri() || !projectPath || !query) return []

      try {
        return await invoke<GitHubDiscussion[]>('search_github_discussions', {
          projectPath,
          projectId,
          query,
        })
      } catch (error) {
        logger.error('Failed to search GitHub discussions', {
          error,
          projectPath,
          query,
        })
        throw error
      }
    },
    enabled: !!projectPath && query.length >= 2,
    staleTime: 1000 * 30,
    gcTime: 1000 * 60 * 5,
    retry: 0,
  })
}

/**
 * Hook to fetch a single GitHub discussion by exact number ("123" or "#123").
 */
export function useGetGitHubDiscussionByNumber(
  projectPath: string | null,
  projectId: string | null | undefined,
  query: string
) {
  const itemNumber = parseItemNumber(query)
  return useQuery({
    queryKey: githubQueryKeys.discussion(projectPath ?? '', itemNumber ?? 0),
    queryFn: async (): Promise<GitHubDiscussionDetail | null> => {
      if (!isTauri() || !projectPath || !itemNumber) return null
      try {
        return await getGitHubDiscussion(projectPath, projectId, itemNumber)
      } catch {
        return null
      }
    },
    enabled: !!projectPath && itemNumber !== null,
    staleTime: 1000 * 30,
    gcTime: 1000 * 60 * 5,
    retry: 0,
  })
}

/**
 * Fetch a discussion with its full markdown content (including comments)
 */
export async function getGitHubDiscussion(
  projectPath: string,
  projectId: string | null | undefined,
  discussionNumber: number
): Promise<GitHubDiscussionDetail> {
  return invoke<GitHubDiscussionDetail>('get_github_discussion', {
    projectPath,
    projectId,
    discussionNumber,
  })
}

/**
 * Hook to list loaded discussion contexts for a session
 */
export function useLoadedDiscussionContexts(
  sessionId: string | null,
  worktreeId?: string | null
) {
  return useQuery({
    queryKey: githubQueryKeys.loadedDiscussionContexts(
      sessionId ?? '',
      worktreeId
    ),
    queryFn: async (): Promise<LoadedDiscussionContext[]> => {
      if (!isTauri() || !sessionId) return []

      try {
        return await invoke<LoadedDiscussionContext[]>(
          'list_loaded_discussion_contexts',
          { sessionId, worktreeId: worktreeId ?? undefined }
        )
      } catch (error) {
        logger.debug('Failed to load discussion contexts', {
          error,
          sessionId,
        })
        return []
      }
    },
    enabled: !!sessionId,
    staleTime: 1000 * 60,
    gcTime: 1000 * 60 * 5,
  })
}

/**
 * Load discussion context for a session (fetch from GitHub and save)
 */
export async function loadDiscussionContext(
  sessionId: string,
  discussionNumber: number,
  projectPath: string
): Promise<LoadedDiscussionContext> {
  return invoke<LoadedDiscussionContext>('load_discussion_context', {
    sessionId,
    discussionNumber,
    projectPath,
  })
}

/**
 * Remove a loaded discussion context from a session
 */
export async function removeDiscussionContext(
  sessionId: string,
  discussionNumber: number,
  projectPath: string
): Promise<void> {
  return invoke('remove_discussion_context', {
    sessionId,
    discussionNumber,
    projectPath,
  })
}

/**
 * Get the content of a loaded discussion context file
 */
export async function getDiscussionContextContent(
  sessionId: string,
  discussionNumber: number,
  projectPath: string
): Promise<string> {
  return invoke<string>('get_discussion_context_content', {
    sessionId,
    discussionNumber,
    projectPath,
  })
}

/**
 * Filter discussions by number, title, body, or category name
 */
export function filterDiscussions(
  discussions: GitHubDiscussion[],
  query: string
): GitHubDiscussion[] {
  const lowerQuery = query.trim().toLowerCase()
  if (!lowerQuery) return discussions

  const numberQuery = lowerQuery.replace(/^#/, '')
  return discussions.filter(
    discussion =>
      discussion.number.toString().includes(numberQuery) ||
      discussion.title.toLowerCase().includes(lowerQuery) ||
      discussion.body.toLowerCase().includes(lowerQuery) ||
      (discussion.category?.name.toLowerCase().includes(lowerQuery) ?? false)
  )
}

// =============================================================================
// Dependabot Alert / Security Hooks and Functions
// =============================================================================

/**
 * Hook to list Dependabot alerts for a project
 *
 * @param projectPath - Path to the git repository
 * @param state - Alert state filter: "open" or "all"
 */
export function dependabotAlertsQueryOptions(
  projectPath: string | null,
  projectId: string | null | undefined,
  state: 'open' | 'all' = 'open',
  options?: { enabled?: boolean; staleTime?: number }
) {
  return queryOptions({
    queryKey: [
      ...githubQueryKeys.securityAlerts(projectPath ?? '', state),
      projectId ?? '',
    ],
    queryFn: async (): Promise<DependabotAlert[]> => {
      if (!isTauri() || !projectPath) {
        return []
      }

      try {
        logger.debug('Fetching Dependabot alerts', { projectPath, state })
        const stateParam =
          state === 'all' ? 'open,dismissed,fixed,auto_dismissed' : state
        const alerts = await invoke<DependabotAlert[]>(
          'list_dependabot_alerts',
          {
            projectPath,
            projectId,
            state: stateParam,
          }
        )
        logger.info('Dependabot alerts loaded', { count: alerts.length })
        return alerts
      } catch (error) {
        // Auth errors should propagate so GhAuthError UI is shown
        if (isGhAuthError(error)) throw error
        // Other errors (permissions, feature not available) — treat as empty
        logger.debug('Dependabot alerts not available', {
          error,
          projectPath,
        })
        return []
      }
    },
    enabled: (options?.enabled ?? true) && !!projectPath,
    staleTime: options?.staleTime ?? 1000 * 60 * 2, // 2 minutes
    gcTime: 1000 * 60 * 10, // 10 minutes
    retry: 1,
  })
}

export function useDependabotAlerts(
  ...args: Parameters<typeof dependabotAlertsQueryOptions>
) {
  return useQuery(dependabotAlertsQueryOptions(...args))
}

/**
 * Hook to fetch a single Dependabot alert by number
 *
 * @param projectPath - The project path
 * @param alertNumber - The alert number, or null to skip
 */
export function useDependabotAlert(
  projectPath: string | null,
  projectId: string | null | undefined,
  alertNumber: number | null
) {
  return useQuery({
    queryKey: githubQueryKeys.securityAlert(
      projectPath ?? '',
      alertNumber ?? 0
    ),
    queryFn: async (): Promise<DependabotAlert> => {
      if (!isTauri() || !projectPath || !alertNumber) {
        throw new Error('Missing required parameters')
      }

      try {
        logger.debug('Fetching Dependabot alert', {
          projectPath,
          alertNumber,
        })
        const alert = await invoke<DependabotAlert>('get_dependabot_alert', {
          projectPath,
          projectId,
          alertNumber,
        })
        logger.info('Dependabot alert loaded', {
          number: alert.number,
          severity: alert.severity,
        })
        return alert
      } catch (error) {
        logger.error('Failed to load Dependabot alert', {
          error,
          projectPath,
          alertNumber,
        })
        throw error
      }
    },
    enabled: !!projectPath && !!alertNumber,
    staleTime: 1000 * 60 * 5, // 5 minutes
    gcTime: 1000 * 60 * 15, // 15 minutes
  })
}

/**
 * Hook to list loaded security alert contexts for a session
 */
export function useLoadedSecurityContexts(
  sessionId: string | null,
  worktreeId?: string | null
) {
  return useQuery({
    queryKey: githubQueryKeys.loadedSecurityContexts(
      sessionId ?? '',
      worktreeId
    ),
    queryFn: async (): Promise<LoadedSecurityAlertContext[]> => {
      if (!isTauri() || !sessionId) {
        return []
      }

      try {
        logger.debug('Fetching loaded security contexts', { sessionId })
        const contexts = await invoke<LoadedSecurityAlertContext[]>(
          'list_loaded_security_contexts',
          {
            sessionId,
            worktreeId: worktreeId ?? undefined,
          }
        )
        logger.info('Loaded security contexts fetched', {
          count: contexts.length,
        })
        return contexts
      } catch (error) {
        logger.debug('Failed to load security contexts', {
          error,
          sessionId,
        })
        return []
      }
    },
    enabled: !!sessionId,
    staleTime: 1000 * 60, // 1 minute
    gcTime: 1000 * 60 * 5, // 5 minutes
  })
}

/**
 * Load security alert context for a session (fetch from GitHub and save)
 */
export async function loadSecurityContext(
  sessionId: string,
  alertNumber: number,
  projectPath: string
): Promise<LoadedSecurityAlertContext> {
  return invoke<LoadedSecurityAlertContext>('load_security_alert_context', {
    sessionId,
    alertNumber,
    projectPath,
  })
}

/**
 * Remove a loaded security alert context from a session
 */
export async function removeSecurityContext(
  sessionId: string,
  alertNumber: number,
  projectPath: string
): Promise<void> {
  return invoke('remove_security_context', {
    sessionId,
    alertNumber,
    projectPath,
  })
}

/**
 * Get the content of a loaded security context file
 */
export async function getSecurityContextContent(
  sessionId: string,
  alertNumber: number,
  projectPath: string
): Promise<string> {
  return invoke<string>('get_security_context_content', {
    sessionId,
    alertNumber,
    projectPath,
  })
}

/**
 * Filter Dependabot alerts by search query
 */
export function filterSecurityAlerts(
  alerts: DependabotAlert[],
  query: string
): DependabotAlert[] {
  if (!query.trim()) return alerts

  const lowerQuery = query.toLowerCase().trim()

  return alerts.filter(alert => {
    const numberQuery = lowerQuery.replace(/^#/, '')
    if (alert.number.toString().includes(numberQuery)) return true
    if (alert.packageName.toLowerCase().includes(lowerQuery)) return true
    if (alert.summary.toLowerCase().includes(lowerQuery)) return true
    if (alert.ghsaId.toLowerCase().includes(lowerQuery)) return true
    if (alert.cveId?.toLowerCase().includes(lowerQuery)) return true
    if (alert.severity.toLowerCase().includes(lowerQuery)) return true
    return false
  })
}

// =============================================================================
// Repository Security Advisory Hooks and Functions
// =============================================================================

const ADVISORY_STATE_ORDER = ['triage', 'draft', 'published', 'closed']

/**
 * Sort advisories by workflow state: triage, draft, published, closed.
 * Keeps GitHub's order (newest first) inside each state.
 */
export function sortAdvisoriesByState(
  advisories: RepositoryAdvisory[]
): RepositoryAdvisory[] {
  const rank = (a: RepositoryAdvisory) => {
    const i = ADVISORY_STATE_ORDER.indexOf(a.state.toLowerCase())
    return i === -1 ? ADVISORY_STATE_ORDER.length : i
  }
  return [...advisories].sort((a, b) => rank(a) - rank(b))
}

/**
 * Hook to list repository security advisories for a project
 *
 * @param projectPath - Path to the git repository
 * @param state - Advisory state filter: "published" or "all"
 */
export function repositoryAdvisoriesQueryOptions(
  projectPath: string | null,
  projectId: string | null | undefined,
  state?: string,
  options?: { enabled?: boolean; staleTime?: number }
) {
  return queryOptions({
    queryKey: [
      ...githubQueryKeys.advisories(projectPath ?? '', state ?? 'all'),
      projectId ?? '',
    ],
    queryFn: async (): Promise<RepositoryAdvisory[]> => {
      if (!isTauri() || !projectPath) {
        return []
      }

      try {
        logger.debug('Fetching repository advisories', { projectPath, state })
        const advisories = await invoke<RepositoryAdvisory[]>(
          'list_repository_advisories',
          {
            projectPath,
            projectId,
            state: state ?? null,
          }
        )
        logger.info('Repository advisories loaded', {
          count: advisories.length,
        })
        return sortAdvisoriesByState(advisories)
      } catch (error) {
        // Auth errors should propagate so GhAuthError UI is shown
        if (isGhAuthError(error)) throw error
        // Other errors (permissions, feature not available) — treat as empty
        logger.debug('Repository advisories not available', {
          error,
          projectPath,
        })
        return []
      }
    },
    enabled: (options?.enabled ?? true) && !!projectPath,
    staleTime: options?.staleTime ?? 1000 * 60 * 2, // 2 minutes
    gcTime: 1000 * 60 * 10, // 10 minutes
    retry: 1,
  })
}

export function useRepositoryAdvisories(
  ...args: Parameters<typeof repositoryAdvisoriesQueryOptions>
) {
  return useQuery(repositoryAdvisoriesQueryOptions(...args))
}

/**
 * Hook to fetch a single repository advisory by GHSA ID
 *
 * @param projectPath - The project path
 * @param ghsaId - The GHSA ID, or null to skip
 */
export function useRepositoryAdvisory(
  projectPath: string | null,
  projectId: string | null | undefined,
  ghsaId: string | null
) {
  return useQuery({
    queryKey: githubQueryKeys.advisory(projectPath ?? '', ghsaId ?? ''),
    queryFn: async (): Promise<RepositoryAdvisory> => {
      if (!isTauri() || !projectPath || !ghsaId) {
        throw new Error('Missing required parameters')
      }

      try {
        logger.debug('Fetching repository advisory', { projectPath, ghsaId })
        const advisory = await invoke<RepositoryAdvisory>(
          'get_repository_advisory',
          {
            projectPath,
            projectId,
            ghsaId,
          }
        )
        logger.info('Repository advisory loaded', {
          ghsaId: advisory.ghsaId,
          severity: advisory.severity,
        })
        return advisory
      } catch (error) {
        logger.error('Failed to load repository advisory', {
          error,
          projectPath,
          ghsaId,
        })
        throw error
      }
    },
    enabled: !!projectPath && !!ghsaId,
    staleTime: 1000 * 60 * 5, // 5 minutes
  })
}

/**
 * Hook to list loaded advisory contexts for a session
 */
export function useLoadedAdvisoryContexts(
  sessionId: string | null,
  worktreeId?: string | null
) {
  return useQuery({
    queryKey: githubQueryKeys.loadedAdvisoryContexts(
      sessionId ?? '',
      worktreeId
    ),
    queryFn: async (): Promise<LoadedAdvisoryContext[]> => {
      if (!isTauri() || !sessionId) {
        return []
      }

      try {
        logger.debug('Fetching loaded advisory contexts', { sessionId })
        const contexts = await invoke<LoadedAdvisoryContext[]>(
          'list_loaded_advisory_contexts',
          {
            sessionId,
            worktreeId: worktreeId ?? undefined,
          }
        )
        logger.info('Loaded advisory contexts fetched', {
          count: contexts.length,
        })
        return contexts
      } catch (error) {
        logger.debug('Failed to load advisory contexts', {
          error,
          sessionId,
        })
        return []
      }
    },
    enabled: !!sessionId,
    staleTime: 1000 * 60, // 1 minute
    gcTime: 1000 * 60 * 5, // 5 minutes
  })
}

/**
 * Load advisory context for a session (fetch from GitHub and save)
 */
export async function loadAdvisoryContext(
  sessionId: string,
  ghsaId: string,
  projectPath: string
): Promise<LoadedAdvisoryContext> {
  return invoke<LoadedAdvisoryContext>('load_advisory_context', {
    sessionId,
    ghsaId,
    projectPath,
  })
}

/**
 * Remove a loaded advisory context from a session
 */
export async function removeAdvisoryContext(
  sessionId: string,
  ghsaId: string,
  projectPath: string
): Promise<void> {
  return invoke('remove_advisory_context', {
    sessionId,
    ghsaId,
    projectPath,
  })
}

/**
 * Get the content of a loaded advisory context file
 */
export async function getAdvisoryContextContent(
  sessionId: string,
  ghsaId: string,
  projectPath: string,
  worktreeId?: string | null
): Promise<string> {
  return invoke<string>('get_advisory_context_content', {
    sessionId,
    ghsaId,
    projectPath,
    worktreeId: worktreeId ?? undefined,
  })
}

/**
 * Filter repository advisories by search query
 */
export function filterAdvisories(
  advisories: RepositoryAdvisory[],
  query: string
): RepositoryAdvisory[] {
  if (!query.trim()) return advisories
  const lower = query.toLowerCase()
  return advisories.filter(
    a =>
      a.ghsaId.toLowerCase().includes(lower) ||
      (a.cveId && a.cveId.toLowerCase().includes(lower)) ||
      a.summary.toLowerCase().includes(lower) ||
      a.severity.toLowerCase().includes(lower) ||
      a.vulnerabilities.some(
        v =>
          v.packageName.toLowerCase().includes(lower) ||
          v.packageEcosystem.toLowerCase().includes(lower)
      )
  )
}

// =============================================================================
// GitHub Actions Workflow Runs
// =============================================================================

/**
 * Hook to list GitHub Actions workflow runs for a project
 *
 * @param projectPath - Path to the git repository
 * @param branch - Optional branch name to filter runs (for PR/worktree-specific views)
 */
export function useWorkflowRuns(
  projectPath: string | null,
  projectId: string | null | undefined,
  branch?: string,
  options?: { enabled?: boolean; staleTime?: number }
) {
  return useQuery({
    queryKey: githubQueryKeys.workflowRuns(projectPath ?? '', branch),
    queryFn: async (): Promise<WorkflowRunsResult> => {
      if (!isTauri() || !projectPath) {
        return { runs: [], failedCount: 0 }
      }

      try {
        logger.debug('Fetching workflow runs', { projectPath, branch })
        const result = await invoke<WorkflowRunsResult>('list_workflow_runs', {
          projectPath,
          projectId,
          branch: branch ?? null,
        })
        logger.info('Workflow runs loaded', {
          count: result.runs.length,
          failedCount: result.failedCount,
        })
        return result
      } catch (error) {
        logger.error('Failed to load workflow runs', { error, projectPath })
        throw error
      }
    },
    enabled: (options?.enabled ?? true) && !!projectPath,
    staleTime: options?.staleTime ?? 1000 * 60 * 3, // 3 minutes
    gcTime: 1000 * 60 * 10, // 10 minutes
    retry: 1,
  })
}

// =============================================================================
// Attached Saved Context Hooks and Functions
// =============================================================================

/**
 * Hook to list attached saved contexts for a session
 *
 * @param sessionId - The session ID
 */
export function useAttachedSavedContexts(sessionId: string | null) {
  return useQuery({
    queryKey: githubQueryKeys.attachedContexts(sessionId ?? ''),
    queryFn: async (): Promise<AttachedSavedContext[]> => {
      if (!isTauri() || !sessionId) {
        return []
      }

      try {
        logger.debug('Fetching attached saved contexts', { sessionId })
        const contexts = await invoke<AttachedSavedContext[]>(
          'list_attached_saved_contexts',
          {
            sessionId,
          }
        )
        logger.info('Attached saved contexts fetched', {
          count: contexts.length,
        })
        return contexts
      } catch (error) {
        logger.error('Failed to load attached saved contexts', {
          error,
          sessionId,
        })
        throw error
      }
    },
    enabled: !!sessionId,
    staleTime: 1000 * 60, // 1 minute
    gcTime: 1000 * 60 * 5, // 5 minutes
  })
}

/**
 * Attach a saved context to a session (copy file to session-specific location)
 */
export async function attachSavedContext(
  sessionId: string,
  sourcePath: string,
  slug: string
): Promise<AttachedSavedContext> {
  return invoke<AttachedSavedContext>('attach_saved_context', {
    sessionId,
    sourcePath,
    slug,
  })
}

/**
 * Inject a lightweight session reference (MCP pointer prompt) into another session.
 * Does not dump full message history — the agent uses Jean MCP to fetch on demand.
 */
export async function attachSessionReference(
  targetSessionId: string,
  sourceSessionId: string,
  sessionName: string,
  projectName: string,
  worktreeName: string
): Promise<AttachedSavedContext> {
  return invoke<AttachedSavedContext>('attach_session_reference', {
    targetSessionId,
    sourceSessionId,
    sessionName,
    projectName,
    worktreeName,
  })
}

/** Stable slug for a session-reference attachment (must match Rust `session_reference_slug`). */
export function sessionReferenceSlug(sourceSessionId: string): string {
  return `session-ref-${sourceSessionId}`
}

/**
 * Remove an attached saved context from a session
 */
export async function removeSavedContext(
  sessionId: string,
  slug: string
): Promise<void> {
  return invoke('remove_saved_context', {
    sessionId,
    slug,
  })
}

/**
 * Get the content of an attached saved context file
 */
export async function getSavedContextContent(
  sessionId: string,
  slug: string
): Promise<string> {
  return invoke<string>('get_saved_context_content', {
    sessionId,
    slug,
  })
}
