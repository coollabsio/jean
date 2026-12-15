/**
 * Opens the session of a tapped push notification (phone app only).
 *
 * Each machine got its id on this phone as `serverRef` (push-registration.ts)
 * and sends it back in the push. The phone core keeps the tap until the page
 * takes it (`take_push_open`, mobile/push.go): the tap that starts the app
 * comes before the page listens.
 */
import { openSessionInWorktree } from '@/components/chat/open-session'
import { logger } from '@/lib/logger'
import {
  serverConnectionManager,
  type ServerConnectionSnapshot,
} from '@/lib/server-connections'
import {
  parseServerResourceKey,
  serverResourceKey,
} from '@/lib/server-resource'
import { invoke, listenLocal } from '@/lib/transport'
import { useProjectsStore } from '@/store/projects-store'
import type { Session, WorktreeSessions } from '@/types/chat'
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

const rawId = (id: string) => parseServerResourceKey(id)?.resourceId ?? id

/** Opens the push's session, or only its worktree when the session is gone. */
async function openFromPush(open: PushOpen): Promise<void> {
  if (!open.worktreeId) return
  if (!(await waitForServerOnline(open.serverRef))) {
    logger.warn('Push machine is not online', { serverId: open.serverRef })
    return
  }
  const scoped = (resourceId: string) =>
    serverResourceKey({ serverId: open.serverRef, resourceId })
  const worktree = await invoke<Worktree>('get_worktree', {
    worktreeId: scoped(open.worktreeId),
  })

  let session: Session | undefined
  if (open.sessionId) {
    const { sessions } = await invoke<WorktreeSessions>('get_sessions', {
      worktreeId: worktree.id,
      worktreePath: worktree.path,
    })
    session = sessions.find(s => rawId(s.id) === open.sessionId)
  }
  if (session) {
    openSessionInWorktree(worktree, session.id)
    return
  }
  const { selectProject, selectWorktree } = useProjectsStore.getState()
  selectProject(worktree.project_id)
  selectWorktree(worktree.id)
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
