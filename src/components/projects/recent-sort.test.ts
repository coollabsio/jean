import { describe, expect, it } from 'vitest'
import type { RecentWorktreeItem } from '@/types/projects'
import {
  groupInboxRows,
  selectedInboxRowId,
  type InboxRowStatus,
} from './RecentWorktreesList'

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
    needs: Object.fromEntries(result.subSessionNeedById),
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
      needs: {},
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
      needs: {},
    })
  })

  it('nests working sub-sessions under their lead, and one that waits moves the family', () => {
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
      needsYou: ['lead', 'child', 'grandchild'],
      working: ['other'],
      recent: [],
      snoozed: [],
      depth: { child: 1, grandchild: 2 },
      needs: { lead: 'waiting' },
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
      needsYou: ['unread-lead', 'unread-lead-child'],
      working: [
        'lead',
        'child',
        'grandchild',
        'snoozed-lead',
        'snoozed-lead-child',
      ],
      recent: ['done-lead'],
      snoozed: [],
      depth: {
        child: 1,
        grandchild: 2,
        'snoozed-lead-child': 1,
        'unread-lead-child': 1,
      },
      needs: {},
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
      needs: {},
    })
  })

  it('gives a finished sub-session no row, read or unread', () => {
    const result = group(
      [
        row('lead'),
        row('read', 'lead'),
        row('unread', 'lead'),
        row('run', 'lead'),
      ],
      {
        read: { tone: 'completed' },
        unread: { tone: 'completed', isUnread: true },
        run: { tone: 'working' },
      }
    )
    expect(result).toMatchObject({
      needsYou: [],
      working: ['lead', 'run'],
      recent: [],
      snoozed: [],
    })
  })

  it.each<[string, Partial<InboxRowStatus>, string]>([
    ['waits', { tone: 'waiting' }, 'waiting'],
    ['failed', { tone: 'failed' }, 'failed'],
    ['has a pending plan', { hasPendingPlan: true }, 'waiting'],
  ])('moves the lead to needs you when a sub-session %s', (_, status, need) => {
    const rows = [row('lead'), row('mid', 'lead'), row('sub', 'mid')]
    expect(group(rows, { sub: status })).toMatchObject({
      needsYou: ['lead'],
      recent: [],
      needs: { lead: need },
    })
  })

  it('reports waiting before failed, also on a pinned lead', () => {
    const rows = [row('lead'), row('a', 'lead'), row('b', 'lead')]
    expect(
      group(rows, { a: { tone: 'failed' }, b: { tone: 'waiting' } }, ['lead'])
    ).toMatchObject({ pinned: ['lead'], needs: { lead: 'waiting' } })
  })

  it('snoozes a lead by hand until a sub-session needs the user again', () => {
    const at = (subActivity: number) =>
      group(
        [row('lead'), row('sub', 'lead', subActivity)],
        { sub: { tone: 'failed' } },
        [],
        { lead: active }
      )
    expect(at(active)).toMatchObject({ needsYou: [], snoozed: ['lead'] })
    expect(at(active + 10)).toMatchObject({ needsYou: ['lead'], snoozed: [] })
  })

  it('keeps the row of a pinned sub-session and of one without a listed lead', () => {
    expect(
      group(
        [row('lead'), row('pinned', 'lead'), row('orphan', 'closed')],
        { pinned: { tone: 'waiting' } },
        ['pinned']
      )
    ).toMatchObject({
      pinned: ['pinned'],
      needsYou: [],
      recent: ['lead', 'orphan'],
      depth: {},
      needs: {},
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
      needs: {},
    })
  })
})

describe('selectedInboxRowId', () => {
  const lead = row('lead')
  const sub = row('sub', 'lead')

  it('selects the lead while an open sub-session has no row', () => {
    expect(selectedInboxRowId('sub', [lead], [lead, sub])).toBe('lead')
    expect(selectedInboxRowId('sub', [lead, sub], [lead, sub])).toBe('sub')
    expect(selectedInboxRowId('other', [lead], [lead, sub])).toBeNull()
  })
})
