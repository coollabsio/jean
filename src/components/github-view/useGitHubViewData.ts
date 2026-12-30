import { useMemo, useState } from 'react'
import {
  useQueries,
  useQueryClient,
  type UseQueryOptions,
  type UseQueryResult,
} from '@tanstack/react-query'
import type { ProjectCopies } from '@/components/command-palette/project-copies'
import {
  buildContextLinkLookup,
  contextLinkUsageQueryOptions,
  type ContextLinkMatch,
  type ContextLinkRef,
} from '@/hooks/useContextLinkUsage'
import { useDebouncedValue } from '@/hooks/useDebouncedValue'
import {
  primaryGitHubRemote,
  distinctGitHubRepos,
  reusesPrimaryGitHubSource,
} from '@/lib/remote-worktree-sources'
import { invoke } from '@/lib/transport'
import { useAllSessions } from '@/services/chat'
import {
  dependabotAlertsQueryOptions,
  getGitHubDiscussion,
  githubIssuesQueryOptions,
  githubPRsQueryOptions,
  githubQueryKeys,
  isUnsupportedGitHubRepoError,
  parseItemNumber,
  repositoryAdvisoriesQueryOptions,
} from '@/services/github'
import { linearIssuesQueryOptions } from '@/services/linear'
import { orbitQueryKeys } from '@/services/orbit'
import { planeWorkItemsQueryOptions } from '@/services/plane'
import { worktreesQueryOptions } from '@/services/projects'
import { sentryIssuesQueryOptions } from '@/services/sentry'
import type {
  DependabotAlert,
  GitHubDiscussion,
  GitHubDiscussionPage,
  GitHubIssue,
  GitHubIssueListResult,
  GitHubPullRequest,
  RepositoryAdvisory,
} from '@/types/github'
import type { LinearIssue, LinearIssueListResult } from '@/types/linear'
import type { OrbitTask, OrbitTaskPage } from '@/types/orbit'
import type { PlaneWorkItem } from '@/types/plane'
import type { Project } from '@/types/projects'
import type { SentryIssue } from '@/types/sentry'
import { LOCAL_SERVER_ID } from '@/types/server-resource'
import {
  TAB_KINDS,
  entryKey,
  isOpenItem,
  isTracker,
  itemRef,
  visibleItems,
  type GitHubViewGroup,
  type GitHubViewItem,
  type GitHubViewKind,
  type GitHubViewTab,
} from './github-view-items'
import { useAvailableKinds } from './useAvailableKinds'

type ListState = 'open' | 'all'

interface ItemList {
  items: GitHubViewItem[]
  hasMore: boolean
}

interface ListResult {
  data: ItemList | undefined
  error: Error | null
  isPending: boolean
  isFetching: boolean
}

type ListOptions = UseQueryOptions<unknown, Error, ItemList>

const serverIdOf = (project: Project | undefined) =>
  project?.serverId ?? LOCAL_SERVER_ID

const EMPTY_LIST: ItemList = { items: [], hasMore: false }
const KINDS: readonly GitHubViewKind[] = Object.values(TAB_KINDS).flat()

// Module-level selectors: React Query reruns an inline one on every render.
const selectIssues = (result: GitHubIssueListResult): ItemList => ({
  items: result.issues.map(data => ({ kind: 'issue', data })),
  hasMore: result.totalCount > result.issues.length,
})
const selectPRs = (prs: GitHubPullRequest[]): ItemList => ({
  items: prs.map(data => ({ kind: 'pr', data })),
  hasMore: false,
})
const selectDiscussions = (page: GitHubDiscussionPage): ItemList => ({
  items: page.discussions.map(data => ({ kind: 'discussion', data })),
  hasMore: page.hasNextPage,
})
const selectAlerts = (alerts: DependabotAlert[]): ItemList => ({
  items: alerts.map(data => ({ kind: 'security', data })),
  hasMore: false,
})
const selectAdvisories = (advisories: RepositoryAdvisory[]): ItemList => ({
  items: advisories.map(data => ({ kind: 'advisory', data })),
  hasMore: false,
})
const selectLinear = (result: LinearIssueListResult): ItemList => ({
  items: result.issues.map(data => ({ kind: 'linear', data })),
  hasMore: false,
})
const selectSentry = (issues: SentryIssue[]): ItemList => ({
  items: issues.map(data => ({ kind: 'sentry', data })),
  hasMore: false,
})
const selectPlane = (items: PlaneWorkItem[]): ItemList => ({
  items: items.map(data => ({ kind: 'plane', data })),
  hasMore: false,
})
const selectOrbit = (page: OrbitTaskPage): ItemList => ({
  items: page.items.map(data => ({ kind: 'orbit', data })),
  hasMore: page.nextCursor !== null,
})

