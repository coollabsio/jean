import type {
  ContextLinkMatch,
  ContextLinkRef,
} from '@/hooks/useContextLinkUsage'
import { providerLabels } from '@/services/git-provider'
import {
  filterAdvisories,
  filterDiscussions,
  filterIssues,
  filterPRs,
  filterSecurityAlerts,
  githubItemKey,
  parseItemNumber,
} from '@/services/github'
import { filterLinearIssues } from '@/services/linear'
import { filterOrbitTasks } from '@/services/orbit'
import { filterPlaneWorkItems } from '@/services/plane'
import { filterSentryIssues } from '@/services/sentry'
import type {
  DependabotAlert,
  GitHubDiscussion,
  GitHubIssue,
  GitHubPullRequest,
  RepositoryAdvisory,
} from '@/types/github'
import type { LinearIssue } from '@/types/linear'
import { orbitTaskLinkKey, type OrbitTask } from '@/types/orbit'
import type { PlaneWorkItem } from '@/types/plane'
import type { Project } from '@/types/projects'
import type { GitProvider } from '@/types/provider'
import type { SentryIssue } from '@/types/sentry'

/** Issue trackers besides the git host. Each has its own tab. */
export type TrackerKind = 'linear' | 'sentry' | 'plane' | 'orbit'
export type GitHubViewTab =
  | 'issues'
  | 'prs'
  | 'discussions'
  | 'security'
  | TrackerKind

/** `kind` is also the ContextLinkType of the item. */
export type GitHubViewItem =
  | { kind: 'issue'; data: GitHubIssue }
  | { kind: 'pr'; data: GitHubPullRequest }
  | { kind: 'discussion'; data: GitHubDiscussion }
  | { kind: 'security'; data: DependabotAlert }
  | { kind: 'advisory'; data: RepositoryAdvisory }
  | { kind: 'linear'; data: LinearIssue }
  | { kind: 'sentry'; data: SentryIssue }
  | { kind: 'plane'; data: PlaneWorkItem }
  | { kind: 'orbit'; data: OrbitTask }

export type GitHubViewKind = GitHubViewItem['kind']

export const TAB_KINDS: Record<GitHubViewTab, readonly GitHubViewKind[]> = {
  issues: ['issue'],
  prs: ['pr'],
  discussions: ['discussion'],
  security: ['security', 'advisory'],
  linear: ['linear'],
  sentry: ['sentry'],
  plane: ['plane'],
  orbit: ['orbit'],
}

const TRACKERS: ReadonlySet<string> = new Set<TrackerKind>([
  'linear',
  'sentry',
  'plane',
  'orbit',
])

/** The tab and the item kind of a tracker have the same name. */
export function isTracker(
  tabOrKind: GitHubViewTab | GitHubViewKind
): tabOrKind is TrackerKind {
  return TRACKERS.has(tabOrKind)
}

/** GitLab and Gitea have no list for these. */
export function isGitHubOnly(kind: GitHubViewKind): boolean {
  return kind === 'discussion' || kind === 'security' || kind === 'advisory'
}

/** Jean has no investigate prompt for discussions and Plane work items. */
export function canInvestigate(kind: GitHubViewKind): boolean {
  return kind !== 'discussion' && kind !== 'plane'
}

export function canPreview(kind: GitHubViewKind): boolean {
  return kind !== 'discussion' && (!isTracker(kind) || kind === 'orbit')
}

/** "PRs", "MRs", or "PRs & MRs", for the projects in the view. */
export function pullRequestsLabel(providers: GitProvider[]): string {
  const names = new Set(
    providers.map(provider => providerLabels(provider).pullRequestsShort)
  )
  return [...names].sort().reverse().join(' & ') || 'PRs'
}

/** One row: an item together with the project it starts sessions in. */
export interface GitHubViewEntry {
  key: string
  project: Project
  provider: GitProvider
  item: GitHubViewItem
  /** Existing worktrees/sessions of this item, on every Jean server */
  matches: ContextLinkMatch[]
}

/** The rows of one project in the active tab. */
export interface GitHubViewGroup {
  project: Project
  provider: GitProvider
  entries: GitHubViewEntry[]
  isLoading: boolean
  error: Error | null
  /** There are more items than the loaded list */
  hasMore: boolean
  /** The project lists items of more than one GitHub repository */
  showSource: boolean
}

export function itemRef(item: GitHubViewItem): ContextLinkRef {
  return { type: item.kind, id: refId(item) }
}

