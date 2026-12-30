import { describe, expect, it } from 'vitest'
import type { RecentWorktreeItem } from '@/types/projects'
import { groupInboxRows, type InboxRowStatus } from './RecentWorktreesList'

const now = 2_000_000_000_000
const active = Math.floor(now / 1000) - 60
const old = Math.floor(now / 1000) - 2 * 24 * 60 * 60

function row(id: string, leadId?: string, lastActivityAt = active) {
  return {
    session: {
      id,
      ...(leadId
        ? {
            delegated_by: {
              origin_session_id: leadId,
              origin_worktree_id: 'wt',
            },
          }
        : {}),
    },
    lastActivityAt,
  } as RecentWorktreeItem
}

const idle: InboxRowStatus = {
  tone: 'idle',
  hasPendingPlan: false,
  isUnread: false,
}

function group(
  rows: RecentWorktreeItem[],
  statuses: Record<string, Partial<InboxRowStatus>> = {},
  pinned: string[] = [],
  snoozedAt: Record<string, number> = {}
) {
  const result = groupInboxRows(
    rows,
    new Set(pinned),
    r => ({ ...idle, ...statuses[r.session.id] }),
    now,
    snoozedAt
  )
  const ids = (part: RecentWorktreeItem[]) => part.map(r => r.session.id)
  return {
    pinned: ids(result.pinned),
    needsYou: ids(result.needsYou),
    working: ids(result.working),
    recent: ids(result.recent),
    snoozed: ids(result.snoozed),
    depth: Object.fromEntries(result.depthById),
  }
}

describe('groupInboxRows', () => {
  it('sorts each row into its bucket and quiet rows into recent', () => {
    expect(
      group(
        [
          row('pin'),
          row('waiting'),
          row('failed'),
          row('plan'),
          row('unread'),
          row('run'),
          row('old', undefined, old),
          row('done'),
        ],
        {
          waiting: { tone: 'waiting' },
          failed: { tone: 'failed' },
          plan: { hasPendingPlan: true },
          unread: { isUnread: true, tone: 'completed' },
          run: { tone: 'working' },
          done: { tone: 'completed' },
        },
        ['pin']
      )
    ).toEqual({
      pinned: ['pin'],
      needsYou: ['waiting', 'failed', 'plan', 'unread'],
      working: ['run'],
      recent: ['done'],
      snoozed: ['old'],
      depth: {},
    })
  })

  it('applies pinned > needs you > working > snoozed precedence', () => {
    expect(
      group(
        [
          row('pinned-waiting'),
          row('working-unread'),
          row('old-working', undefined, old),
          row('old-plan', undefined, old),
        ],
        {
          'pinned-waiting': { tone: 'waiting' },
          'working-unread': { tone: 'working', isUnread: true },
          'old-working': { tone: 'working' },
          'old-plan': { hasPendingPlan: true },
        },
        ['pinned-waiting']
      )
    ).toEqual({
      pinned: ['pinned-waiting'],
      needsYou: ['working-unread', 'old-plan'],
      working: ['old-working'],
      recent: [],
      snoozed: [],
      depth: {},
    })
  })

  it('nests a sub-session under its lead inside the same bucket only', () => {
    expect(
      group(
        [
          row('child', 'lead'),
          row('other'),
          row('lead'),
          row('grandchild', 'child'),
          row('running-child', 'lead'),
        ],
        {
          child: { tone: 'working' },
          other: { tone: 'working' },
          lead: { tone: 'working' },
          grandchild: { tone: 'working' },
          'running-child': { tone: 'waiting' },
        }
      )
    ).toEqual({
      pinned: [],
      needsYou: ['running-child'],
      working: ['other', 'lead', 'child', 'grandchild'],
      recent: [],
      snoozed: [],
      depth: { child: 1, grandchild: 2 },
    })
  })

  it('shows a lead in working while a sub-session at any depth works', () => {
    expect(
      group(
        [
          row('grandchild', 'child'),
          row('child', 'lead'),
          row('lead', undefined, old),
          row('snoozed-lead'),
          row('snoozed-lead-child', 'snoozed-lead'),
          row('unread-lead'),
          row('unread-lead-child', 'unread-lead'),
          row('done-lead'),
          row('done-child', 'done-lead'),
        ],
        {
          grandchild: { tone: 'working' },
          'snoozed-lead-child': { tone: 'working' },
          'unread-lead': { tone: 'completed', isUnread: true },
          'unread-lead-child': { tone: 'working' },
          'done-child': { tone: 'completed' },
        },
        [],
        { 'snoozed-lead': active }
      )
    ).toEqual({
      pinned: [],
      needsYou: ['unread-lead'],
      working: [
        'lead',
        'child',
        'grandchild',
        'snoozed-lead',
        'snoozed-lead-child',
        'unread-lead-child',
      ],
      recent: ['done-lead', 'done-child'],
      snoozed: [],
      depth: {
        child: 1,
        grandchild: 2,
        'snoozed-lead-child': 1,
        'done-child': 1,
      },
    })
  })

  it('keeps a hand-snoozed row snoozed until it has new activity', () => {
    expect(
      group(
        [
          row('snoozed-unread'),
          row('woke', undefined, active + 10),
          row('working'),
          row('pinned'),
        ],
        { 'snoozed-unread': { isUnread: true }, working: { tone: 'working' } },
        ['pinned'],
        {
          'snoozed-unread': active,
          woke: active,
          working: active,
          pinned: active,
        }
      )
    ).toEqual({
      pinned: ['pinned'],
      needsYou: [],
      working: ['working'],
      recent: ['woke'],
      snoozed: ['snoozed-unread'],
      depth: {},
    })
  })

  it('returns empty buckets for no rows', () => {
    expect(group([])).toEqual({
      pinned: [],
      needsYou: [],
      working: [],
      recent: [],
      snoozed: [],
      depth: {},
    })
  })
})