/**
 * All but discussions and Orbit share their cache with the New Session window.
 * That window loads those two page by page; this view needs only one page.
 */
function listOptions(
  kind: GitHubViewKind,
  { id, path }: Project,
  state: ListState
): ListOptions {
  const typed = <T>(options: object, select: (data: T) => ItemList) =>
    ({ ...options, select }) as unknown as ListOptions
  switch (kind) {
    case 'issue':
      return typed(
        githubIssuesQueryOptions(path, state, { ownerId: id }),
        selectIssues
      )
    case 'pr':
      return typed(
        githubPRsQueryOptions(path, state, { ownerId: id }),
        selectPRs
      )
    case 'security':
      return typed(dependabotAlertsQueryOptions(path, id, state), selectAlerts)
    case 'advisory':
      return typed(repositoryAdvisoriesQueryOptions(path, id), selectAdvisories)
    case 'discussion':
      return typed(
        {
          queryKey: [
            ...githubQueryKeys.discussions(path, state),
            id,
            'first-page',
          ],
          queryFn: () =>
            invoke<GitHubDiscussionPage>('list_github_discussions', {
              projectPath: path,
              projectId: id,
              state,
              after: null,
            }),
          staleTime: 1000 * 60 * 2,
          retry: 1,
        },
        selectDiscussions
      )
    case 'linear':
      return typed(linearIssuesQueryOptions(id), selectLinear)
    case 'sentry':
      return typed(sentryIssuesQueryOptions(id), selectSentry)
    case 'plane':
      return typed(planeWorkItemsQueryOptions(id), selectPlane)
    case 'orbit':
      return typed(
        {
          queryKey: [...orbitQueryKeys.tasks(id), 'first-page'],
          queryFn: () =>
            invoke<OrbitTaskPage>('list_orbit_tasks', {
              projectId: id,
              cursor: null,
            }),
          staleTime: 1000 * 60 * 2,
          retry: 1,
        },
        selectOrbit
      )
  }
}

/** Items that the server finds beyond the loaded lists. Alerts have no search. */
async function searchItems(
  tab: GitHubViewTab,
  { id: projectId, path: projectPath }: Project,
  query: string
): Promise<GitHubViewItem[]> {
  const number = parseItemNumber(query)
  const args = { projectPath, projectId }
  switch (tab) {
    case 'issues': {
      const issues =
        number === null
          ? await invoke<GitHubIssue[]>('search_github_issues', {
              ...args,
              query,
            })
          : await invoke<GitHubIssue[]>('list_github_issues_by_number', {
              ...args,
              issueNumber: number,
            })
      return issues.map(data => ({ kind: 'issue', data }))
    }
    case 'prs': {
      const prs =
        number === null
          ? await invoke<GitHubPullRequest[]>('search_github_prs', {
              ...args,
              query,
            })
          : await invoke<GitHubPullRequest[]>('list_github_prs_by_number', {
              ...args,
              prNumber: number,
            })
      return prs.map(data => ({ kind: 'pr', data }))
    }
    case 'discussions': {
      const discussions: GitHubDiscussion[] =
        number === null
          ? await invoke<GitHubDiscussion[]>('search_github_discussions', {
              ...args,
              query,
            })
          : [await getGitHubDiscussion(projectPath, projectId, number)]
      return discussions.map(data => ({ kind: 'discussion', data }))
    }
    case 'security':
      return []
    case 'linear': {
      const [found, exact] = await Promise.all([
        invoke<LinearIssue[]>('search_linear_issues', { projectId, query }),
        number === null
          ? null
          : invoke<LinearIssue | null>('get_linear_issue_by_number', {
              projectId,
              issueNumber: number,
            }),
      ])
      const issues = exact
        ? [exact, ...found.filter(issue => issue.id !== exact.id)]
        : found
      return issues.map(data => ({ kind: 'linear', data }))
    }
    case 'sentry': {
      const issues = await invoke<SentryIssue[]>('list_sentry_issues', {
        projectId,
        query,
      })
      return issues.map(data => ({ kind: 'sentry', data }))
    }
    case 'plane': {
      const items = await invoke<PlaneWorkItem[]>('search_plane_work_items', {
        projectId,
        query,
      })
      return items.map(data => ({ kind: 'plane', data }))
    }
    case 'orbit': {
      const tasks = await invoke<OrbitTask[]>('search_orbit_tasks', {
        projectId,
        query,
      })
      return tasks.map(data => ({ kind: 'orbit', data }))
    }
  }
}

// Stable `combine` functions: useQueries then returns the same reference until
// a result changes, so the lists below are not rebuilt on every render.
const combineLists = (
  results: UseQueryResult<ItemList, Error>[]
): ListResult[] =>
  results.map(({ data, error, isPending, isFetching }) => ({
    data,
    error,
    isPending,
    isFetching,
  }))
