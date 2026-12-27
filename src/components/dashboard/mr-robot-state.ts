import type {
  AutoFixFailedIssue,
  AutoFixHeldPlan,
  AutoFixIssuePreview,
  AutoFixRun,
  AutoFixStatus,
  ProjectAutoFixSettings,
  Worktree,
} from '@/types/projects'
import {
  isActionableWaitingStatus,
  type SessionCardData,
} from '@/components/chat/session-card-utils'

export interface RobotWorktreeState {
  label: string
  active: boolean
  needsAttention: boolean
  card?: SessionCardData
}

const RUN_LABELS: Partial<Record<AutoFixRun['stage'], string>> = {
  building: 'Building',
  reviewing: 'Reviewing changes',
  fixing: 'Fixing review findings',
  opening_pr: 'Opening draft PR',
}

const HELD_LABELS: Record<AutoFixHeldPlan['verdict'], string> = {
  'needs-info': 'Issue needs more information',
  'too-large': 'Too large for one PR',
}

export function getRobotWorktreeState(
  worktree: Worktree,
  cards: SessionCardData[],
  settings?: ProjectAutoFixSettings | null,
  heldPlans?: AutoFixHeldPlan[]
): RobotWorktreeState {
  const held = heldPlans?.find(
    plan => plan.issueNumber === worktree.issue_number
  )
  const heldLabel = held && HELD_LABELS[held.verdict]
  if (worktree.status === 'pending') {
    return {
      label: 'Creating worktree',
      active: true,
      needsAttention: false,
    }
  }
  const active = cards.some(card =>
    ['planning', 'scheduled', 'vibing', 'yoloing', 'reviewing'].includes(
      card.status
    )
  )
  const waiting = cards.find(card => isActionableWaitingStatus(card.status))
  if (waiting) {
    return {
      label:
        waiting.status === 'plan_approval'
          ? (heldLabel ?? 'Awaiting approval')
          : 'Needs input',
      active,
      needsAttention: true,
      card: waiting,
    }
  }
  const running = cards.find(card =>
    ['planning', 'scheduled', 'vibing', 'yoloing', 'reviewing'].includes(
      card.status
    )
  )
  if (running) {
    return {
      label:
        running.status === 'planning'
          ? 'Planning'
          : running.status === 'scheduled'
            ? 'Queued'
            : 'Building',
      active: true,
      needsAttention: false,
      card: running,
    }
  }
  const failed = cards.find(card => card.status === 'crashed')
  if (worktree.status === 'error' || failed) {
    return {
      label: 'Needs attention',
      active: false,
      needsAttention: true,
      card: failed,
    }
  }
  const run = worktree.auto_fix_run
  const runLabel = run && RUN_LABELS[run.stage]
  // The run waits while one of these settings is off.
  if (
    runLabel &&
    settings?.enabled &&
    settings.auto_yolo_enabled &&
    settings.auto_pr_enabled
  ) {
    return {
      label: runLabel,
      active: true,
      needsAttention: false,
      card: cards[0],
    }
  }
  if (worktree.pr_url) {
    return {
      label:
        worktree.cached_pr_status === 'MERGED'
          ? 'PR merged'
          : worktree.cached_pr_status === 'CLOSED'
            ? 'PR closed'
            : 'PR ready',
      active: false,
      needsAttention: false,
    }
  }
  if (run?.stage === 'stopped') {
    return {
      label: `No PR: ${run.message ?? 'stopped'}`,
      active: false,
      needsAttention: true,
      card: cards[0],
    }
  }
  const review = cards.find(
    card => card.status === 'review' || card.status === 'completed'
  )
  if (review) {
    return {
      // The agent can give its verdict as text, without a plan to approve.
      label: heldLabel ?? 'Ready for review',
      active: false,
      needsAttention: Boolean(heldLabel),
      card: review,
    }
  }
  return {
    label: cards.length ? 'Idle' : 'Waiting for planning',
    active: false,
    needsAttention: false,
    card: cards[0],
  }
}

export function getRobotStatus(
  enabled: boolean,
  status: AutoFixStatus | undefined,
  states: RobotWorktreeState[],
  now: number
): string {
  if (!enabled) return 'Off'
  if (
    status?.lastError ||
    status?.failedIssues.length ||
    states.some(state => state.needsAttention)
  )
    return 'Needs attention'
  if (status?.rateLimitedUntil && status.rateLimitedUntil > now)
    return 'Rate limited'
  if (status?.quotaPausedUntil && status.quotaPausedUntil > now)
    return 'Usage limit'
  if (status?.scanning) return 'Scanning'
  if (states.some(state => state.label === 'Planning')) return 'Planning'
  if (states.some(state => state.active) || status?.startingIssues.length)
    return 'Working'
  if (status?.activeNow === false) return 'Outside active hours'
  return status ? 'Idle' : 'Loading status'
}

/**
 * Splits the issue preview into the groups of the Mr. Robot tab. Issues with a
 * worktree are left out: the worktree list shows them.
 */
export function groupRobotIssues(
  preview: AutoFixIssuePreview[] | undefined,
  status: AutoFixStatus | undefined,
  searchQuery: string
) {
  const query = searchQuery.trim().toLowerCase()
  const matches = (issueNumber: number, title = '') =>
    !query || `#${issueNumber} ${title}`.toLowerCase().includes(query)
  const byNumber = new Map(preview?.map(issue => [issue.issueNumber, issue]))
  const failed: {
    failure: AutoFixFailedIssue
    issue?: AutoFixIssuePreview
  }[] = []
  for (const failure of status?.failedIssues ?? []) {
    const issue = byNumber.get(failure.issueNumber)
    if (matches(failure.issueNumber, issue?.title))
      failed.push({ failure, issue })
  }
  const failedNumbers = new Set(failed.map(f => f.failure.issueNumber))
  const upNext: AutoFixIssuePreview[] = []
  const notEligible: AutoFixIssuePreview[] = []
  for (const issue of preview ?? []) {
    if (
      issue.reason === 'Worktree already exists' ||
      failedNumbers.has(issue.issueNumber) ||
      !matches(issue.issueNumber, issue.title)
    )
      continue
    const next = issue.selected || issue.canStart || issue.reason === 'Starting'
    ;(next ? upNext : notEligible).push(issue)
  }
  return { failed, upNext, notEligible }
}

export function formatRobotTime(
  timestamp: number | null | undefined,
  now: number
): string {
  if (timestamp == null) return 'Not yet'
  const seconds = timestamp - now
  if (Math.abs(seconds) < 60)
    return seconds > 0 ? 'in less than a minute' : 'just now'
  const minutes = Math.ceil(Math.abs(seconds) / 60)
  const value =
    minutes < 60 ? `${minutes} min` : `${Math.ceil(minutes / 60)} hr`
  return seconds > 0 ? `in ${value}` : `${value} ago`
}
