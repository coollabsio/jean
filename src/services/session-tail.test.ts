import { describe, expect, it } from 'vitest'
import type { ChatMessage, Session } from '@/types/chat'
import { mergeSessionTail } from './session-tail'

const user = (id: string, content = id): ChatMessage =>
  ({ id, role: 'user', content }) as ChatMessage
const reply = (id: string, extra: Partial<ChatMessage> = {}): ChatMessage =>
  ({ id, role: 'assistant', content: id, ...extra }) as ChatMessage
const session = (messages: ChatMessage[], extra: Partial<Session> = {}) =>
  ({ id: 's1', messages, loaded_run_start_index: 0, ...extra }) as Session

describe('mergeSessionTail', () => {
  it('replaces the cached copy of the tail run and keeps older runs', () => {
    const cached = session(
      [user('u1'), reply('a1'), user('u2'), reply('running-r2')],
      { loaded_run_start_index: 3 }
    )
    const tail = session([user('u2'), reply('a2')], {
      loaded_run_start_index: 4,
      total_runs: 5,
    })
    const merged = mergeSessionTail(cached, tail)
    expect(merged?.messages.map(m => m.id)).toEqual(['u1', 'a1', 'u2', 'a2'])
    expect(merged?.loaded_run_start_index).toBe(3)
    expect(merged?.total_runs).toBe(5)
  })

  it('matches an optimistic prompt by its text', () => {
    const cached = session([user('u1'), reply('a1'), user('temp', 'hi')])
    const merged = mergeSessionTail(
      cached,
      session([user('u2', 'hi'), reply('a2')])
    )
    expect(merged?.messages.map(m => m.id)).toEqual(['u1', 'a1', 'u2', 'a2'])
  })

  it('returns null when runs are missing between the cache and the tail', () => {
    const cached = session([user('u1'), reply('a1')])
    expect(
      mergeSessionTail(cached, session([user('u3'), reply('a3')]))
    ).toBeNull()
  })

  it('marks an older plan that was approved after it was cached', () => {
    const cached = session([user('u1'), reply('plan'), user('u2')])
    const tail = session([user('u2'), reply('a2')], {
      approved_plan_message_ids: ['plan'],
    })
    expect(mergeSessionTail(cached, tail)?.messages[1]?.plan_approved).toBe(
      true
    )
  })

  it('takes an empty tail as the whole session', () => {
    const tail = session([])
    expect(mergeSessionTail(session([user('u1')]), tail)).toBe(tail)
  })
})
