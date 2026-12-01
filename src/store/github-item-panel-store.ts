import { create } from 'zustand'
import { useUIStore } from '@/store/ui-store'

export type GitHubItemType = 'issue' | 'pr' | 'security' | 'advisory'

export interface GitHubItemRef {
  projectPath: string
  /** Owner of `projectPath`; routes the fetch to the right Jean server */
  projectId: string | null | undefined
  type: GitHubItemType
  number: number
  ghsaId?: string
  /** `owner/name` when the item is not on the default remote */
  repo?: string
}

interface GitHubItemPanelState {
  /** Item that the right panel's GitHub tab shows, by worktree id */
  items: Record<string, GitHubItemRef>
  openItem: (worktreeId: string, item: GitHubItemRef) => void
}

/**
 * The issue/PR view is a right panel tab, so any button (toolbar, canvas row,
 * menu) can open it without owning a dialog. Each worktree keeps its own item.
 */
export const useGitHubItemPanelStore = create<GitHubItemPanelState>()(set => ({
  items: {},
  openItem: (worktreeId, item) => {
    set(state => ({ items: { ...state.items, [worktreeId]: item } }))
    useUIStore.getState().openRightPanelTab('github')
  },
}))

/** Identity of an item; ignores `repo` so a worktree link matches its context. */
export function githubItemKey(
  item: Pick<GitHubItemRef, 'type' | 'number' | 'ghsaId'>
) {
  return `${item.type}:${item.ghsaId ?? item.number}`
}

/** Short tab label, e.g. `PR #12`, `Issue #5` or the GHSA id. */
export function githubItemLabel(
  item: Pick<GitHubItemRef, 'type' | 'number' | 'ghsaId'>,
  pullRequestShort = 'PR'
) {
  switch (item.type) {
    case 'pr':
      return `${pullRequestShort} #${item.number}`
    case 'issue':
      return `Issue #${item.number}`
    case 'security':
      return `Security #${item.number}`
    case 'advisory':
      return item.ghsaId ?? 'Advisory'
  }
}

/** `owner/name` from a GitHub pull request or issue URL, else undefined. */
export function repoFromGitHubUrl(url: string | null | undefined) {
  const match = url?.match(
    /^https:\/\/github\.com\/([^/]+\/[^/]+)\/(?:pull|issues)\/\d+/
  )
  return match?.[1]
}

/** Open a worktree's linked pull request in the side panel. */
export function openWorktreePr(worktree: {
  id: string
  path: string
  project_id: string
  pr_number?: number
  pr_url?: string
}) {
  if (!worktree.pr_number) return
  useGitHubItemPanelStore.getState().openItem(worktree.id, {
    projectPath: worktree.path,
    projectId: worktree.project_id,
    type: 'pr',
    number: worktree.pr_number,
    repo: repoFromGitHubUrl(worktree.pr_url),
  })
}
