/**
 * Git status polling service
 *
 * This module provides functions to control the background git status polling
 * and listen for status updates from the Rust backend.
 */

import { invoke, useWsConnectionStatus } from '@/lib/transport'
import { listen, type UnlistenFn } from '@/lib/transport'
import { useEffect, useRef } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { create } from 'zustand'
import type { ExternalToast } from 'sonner'

import {
  isTauri,
  updateWorktreeCachedStatus,
  projectsQueryKeys,
} from '@/services/projects'
import type {
  DetectPrResponse,
  GitPushResponse,
  RecentWorktreeItem,
  Worktree,
} from '@/types/projects'
import type { GitDiff, CommitHistoryResult } from '@/types/git-diff'
import { toastActionLabel } from '@/lib/toast-action-label'
import { logger } from '@/lib/logger'
import { hasLocalMachine } from '@/lib/mobile-shell'
import {
  invokeOnServer,
  serverConnectionManager,
} from '@/lib/server-connections'
import type { ServerId } from '@/types/server-resource'
import { queryClient } from '@/lib/query-client'

// ============================================================================
// Git sync activity (pull/push in progress per worktree)
// ============================================================================

/** Count of running pull/push operations per worktree id (nesting-safe). */
const useGitSyncActivityStore = create<{ counts: Record<string, number> }>(
  () => ({ counts: {} })
)

function beginGitSync(worktreeId: string | undefined): () => void {
  if (!worktreeId) return () => undefined
  const adjust = (delta: number) =>
    useGitSyncActivityStore.setState(({ counts }) => {
      const next = (counts[worktreeId] ?? 0) + delta
      const { [worktreeId]: _, ...rest } = counts
      return { counts: next > 0 ? { ...rest, [worktreeId]: next } : rest }
    })
  adjust(1)
  return () => adjust(-1)
}

/** True while a pull, push, or sync runs on the worktree. */
export function useIsGitSyncing(worktreeId: string | undefined): boolean {
  return useGitSyncActivityStore(state =>
    worktreeId ? (state.counts[worktreeId] ?? 0) > 0 : false
  )
}

function invalidateJeanConfigQueries() {
  queryClient.invalidateQueries({ queryKey: ['run-scripts'] })
  queryClient.invalidateQueries({ queryKey: ['ports'] })
  queryClient.invalidateQueries({ queryKey: ['jean-config'] })
}

// ============================================================================
// Types
// ============================================================================

/**
 * Git branch status event from the Rust backend
 */
export interface GitStatusEvent {
  worktree_id: string
  current_branch: string
  base_branch: string
  /** Remote the base branch was compared against, when not origin */
  base_remote?: string
  behind_count: number
  ahead_count: number
  has_updates: boolean
  checked_at: number // Unix timestamp
  /** Lines added in uncommitted changes (working directory) */
  uncommitted_added: number
  /** Lines removed in uncommitted changes (working directory) */
  uncommitted_removed: number
  /** Lines added compared to base branch (origin/main) */
  branch_diff_added: number
  /** Lines removed compared to base branch (origin/main) */
  branch_diff_removed: number
  /** Commits the local base branch is ahead of origin (unpushed on base) */
  base_branch_ahead_count: number
  /** Commits the local base branch is behind origin */
  base_branch_behind_count: number
  /** Commits unique to this worktree (ahead of local base branch) */
  worktree_ahead_count: number
  /** Commits in HEAD not yet pushed to origin/current_branch */
  unpushed_count: number
  /** True when the backend bootstrap coordinator owns cache persistence. */
  cache_persisted?: boolean
}

/**
 * Compare status fields that affect the UI and persisted cache.
 *
 * `checked_at` is deliberately excluded: the poller emits a fresh timestamp
 * even when the repository state is unchanged, and treating that as a change
 * would trigger React notifications and a projects.json write every poll.
 */
export function areGitStatusValuesEqual(
  left: GitStatusEvent,
  right: GitStatusEvent
): boolean {
  return (
    left.worktree_id === right.worktree_id &&
    left.current_branch === right.current_branch &&
    left.base_branch === right.base_branch &&
    left.base_remote === right.base_remote &&
    left.behind_count === right.behind_count &&
    left.ahead_count === right.ahead_count &&
    left.has_updates === right.has_updates &&
    left.uncommitted_added === right.uncommitted_added &&
    left.uncommitted_removed === right.uncommitted_removed &&
    left.branch_diff_added === right.branch_diff_added &&
    left.branch_diff_removed === right.branch_diff_removed &&
    left.base_branch_ahead_count === right.base_branch_ahead_count &&
    left.base_branch_behind_count === right.base_branch_behind_count &&
    left.worktree_ahead_count === right.worktree_ahead_count &&
    left.unpushed_count === right.unpushed_count
  )
}

