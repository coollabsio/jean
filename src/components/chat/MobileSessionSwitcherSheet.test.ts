import { describe, expect, it } from 'vitest'
import type { Session } from '@/types/chat'
import { groupSwitcherCards } from './MobileSessionSwitcherSheet'
import type { SessionCardData, SessionStatus } from './session-card-utils'

function card(
  id: string,
  status: SessionStatus,
  session: Partial<Session> = {}
): SessionCardData {
  return {
    session: {
      id,
      name: id,
      order: 0,
      created_at: 1,
      updated_at: 10,
      messages: [],
      ...session,
    },
    status,
  } as SessionCardData
}

describe('groupSwitcherCards', () => {
  it('puts waiting and unread finished sessions first, then running, then the rest, in tab order', () => {
    const groups = groupSwitcherCards([
      card('read-done', 'completed', {
        last_run_status: 'completed',
        last_opened_at: 20,
      }),
      card('running', 'vibing'),
      card('unread-done', 'completed', { last_run_status: 'completed' }),
      card('idle', 'idle'),
      card('plan', 'plan_approval'),
    ])

    expect(groups.map(g => [g.group, g.cards.map(c => c.session.id)])).toEqual([
      ['attention', ['unread-done', 'plan']],
      ['running', ['running']],
      ['done', ['read-done', 'idle']],
    ])
  })

  it('omits empty groups', () => {
    expect(
      groupSwitcherCards([card('idle', 'idle')]).map(g => g.group)
    ).toEqual(['done'])
  })
})
