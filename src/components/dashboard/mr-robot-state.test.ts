import { describe, expect, it } from 'vitest'
import type {
  AutoFixStatus,
  ProjectAutoFixSettings,
  Worktree,
} from '@/types/projects'
import type {
  SessionCardData,
  SessionStatus,
} from '@/components/chat/session-card-utils'
import {
  formatRobotTime,
  getRobotStatus,
  getRobotWorktreeState,
  groupRobotIssues,
} from './mr-robot-state'

const worktree = {
  id: 'robot',
  origin: 'auto_fix',
  status: 'ready',
} as Worktree
const card = (status: SessionStatus) =>
  ({ status, session: { id: status } }) as SessionCardData
const status: AutoFixStatus = {
  lastScanAt: null,
  nextScanAt: null,
  rateLimitedUntil: null,
  lastError: null,
  failedIssues: [],
  startingIssues: [],
  pendingYoloSessions: 0,
}

describe('Mr. Robot state', () => {
  it('opens the session that needs approval instead of an unrelated completed session', () => {
    const approval = card('plan_approval')
    expect(
      getRobotWorktreeState(worktree, [card('completed'), approval])
    ).toMatchObject({
      label: 'Awaiting approval',
      card: approval,
      needsAttention: true,
      active: false,
    })
  })
  it('says why Mr. Robot left a plan to the user', () => {
    const held = [
      { issueNumber: 7, verdict: 'needs-info' as const },
      { issueNumber: 8, verdict: 'too-large' as const },
    ]
    const label = (issue: number, status: 'plan_approval' | 'completed') =>
      getRobotWorktreeState(
        { ...worktree, issue_number: issue },
        [card(status)],
        null,
        held
      )
    expect(label(7, 'plan_approval').label).toBe('Issue needs more information')
    expect(label(8, 'plan_approval').label).toBe('Too large for one PR')
    expect(label(9, 'plan_approval').label).toBe('Awaiting approval')
    expect(label(7, 'completed')).toMatchObject({
      label: 'Issue needs more information',
      needsAttention: true,
    })
  })
  it('counts a worktree as active even when a different session awaits approval', () => {
    expect(
      getRobotWorktreeState(worktree, [card('plan_approval'), card('yoloing')])
    ).toMatchObject({ active: true, needsAttention: true })
  })
  it('shows the pull request run only while its settings are on', () => {
    const reviewing = {
      ...worktree,
      auto_fix_run: { stage: 'reviewing' },
    } as Worktree
    const on = {
      enabled: true,
      auto_yolo_enabled: true,
      auto_pr_enabled: true,
    } as ProjectAutoFixSettings
    const cards = [card('completed')]
    expect(getRobotWorktreeState(reviewing, cards, on)).toMatchObject({
      label: 'Reviewing changes',
      active: true,
    })
    expect(
      getRobotWorktreeState(reviewing, cards, { ...on, enabled: false })
    ).toMatchObject({ label: 'Ready for review', active: false })
  })
  it('asks for attention when the run stopped without a pull request', () => {
    const stopped = {
      ...worktree,
      auto_fix_run: { stage: 'stopped', message: 'the issue is closed' },
    } as Worktree
    expect(getRobotWorktreeState(stopped, [card('completed')])).toMatchObject({
      label: 'No PR: the issue is closed',
      needsAttention: true,
    })
  })
  it('does not report a merged PR as ready for merge', () => {
    expect(
      getRobotWorktreeState(
        {
          ...worktree,
          pr_url: 'https://github.com/test/repo/pull/1',
          cached_pr_status: 'MERGED',
        },
        []
      )
    ).toMatchObject({ label: 'PR merged' })
  })
  it('does not report an existing PR as ready while a new turn is running', () => {
    expect(
      getRobotWorktreeState(
        { ...worktree, pr_url: 'https://github.com/test/repo/pull/1' },
        [card('yoloing')]
      )
    ).toMatchObject({ label: 'Building', active: true })
  })
  it('keeps pending creation active and reports failed creation as actionable', () => {
    expect(
      getRobotWorktreeState({ ...worktree, status: 'pending' }, [])
    ).toMatchObject({ active: true, needsAttention: false })
    expect(
      getRobotWorktreeState({ ...worktree, status: 'error' }, [])
    ).toMatchObject({ active: false, needsAttention: true })
  })
  it('does not count a completed result as an active run or claim it has a PR', () => {
    expect(getRobotWorktreeState(worktree, [card('completed')])).toMatchObject({
      label: 'Ready for review',
      active: false,
    })
  })
  it('uses server active hours and only treats a future rate limit as current', () => {
    expect(getRobotStatus(true, { ...status, activeNow: false }, [], 100)).toBe(
      'Outside active hours'
    )
    expect(
      getRobotStatus(true, { ...status, rateLimitedUntil: 101 }, [], 100)
    ).toBe('Rate limited')
    expect(
      getRobotStatus(true, { ...status, rateLimitedUntil: 99 }, [], 100)
    ).toBe('Idle')
  })
  it('shows off when paused without changing the active session state', () => {
    const building = getRobotWorktreeState(worktree, [card('yoloing')])
    expect(getRobotStatus(false, status, [building], 100)).toBe('Off')
    expect(building.active).toBe(true)
  })
  it('gives errors and approval requests priority over idle or running summaries', () => {
    expect(
      getRobotStatus(
        true,
        { ...status, lastError: { message: 'failed', at: 1 } },
        [],
        100
      )
    ).toBe('Needs attention')
    expect(
      getRobotStatus(
        true,
        status,
        [getRobotWorktreeState(worktree, [card('permission')])],
        100
      )
    ).toBe('Needs attention')
  })
  it('formats timestamps in seconds and handles absent or future scans', () => {
    expect(formatRobotTime(null, 1000)).toBe('Not yet')
    expect(formatRobotTime(940, 1000)).toBe('1 min ago')
    expect(formatRobotTime(1120, 1000)).toBe('in 2 min')
  })
  it('groups issues once each and leaves out those with a worktree', () => {
    const issue = (issueNumber: number, reason: string, canStart = false) => ({
      issueNumber,
      title: `Title ${issueNumber}`,
      labels: [],
      reason,
      selected: reason === 'Next scan candidate',
      canStart,
    })
    const preview = [
      issue(1, 'Next scan candidate', true),
      issue(2, 'Waiting for capacity', true),
      issue(3, 'Starting'),
      issue(4, 'Skipped'),
      issue(5, 'Worktree already exists'),
      issue(6, 'Retry required', true),
    ]
    const failed = {
      ...status,
      failedIssues: [
        {
          issueNumber: 6,
          attempts: 3,
          error: 'boom',
          failedAt: 1,
          gaveUp: true,
        },
      ],
    }
    const numbers = (query: string) => {
      const groups = groupRobotIssues(preview, failed, query)
      return [
        groups.failed.map(f => f.failure.issueNumber),
        groups.upNext.map(i => i.issueNumber),
        groups.notEligible.map(i => i.issueNumber),
      ]
    }
    expect(numbers('')).toEqual([[6], [1, 2, 3], [4]])
    expect(numbers('title 2')).toEqual([[], [2], []])
    expect(numbers('#4')).toEqual([[], [], [4]])
  })
})
