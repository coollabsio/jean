import { describe, expect, it } from 'vitest'
import type { Session } from '@/types/chat'
import type { Worktree } from '@/types/projects'
import {
  compareWorktreesForCanvasSort,
  getSessionActivityTimestamp,
  getWorktreeLastActivity,
} from './worktree-sort-utils'

function worktree(overrides: Partial<Worktree> & { id: string }): Worktree {
  const { id, ...rest } = overrides
  return {
    id,
    project_id: 'project-1',
    name: rest.name ?? id,
    path: `/tmp/${id}`,
    branch: rest.branch ?? rest.name ?? id,
    created_at: overrides.created_at ?? 1,
    order: overrides.order ?? 0,
    ...rest,
  }
}

function session(overrides: Partial<Session> = {}): Session {
  return {
    id: overrides.id ?? 'session-1',
    name: overrides.name ?? 'Session 1',
    order: overrides.order ?? 0,
    created_at: overrides.created_at ?? 1,
    updated_at: overrides.updated_at ?? overrides.created_at ?? 1,
    messages: overrides.messages ?? [],
    ...overrides,
  } as Session
}

describe('worktree-sort-utils', () => {
  it('prefers last_message_at over updated_at and created_at', () => {
    expect(
      getSessionActivityTimestamp(
        session({ created_at: 10, updated_at: 20, last_message_at: 30 })
      )
    ).toBe(30)
    expect(
      getSessionActivityTimestamp(session({ created_at: 10, updated_at: 20 }))
    ).toBe(20)
  })

  it('ignores sessions that were only created, with no activity', () => {
    expect(getSessionActivityTimestamp(session({ created_at: 10 }))).toBe(0)
    expect(
      getWorktreeLastActivity(
        [session({ created_at: 100, updated_at: 100 })],
        5
      )
    ).toBe(5)
  })

  it('puts worktrees with a running session above all others', () => {
    const running = getWorktreeLastActivity(
      [session({ id: 'run', created_at: 10, last_message_at: 20 })],
      5,
      { run: true }
    )
    const recent = getWorktreeLastActivity(
      [session({ id: 'idle', created_at: 10, last_message_at: 9_999_999_999 })],
      5,
      { run: true }
    )
    expect(running).toBeGreaterThan(recent)
  })

  it('finds latest activity across sessions with worktree fallback', () => {
    expect(
      getWorktreeLastActivity(
        [
          session({ id: 'old', created_at: 10, updated_at: 20 }),
          session({ id: 'new', created_at: 30, last_message_at: 40 }),
        ],
        5
      )
    ).toBe(40)

    expect(getWorktreeLastActivity([], 50)).toBe(50)
  })

  it('sorts base sessions first, then by last activity desc', () => {
    const base = worktree({
      id: 'base',
      name: 'main',
      branch: 'main',
      session_type: 'base',
      created_at: 1,
    })
    const recent = worktree({ id: 'recent', created_at: 10 })
    const old = worktree({ id: 'old', created_at: 20 })
    const latestById = new Map([
      ['base', 1],
      ['recent', 100],
      ['old', 50],
    ])

    const sorted = [old, recent, base].sort((a, b) =>
      compareWorktreesForCanvasSort(a, b, latestById, 'last_activity')
    )

    expect(sorted.map(w => w.id)).toEqual(['base', 'recent', 'old'])
  })

  it('sorts created mode by created_at desc after base sessions', () => {
    const newest = worktree({ id: 'newest', created_at: 30, order: 100 })
    const oldest = worktree({ id: 'oldest', created_at: 10, order: 0 })
    const middle = worktree({ id: 'middle', created_at: 20, order: 50 })

    const sorted = [oldest, newest, middle].sort((a, b) =>
      compareWorktreesForCanvasSort(a, b, new Map(), 'created')
    )

    expect(sorted.map(w => w.id)).toEqual(['newest', 'middle', 'oldest'])
  })

  it('sorts manual mode by persisted order after base sessions', () => {
    const base = worktree({
      id: 'base',
      session_type: 'base',
      created_at: 1,
      order: 0,
    })
    const first = worktree({ id: 'first', created_at: 10, order: 1 })
    const second = worktree({ id: 'second', created_at: 30, order: 2 })
    const third = worktree({ id: 'third', created_at: 20, order: 3 })

    const sorted = [third, second, base, first].sort((a, b) =>
      compareWorktreesForCanvasSort(a, b, new Map(), 'manual')
    )

    expect(sorted.map(w => w.id)).toEqual(['base', 'first', 'second', 'third'])
  })

  it('uses created_at as manual mode tie-breaker', () => {
    const older = worktree({ id: 'older', created_at: 10, order: 1 })
    const newer = worktree({ id: 'newer', created_at: 20, order: 1 })

    const sorted = [older, newer].sort((a, b) =>
      compareWorktreesForCanvasSort(a, b, new Map(), 'manual')
    )

    expect(sorted.map(w => w.id)).toEqual(['newer', 'older'])
  })

  it('uses created_at as tie-breaker', () => {
    const older = worktree({ id: 'older', created_at: 10 })
    const newer = worktree({ id: 'newer', created_at: 20 })
    const latestById = new Map([
      ['older', 100],
      ['newer', 100],
    ])

    const sorted = [older, newer].sort((a, b) =>
      compareWorktreesForCanvasSort(a, b, latestById, 'last_activity')
    )

    expect(sorted.map(w => w.id)).toEqual(['newer', 'older'])
  })

  describe('with several projects (one repo on several servers)', () => {
    const rank = new Map([
      ['local', 0],
      ['remote:p', 1],
    ])

    it('lists the base sessions in project order, before other rows', () => {
      const localBase = worktree({
        id: 'local-base',
        project_id: 'local',
        session_type: 'base',
      })
      const remoteBase = worktree({
        id: 'remote-base',
        project_id: 'remote:p',
        session_type: 'base',
        created_at: 50,
      })
      const recent = worktree({ id: 'recent', project_id: 'remote:p' })
      const latestById = new Map([
        ['remote-base', 1000],
        ['local-base', 1],
        ['recent', 2000],
      ])

      const sorted = [recent, remoteBase, localBase].sort((a, b) =>
        compareWorktreesForCanvasSort(a, b, latestById, 'last_activity', rank)
      )

      expect(sorted.map(w => w.id)).toEqual([
        'local-base',
        'remote-base',
        'recent',
      ])
    })

    it('keeps each project manual order together', () => {
      const local1 = worktree({ id: 'l1', project_id: 'local', order: 1 })
      const local2 = worktree({ id: 'l2', project_id: 'local', order: 2 })
      const remote1 = worktree({ id: 'r1', project_id: 'remote:p', order: 1 })
      const remote2 = worktree({ id: 'r2', project_id: 'remote:p', order: 2 })

      const sorted = [remote2, local2, remote1, local1].sort((a, b) =>
        compareWorktreesForCanvasSort(a, b, new Map(), 'manual', rank)
      )

      expect(sorted.map(w => w.id)).toEqual(['l1', 'l2', 'r1', 'r2'])
    })

    it('mixes projects by activity in activity sort', () => {
      const local = worktree({ id: 'l', project_id: 'local' })
      const remote = worktree({ id: 'r', project_id: 'remote:p' })
      const latestById = new Map([
        ['l', 1],
        ['r', 2],
      ])

      const sorted = [local, remote].sort((a, b) =>
        compareWorktreesForCanvasSort(a, b, latestById, 'last_activity', rank)
      )

      expect(sorted.map(w => w.id)).toEqual(['r', 'l'])
    })
  })
})
