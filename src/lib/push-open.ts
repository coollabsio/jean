/**
 * Opens the session of a tapped push notification (phone app only).
 *
 * Each machine got its id on this phone as `serverRef` (push-registration.ts)
 * and sends it back in the push. The phone core keeps the tap until the page
 * takes it (`take_push_open`, mobile/push.go): the tap that starts the app
 * comes before the page listens.
 */
import { toast } from 'sonner'
import { openSessionInWorktree } from '@/components/chat/open-session'
import { logger } from '@/lib/logger'
import { queryClient } from '@/lib/query-client'
import {
  serverConnectionManager,
  type ServerConnectionSnapshot,
} from '@/lib/server-connections'
import { serverResourceKey } from '@/lib/server-resource'
import { invoke, listenLocal } from '@/lib/transport'
import { chatQueryKeys } from '@/services/chat'
import { useProjectsStore } from '@/store/projects-store'
import type { Session } from '@/types/chat'
import type { Worktree } from '@/types/projects'
import type { ServerId } from '@/types/server-resource'

const PUSH_OPENED_EVENT = 'mobile:push-opened'
/** How long a cold start may take to connect to the push's machine. */
export const PUSH_OPEN_CONNECT_TIMEOUT_MS = 20_000

export interface PushOpen {
  serverRef: string
  sessionId: string
  worktreeId: string
}

interface ConnectionSource {
  getSnapshot(): ReadonlyMap<ServerId, ServerConnectionSnapshot>
  subscribe(callback: () => void): () => void
}

/** Resolves true when the machine is online, false after the timeout. */
export function waitForServerOnline(
  serverId: ServerId,
  source: ConnectionSource = serverConnectionManager,
  timeoutMs = PUSH_OPEN_CONNECT_TIMEOUT_MS
): Promise<boolean> {
  const isOnline = () => source.getSnapshot().get(serverId)?.status === 'online'
  if (isOnline()) return Promise.resolve(true)
  return new Promise(resolve => {
    const finish = (online: boolean) => {
      clearTimeout(timer)
      unsubscribe()
      resolve(online)
    }
    const timer = setTimeout(() => finish(false), timeoutMs)
    const unsubscribe = source.subscribe(() => {
      if (isOnline()) finish(true)
    })
  })
}

/** Tries per call of a tapped push: a resume reconnect can reject one. */
const PUSH_OPEN_ATTEMPTS = 3

function errorMessage(error: unknown): string {
  return error instanceof Error ? error.message : String(error)
}

/** The backend says "Worktree not found" / "Session not found" for a deleted one. */
function isNotFound(error: unknown): boolean {
  return /not found/i.test(errorMessage(error))
}

/**
 * Invokes a command of the push's machine. A tap often resumes the app on a
 * socket that died while suspended: the reconnect rejects the call with
 * "WebSocket disconnected". Such a failure is not a deleted session, so wait
 * until the machine is online again and retry.
 */
async function invokeOnServer<T>(
  serverId: ServerId,
  command: string,
  args: Record<string, unknown>
): Promise<T> {
  for (let attempt = 1; ; attempt++) {
    try {
      return await invoke<T>(command, args)
    } catch (error) {
      if (isNotFound(error) || attempt >= PUSH_OPEN_ATTEMPTS) throw error
      logger.warn('Push open call failed, retrying', { command, error })
      if (!(await waitForServerOnline(serverId))) throw error
    }
  }
}

/** Says why a push opened nothing. Only "not found" means deleted. */
function reportOpenFailure(error: unknown, deletedMessage: string): void {
  if (isNotFound(error)) {
    toast.info(deletedMessage)
    return
  }
  toast.error('Could not open the session of this notification', {
    description: errorMessage(error),
  })
}

/** How long the "session closed" toast stays, so its Restore button can be tapped. */
const PUSH_GONE_TOAST_DURATION_MS = 10_000

/**
 * Opens the push's session. A push can outlive its session or worktree: then
 * it opens nothing else (another session of the worktree would look like the
 * wrong one) and says why, with Restore for an archived session.
 */
export async function openFromPush(open: PushOpen): Promise<void> {
  if (!open.worktreeId) return
  if (!(await waitForServerOnline(open.serverRef))) {
    logger.warn('Push machine is not online', { serverId: open.serverRef })
    return
  }
  const scoped = (resourceId: string) =>
    serverResourceKey({ serverId: open.serverRef, resourceId })
  let worktree: Worktree
  try {
    worktree = await invokeOnServer<Worktree>(open.serverRef, 'get_worktree', {
      worktreeId: scoped(open.worktreeId),
    })
  } catch (error) {
    logger.warn('Could not load the worktree of a push', { error })
    reportOpenFailure(error, 'The worktree of this notification was deleted')
    return
  }
  if (!open.sessionId) {
    const { selectProject, selectWorktree } = useProjectsStore.getState()
    selectProject(worktree.project_id)
    selectWorktree(worktree.id)
    return
  }

  const target = {
    worktreeId: worktree.id,
    worktreePath: worktree.path,
    sessionId: scoped(open.sessionId),
  }
  let session: Session
  try {
    // get_session also finds archived sessions; get_sessions skips them.
    session = await invokeOnServer<Session>(open.serverRef, 'get_session', {
      ...target,
      limit: 1,
      previewToolOutputs: true,
      holdBackSubagentCalls: true,
    })
  } catch (error) {
    logger.warn('Could not load the session of a push', { error })
    reportOpenFailure(error, 'The session of this notification was deleted')
    return
  }
  if (session.archived_at == null) {
    openSessionInWorktree(worktree, target.sessionId)
    return
  }
  toast.info(`Session "${session.name}" was closed`, {
    duration: PUSH_GONE_TOAST_DURATION_MS,
    action: {
      label: 'Restore',
      onClick: () => void restoreAndOpen(worktree, target),
    },
  })
}

async function restoreAndOpen(
  worktree: Worktree,
  target: { worktreeId: string; worktreePath: string; sessionId: string }
): Promise<void> {
  try {
    await invoke('restore_session', target)
  } catch (error) {
    const message = error instanceof Error ? error.message : String(error)
    toast.error('Failed to restore session', { description: message })
    return
  }
  await queryClient.invalidateQueries({
    queryKey: chatQueryKeys.sessions(worktree.id),
  })
  openSessionInWorktree(worktree, target.sessionId)
}

/** Starts handling tapped pushes; returns its stop function. */
export function startPushOpenHandler(): () => void {
  let stopped = false
  const take = async () => {
    try {
      const open = await invoke<PushOpen | null>('take_push_open')
      if (open && !stopped) await openFromPush(open)
    } catch (error) {
      logger.warn('Could not open the session of a push', { error })
    }
  }
  const unlisten = listenLocal(PUSH_OPENED_EVENT, () => void take())
  void take()
  return () => {
    stopped = true
    void unlisten.then(fn => fn())
  }
}
