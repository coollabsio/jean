import { create } from 'zustand'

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
  item: GitHubItemRef | null
  open: boolean
  openItem: (item: GitHubItemRef) => void
  close: () => void
}

/**
 * The issue/PR side panel renders from one host at the app root, so any
 * button (toolbar, canvas row, menu) can open it without owning a dialog.
 */
export const useGitHubItemPanelStore = create<GitHubItemPanelState>()(set => ({
  item: null,
  open: false,
  openItem: item => set({ item, open: true }),
  // Keep `item` so the close animation still has content to show.
  close: () => set(state => (state.open ? { open: false } : state)),
}))

/** `owner/name` from a GitHub pull request or issue URL, else undefined. */
export function repoFromGitHubUrl(url: string | null | undefined) {
  const match = url?.match(
    /^https:\/\/github\.com\/([^/]+\/[^/]+)\/(?:pull|issues)\/\d+/
  )
  return match?.[1]
}

/** Open a worktree's linked pull request in the side panel. */
export function openWorktreePr(worktree: {
  path: string
  project_id: string
  pr_number?: number
  pr_url?: string
}) {
  if (!worktree.pr_number) return
  useGitHubItemPanelStore.getState().openItem({
    projectPath: worktree.path,
    projectId: worktree.project_id,
    type: 'pr',
    number: worktree.pr_number,
    repo: repoFromGitHubUrl(worktree.pr_url),
  })
}
