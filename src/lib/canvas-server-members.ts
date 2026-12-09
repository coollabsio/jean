import type { ProjectServerTarget } from '@/services/project-server-targets'
import type { Worktree } from '@/types/projects'

/**
 * Which servers the project canvas lists when the selected repo is on more
 * than one Jean server. 'all' merges every online copy of the repo;
 * 'selected' shows only the selected project's server.
 */
export type CanvasServerFilter = 'all' | 'selected'

type ExistingTarget = Extract<ProjectServerTarget, { kind: 'existing' }>

export function existingServerTargets(
  targets: readonly ProjectServerTarget[]
): ExistingTarget[] {
  return targets.filter(
    (target): target is ExistingTarget => target.kind === 'existing'
  )
}

/**
 * The projects whose worktrees the canvas lists, selected project first.
 * Offline copies are left out: their worktrees cannot load.
 */
export function canvasMemberProjectIds(
  targets: readonly ProjectServerTarget[],
  selectedProjectId: string,
  filter: CanvasServerFilter
): string[] {
  const existing = existingServerTargets(targets)
  if (filter === 'selected' || existing.length < 2) return [selectedProjectId]
  const ids = [selectedProjectId]
  for (const target of existing) {
    if (target.online && !ids.includes(target.projectId)) {
      ids.push(target.projectId)
    }
  }
  return ids
}

/** Number of distinct servers among the listed member projects. */
export function countMemberServers(
  targets: readonly ProjectServerTarget[],
  memberProjectIds: readonly string[]
): number {
  const servers = new Set<string>()
  for (const target of existingServerTargets(targets)) {
    if (memberProjectIds.includes(target.projectId)) {
      servers.add(target.serverId)
    }
  }
  return Math.max(servers.size, memberProjectIds.length > 0 ? 1 : 0)
}

/** One list of every member's worktrees; a worktree id appears once. */
export function mergeMemberWorktrees(
  lists: readonly (readonly Worktree[] | undefined)[]
): Worktree[] {
  const loaded = lists.filter((list): list is Worktree[] => !!list)
  if (loaded.length === 1) return loaded[0] as Worktree[]
  const seen = new Set<string>()
  const merged: Worktree[] = []
  for (const list of loaded) {
    for (const worktree of list) {
      if (seen.has(worktree.id)) continue
      seen.add(worktree.id)
      merged.push(worktree)
    }
  }
  return merged
}
