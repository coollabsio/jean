import type {
  ContextLinkMatch,
  ContextLinkRef,
} from '@/hooks/useContextLinkUsage'
import {
  filterAdvisories,
  filterDiscussions,
  filterIssues,
  filterPRs,
  filterSecurityAlerts,
  githubItemKey,
  parseItemNumber,
} from '@/services/github'
import type {
  DependabotAlert,
  GitHubDiscussion,
  GitHubIssue,
  GitHubPullRequest,
  RepositoryAdvisory,
} from '@/types/github'
import type { Project } from '@/types/projects'

export type GitHubViewTab = 'issues' | 'prs' | 'discussions' | 'security'

/** `kind` is also the ContextLinkType of the item. */
export type GitHubViewItem =
  | { kind: 'issue'; data: GitHubIssue }
  | { kind: 'pr'; data: GitHubPullRequest }
  | { kind: 'discussion'; data: GitHubDiscussion }
  | { kind: 'security'; data: DependabotAlert }
  | { kind: 'advisory'; data: RepositoryAdvisory }

export type GitHubViewKind = GitHubViewItem['kind']

export const TAB_KINDS: Record<GitHubViewTab, readonly GitHubViewKind[]> = {
  issues: ['issue'],
  prs: ['pr'],
  discussions: ['discussion'],
  security: ['security', 'advisory'],
}

/** One row: an item together with the project it starts sessions in. */
export interface GitHubViewEntry {
  key: string
  project: Project
  item: GitHubViewItem
  /** Existing worktrees/sessions of this item, on every Jean server */
  matches: ContextLinkMatch[]
}

/** The rows of one project in the active tab. */
export interface GitHubViewGroup {
  project: Project
  entries: GitHubViewEntry[]
  isLoading: boolean
  error: Error | null
  /** GitHub has more items than the loaded list */
  hasMore: boolean
  /** The project lists items of more than one GitHub repository */
  showSource: boolean
}

export function itemRef(item: GitHubViewItem): ContextLinkRef {
  return {
    type: item.kind,
    id: item.kind === 'advisory' ? item.data.ghsaId : item.data.number,
  }
}

/** Unique across projects: two projects can both have issue #12. */
export function entryKey(projectId: string, item: GitHubViewItem): string {
  const id =
    item.kind === 'advisory' ? item.data.ghsaId : githubItemKey(item.data)
  return `${projectId}:${item.kind}:${id}`
}

export function itemLabel(item: GitHubViewItem): string {
  switch (item.kind) {
    case 'issue':
      return `issue #${item.data.number}`
    case 'pr':
      return `PR #${item.data.number}`
    case 'discussion':
      return `discussion #${item.data.number}`
    case 'security':
      return `alert #${item.data.number}`
    case 'advisory':
      return item.data.ghsaId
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
  }
}

/**
 * Rows for a search: the loaded items that match, then the items that only
 * GitHub's search found. A number ("123" or "#123") matches exactly.
 */
export function visibleItems(
  loaded: GitHubViewItem[],
  found: GitHubViewItem[],
  query: string,
  includeClosed: boolean
): GitHubViewItem[] {
  const number = parseItemNumber(query)
  const byNumber = (item: GitHubViewItem) =>
    item.kind !== 'advisory' && item.data.number === number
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
