import type { ExternalToast } from 'sonner'
import { toast } from 'sonner'
import { useChatStore } from '@/store/chat-store'
import { toastActionLabel } from '@/lib/toast-action-label'
import { queryClient } from '@/lib/query-client'
import { chatQueryKeys } from '@/services/chat'
import { idleSubSessionIds } from '@/components/projects/recent-session-status'
import type { Session, WorktreeSessions } from '@/types/chat'

export interface CloseSessionTarget {
  worktreeId: string
  worktreePath: string
  sessionId: string
}

/**
 * `mutateAsync` of `useCloseSession` and `useRestoreSession`. Both report their
 * own errors. The callbacks of `mutate` do not run after the caller unmounts.
 */
export interface CloseSessionActions {
  close: (target: CloseSessionTarget) => Promise<unknown>
  restore: (target: CloseSessionTarget) => Promise<unknown>
}

/** Keep the toast up long enough to tap its action on mobile. */
export const CLOSE_SESSION_TOAST_DURATION_MS = 10_000

/** A running session or one that waits for an answer must stay open. */
export function isSessionBusyForClose(sessionId: string): boolean {
  const { sendingSessionIds, waitingForInputSessionIds } =
    useChatStore.getState()
  return Boolean(
    sendingSessionIds[sessionId] || waitingForInputSessionIds[sessionId]
  )
}

function cachedSessions(worktreeId: string): Session[] {
  const lists = queryClient.getQueriesData<WorktreeSessions>({
    queryKey: chatQueryKeys.sessions(worktreeId),
  })
  return lists.flatMap(([, data]) => data?.sessions ?? [])
}

/**
 * The store can keep a stale active session ID for a worktree that has no
 * sessions now. Only a session in the cached session list can be closed.
 */
function isListedSession(worktreeId: string, sessionId: string): boolean {
  return cachedSessions(worktreeId).some(s => s.id === sessionId)
}

function completeTarget(
  target: Partial<CloseSessionTarget> | null | undefined
): CloseSessionTarget | null {
  const { worktreeId, worktreePath, sessionId } = target ?? {}
  if (!worktreeId || !worktreePath || !sessionId) return null
  if (!isListedSession(worktreeId, sessionId)) return null
  return { worktreeId, worktreePath, sessionId }
}

/**
 * Close the session after its idle sub-sessions in the same worktree, then
 * show a toast that offers Undo. The session closes last, so a sub-session
 * never becomes the active one in between.
 */
export async function closeSessionWithUndo(
  target: CloseSessionTarget,
  actions: CloseSessionActions
): Promise<void> {
  if (isSessionBusyForClose(target.sessionId)) {
    toast.error('Session is busy. It stays open.')
    return
  }
  const subSessionIds = idleSubSessionIds(
    target.sessionId,
    cachedSessions(target.worktreeId)
  ).reverse()
  const closed: CloseSessionTarget[] = []
  try {
    for (const sessionId of [...subSessionIds, target.sessionId]) {
      // It can start work while the sessions before it close.
      if (sessionId !== target.sessionId && isSessionBusyForClose(sessionId)) {
        continue
      }
      const next = { ...target, sessionId }
      await actions.close(next)
      closed.push(next)
    }
  } catch {
    return
  }

  const subCount = closed.length - 1
  const message =
    subCount === 0
      ? 'Session closed'
      : `Session and ${subCount} ${subCount === 1 ? 'sub-session' : 'sub-sessions'} closed`
  toast.success(message, {
    duration: CLOSE_SESSION_TOAST_DURATION_MS,
    action: {
      label: toastActionLabel('Undo'),
      onClick: () => void restoreSessions(closed, actions),
    },
  })
}

/** Restores in order. The last one, the lead, becomes the active session. */
async function restoreSessions(
  targets: CloseSessionTarget[],
  actions: CloseSessionActions
): Promise<void> {
  for (const target of targets) {
    try {
      await actions.restore(target)
    } catch {
      // useRestoreSession shows the error. Restore the others.
    }
  }
}

/**
 * Toast options that offer "Close session" after a magic action succeeds.
 * Returns no action when there is no session or the session is busy. The
 * busy check runs again on tap, because the session can start work later.
 * After the close, a second toast offers Undo.
 */
export function closeSessionToastOptions(
  target: Partial<CloseSessionTarget> | null | undefined,
  actions: CloseSessionActions
): ExternalToast {
  const closeTarget = completeTarget(target)
  if (!closeTarget || isSessionBusyForClose(closeTarget.sessionId)) return {}
  return {
    duration: CLOSE_SESSION_TOAST_DURATION_MS,
    action: {
      label: toastActionLabel('Close session'),
      onClick: () => void closeSessionWithUndo(closeTarget, actions),
    },
  }
}

/**
 * After a magic action succeeds: close the session now when the user asked
 * for it (Shift or long-press) and it is safe, else offer "Close session" on
 * the success toast. Returns the options for the success toast.
 */
export function afterSuccessCloseOptions(
  target: Partial<CloseSessionTarget> | null | undefined,
  actions: CloseSessionActions,
  closeNow: boolean
): ExternalToast {
  const closeTarget = completeTarget(target)
  if (closeNow && closeTarget) {
    // Reports "Session is busy" itself when it cannot close.
    void closeSessionWithUndo(closeTarget, actions)
    return {}
  }
  return closeSessionToastOptions(target, actions)
}

/** Magic options that can close the session after they succeed. */
export const CLOSE_AFTER_OPTIONS: ReadonlySet<string> = new Set([
  'commit',
  'commit-and-push',
  'commit-in-session',
  'comment-and-close-issue',
])