function refId(item: GitHubViewItem): number | string {
  switch (item.kind) {
    case 'advisory':
      return item.data.ghsaId
    case 'linear':
    case 'plane':
      return item.data.identifier
    case 'sentry':
      return item.data.shortId
    case 'orbit':
      return orbitTaskLinkKey({ ...item.data, taskId: item.data.id })
    default:
      return item.data.number
  }
}

/** Unique in one project. */
function itemId(item: GitHubViewItem): string {
  switch (item.kind) {
    case 'advisory':
      return item.data.ghsaId
    case 'linear':
    case 'sentry':
    case 'plane':
    case 'orbit':
      return item.data.id
    default:
      return githubItemKey(item.data)
  }
}

/** Unique across projects: two projects can both have issue #12. */
export function entryKey(projectId: string, item: GitHubViewItem): string {
  return `${projectId}:${item.kind}:${itemId(item)}`
}

/**
 * Entries without repeated tracker items: projects that share a tracker
 * workspace list the same items. Keeps the entry that already has a worktree,
 * so the item does not start again, else the one of the first project.
 */
export function uniqueEntries(entries: GitHubViewEntry[]): GitHubViewEntry[] {
  const byItem = new Map<string, GitHubViewEntry>()
  for (const entry of entries) {
    const key = isTracker(entry.item.kind)
      ? entryKey('', entry.item)
      : entry.key
    const kept = byItem.get(key)
    if (!kept || (kept.matches.length === 0 && entry.matches.length > 0))
      byItem.set(key, entry)
  }
  return [...byItem.values()]
}

export function itemLabel(item: GitHubViewItem, provider: GitProvider): string {
  switch (item.kind) {
    case 'issue':
      return `issue #${item.data.number}`
    case 'pr':
      return `${providerLabels(provider).pullRequestShort} #${item.data.number}`
    case 'discussion':
      return `discussion #${item.data.number}`
    case 'security':
      return `alert #${item.data.number}`
    case 'advisory':
      return item.data.ghsaId
    case 'linear':
    case 'plane':
    case 'orbit':
      return item.data.identifier
    case 'sentry':
      return item.data.shortId
  }
}

export function isOpenItem(item: GitHubViewItem): boolean {
  switch (item.kind) {
    case 'issue':
    case 'pr':
      return item.data.state === 'OPEN'
    case 'discussion':
      return !item.data.closed
    case 'security':
      return item.data.state === 'open'
    case 'advisory':
      return item.data.state !== 'closed' && item.data.state !== 'published'
    case 'linear':
    case 'sentry':
    case 'plane':
    case 'orbit':
      // The tracker lists contain only open items.
      return true
  }
}

function matchesQuery(item: GitHubViewItem, query: string): boolean {
  switch (item.kind) {
    case 'issue':
      return filterIssues([item.data], query).length > 0
    case 'pr':
      return filterPRs([item.data], query).length > 0
    case 'discussion':
      return filterDiscussions([item.data], query).length > 0
    case 'security':
      return filterSecurityAlerts([item.data], query).length > 0
    case 'advisory':
      return filterAdvisories([item.data], query).length > 0
    case 'linear':
      return filterLinearIssues([item.data], query).length > 0
    case 'sentry':
      return filterSentryIssues([item.data], query).length > 0
    case 'plane':
      return filterPlaneWorkItems([item.data], query).length > 0
    case 'orbit':
      return filterOrbitTasks([item.data], query).length > 0
  }
}

/**
 * Rows for a search: the loaded items that match, then the items that only
 * the server's search found. A number ("123" or "#123") matches exactly, or
 * as text in a tracker identifier ("ENG-123").
 */
export function visibleItems(
  loaded: GitHubViewItem[],
  found: GitHubViewItem[],
  query: string,
  includeClosed: boolean
): GitHubViewItem[] {
  const number = parseItemNumber(query)
  const byNumber = (item: GitHubViewItem) =>
    isTracker(item.kind)
      ? matchesQuery(item, String(number))
      : 'number' in item.data && item.data.number === number
  const local = loaded.filter(item =>
    number === null ? matchesQuery(item, query) : byNumber(item)
  )
  const seen = new Set(local.map(item => entryKey('', item)))
  const remote = found.filter(item => !seen.has(entryKey('', item)))
  return [...local, ...remote].filter(
    // An exact number also finds a closed item.
    item => includeClosed || number !== null || isOpenItem(item)
  )
}