/** Apply a live Git status event to cached Recent rows for the worktree. */
export function syncRecentRowsWithGitStatus(
  rows: RecentWorktreeItem[],
  status: GitStatusEvent
): RecentWorktreeItem[] {
  let changed = false
  const nextRows = rows.map(row => {
    if (row.worktree.id !== status.worktree_id) return row
    const isBase = row.worktree.session_type === 'base'
    const added =
      status.uncommitted_added + (isBase ? 0 : status.branch_diff_added)
    const removed =
      status.uncommitted_removed + (isBase ? 0 : status.branch_diff_removed)
    if (row.added === added && row.removed === removed) return row
    changed = true
    return { ...row, added, removed }
  })
  return changed ? nextRows : rows
}

/**
 * Information needed to set up polling for a worktree
 */
export interface WorktreePollingInfo {
  worktreeId: string
  worktreePath: string
  baseBranch: string
  /** GitHub PR number (if a PR has been created) */
  prNumber?: number
  /** GitHub PR URL (if a PR has been created) */
  prUrl?: string
}

// ============================================================================
// Commands
// ============================================================================

function logBackgroundPollingError(command: string, error: unknown) {
  logger.debug('Background git polling command failed', { command, error })
}

/**
 * Set the application focus state for the background task manager.
 * Polling only occurs when the app is focused.
 */
export async function setAppFocusState(focused: boolean): Promise<void> {
  if (!isTauri()) return
  // Each server polls only the worktrees of clients that reported focus, so
  // tell every connected remote server too. The phone core does not poll.
  const calls: Promise<unknown>[] = onlineRemoteServerIds().map(serverId =>
    invokeOnServer(serverId, 'set_app_focus_state', { focused })
  )
  if (hasLocalMachine()) calls.push(invoke('set_app_focus_state', { focused }))
  await Promise.all(calls)
}

function onlineRemoteServerIds(): ServerId[] {
  return [...serverConnectionManager.getSnapshot().values()]
    .filter(server => server.status === 'online')
    .map(server => server.serverId)
}

/**
 * Set the active worktree for git status polling.
 * Pass null to clear the active worktree and stop polling.
 */
export async function setActiveWorktreeForPolling(
  info: WorktreePollingInfo | null
): Promise<void> {
  if (!isTauri()) return

  if (info) {
    await invoke('set_active_worktree_for_polling', {
      worktreeId: info.worktreeId,
      worktreePath: info.worktreePath,
      baseBranch: info.baseBranch,
      prNumber: info.prNumber ?? null,
      prUrl: info.prUrl ?? null,
    })
  } else if (hasLocalMachine()) {
    // Clearing carries no worktree id, so the phone app has no server to tell.
    await invoke('set_active_worktree_for_polling', {
      worktreeId: null,
      worktreePath: null,
      baseBranch: null,
      prNumber: null,
      prUrl: null,
    })
  }
}

/**
 * Ask a server to poll now. `worktreeId` routes the request to the server that
 * owns the worktree. Without it the active transport gets it, except in the
 * phone app: its active transport is the phone core, which does not poll.
 * Best effort: a failed refresh must not fail the git operation before it.
 */
async function triggerImmediatePoll(
  command: string,
  worktreeId?: string | null
): Promise<void> {
  if (!isTauri()) return
  if (!worktreeId && !hasLocalMachine()) return
  try {
    await invoke(command, worktreeId ? { worktreeId } : undefined)
  } catch (error) {
    logger.warn(`${command} failed`, { error })
  }
}

/**
 * Trigger an immediate git status poll.
 *
 * This bypasses the normal polling interval and debounce timer.
 * Useful after git operations like pull, push, commit, etc.
 */
export function triggerImmediateGitPoll(
  worktreeId?: string | null
): Promise<void> {
  return triggerImmediatePoll('trigger_immediate_git_poll', worktreeId)
}

/**
 * Pull changes from remote origin.
 *
 * @param worktreePath - Path to the worktree/repository
 * @param baseBranch - The base branch to pull from (e.g., 'main')
 * @returns Output from git pull command
 */
export async function gitPull(
  worktreeId: string,
  worktreePath: string,
  baseBranch: string,
  remote?: string
): Promise<string> {
  if (!isTauri()) {
    throw new Error('Git pull needs a backend connection')
  }
  return invoke<string>('git_pull', {
    worktreeId,
    worktreePath,
    baseBranch,
    remote: remote ?? null,
  })
}

/**
 * Stash all local changes including untracked files.
 */
