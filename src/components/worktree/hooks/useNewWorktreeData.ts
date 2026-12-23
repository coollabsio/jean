import { useMemo } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import {
  useGitHubIssues,
  useGitHubPRs,
  useSearchGitHubIssues,
  useSearchGitHubPRs,
  useListGitHubIssuesByNumber,
  useListGitHubPRsByNumber,
  prependExactMatches,
  useDependabotAlerts,
  useRepositoryAdvisories,
  useGitHubDiscussions,
  useSearchGitHubDiscussions,
  useGetGitHubDiscussionByNumber,
  filterIssues,
  filterDiscussions,
  filterPRs,
  filterSecurityAlerts,
  filterAdvisories,
  mergeWithSearchResults,
  prependExactMatch,
  parseItemNumber,
  isNewIssue,
} from '@/services/github'
import type { GitHubIssue, GitHubPullRequest } from '@/types/github'
import { groupByOrder } from '../group-by-order'
import {
  useLinearIssues,
  useSearchLinearIssues,
  filterLinearIssues,
} from '@/services/linear'
import {
  usePlaneWorkItems,
  useSearchPlaneWorkItems,
  filterPlaneWorkItems,
} from '@/services/plane'
import {
  useOrbitTasks,
  useSearchOrbitTasks,
  filterOrbitTasks,
} from '@/services/orbit'
import { filterSentryIssues, useSentryIssues } from '@/services/sentry'
import { useDebouncedValue } from '@/hooks/useDebouncedValue'
import {
  useProjects,
  useWorktrees,
  useCreateWorktree,
  useCreateBaseSession,
  useWorktreeBranches,
  useCreateWorktreeFromExistingBranch,
  useJeanConfig,
  useProjectRemotes,
} from '@/services/projects'
import { isBaseSession } from '@/types/projects'
import {
  distinctGitHubRepos,
  filterWorktreeBranches,
  primaryGitHubRemote,
  worktreeBaseBranchOption,
  worktreeBranchRemoteCount,
} from '@/lib/remote-worktree-sources'

const ISSUE_GROUPS = [
  { key: 'new', label: 'New' },
  { key: 'open', label: 'Open' },
  { key: 'closed', label: 'Closed' },
] as const

const PR_GROUPS = [
  { key: 'open', label: 'Open' },
  { key: 'draft', label: 'Draft' },
  { key: 'merged', label: 'Merged' },
  { key: 'closed', label: 'Closed' },
] as const

function issueGroupKey(issue: GitHubIssue) {
  if (issue.state !== 'OPEN') return 'closed'
  return isNewIssue(issue.created_at) ? 'new' : 'open'
}

function prGroupKey(pr: GitHubPullRequest) {
  if (pr.state === 'MERGED') return 'merged'
  if (pr.state !== 'OPEN') return 'closed'
  return pr.isDraft ? 'draft' : 'open'
}

/**
 * Data for the new-session modal. `selectedProjectId` is the project the
 * worktree is created in: the "Run on" target, which can be another server's
 * copy of the selected project.
 */