const combineData = <T>(results: UseQueryResult<T, Error>[]) =>
  results.map(result => result.data)
const combineSearch = (results: UseQueryResult<GitHubViewItem[], Error>[]) => ({
  data: results.map(result => result.data),
  isFetching: results.some(result => result.isFetching),
})

/** Lists of every added project, grouped by project for the active tab. */
export function useGitHubViewData({
  enabled,
  projects,
  repos,
  tab,
  query,
  includeClosed,
}: {
  enabled: boolean
  projects: Project[]
  /** Repositories with their copies on the Jean servers */
  repos: ProjectCopies[]
  tab: GitHubViewTab
  query: string
  includeClosed: boolean
}) {
  const queryClient = useQueryClient()
  const state: ListState = includeClosed ? 'all' : 'open'
  const activeKinds = TAB_KINDS[tab]

  // The active tab loads first. The other tabs follow for their counts, so
  // opening the view does not start every request at the same time. A tracker
  // loads only when its tab is open: many projects do not use one.
  const [loadOtherTabs, setLoadOtherTabs] = useState(false)
  const sources = useAvailableKinds(projects, enabled)
  const rawLists = useQueries({
    queries: projects.flatMap((project, index) =>
      KINDS.map(kind => ({
        ...listOptions(kind, project, state),
        enabled:
          enabled &&
          (activeKinds.includes(kind) || (loadOtherTabs && !isTracker(kind))) &&
          !!sources[index]?.isAvailable(kind),
      }))
    ),
    combine: combineLists,
  })
  /** null: the project cannot have items of this kind */
  const lists = useMemo(
    () =>
      rawLists.map((list, index) => {
        const source = sources[Math.floor(index / KINDS.length)]
        const kind = KINDS[index % KINDS.length]
        return kind &&
          source?.isAvailable(kind) &&
          !isUnsupportedGitHubRepoError(list.error)
          ? list
          : null
      }),
    [rawLists, sources]
  )
  const listAt = (projectIndex: number, kind: GitHubViewKind) =>
    lists[projectIndex * KINDS.length + KINDS.indexOf(kind)]
  if (
    enabled &&
    !loadOtherTabs &&
    projects.length > 0 &&
    projects.every((_, index) =>
      activeKinds.every(kind => !listAt(index, kind)?.isPending)
    )
  ) {
    setLoadOtherTabs(true)
  }

  const searchQuery = useDebouncedValue(query.trim(), 400)
  const searchEnabled =
    enabled &&
    tab !== 'security' &&
    (searchQuery.length >= 2 || parseItemNumber(searchQuery) !== null)
  const search = useQueries({
    queries: projects.map((project, index) => ({
      queryKey: [
        ...githubQueryKeys.all,
        'view-search',
        tab,
        project.id,
        searchQuery,
      ],
      queryFn: () => searchItems(tab, project, searchQuery),
      enabled:
        searchEnabled && activeKinds.some(kind => listAt(index, kind) !== null),
      staleTime: 1000 * 30,
      // The rows also contain the local matches, so a failed search (such as
      // GitHub's rate limit) only means fewer rows.
      retry: 0,
    })),
    combine: combineSearch,
  })
  // Results of an old query must not mix with a new one.
  const found =
    searchEnabled && searchQuery === query.trim() ? search.data : null

  // Worktrees can be in any copy of the repository. The copy that gets the
  // sessions is first, so its worktrees are the first matches.
  const copies = useMemo(
    () =>
      projects.map(project => [
        project,
        ...(
          repos.find(repo => repo.copies.some(copy => copy.id === project.id))
            ?.copies ?? []
        ).filter(copy => copy.id !== project.id && !copy.offline),
      ]),
    [projects, repos]
  )
  const allCopies = useMemo(() => copies.flat(), [copies])
  const usage = useQueries({
    queries: allCopies.map(project => ({
      ...contextLinkUsageQueryOptions(project.id, project.path),
      enabled,
    })),
    combine: combineData,
  })
  const worktrees = useQueries({
    queries: allCopies.map(project =>
      worktreesQueryOptions(project.id, queryClient, enabled)
    ),
    combine: combineData,
  })
  const { data: allSessions } = useAllSessions(enabled && projects.length > 0)

  /** Matches of an item in every copy, one function per project. */
  const matchers = useMemo(() => {
    const lookups = new Map(
      allCopies.map((copy, index) => [
        copy.id,
        buildContextLinkLookup({
          projectId: copy.id,
          usage: usage[index],
          worktrees: worktrees[index],
          allSessions,
        }),
      ])
    )
    return copies.map(
      ([project, ...others]) =>
        (ref: ContextLinkRef): ContextLinkMatch[] => [
          ...(lookups.get(project?.id ?? '')?.getMatches(ref) ?? []),
          ...others.flatMap(copy =>
            (lookups.get(copy.id)?.getMatches(ref) ?? []).map(match => ({
              ...match,
              projectId: copy.id,
              ...(serverIdOf(copy) !== serverIdOf(project) && {
                serverName: copy.serverName ?? 'Local',
              }),
            }))
          ),
        ]
    )
  }, [allCopies, allSessions, copies, usage, worktrees])

  const groups = useMemo<GitHubViewGroup[]>(
    () =>
      projects.flatMap((project, index) => {
        const at = (kind: GitHubViewKind) =>
          lists[index * KINDS.length + KINDS.indexOf(kind)]
        const results = TAB_KINDS[tab].map(at).filter(result => result)
        if (results.length === 0) return []
        const loaded = results.flatMap(
          result => (result?.data ?? EMPTY_LIST).items
        )
        // Several remotes: only items of the primary one reuse a worktree.
        const gitItems = (['issue', 'pr'] as const).flatMap(kind =>
          (at(kind)?.data ?? EMPTY_LIST).items.map(
            item => item.data as GitHubIssue | GitHubPullRequest
          )
        )
        const primaryRemote = primaryGitHubRemote(gitItems)
        const hasMultipleRemotes =
          new Set(gitItems.map(s => s.remote?.trim()).filter(Boolean)).size > 1
        const getMatches = matchers[index]
        const provider = sources[index]?.provider ?? 'github'
        return [
          {
            project,
            provider,
            entries: visibleItems(
              loaded,
              found?.[index] ?? [],
              query,
              includeClosed
            ).map(item => ({
              key: entryKey(project.id, item),
              project,
              provider,
              item,
              matches:
                getMatches &&
                ((item.kind !== 'issue' && item.kind !== 'pr') ||
                  reusesPrimaryGitHubSource(
                    item.data,
                    hasMultipleRemotes,
                    primaryRemote
                  ))
                  ? getMatches(itemRef(item))
                  : [],
            })),
            isLoading: results.some(result => result?.isPending ?? false),
            error: results.find(result => result?.error)?.error ?? null,
            hasMore: results.some(result => result?.data?.hasMore ?? false),
            showSource: distinctGitHubRepos(gitItems).length > 1,
          },
        ]
      }),
    [found, includeClosed, lists, matchers, projects, query, sources, tab]
  )

  /** Open items per tab; undefined until every project has loaded. */
  const counts = useMemo(() => {
    const countOf = (kinds: readonly GitHubViewKind[]) => {
      const keys = new Set<string>()
      for (let index = 0; index < projects.length; index++) {
        for (const kind of kinds) {
          const result = lists[index * KINDS.length + KINDS.indexOf(kind)]
          if (!result) continue
          if (result.isPending) return undefined
          for (const item of (result.data?.items ?? []).filter(isOpenItem)) {
            // Projects can list the same items of one tracker workspace.
            keys.add(
              entryKey(isTracker(kind) ? '' : (projects[index]?.id ?? ''), item)
            )
          }
        }
      }
      return keys.size
    }
    if (projects.length === 0) return {}
    return {
      issues: countOf(TAB_KINDS.issues),
      prs: countOf(TAB_KINDS.prs),
      discussions: countOf(TAB_KINDS.discussions),
      security: countOf(TAB_KINDS.security),
      linear: countOf(TAB_KINDS.linear),
      sentry: countOf(TAB_KINDS.sentry),
      plane: countOf(TAB_KINDS.plane),
      orbit: countOf(TAB_KINDS.orbit),
    }
  }, [lists, projects])

  /** Tabs that at least one project can fill */
  const tabs = useMemo(
    () =>
      (Object.keys(TAB_KINDS) as GitHubViewTab[]).filter(id =>
        lists.some((list, index) => {
          const kind = KINDS[index % KINDS.length]
          return list && kind && TAB_KINDS[id].includes(kind)
        })
      ),
    [lists]
  )
  const pullRequestProviders = projects.flatMap((_, index) =>
    listAt(index, 'pr') ? [sources[index]?.provider ?? 'github'] : []
  )

  const isRefreshing = projects.some((_, index) =>
    activeKinds.some(kind => listAt(index, kind)?.isFetching)
  )
  const refresh = () => {
    for (const project of projects) {
      for (const kind of activeKinds) {
        void queryClient.invalidateQueries({
          queryKey: listOptions(kind, project, state).queryKey,
        })
      }
    }
  }

  return {
    groups,
    tabs,
    pullRequestProviders,
    counts,
    isSearching: searchEnabled && search.isFetching,
    isRefreshing,
    refresh,
  }
}