export async function gitStash(
  worktreeId: string,
  worktreePath: string
): Promise<string> {
  if (!isTauri()) {
    throw new Error('Git stash needs a backend connection')
  }
  return invoke<string>('git_stash', { worktreeId, worktreePath })
}

/**
 * Pop the most recent stash.
 */
export async function gitStashPop(
  worktreeId: string,
  worktreePath: string
): Promise<string> {
  if (!isTauri()) {
    throw new Error('Git stash pop needs a backend connection')
  }
  return invoke<string>('git_stash_pop', { worktreeId, worktreePath })
}

// ============================================================================
// Consolidated Git Pull
// ============================================================================

export interface GitPullOptions {
  worktreeId: string
  worktreePath: string
  baseBranch: string
  branchLabel?: string
  projectId?: string
  remote?: string
  onMergeConflict?: () => void
  /** Reuse an existing toast id (e.g. from performGitSync) */
  toastId?: string | number
  /** Override the loading toast message */
  loadingMessage?: string
  /** Override the success toast message */
  successMessage?: string
  /**
   * When true, leave the toast in loading state on success so the caller can
   * continue a multi-step flow (e.g. push after pull during sync).
   */
  keepLoadingOnSuccess?: boolean
}

/**
 * Consolidated git pull with auto-stash support.
 *
 * When pull fails because local changes would be overwritten:
 * - If no build/yolo session is running on the worktree → auto-stash, pull, unstash
 * - If a build/yolo session is running → show error, refuse to stash
 *
 * All 9 pull locations in the app should use this function.
 *
 * @returns true if pull completed successfully, false on failure/conflict
 */
export async function performGitPull(opts: GitPullOptions): Promise<boolean> {
  const {
    worktreeId,
    worktreePath,
    baseBranch,
    branchLabel,
    projectId,
    remote,
    onMergeConflict,
    toastId: existingToastId,
    loadingMessage,
    successMessage,
    keepLoadingOnSuccess,
  } = opts
  const [{ toast }, { useChatStore }] = await Promise.all([
    import('sonner'),
    import('@/store/chat-store'),
  ])

  const { setWorktreeLoading, clearWorktreeLoading } = useChatStore.getState()

  if (worktreeId) {
    setWorktreeLoading(worktreeId, 'commit')
  }
  const endGitSync = beginGitSync(worktreeId)
  const label = branchLabel || baseBranch
  const toastId =
    existingToastId ??
    toast.loading(loadingMessage ?? `Pulling changes on ${label}...`)
  if (existingToastId && loadingMessage) {
    toast.loading(loadingMessage, { id: existingToastId })
  }

  try {
    await gitPull(worktreeId, worktreePath, baseBranch, remote)
    await triggerImmediateGitPoll(worktreeId)
    invalidateJeanConfigQueries()
    if (projectId) fetchWorktreesStatus(projectId)
    if (keepLoadingOnSuccess) {
      // Caller continues the flow (e.g. push after pull)
    } else {
      toast.success(successMessage ?? 'Changes pulled', { id: toastId })
    }
    return true
  } catch (error) {
    const errorStr = String(error)

    // Auto-stash path: local changes would be overwritten
    if (
      errorStr.includes('local changes') &&
      (errorStr.includes('would be overwritten') ||
        errorStr.includes('Please commit your changes or stash'))
    ) {
      // Safety: refuse if a build/yolo session is running on this worktree
      if (
        worktreeId &&
        useChatStore.getState().isWorktreeRunningNonPlan(worktreeId)
      ) {
        toast.error(
          'Cannot auto-stash: a Build or Full access session is running on this worktree. Stop it first.',
          { id: toastId }
        )
        return false
      }

      toast.loading('Auto-stashing local changes...', { id: toastId })
      try {
        await gitStash(worktreeId, worktreePath)
        await gitPull(worktreeId, worktreePath, baseBranch, remote)
        toast.loading('Restoring stashed changes...', { id: toastId })
        await gitStashPop(worktreeId, worktreePath)
        await triggerImmediateGitPoll(worktreeId)
        invalidateJeanConfigQueries()
        if (projectId) fetchWorktreesStatus(projectId)
        if (keepLoadingOnSuccess) {
          toast.loading(loadingMessage ?? `Syncing ${label}...`, {
            id: toastId,
          })
        } else {
          toast.success(
            successMessage ??
              'Pulled (auto-stashed and restored local changes)',
            {
              id: toastId,
            }
          )
        }
        return true
      } catch (stashError) {
        const stashErrStr = String(stashError)
        if (
          stashErrStr.includes('CONFLICT') ||
          stashErrStr.includes('Merge conflict')
        ) {
          toast.warning('Auto-stash pop caused merge conflicts', {
            id: toastId,
            duration: Infinity,
            action: {
              label: toastActionLabel('Resolve Conflicts'),
              onClick: () => {
                if (onMergeConflict) {
                  onMergeConflict()
                  return
                }
                window.dispatchEvent(
                  new CustomEvent('magic-command', {
                    detail: { command: 'resolve-conflicts' },
                  })
                )
              },
            },
          })
        } else {
          toast.error('Auto-stash failed', {
            id: toastId,
            duration: Infinity,
            description:
              stashErrStr.length > 200
                ? stashErrStr.slice(0, 200) + '…'
                : stashErrStr,
          })
        }
        return false
      }
    }

    // Merge conflict path
    if (errorStr.includes('Merge conflicts in:')) {
      toast.warning('Pull resulted in merge conflicts', {
        id: toastId,
        duration: Infinity,
        action: {
          label: toastActionLabel('Resolve Conflicts'),
          onClick: () => {
            if (onMergeConflict) {
              onMergeConflict()
              return
            }
            window.dispatchEvent(
              new CustomEvent('magic-command', {
                detail: { command: 'resolve-conflicts' },
              })
            )
          },
        },
      })
      return false
    }

    toast.error(`Pull failed: ${errorStr}`, { id: toastId })
    return false
  } finally {
    if (worktreeId) {
      clearWorktreeLoading(worktreeId)
    }
    endGitSync()
  }
}

