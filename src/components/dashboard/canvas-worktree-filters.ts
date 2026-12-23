import type { LucideIcon } from '@/components/icons/reicon'
import {
  Bot,
  CircleDot,
  GitBranch,
  GitPullRequestArrow,
  Home,
  Sentry,
  ShieldAlert,
} from '@/components/icons/reicon'
import { LinearIcon } from '@/components/icons/LinearIcon'
import { PlaneIcon } from '@/components/icons/PlaneIcon'
import { OrbitIcon } from '@/components/icons/OrbitIcon'
import { getWorktreeLabels } from '@/lib/worktree-labels'
import { isBaseSession, type Worktree } from '@/types/projects'

export type CanvasPredefinedFilterTab =
  | 'all'
  | 'manual'
  | 'issues'
  | 'prs'
  | 'security'
  | 'linear'
  | 'sentry'
  | 'plane'
  | 'orbit'
  | 'auto_fix'
export type CanvasLabelFilterTab = `label:${string}`
export type CanvasFilterTab = CanvasPredefinedFilterTab | CanvasLabelFilterTab

export interface CanvasPredefinedFilterTabItem {
  value: CanvasPredefinedFilterTab
  label: string
  icon: LucideIcon
  settingsPane?: string
  badge?: string
}

export const CANVAS_FILTER_TABS: CanvasPredefinedFilterTabItem[] = [
  { value: 'all', label: 'All', icon: Home },
  { value: 'manual', label: 'Manual', icon: GitBranch },
  { value: 'issues', label: 'Issues', icon: CircleDot },
  { value: 'prs', label: 'PRs', icon: GitPullRequestArrow },
  { value: 'security', label: 'Security', icon: ShieldAlert },
  { value: 'linear', label: 'Linear', icon: LinearIcon },
  { value: 'sentry', label: 'Sentry', icon: Sentry },
  { value: 'plane', label: 'Plane', icon: PlaneIcon },
  { value: 'orbit', label: 'Orbit', icon: OrbitIcon },
  {
    value: 'auto_fix',
    label: 'Mr. Robot',
    icon: Bot,
    settingsPane: 'auto-fix',
    badge: 'Beta',
  },
]

export function isLabelFilterTab(
  value: CanvasFilterTab
): value is CanvasLabelFilterTab {
  return value.startsWith('label:')
}

export function isAutoFixWorktree(worktree: Worktree): boolean {
  return worktree.origin === 'auto_fix'
}

/** Worktree created from a GitHub/GitLab issue. Linear issues have their own tab. */
export function isIssueWorktree(worktree: Worktree): boolean {
  return worktree.issue_number != null
}

export function isLinearWorktree(worktree: Worktree): boolean {
  return !!worktree.linear_issue_identifier?.trim()
}

export function isSentryWorktree(worktree: Worktree): boolean {
  return !!worktree.sentry_issue_short_id?.trim()
}

export function isPlaneWorktree(worktree: Worktree): boolean {
  return !!worktree.plane_work_item_identifier?.trim()
}

export function isOrbitWorktree(worktree: Worktree): boolean {
  return !!worktree.orbit_task?.task_id?.trim()
}

export function isPrWorktree(worktree: Worktree): boolean {
  return worktree.pr_number != null
}

export function isSecurityWorktree(worktree: Worktree): boolean {
  return (
    worktree.security_alert_number != null ||
    !!worktree.advisory_ghsa_id?.trim()
  )
}

export function isManualWorktree(worktree: Worktree): boolean {
  return (
    !isBaseSession(worktree) &&
    !isAutoFixWorktree(worktree) &&
    !isIssueWorktree(worktree) &&
    !isLinearWorktree(worktree) &&
    !isSentryWorktree(worktree) &&
    !isPlaneWorktree(worktree) &&
    !isOrbitWorktree(worktree) &&
    !isPrWorktree(worktree) &&
    !isSecurityWorktree(worktree)
  )
}

export function matchesCanvasFilterTab(
  worktree: Worktree,
  activeFilterTab: CanvasFilterTab
): boolean {
  if (isAutoFixWorktree(worktree)) return activeFilterTab === 'auto_fix'

  if (isLabelFilterTab(activeFilterTab)) {
    const labelName = activeFilterTab.slice('label:'.length).toLowerCase()
    return getWorktreeLabels(worktree).some(
      label => label.name.toLowerCase() === labelName
    )
  }

  switch (activeFilterTab) {
    case 'all':
      return !isAutoFixWorktree(worktree)
    case 'manual':
      return isManualWorktree(worktree)
    case 'issues':
      return isIssueWorktree(worktree) && !isAutoFixWorktree(worktree)
    case 'prs':
      return isPrWorktree(worktree) && !isAutoFixWorktree(worktree)
    case 'security':
      return isSecurityWorktree(worktree) && !isAutoFixWorktree(worktree)
    case 'linear':
      return isLinearWorktree(worktree)
    case 'sentry':
      return isSentryWorktree(worktree)
    case 'plane':
      return isPlaneWorktree(worktree)
    case 'orbit':
      return isOrbitWorktree(worktree)
    case 'auto_fix':
      return isAutoFixWorktree(worktree)
  }
}

/**
 * Return the lower-cased worktree fields that the canvas search indexes.
 *
 * Keep each field as a separate term so a query cannot match across two
 * unrelated fields after they are joined. The canvas evaluates these terms
 * once per worktree instead of rebuilding/normalizing them for every session.
 */
export function getCanvasWorktreeSearchTerms(worktree: Worktree): string[] {
  const values = [
    worktree.name,
    worktree.branch,
    ...getWorktreeLabels(worktree).map(label => label.name),
    worktree.pr_number != null ? worktree.pr_number.toString() : null,
    worktree.issue_number != null ? worktree.issue_number.toString() : null,
    worktree.linear_issue_identifier ?? null,
    worktree.sentry_issue_short_id ?? null,
    worktree.plane_work_item_identifier ?? null,
    worktree.orbit_task?.identifier ?? null,
    worktree.security_alert_number != null
      ? worktree.security_alert_number.toString()
      : null,
    worktree.advisory_ghsa_id ?? null,
  ]

  return values
    .filter((value): value is string => value != null && value.length > 0)
    .map(value => value.toLowerCase())
}

export function getCanvasFilterTabCount(
  worktrees: Worktree[],
  tab: CanvasPredefinedFilterTab
): number {
  return worktrees.filter(worktree => matchesCanvasFilterTab(worktree, tab))
    .length
}

export function matchesCanvasWorktreeSearch(
  worktree: Worktree,
  searchQuery: string
): boolean {
  const query = searchQuery.trim().toLowerCase()
  if (!query) return true

  return getCanvasWorktreeSearchTerms(worktree).some(term =>
    term.includes(query)
  )
}

export function shouldShowCanvasWorktreeSection(worktree: Worktree): boolean {
  return worktree.status !== 'deleting'
}
