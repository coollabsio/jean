import { finishedSubSessionIds } from '@/components/chat/session-lifecycle'
import { useChatStore } from '@/store/chat-store'
import type { Session } from '@/types/chat'

export type RecentSessionStatus =
  | { label: 'Waiting'; tone: 'waiting' }
  | { label: 'Working'; tone: 'working' }
  | { label: 'Failed'; tone: 'failed' }
  | { label: 'Completed'; tone: 'completed' }
  | {
      label: 'Idle' | 'Review' | 'Cancelled'
      tone: 'idle'
    }

export function getRecentSessionStatus(
  session: Session,
  state: {
    sending: boolean
    waiting: boolean
  }
): RecentSessionStatus {
  if (state.waiting || session.waiting_for_input) {
    return { label: 'Waiting', tone: 'waiting' }
  }
  if (
    state.sending ||
    session.last_run_status === 'running' ||
    session.last_run_status === 'resumable'
  ) {
    return { label: 'Working', tone: 'working' }
  }
  if (session.last_run_status === 'crashed') {
    return { label: 'Failed', tone: 'failed' }
  }
  if (session.status_override === 'review' || session.is_reviewing) {
    return { label: 'Review', tone: 'idle' }
  }
  if (session.status_override === 'completed') {
    return { label: 'Completed', tone: 'completed' }
  }
  if (
    session.status_override === 'cancelled' ||
    session.last_run_status === 'cancelled'
  ) {
    return { label: 'Cancelled', tone: 'idle' }
  }
  if (session.last_run_status === 'completed') {
    return { label: 'Completed', tone: 'completed' }
  }
  return { label: 'Idle', tone: 'idle' }
}

/**
 * Sub-sessions in `sessions` that can close together with `leadId`: not at
 * work, not waiting for the user, and not scheduled. Reads the live chat state
 * at the time of the call.
 */
export function idleSubSessionIds(
  leadId: string,
  sessions: readonly Session[]
): string[] {
  const chat = useChatStore.getState()
  return finishedSubSessionIds(
    leadId,
    sessions,
    session => session,
    session => {
      const { tone } = getRecentSessionStatus(session, {
        sending: chat.sendingSessionIds[session.id] ?? false,
        waiting: chat.waitingForInputSessionIds[session.id] ?? false,
      })
      return (
        tone !== 'working' && tone !== 'waiting' && !session.scheduled_wakeup
      )
    }
  )
}
