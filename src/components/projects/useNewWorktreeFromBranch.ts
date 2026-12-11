import { useCallback } from 'react'
import { useCreateWorktree } from '@/services/projects'
import { isBaseSession, type Worktree } from '@/types/projects'

/**
 * A new worktree can stack on a ready worktree that has its own branch.
 * The base session is on the default branch, so "New Worktree" covers it.
 */
export function canCreateWorktreeFromBranch(worktree: Worktree): boolean {
  return (
    !isBaseSession(worktree) &&
    (worktree.status ?? 'ready') === 'ready' &&
    !!worktree.branch
  )
}

/**
 * Creates a worktree stacked on another worktree's branch (issue #976). The
 * source branch becomes the base branch, so diffs and PRs target it, and the
 * new branch starts at its local tip, unpushed commits included.
 */
export function useNewWorktreeFromBranch() {
  const { mutate } = useCreateWorktree()
  return useCallback(
    (worktree: Worktree) =>
      mutate({
        projectId: worktree.project_id,
        baseBranch: worktree.branch,
        fromLocalBase: true,
      }),
    [mutate]
  )
}