/**
 * The branch to pull when the backend stopped a force push because the remote
 * branch has unseen commits, else null. The text comes from ForcePushLease
 * (internal/projects/forcepush.go).
 */
export function unseenRemoteCommits(
  error: unknown
): { remote: string; branch: string } | null {
  const match = /git pull --no-rebase (\S+) (\S+)' in this worktree/.exec(
    String(error)
  )
  return match?.[1] && match[2] ? { remote: match[1], branch: match[2] } : null
}

/**
 * Toast options for a failed push: a "Pull & push" button when the remote
 * branch has unseen commits, else undefined. It pulls the pushed branch, not
 * the base branch.
 */
export function pullAndPushToastOptions(
  error: unknown,
  target: Omit<GitPullOptions, 'baseBranch' | 'remote'> & { prNumber?: number }
): ExternalToast | undefined {
  const unseen = unseenRemoteCommits(error)
  if (!unseen) return undefined
  const { worktreeId, worktreePath, projectId, onMergeConflict, prNumber } =
    target
  return {
    duration: Infinity,
    action: {
      label: toastActionLabel('Pull & push'),
      onClick: () =>
        void performGitSync({
          needsPull: true,
          needsPush: true,
          pull: {
            worktreeId,
            worktreePath,
            projectId,
            onMergeConflict,
            baseBranch: unseen.branch,
            remote: unseen.remote,
          },
          prNumber,
          pushRemote: unseen.remote,
        }),
    },
  }
}

export interface GitSyncOptions {
  /** When true, pull first (if pull fails, push is skipped) */
  needsPull: boolean
  /** Whether the branch needs pushing before the sync starts */
  needsPush: boolean
  pull: GitPullOptions
  prNumber?: number
  /** Remote for push (caller resolves multi-remote pickers first) */
  pushRemote?: string
}

/**
 * One-click git sync: pull (when behind) then push.
 * Uses a single "Syncing …" toast for the whole operation.
 * A successful pull is always followed by a push because merging the remote
 * branch can create a new local commit that was not ahead before the pull.
 * Skips push if pull was requested and failed.
 */
export async function performGitSync(opts: GitSyncOptions): Promise<void> {
  const { needsPull, needsPush, pull } = opts
  const shouldPush = needsPush || needsPull

  if (!needsPull && !needsPush) return

  // Covers the gap between pull and push so the indicator does not flicker
  const endGitSync = beginGitSync(pull.worktreeId)
  try {
    await runGitSync(opts, shouldPush)
  } finally {
    endGitSync()
  }
}

