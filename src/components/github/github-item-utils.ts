import type {
  GitHubPullRequestDetail,
  GitHubReview,
  GitHubStatusCheck,
} from '@/types/github'

export type CheckState = 'failure' | 'pending' | 'success' | 'skipped'

export interface PanelCheck {
  name: string
  state: CheckState
  url: string | null
}

const CHECK_ORDER: Record<CheckState, number> = {
  failure: 0,
  pending: 1,
  success: 2,
  skipped: 3,
}

function checkState(check: GitHubStatusCheck): CheckState {
  // StatusContext (commit status API)
  if (check.state && !check.status) {
    if (check.state === 'SUCCESS') return 'success'
    if (check.state === 'FAILURE' || check.state === 'ERROR') return 'failure'
    return 'pending'
  }
  // CheckRun
  if (check.status !== 'COMPLETED') return 'pending'
  switch (check.conclusion) {
    case 'SUCCESS':
      return 'success'
    case 'SKIPPED':
    case 'NEUTRAL':
    case 'STALE':
      return 'skipped'
    default:
      return 'failure'
  }
}

/** Normalize CheckRun and StatusContext entries; failures first. */
export function normalizeChecks(
  rollup: GitHubStatusCheck[] | undefined
): PanelCheck[] {
  return (rollup ?? [])
    .map(check => {
      const base = check.name ?? check.context ?? 'Check'
      return {
        name: check.workflowName ? `${check.workflowName} / ${base}` : base,
        state: checkState(check),
        url: check.detailsUrl || check.targetUrl || null,
      }
    })
    .sort(
      (a, b) =>
        CHECK_ORDER[a.state] - CHECK_ORDER[b.state] ||
        a.name.localeCompare(b.name)
    )
}

/** "2 failed, 5 passed" style summary, or null when there are no checks. */
export function summarizeChecks(checks: PanelCheck[]): string | null {
  if (checks.length === 0) return null
  const count = (state: CheckState) =>
    checks.filter(check => check.state === state).length
  const parts = [
    [count('failure'), 'failed'],
    [count('pending'), 'pending'],
    [count('success'), 'passed'],
    [count('skipped'), 'skipped'],
  ] as const
  return parts
    .filter(([n]) => n > 0)
    .map(([n, label]) => `${n} ${label}`)
    .join(', ')
}

export type PrStatus =
  | 'merged'
  | 'closed'
  | 'draft'
  | 'approved'
  | 'changes_requested'
  | 'ready'

export function prStatus(pr: GitHubPullRequestDetail): PrStatus {
  if (pr.state === 'MERGED') return 'merged'
  if (pr.state === 'CLOSED') return 'closed'
  if (pr.isDraft) return 'draft'
  if (pr.reviewDecision === 'APPROVED') return 'approved'
  if (pr.reviewDecision === 'CHANGES_REQUESTED') return 'changes_requested'
  return 'ready'
}

export interface PanelReviewer {
  name: string
  /** Latest review state, or null when the review is only requested */
  state: string | null
}

/**
 * Reviewers who submitted a decision (latest state wins), then requested
 * reviewers who have not reviewed yet.
 */
export function collectReviewers(pr: GitHubPullRequestDetail): PanelReviewer[] {
  const latest = new Map<string, string>()
  for (const review of pr.reviews as GitHubReview[]) {
    if (review.author.login === pr.author.login) continue
    // A plain comment does not replace an earlier approval or change request
    if (review.state === 'COMMENTED' && latest.has(review.author.login))
      continue
    latest.set(review.author.login, review.state)
  }
  const reviewers: PanelReviewer[] = [...latest].map(([name, state]) => ({
    name,
    state,
  }))
  for (const request of pr.reviewRequests ?? []) {
    const name = request.login ?? request.name
    if (name && !latest.has(name)) reviewers.push({ name, state: null })
  }
  return reviewers
}
