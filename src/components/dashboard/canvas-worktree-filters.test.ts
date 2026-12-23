import { describe, expect, it } from 'vitest'
import type { Worktree } from '@/types/projects'
import {
  CANVAS_FILTER_TABS,
  getCanvasFilterTabCount,
  getCanvasWorktreeSearchTerms,
  matchesCanvasWorktreeSearch,
  matchesCanvasFilterTab,
  shouldShowCanvasWorktreeSection,
} from './canvas-worktree-filters'

function worktree(overrides: Partial<Worktree>): Worktree {
  return {
    id: overrides.id ?? 'wt-1',
    project_id: 'project-1',
    name: overrides.name ?? 'worktree',
    path: `/tmp/${overrides.name ?? 'worktree'}`,
    branch: overrides.branch ?? 'branch',
    created_at: 1,
    session_type: 'worktree',
    order: 0,
    ...overrides,
  }
}

describe('canvas worktree filters', () => {
  it('marks the Mr. Robot tab as configurable from project settings', () => {
    const mrRobotTab = CANVAS_FILTER_TABS.find(tab => tab.value === 'auto_fix')

    expect(mrRobotTab?.settingsPane).toBe('auto-fix')
    expect(mrRobotTab?.badge).toBe('Beta')
  })

  it('hides auto-fix issue worktrees from All and Issues', () => {
    const autoFixIssue = worktree({
      id: 'auto-fix-issue',
      issue_number: 123,
      origin: 'auto_fix',
    })

    expect(matchesCanvasFilterTab(autoFixIssue, 'all')).toBe(false)
    expect(matchesCanvasFilterTab(autoFixIssue, 'issues')).toBe(false)
    expect(matchesCanvasFilterTab(autoFixIssue, 'auto_fix')).toBe(true)
  })

  it('keeps pending, failed, and ready automation worktrees out of every normal filter, including labels', () => {
    for (const status of ['pending', 'error', 'ready'] as const) {
      const robot = worktree({
        origin: 'auto_fix',
        status,
        issue_number: 1,
        pr_number: 2,
        security_alert_number: 3,
        labels: [{ name: 'Bug', color: '#fff', pinned: true }],
      })
      for (const filter of [
        'all',
        'manual',
        'issues',
        'prs',
        'security',
        'label:bug',
      ] as const) {
        expect(matchesCanvasFilterTab(robot, filter)).toBe(false)
      }
      expect(matchesCanvasFilterTab(robot, 'auto_fix')).toBe(true)
    }
    expect(matchesCanvasFilterTab(worktree({}), 'auto_fix')).toBe(false)
  })

  it('counts auto-fix worktrees separately from All', () => {
    const worktrees = [
      worktree({ id: 'manual' }),
      worktree({ id: 'issue', issue_number: 123 }),
      worktree({ id: 'auto', issue_number: 456, origin: 'auto_fix' }),
    ]

    expect(getCanvasFilterTabCount(worktrees, 'all')).toBe(2)
    expect(getCanvasFilterTabCount(worktrees, 'issues')).toBe(1)
    expect(getCanvasFilterTabCount(worktrees, 'auto_fix')).toBe(1)
  })

  it('shows ready worktrees even when they have no sessions', () => {
    const base = worktree({
      id: 'base',
      name: 'main',
      branch: 'main',
      session_type: 'base',
    })
    const regular = worktree({ id: 'regular' })

    expect(shouldShowCanvasWorktreeSection(base)).toBe(true)
    expect(shouldShowCanvasWorktreeSection(regular)).toBe(true)
    expect(
      shouldShowCanvasWorktreeSection(
        worktree({ id: 'deleting', status: 'deleting' })
      )
    ).toBe(false)
  })

  it('shows Linear worktrees in the Linear tab, not in Issues or Manual', () => {
    const linear = worktree({ id: 'linear', linear_issue_identifier: 'ENG-1' })
    const github = worktree({ id: 'github', issue_number: 7 })
    const blankLinear = worktree({ id: 'blank', linear_issue_identifier: ' ' })
    const autoFixLinear = worktree({
      id: 'auto-fix-linear',
      linear_issue_identifier: 'ENG-2',
      origin: 'auto_fix',
    })
    const all = [linear, github, blankLinear, autoFixLinear]

    expect(all.filter(wt => matchesCanvasFilterTab(wt, 'linear'))).toEqual([
      linear,
    ])
    expect(all.filter(wt => matchesCanvasFilterTab(wt, 'issues'))).toEqual([
      github,
    ])
    expect(all.filter(wt => matchesCanvasFilterTab(wt, 'manual'))).toEqual([
      blankLinear,
    ])
    expect(getCanvasFilterTabCount(all, 'linear')).toBe(1)
  })

  it('shows Sentry worktrees only in the Sentry tab', () => {
    const sentry = worktree({ id: 'sentry', sentry_issue_short_id: 'JEAN-42' })
    const plain = worktree({ id: 'plain' })
    const all = [sentry, plain]

    expect(all.filter(wt => matchesCanvasFilterTab(wt, 'sentry'))).toEqual([
      sentry,
    ])
    expect(all.filter(wt => matchesCanvasFilterTab(wt, 'manual'))).toEqual([
      plain,
    ])
    expect(matchesCanvasWorktreeSearch(sentry, 'jean-42')).toBe(true)
  })

  it('shows Plane worktrees only in the Plane tab', () => {
    const plane = worktree({
      id: 'plane',
      plane_work_item_identifier: 'PROJ-7',
    })
    const plain = worktree({ id: 'plain' })
    const all = [plane, plain]

    expect(all.filter(wt => matchesCanvasFilterTab(wt, 'plane'))).toEqual([
      plane,
    ])
    expect(all.filter(wt => matchesCanvasFilterTab(wt, 'manual'))).toEqual([
      plain,
    ])
    expect(matchesCanvasWorktreeSearch(plane, 'proj-7')).toBe(true)
  })

  it('shows Orbit worktrees only in the Orbit tab', () => {
    const orbit = worktree({
      id: 'orbit',
      orbit_task: {
        instance_url: 'https://app.orbit.so',
        workspace_id: 'ws-1',
        task_id: 'task-1',
        identifier: 'ENG-12',
        url: 'https://app.orbit.so/t/ENG-12',
      },
    })
    const plain = worktree({ id: 'plain' })
    const all = [orbit, plain]

    expect(all.filter(wt => matchesCanvasFilterTab(wt, 'orbit'))).toEqual([
      orbit,
    ])
    expect(all.filter(wt => matchesCanvasFilterTab(wt, 'manual'))).toEqual([
      plain,
    ])
    expect(matchesCanvasWorktreeSearch(orbit, 'eng-12')).toBe(true)
  })

  it('matches worktree search only against relevant worktree metadata', () => {
    const matching = worktree({
      name: 'pr-10960-memory-crash',
      branch: 'fix/memory-crash',
      pr_number: 10960,
    })
    const unrelated = worktree({
      name: 'smtp-server-setup',
      branch: 'fix/smtp',
      pr_number: 5877,
    })

    expect(matchesCanvasWorktreeSearch(matching, '10960')).toBe(true)
    expect(matchesCanvasWorktreeSearch(unrelated, '10960')).toBe(false)
  })

  it('normalizes searchable worktree metadata once per worktree', () => {
    const terms = getCanvasWorktreeSearchTerms(
      worktree({
        name: 'Feature/Search',
        branch: 'Feature/Search',
        labels: [{ name: 'Needs Review', color: '#fff' }],
        pr_number: 42,
        issue_number: 7,
        linear_issue_identifier: 'ENG-123',
        security_alert_number: 9,
        advisory_ghsa_id: 'GHSA-AbCd',
      })
    )

    expect(terms).toEqual([
      'feature/search',
      'feature/search',
      'needs review',
      '42',
      '7',
      'eng-123',
      '9',
      'ghsa-abcd',
    ])
  })
})