async function runGitSync(
  { needsPull, pull, prNumber, pushRemote }: GitSyncOptions,
  shouldPush: boolean
): Promise<void> {
  const [{ toast }] = await Promise.all([import('sonner')])
  const label = pull.branchLabel || pull.baseBranch
  const toastId = toast.loading(`Syncing ${label}...`)

  if (needsPull) {
    const pulled = await performGitPull({
      ...pull,
      toastId,
      loadingMessage: `Syncing ${label}...`,
      successMessage: 'Synced with remote',
      keepLoadingOnSuccess: shouldPush,
    })
    if (!pulled) return
  }

  if (!shouldPush) return

  try {
    const result = await gitPush(
      pull.worktreePath,
      prNumber,
      pushRemote,
      pull.worktreeId || pull.projectId
    )
    await triggerImmediateGitPoll(pull.worktreeId)
    if (pull.projectId) fetchWorktreesStatus(pull.projectId)
    if (result.permissionDenied) {
      toast.error('Sync failed', {
        id: toastId,
        duration: Infinity,
        description: result.output.trim() || 'The remote rejected the push.',
      })
    } else if (result.fellBack) {
      toast.warning(
        'Could not push to PR branch, pushed to new branch instead',
        { id: toastId }
      )
    } else {
      toast.success('Synced with remote', { id: toastId })
    }
  } catch (error) {
    toast.error(`Sync failed: ${error}`, {
      ...pullAndPushToastOptions(error, { ...pull, prNumber }),
      id: toastId,
    })
  }
}

/**
 * Push current branch to remote. If prNumber is provided, uses PR-aware push
 * that handles fork remotes and uses --force-with-lease.
 * Falls back to creating a new branch if pushing to the PR branch fails.
 *
 * @param worktreePath - Path to the worktree/repository
 * @param prNumber - Optional PR number for PR-aware push
 * @returns Push result including whether it fell back to a new branch
 */
export async function gitPush(
  worktreePath: string,
  prNumber?: number,
  remote?: string,
  ownerId?: string
): Promise<GitPushResponse> {
  if (!isTauri()) {
    throw new Error('Git push needs a backend connection')
  }
  const endGitSync = beginGitSync(ownerId)
  try {
    return await invoke<GitPushResponse>('git_push', {
      worktreePath,
      prNumber: prNumber ?? null,
      remote: remote ?? null,
      worktreeId: ownerId,
    })
  } finally {
    endGitSync()
  }
}

export interface GitRemote {
  name: string
}

/** The worktree or project whose path a repository command receives. */
export type GitRepoOwner =
  | { worktreeId: string; projectId?: never }
  | { projectId: string; worktreeId?: never }

function sortRemotesOriginFirst(remotes: GitRemote[]): GitRemote[] {
  const origin = remotes.find(remote => remote.name === 'origin')
  if (!origin) return remotes
  return [origin, ...remotes.filter(remote => remote.name !== 'origin')]
}

/**
 * Get all git remotes for a repository.
 */
export async function getGitRemotes(
  owner: GitRepoOwner,
  repoPath: string
): Promise<GitRemote[]> {
  const remotes = await invoke<GitRemote[]>('get_git_remotes', {
    worktreeId: owner.worktreeId,
    projectId: owner.projectId,
    repoPath,
  })
  return sortRemotesOriginFirst(remotes)
}

/**
 * Remove a git remote from a repository.
 */
export async function removeGitRemote(
  owner: GitRepoOwner,
  repoPath: string,
  remoteName: string
): Promise<void> {
  await invoke('remove_git_remote', {
    worktreeId: owner.worktreeId,
    projectId: owner.projectId,
    repoPath,
    remoteName,
  })
}

/**
 * Fetch git status for all worktrees in a project.
 *
 * This is used to populate status indicators in the sidebar without requiring
 * each worktree to be selected first. Status is fetched in parallel and emitted
 * via the existing `git:status-update` event channel.
 *
 * @param projectId - The project ID to fetch worktree statuses for
 */
export async function fetchWorktreesStatus(projectId: string): Promise<void> {
  if (!isTauri()) return
  await invoke('fetch_worktrees_status', { projectId })
}

// ============================================================================
// Remote polling (PR status, etc.)
// ============================================================================

/**
 * Set all worktrees for background git status sweep polling.
 *
 * Every 2 minutes the sweep refreshes all of them except the active one,
 * to keep uncommitted diff stats up to date even when not actively selected.
 */
export async function setAllWorktreesForPolling(
  worktrees: {
    worktreeId: string
    worktreePath: string
    baseBranch: string
  }[]
): Promise<void> {
  if (!isTauri()) return
  await invoke('set_all_worktrees_for_polling', { worktrees })
}

/**
 * Set all worktrees with open PRs for background sweep polling.
 *
 * Every 5 minutes the sweep refreshes all of them except the active one,
 * to detect PR merges even when the worktree isn't actively selected.
 */
export async function setPrWorktreesForPolling(
  worktrees: {
    worktreeId: string
    worktreePath: string
    baseBranch: string
    prNumber: number
    prUrl: string
  }[]
): Promise<void> {
  if (!isTauri()) return
  await invoke('set_pr_worktrees_for_polling', { worktrees })
}

/**
 * Trigger an immediate remote poll.
 *
 * This bypasses the normal remote polling interval.
 * Useful when you want to force-refresh PR status.
 */