export function useNewWorktreeData(
  selectedProjectId: string | null,
  searchQuery: string,
  includeClosed: boolean
) {
  const queryClient = useQueryClient()

  // Project data
  const { data: projects } = useProjects()
  const selectedProject = useMemo(
    () => projects?.find(p => p.id === selectedProjectId),
    [projects, selectedProjectId]
  )

  // Worktrees & base session
  const { data: worktrees } = useWorktrees(selectedProjectId)
  const hasBaseSession = useMemo(
    () => worktrees?.some(w => isBaseSession(w)) ?? false,
    [worktrees]
  )
  const baseSession = useMemo(
    () => worktrees?.find(w => isBaseSession(w)),
    [worktrees]
  )

  // GitHub issues
  const issueState = includeClosed ? 'all' : 'open'
  const {
    data: issueResult,
    isLoading: isLoadingIssues,
    isFetching: isRefetchingIssues,
    error: issuesError,
    refetch: refetchIssues,
  } = useGitHubIssues(selectedProject?.path ?? null, issueState, {
    ownerId: selectedProjectId ?? undefined,
  })
  const issues = issueResult?.issues

  // GitHub PRs
  const prState = includeClosed ? 'all' : 'open'
  const {
    data: prs,
    isLoading: isLoadingPRs,
    isFetching: isRefetchingPRs,
    error: prsError,
    refetch: refetchPRs,
  } = useGitHubPRs(selectedProject?.path ?? null, prState, {
    ownerId: selectedProjectId ?? undefined,
  })

  // Debounced search for GitHub API
  const debouncedSearchQuery = useDebouncedValue(searchQuery, 300)

  const { data: searchedIssues, isFetching: isSearchingIssues } =
    useSearchGitHubIssues(
      selectedProject?.path ?? null,
      selectedProject?.id,
      debouncedSearchQuery
    )

  const { data: searchedPRs, isFetching: isSearchingPRs } = useSearchGitHubPRs(
    selectedProject?.path ?? null,
    selectedProject?.id,
    debouncedSearchQuery
  )

  // Exact number lookups across every linked GitHub repository.
  const { data: exactIssues } = useListGitHubIssuesByNumber(
    selectedProject?.path ?? null,
    selectedProject?.id,
    debouncedSearchQuery
  )
  const { data: exactPRs } = useListGitHubPRsByNumber(
    selectedProject?.path ?? null,
    selectedProject?.id,
    debouncedSearchQuery
  )

  // Filtered issues. A numeric query returns every repository's match.
  const searchedIssueList = useMemo(() => {
    if (parseItemNumber(searchQuery) !== null) {
      return exactIssues ?? []
    }
    const stateFilteredSearch = includeClosed
      ? searchedIssues
      : searchedIssues?.filter(i => i.state === 'OPEN')
    return prependExactMatches(
      mergeWithSearchResults(
        filterIssues(issues ?? [], searchQuery),
        stateFilteredSearch
      ),
      exactIssues
    )
  }, [issues, searchQuery, searchedIssues, exactIssues, includeClosed])

  // Filtered PRs
  const searchedPRList = useMemo(() => {
    if (parseItemNumber(searchQuery) !== null) {
      return exactPRs ?? []
    }
    const stateFilteredSearch = includeClosed
      ? searchedPRs
      : searchedPRs?.filter(p => p.state === 'OPEN')
    return prependExactMatches(
      mergeWithSearchResults(
        filterPRs(prs ?? [], searchQuery),
        stateFilteredSearch
      ),
      exactPRs
    )
  }, [prs, searchQuery, searchedPRs, exactPRs, includeClosed])

  // Without a query, issues and PRs are grouped by state. Keyboard navigation
  // indexes `filteredIssues`/`filteredPRs`, so they hold the grouped order.
  const hasQuery = searchQuery.trim() !== ''
  const issueList = useMemo(
    () =>
      hasQuery
        ? { items: searchedIssueList, groups: [] }
        : groupByOrder(searchedIssueList, issueGroupKey, ISSUE_GROUPS),
    [hasQuery, searchedIssueList]
  )
  const prList = useMemo(
    () =>
      hasQuery
        ? { items: searchedPRList, groups: [] }
        : groupByOrder(searchedPRList, prGroupKey, PR_GROUPS),
    [hasQuery, searchedPRList]
  )
  const openIssueCount = issues?.filter(i => i.state === 'OPEN').length
  const openPRCount = prs?.filter(p => p.state === 'OPEN').length

  const githubSourceItems = useMemo(
    () => [...(issues ?? []), ...(prs ?? [])],
    [issues, prs]
  )
  const primaryGitHubRemoteName = useMemo(
    () => primaryGitHubRemote(githubSourceItems),
    [githubSourceItems]
  )
  const hasMultipleGitHubRemotes = useMemo(() => {
    const remotes = new Set(
      githubSourceItems
        .map(item => item.remote?.trim())
        .filter((remote): remote is string => Boolean(remote))
    )
    return remotes.size > 1
  }, [githubSourceItems])
  const showGitHubSource = useMemo(
    () => distinctGitHubRepos(githubSourceItems).length > 1,
    [githubSourceItems]
  )

  // GitHub discussions
  const discussionState = includeClosed ? 'all' : 'open'
  const {
    data: discussions,
    isLoading: isLoadingDiscussions,
    isFetching: isRefetchingDiscussions,
    error: discussionsError,
    refetch: refetchDiscussions,
    hasNextPage: hasMoreDiscussions,
    fetchNextPage: fetchMoreDiscussions,
    isFetchingNextPage: isLoadingMoreDiscussions,
  } = useGitHubDiscussions(
    selectedProject?.path ?? null,
    selectedProject?.id,
    discussionState
  )

  const { data: searchedDiscussions, isFetching: isSearchingDiscussions } =
    useSearchGitHubDiscussions(
      selectedProject?.path ?? null,
      selectedProject?.id,
      debouncedSearchQuery
    )
  const { data: exactDiscussion } = useGetGitHubDiscussionByNumber(
    selectedProject?.path ?? null,
    selectedProject?.id,
    debouncedSearchQuery
  )

  const filteredDiscussions = useMemo(() => {
    if (parseItemNumber(searchQuery) !== null) {
      return exactDiscussion ? [exactDiscussion] : []
    }
    const stateFilteredSearch = includeClosed
      ? searchedDiscussions
      : searchedDiscussions?.filter(d => !d.closed)
    return prependExactMatch(
      mergeWithSearchResults(
        filterDiscussions(discussions ?? [], searchQuery),
        stateFilteredSearch
      ),
      exactDiscussion
    )
  }, [
    discussions,
    searchQuery,
    searchedDiscussions,
    exactDiscussion,
    includeClosed,
  ])

  // Branches from every configured remote. The dialog keeps same-named
  // branches distinct; the quick-action picker still uses short origin names.
  const {
    data: remoteBranches,
    isLoading: isLoadingBranches,
    isFetching: isRefetchingBranches,
    error: branchesError,
    refetch: refetchBranches,
  } = useWorktreeBranches(selectedProjectId)

  const branches = useMemo(() => {
    const seen = new Set<string>()
    const names: string[] = []
    for (const branch of remoteBranches ?? []) {
      const option = worktreeBaseBranchOption(branch)
      if (!option || seen.has(option)) continue
      seen.add(option)
      names.push(option)
    }
    return names
  }, [remoteBranches])

  const branchRemoteCount = useMemo(
    () => worktreeBranchRemoteCount(remoteBranches ?? []),
    [remoteBranches]
  )

  const filteredBranches = useMemo(
    () =>
      filterWorktreeBranches(
        remoteBranches ?? [],
        selectedProject?.default_branch,
        searchQuery
      ),
    [remoteBranches, searchQuery, selectedProject?.default_branch]
  )

  // Git remotes that have the default branch (drives the per-remote quick
  // actions when a project tracks more than one, e.g. upstream plus a fork)
  const { data: remotes } = useProjectRemotes(
    selectedProject?.path,
    selectedProject?.id,
    selectedProject?.default_branch
  )

  // Security alerts (Dependabot)
  const securityState = includeClosed ? 'all' : ('open' as const)
  const {
    data: securityAlerts,
    isLoading: isLoadingSecurityAlerts,
    isFetching: isRefetchingSecurityAlerts,
    error: securityError,
    refetch: refetchSecurityAlerts,
  } = useDependabotAlerts(
    selectedProject?.path ?? null,
    selectedProject?.id,
    securityState
  )

  const filteredSecurityAlerts = useMemo(() => {
    const ALERT_STATE_ORDER = ['open', 'dismissed', 'fixed', 'auto_dismissed']
    return filterSecurityAlerts(securityAlerts ?? [], searchQuery).sort(
      (a, b) =>
        (ALERT_STATE_ORDER.indexOf(a.state) ?? 99) -
        (ALERT_STATE_ORDER.indexOf(b.state) ?? 99)
    )
  }, [securityAlerts, searchQuery])

  // Repository advisories — fetch all states, filter closed on frontend
  const {
    data: advisories,
    isLoading: isLoadingAdvisories,
    isFetching: isRefetchingAdvisories,
    refetch: refetchAdvisories,
  } = useRepositoryAdvisories(
    selectedProject?.path ?? null,
    selectedProject?.id
  )

  const filteredAdvisories = useMemo(() => {
    const ADVISORY_STATE_ORDER = ['triage', 'draft', 'published', 'closed']
    return filterAdvisories(advisories ?? [], searchQuery)
      .filter(
        advisory =>
          includeClosed ||
          (advisory.state !== 'closed' && advisory.state !== 'published')
      )
      .sort(
        (a, b) =>
          (ADVISORY_STATE_ORDER.indexOf(a.state) ?? 99) -
          (ADVISORY_STATE_ORDER.indexOf(b.state) ?? 99)
      )
  }, [advisories, searchQuery, includeClosed])

  // Linear issues
  const {
    data: linearIssueResult,
    isLoading: isLoadingLinearIssues,
    isFetching: isRefetchingLinearIssues,
    error: linearIssuesError,
    refetch: refetchLinearIssues,
  } = useLinearIssues(selectedProjectId)
  const linearIssues = linearIssueResult?.issues

  const { data: searchedLinearIssues, isFetching: isSearchingLinearIssues } =
    useSearchLinearIssues(selectedProjectId, debouncedSearchQuery)

  const filteredLinearIssues = useMemo(() => {
    const local = filterLinearIssues(linearIssues ?? [], searchQuery)
    if (!searchedLinearIssues?.length) return local
    // Merge search results, dedup by id
    const ids = new Set(local.map(i => i.id))
    const extra = searchedLinearIssues.filter(i => !ids.has(i.id))
    return [...local, ...extra]
  }, [linearIssues, searchQuery, searchedLinearIssues])

  // Plane work items
  const {
    data: planeWorkItems,
    isLoading: isLoadingPlaneWorkItems,
    isFetching: isRefetchingPlaneWorkItems,
    error: planeWorkItemsError,
    refetch: refetchPlaneWorkItems,
  } = usePlaneWorkItems(selectedProjectId)

  const {
    data: searchedPlaneWorkItems,
    isFetching: isSearchingPlaneWorkItems,
  } = useSearchPlaneWorkItems(selectedProjectId, debouncedSearchQuery)

  const filteredPlaneWorkItems = useMemo(() => {
    const local = filterPlaneWorkItems(planeWorkItems ?? [], searchQuery)
    if (!searchedPlaneWorkItems?.length) return local
    const ids = new Set(local.map(i => i.id))
    return [...local, ...searchedPlaneWorkItems.filter(i => !ids.has(i.id))]
  }, [planeWorkItems, searchQuery, searchedPlaneWorkItems])

  // Orbit tasks (paginated)
  const {
    data: orbitTasks,
    isLoading: isLoadingOrbitTasks,
    isFetching: isRefetchingOrbitTasks,
    error: orbitTasksError,
    refetch: refetchOrbitTasks,
    hasNextPage: hasMoreOrbitTasks,
    fetchNextPage: fetchMoreOrbitTasks,
    isFetchingNextPage: isLoadingMoreOrbitTasks,
  } = useOrbitTasks(selectedProjectId)

  const { data: searchedOrbitTasks, isFetching: isSearchingOrbitTasks } =
    useSearchOrbitTasks(selectedProjectId, debouncedSearchQuery)

  const filteredOrbitTasks = useMemo(() => {
    const local = filterOrbitTasks(orbitTasks ?? [], searchQuery)
    if (!searchedOrbitTasks?.length) return local
    const ids = new Set(local.map(t => t.id))
    return [...local, ...searchedOrbitTasks.filter(t => !ids.has(t.id))]
  }, [orbitTasks, searchQuery, searchedOrbitTasks])

  // Sentry issues. The debounced query is also sent to Sentry so structured
  // searches can find issues outside the initial unresolved result page.
  const {
    data: sentryIssues = [],
    isLoading: isLoadingSentryIssues,
    isFetching: isRefetchingSentryIssues,
    error: sentryIssuesError,
    refetch: refetchSentryIssues,
  } = useSentryIssues(selectedProjectId, debouncedSearchQuery)
  const filteredSentryIssues = useMemo(
    () => filterSentryIssues(sentryIssues, searchQuery),
    [sentryIssues, searchQuery]
  )

  // Jean config
  const { data: jeanConfig } = useJeanConfig(
    selectedProject?.path ?? null,
    selectedProject?.id
  )

  // Mutations
  const createWorktree = useCreateWorktree()
  const createBaseSession = useCreateBaseSession()
  const createWorktreeFromBranch = useCreateWorktreeFromExistingBranch()

  return {
    queryClient,
    selectedProjectId,
    selectedProject,
    hasBaseSession,
    baseSession,
    jeanConfig,

    // Issues
    filteredIssues: issueList.items,
    issueGroups: issueList.groups,
    openIssueCount,
    hasMultipleGitHubRemotes,
    primaryGitHubRemote: primaryGitHubRemoteName,
    showGitHubSource,
    isLoadingIssues,
    isRefetchingIssues,
    isSearchingIssues,
    issuesError,
    refetchIssues,

    // PRs
    filteredPRs: prList.items,
    prGroups: prList.groups,
    openPRCount,
    isLoadingPRs,
    isRefetchingPRs,
    isSearchingPRs,
    prsError,
    refetchPRs,

    // Discussions
    filteredDiscussions,
    isLoadingDiscussions,
    isRefetchingDiscussions,
    isSearchingDiscussions,
    discussionsError,
    refetchDiscussions,
    hasMoreDiscussions,
    fetchMoreDiscussions,
    isLoadingMoreDiscussions,

    // Remotes
    remotes,

    // Branches
    branches,
    filteredBranches,
    branchRemoteCount,
    isLoadingBranches,
    isRefetchingBranches,
    branchesError,
    refetchBranches,

    // Security alerts
    filteredSecurityAlerts,
    isLoadingSecurityAlerts,
    isRefetchingSecurityAlerts,
    securityError,
    refetchSecurityAlerts,

    // Repository advisories
    filteredAdvisories,
    isLoadingAdvisories,
    isRefetchingAdvisories,
    refetchAdvisories,

    // Linear issues
    filteredLinearIssues,
    isLoadingLinearIssues,
    isRefetchingLinearIssues,
    isSearchingLinearIssues,
    linearIssuesError,
    refetchLinearIssues,

    // Plane work items
    filteredPlaneWorkItems,
    isLoadingPlaneWorkItems,
    isRefetchingPlaneWorkItems,
    isSearchingPlaneWorkItems,
    planeWorkItemsError,
    refetchPlaneWorkItems,

    // Orbit tasks
    filteredOrbitTasks,
    isLoadingOrbitTasks,
    isRefetchingOrbitTasks,
    isSearchingOrbitTasks,
    orbitTasksError,
    refetchOrbitTasks,
    hasMoreOrbitTasks,
    fetchMoreOrbitTasks,
    isLoadingMoreOrbitTasks,

    // Sentry issues
    filteredSentryIssues,
    isLoadingSentryIssues,
    isRefetchingSentryIssues,
    sentryIssuesError,
    refetchSentryIssues,

    // Mutations
    createWorktree,
    createBaseSession,
    createWorktreeFromBranch,
  }
}