export function triggerImmediateRemotePoll(
  worktreeId?: string | null
): Promise<void> {
  return triggerImmediatePoll('trigger_immediate_remote_poll', worktreeId)
}

/** Keep a worktree id on path-based git commands so routing can see its owner. */
function withWorktreeOwner(
  worktreeId: string | undefined,
  args: Record<string, unknown>
): Record<string, unknown> {
  return worktreeId ? { worktreeId, ...args } : args
}

/**
 * Get detailed git diff for a worktree.
 *
 * @param worktreePath - Path to the worktree/repository
 * @param diffType - "uncommitted" for working directory changes, "branch" for changes vs base branch
 * @param baseBranch - Base branch name (used for "branch" diff type)
 * @param baseRemote - Remote the base branch lives on (defaults to origin)
 */
/** Narrows getGitDiff. */
export interface GitDiffScope {
  /** List the files with counts and hash, without patch text */
  filesOnly?: boolean
  /** Only these repo-relative paths (both paths of a rename) */
  paths?: string[]
}

export async function getGitDiff(
  worktreePath: string,
  diffType: 'uncommitted' | 'branch',
  baseBranch?: string,
  baseRemote?: string,
  worktreeId?: string,
  scope?: GitDiffScope
): Promise<GitDiff> {
  if (!isTauri()) {
    throw new Error('Git diff needs a backend connection')
  }
  const diff = await invoke<GitDiff>(
    'get_git_diff',
    withWorktreeOwner(worktreeId, {
      worktreePath,
      diffType,
      baseBranch,
      baseRemote,
      ...scope,
    })
  )
  // A path-limited diff has the totals of its paths only.
  if (worktreeId && !scope?.paths) syncGitStatusDiffTotals(worktreeId, diff)
  return diff
}

/**
 * Write fresh diff totals into the polled git status, so header counts match
 * the diff the user just opened instead of waiting for the next poll.
 */
function syncGitStatusDiffTotals(worktreeId: string, diff: GitDiff) {
  const added = diff.total_additions
  const removed = diff.total_deletions
  queryClient.setQueryData<GitStatusEvent | null>(
    gitStatusQueryKeys.worktree(worktreeId),
    status => {
      if (!status) return status
      if (diff.diff_type === 'uncommitted') {
        if (
          status.uncommitted_added === added &&
          status.uncommitted_removed === removed
        )
          return status
        return {
          ...status,
          uncommitted_added: added,
          uncommitted_removed: removed,
        }
      }
      // Branch totals only match when the diff used the same base as the poll
      const statusBase = `${status.base_remote ?? 'origin'}/${status.base_branch}`
      if (diff.base_ref !== statusBase) return status
      if (
        status.branch_diff_added === added &&
        status.branch_diff_removed === removed
      )
        return status
      return {
        ...status,
        branch_diff_added: added,
        branch_diff_removed: removed,
      }
    }
  )
}

/**
 * Get paginated commit history for a branch.
 *
 * @param worktreePath - Path to the worktree/repository
 * @param branch - Branch name (defaults to HEAD if omitted)
 * @param limit - Max commits to return (default 50)
 * @param skip - Number of commits to skip (for pagination)
 */
export async function getCommitHistory(
  worktreePath: string,
  branch?: string,
  limit?: number,
  skip?: number,
  worktreeId?: string
): Promise<CommitHistoryResult> {
  if (!isTauri()) {
    throw new Error('Commit history needs a backend connection')
  }
  return invoke<CommitHistoryResult>(
    'get_commit_history',
    withWorktreeOwner(worktreeId, {
      worktreePath,
      branch: branch ?? null,
      limit: limit ?? null,
      skip: skip ?? null,
    })
  )
}

/**
 * Get the unified diff for a single commit.
 *
 * @param worktreePath - Path to the worktree/repository
 * @param commitSha - Full or short SHA of the commit
 */
export async function getCommitDiff(
  worktreePath: string,
  commitSha: string,
  worktreeId?: string
): Promise<GitDiff> {
  if (!isTauri()) {
    throw new Error('Commit diff needs a backend connection')
  }
  return invoke<GitDiff>(
    'get_commit_diff',
    withWorktreeOwner(worktreeId, {
      worktreePath,
      commitSha,
    })
  )
}

/**
 * Get local branches for a repository by path.
 */
export async function getRepoBranches(
  repoPath: string,
  worktreeId?: string
): Promise<string[]> {
  if (!isTauri()) {
    throw new Error('Branch listing needs a backend connection')
  }
  return invoke<string[]>(
    'get_repo_branches',
    withWorktreeOwner(worktreeId, { repoPath })
  )
}

/**
 * Revert a single file to its HEAD state, discarding uncommitted changes.
 */
export async function revertFile(
  worktreePath: string,
  filePath: string,
  fileStatus: string,
  worktreeId?: string
): Promise<void> {
  if (!isTauri()) {
    throw new Error('Revert file needs a backend connection')
  }
  return invoke(
    'revert_file',
    withWorktreeOwner(worktreeId, { worktreePath, filePath, fileStatus })
  )
}

// ============================================================================
// Query Keys
// ============================================================================

export const gitStatusQueryKeys = {
  all: ['git-status'] as const,
  worktree: (worktreeId: string) =>
    [...gitStatusQueryKeys.all, worktreeId] as const,
}

// ============================================================================
// Hooks
// ============================================================================

/**
 * Hook to listen for git status update events from the backend.
 *
 * This hook sets up an event listener for 'git:status-update' events
 * and updates the query cache with the new status.
 */
export function useGitStatusEvents(
  onStatusUpdate?: (status: GitStatusEvent) => void
) {
  const queryClient = useQueryClient()
  const wsConnected = useWsConnectionStatus()

  useEffect(() => {
    if (!isTauri()) return

    const unlistenPromises: Promise<UnlistenFn>[] = []

    // Listen for git status updates
    unlistenPromises.push(
      listen<GitStatusEvent>('git:status-update', event => {
        const status = event.payload

        // PERFORMANCE: Check existing cache before updating to detect branch changes
        const existingStatus = queryClient.getQueryData<GitStatusEvent>(
          gitStatusQueryKeys.worktree(status.worktree_id)
        )

        const statusChanged =
          !existingStatus || !areGitStatusValuesEqual(existingStatus, status)

        // Avoid notifying every status subscriber when only checked_at changed.
        if (statusChanged) {
          queryClient.setQueryData(
            gitStatusQueryKeys.worktree(status.worktree_id),
            status
          )
          queryClient.setQueriesData<{ items: RecentWorktreeItem[] }>(
            { queryKey: ['recent-worktrees'] },
            current => {
              if (!current) return current
              const items = syncRecentRowsWithGitStatus(current.items, status)
              return items === current.items ? current : { ...current, items }
            }
          )
        }
        if (
          !existingStatus ||
          existingStatus.current_branch !== status.current_branch
        ) {
          const worktreesQueries = queryClient.getQueriesData<Worktree[]>({
            queryKey: projectsQueryKeys.all,
          })
          for (const [key, worktrees] of worktreesQueries) {
            if (!worktrees || !Array.isArray(worktrees)) continue
            const idx = worktrees.findIndex(w => w.id === status.worktree_id)
            const match = idx !== -1 ? worktrees[idx] : undefined
            if (match && match.branch !== status.current_branch) {
              const updated = [...worktrees]
              const patch: Partial<Worktree> = { branch: status.current_branch }
              // For base sessions, also update the display name to match the branch
              if (match.session_type === 'base') {
                patch.name = status.current_branch
              }
              updated[idx] = { ...match, ...patch }
              queryClient.setQueryData(key, updated)

              // Auto-detect PR for the new branch (fire-and-forget)
              invoke<DetectPrResponse | null>('detect_and_link_pr', {
                worktreeId: status.worktree_id,
                worktreePath: match.path,
              })
                .then(result => {
                  if (result || match.pr_number) {
                    // PR found or old PR needs clearing — refresh worktree data
                    queryClient.invalidateQueries({
                      queryKey: projectsQueryKeys.worktrees(match.project_id),
                    })
                  }
                })
                .catch(() => {
                  /* noop - PR detection is best-effort */
                })
            }
          }
        }

        // Persist only meaningful changes (fire and forget). The backend also
        // guards its full-file write for races with other status listeners.
        if (statusChanged && !status.cache_persisted) {
          updateWorktreeCachedStatus(
            status.worktree_id,
            status.current_branch,
            null, // pr_status - handled by pr-status service
            null, // check_status - handled by pr-status service
            status.behind_count,
            status.ahead_count,
            status.uncommitted_added,
            status.uncommitted_removed,
            status.branch_diff_added,
            status.branch_diff_removed,
            status.base_branch_ahead_count,
            status.base_branch_behind_count,
            status.worktree_ahead_count,
            status.unpushed_count
          ).catch(console.error)
        }

        // Call the optional callback
        onStatusUpdate?.(status)
      })
    )

    // Cleanup listeners on unmount
    const unlistens: UnlistenFn[] = []
    Promise.all(unlistenPromises).then(fns => {
      unlistens.push(...fns)
    })

    return () => {
      unlistens.forEach(unlisten => unlisten())
    }
  }, [queryClient, onStatusUpdate, wsConnected])
}

/**
 * Hook to manage app focus state for the background task manager.
 *
 * This hook sets up window focus/blur listeners and notifies the
 * Rust backend when the app gains or loses focus.
 */
export function useAppFocusTracking() {
  const isMounted = useRef(true)
  const wsConnected = useWsConnectionStatus()

  useEffect(() => {
    if (!isTauri()) return

    isMounted.current = true

    const handleFocus = () => {
      if (isMounted.current) {
        void setAppFocusState(true).catch(error =>
          logBackgroundPollingError('set_app_focus_state', error)
        )
      }
    }

    const handleBlur = () => {
      if (isMounted.current) {
        void setAppFocusState(false).catch(error =>
          logBackgroundPollingError('set_app_focus_state', error)
        )
      }
    }

    // Set up listeners
    window.addEventListener('focus', handleFocus)
    window.addEventListener('blur', handleBlur)

    const reportCurrentFocus = () =>
      void setAppFocusState(document.hasFocus()).catch(error =>
        logBackgroundPollingError('set_app_focus_state', error)
      )
    reportCurrentFocus()

    // A server forgets a client's focus when its connection drops; report it
    // again when the set of online remote servers changes.
    let onlineKey = onlineRemoteServerIds().join(',')
    const unsubscribeServers = serverConnectionManager.subscribe(() => {
      const next = onlineRemoteServerIds().join(',')
      if (next === onlineKey) return
      onlineKey = next
      reportCurrentFocus()
    })

    return () => {
      isMounted.current = false
      window.removeEventListener('focus', handleFocus)
      window.removeEventListener('blur', handleBlur)
      unsubscribeServers()
    }
  }, [wsConnected])
}

/**
 * Hook to get the cached git status for a worktree.
 *
 * This returns the most recent status update from the background polling.
 * Returns undefined if no status has been received yet.
 */
export function useGitStatus(worktreeId: string | null) {
  return useQuery({
    queryKey: worktreeId
      ? gitStatusQueryKeys.worktree(worktreeId)
      : ['git-status', 'none'],
    queryFn: () => null as GitStatusEvent | null, // Status comes from events, not fetching
    enabled: !!worktreeId,
    staleTime: Infinity, // Never refetch automatically; data comes from events
    gcTime: 1000 * 60 * 2,
  })
}

/**
 * Hook to set up polling for a specific worktree.
 *
 * When the worktree changes, this hook updates the backend
 * with the new worktree information for polling.
 */
export function useWorktreePolling(info: WorktreePollingInfo | null) {
  const prevInfoRef = useRef<WorktreePollingInfo | null>(null)
  const wsConnected = useWsConnectionStatus()

  useEffect(() => {
    if (!isTauri()) return

    // Check if the info has actually changed
    const prevInfo = prevInfoRef.current
    const hasChanged =
      info?.worktreeId !== prevInfo?.worktreeId ||
      info?.worktreePath !== prevInfo?.worktreePath ||
      info?.baseBranch !== prevInfo?.baseBranch ||
      info?.prNumber !== prevInfo?.prNumber ||
      info?.prUrl !== prevInfo?.prUrl

    if (hasChanged) {
      void setActiveWorktreeForPolling(info).catch(error =>
        logBackgroundPollingError('set_active_worktree_for_polling', error)
      )
      prevInfoRef.current = info
    }
  }, [info, wsConnected])

  // Clear polling on unmount
  useEffect(() => {
    return () => {
      if (isTauri()) {
        void setActiveWorktreeForPolling(null).catch(error =>
          logBackgroundPollingError('set_active_worktree_for_polling', error)
        )
      }
    }
  }, [])
}

/**
 * Hook to fetch git status for all worktrees in a project.
 *
 * This triggers a backend call that fetches status for all worktrees
 * and emits events that update the query cache via useGitStatusEvents.
 *
 * @param projectId - The project ID to fetch worktree statuses for
 * @param enabled - Whether to fetch (e.g., only when project is expanded)
 */
export function useFetchWorktreesStatus(
  projectId: string | null,
  enabled: boolean
) {
  return useQuery({
    queryKey: ['worktrees-status-fetch', projectId],
    queryFn: async () => {
      if (!projectId) return null
      await fetchWorktreesStatus(projectId)
      return { fetchedAt: Date.now() }
    },
    enabled: !!projectId && enabled && isTauri(),
    staleTime: 1000 * 60 * 2, // 2 minutes - won't refetch if recently done
    gcTime: 1000 * 60 * 5, // Keep in cache for 5 minutes
  })
}
