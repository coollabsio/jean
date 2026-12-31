import type { Query, QueryClient } from '@tanstack/react-query'
import { invoke } from '@/lib/transport'
import { hydrateRunningSnapshot } from '@/lib/hydrate-running-snapshot'
import { logger } from '@/lib/logger'
import { parseServerResourceKey } from '@/lib/server-resource'
import { chatQueryKeys } from '@/services/chat'
import { mergeSessionTail } from '@/services/session-tail'
import { refreshRunStates } from '@/services/run-states'
import { useChatStore } from '@/store/chat-store'
import { applyLiveRequests } from '@/services/live-requests'
import type { ChatMessage, QueuedMessage, Session } from '@/types/chat'
import { LOCAL_SERVER_ID, type ServerId } from '@/types/server-resource'

/**
 * Bring the page back in line with a server after its socket reconnected:
 * the Web Access page's own server, or one remote server of the native app
 * (`serverId`; the phone app drops its sockets in the background). Every
 * event sent during the gap was lost, so this loads what a page reload would
 * get from `/api/init`.
 *
 * The transport holds stream events until this settles. Each running turn is
 * replaced by the server's snapshot first; the held events then pass through
 * the same replay filter a reload uses, so text already in the snapshot is
 * not shown twice.
 *
 * The chat catch-up runs before any other refetch: on a slow link the bulk
 * refetch (file lists, issues, skills) would otherwise delay the reply. The
 * turns that were running at the drop, and the open session, are fetched
 * alongside the run states.
 */
export async function resyncAfterReconnect(
  queryClient: QueryClient,
  serverId?: ServerId
): Promise<void> {
  const owned = (sessionId: string) =>
    !serverId || parseServerResourceKey(sessionId)?.serverId === serverId
  clearSessionNaming(owned)
  // A session tail carries the running turn and the queue. Queues are
  // refreshed too: the drain's `queue:updated` events were lost in the gap,
  // so a prompt that ran meanwhile would otherwise stay listed as queued.
  const tails = new Map<string, Promise<Session | null>>()
  const fetchTails = () => {
    const {
      sendingSessionIds,
      messageQueues,
      activeWorktreeId,
      activeSessionIds,
    } = useChatStore.getState()
    const openSessionId = activeWorktreeId
      ? activeSessionIds[activeWorktreeId]
      : undefined
    for (const sessionId of [
      ...(openSessionId ? [openSessionId] : []),
      ...Object.keys(sendingSessionIds),
      ...Object.keys(messageQueues),
    ]) {
      if (!tails.has(sessionId) && owned(sessionId))
        tails.set(sessionId, fetchSessionTail(sessionId))
    }
  }
  fetchTails()
  await refreshRunStates(queryClient, serverId ? { serverId } : {})
  // Turns found running by the run states are fetched too.
  fetchTails()
  // Sessions whose cached transcript now holds the tail need no refetch.
  const current = new Set<string>()
  await Promise.all(
    [...tails].map(async ([sessionId, tail]) => {
      const session = await tail
      if (!session) return
      restoreQueue(sessionId, session.queued_messages ?? [])
      applyLiveRequests(sessionId, session)
      const running = runningTurn(session)
      if (running) restoreRunningTurn(sessionId, running)
      else if (showFinishedRun(queryClient, sessionId, session))
        current.add(sessionId)
    })
  )
  refetchAfterReconnect(queryClient, current)
}

/**
 * Refetch what a socket drop can leave stale or failed: requests sent in the
 * gap failed, and the events that would have refreshed them were lost. Web
 * Access calls it from `resyncAfterReconnect`; native calls it when one of
 * its remote servers reconnects (the phone app drops its sockets in the
 * background).
 */
export function refetchAfterReconnect(
  queryClient: QueryClient,
  currentSessionIds: ReadonlySet<string> = new Set()
): void {
  // `cancelRefetch: false`: a session reload started when the run states
  // ended its run is not cancelled and sent again, and other queries are not
  // sent twice. A session whose tail is already merged is skipped.
  const currentKeys = new Set(
    [...currentSessionIds].map(id => JSON.stringify(chatQueryKeys.session(id)))
  )
  void queryClient.invalidateQueries(
    {
      queryKey: chatQueryKeys.all,
      predicate: query => !currentKeys.has(JSON.stringify(query.queryKey)),
    },
    { cancelRefetch: false }
  )
  // 'chat' was refetched above. 'ui-state' is owned by this client: a
  // refetch would replace it with an older debounced save.
  const refetchable = (query: Query) => {
    const key = query.queryKey[0]
    return key !== 'chat' && key !== 'ui-state'
  }
  // External data that failed in the gap is refetched too: a CLI auth check
  // that failed would otherwise stay failed until its view opens again.
  const skipRefetch = (query: Query) =>
    isExternalData(query) && query.state.status !== 'error'
  void queryClient.invalidateQueries(
    { predicate: query => refetchable(query) && !skipRefetch(query) },
    { cancelRefetch: false }
  )
  void queryClient.invalidateQueries({
    predicate: query => refetchable(query) && skipRefetch(query),
    refetchType: 'none',
  })
}

/**
 * Native app: reload the queue of each session that still lists queued
 * prompts. The drain's `queue:updated` events sent while the socket was down
 * were lost, so prompts that already ran would stay listed. `serverId` limits
 * the reload to that server's sessions.
 */
export async function refreshQueuedMessages(serverId?: string): Promise<void> {
  const { messageQueues } = useChatStore.getState()
  const sessionIds = Object.entries(messageQueues)
    .filter(([sessionId, queue]) => {
      if (!queue.length) return false
      if (!serverId) return true
      const owner = parseServerResourceKey(sessionId)?.serverId
      return serverId === LOCAL_SERVER_ID ? !owner : owner === serverId
    })
    .map(([sessionId]) => sessionId)
  await Promise.all(
    sessionIds.map(async sessionId => {
      const session = await fetchSessionTail(sessionId)
      if (session) restoreQueue(sessionId, session.queued_messages ?? [])
    })
  )
}

const EXTERNAL_DATA_ROOTS = new Set([
  'github',
  'git-provider',
  'files',
  'cli-skills',
  'model-catalog',
  'sentry',
  'linear',
  'plane',
  'orbit',
])

/**
 * GitHub, issue trackers, CLI status, skills, models and file lists: large
 * or slow to load, and rarely changed by the events missed in the gap. They
 * are only marked stale and load again when their view next opens. The
 * contexts attached to a session share these roots but are session state.
 */
function isExternalData(query: Query): boolean {
  const [root, kind] = query.queryKey
  if (typeof root !== 'string') return false
  if (typeof kind === 'string' && kind.endsWith('-contexts')) return false
  return EXTERNAL_DATA_ROOTS.has(root) || root.endsWith('-cli')
}

/** The latest run of a session, with its queue. */
async function fetchSessionTail(sessionId: string): Promise<Session | null> {
  const { sessionWorktreeMap, worktreePaths } = useChatStore.getState()
  const worktreeId = sessionWorktreeMap[sessionId]
  const worktreePath = worktreeId ? worktreePaths[worktreeId] : undefined
  if (!worktreeId || !worktreePath) return null

  try {
    return await invoke<Session>('get_session', {
      worktreeId,
      worktreePath,
      sessionId,
      limit: 1,
      previewToolOutputs: true,
      holdBackSubagentCalls: true,
    })
  } catch (error) {
    // The turn keeps streaming without its gap; `chat:done` loads the reply.
    logger.warn('Failed to reload session after reconnect', {
      sessionId,
      error,
    })
    return null
  }
}

/** The running turn is the last message of the latest run. */
function runningTurn(session: Session): ChatMessage | null {
  const running = session.messages.at(-1)
  return running?.role === 'assistant' && running.id.startsWith('running-')
    ? running
    : null
}

/**
 * A run that ended in the gap is in the tail already. Put it in the cached
 * transcript at once, in place of the cached copy of that run. Returns false
 * when the cache does not hold the run's prompt (more than one run ended in
 * the gap); the session reload then fills it in.
 */
function showFinishedRun(
  queryClient: QueryClient,
  sessionId: string,
  tail: Session
): boolean {
  if (tail.messages[0]?.role !== 'user') return false
  const key = chatQueryKeys.session(sessionId)
  const cached = queryClient.getQueryData<Session | null>(key)
  const merged = cached ? mergeSessionTail(cached, tail) : null
  if (!merged) return false
  queryClient.setQueryData(key, merged)
  return true
}

/**
 * The result of a session naming (session-renamed or session-naming-failed)
 * can be lost in the gap. A failed naming keeps the old name, and a server
 * before 1.1.5 does not send the name at start, so "Generating…" would stay.
 * A naming that still runs shows the old name until its result arrives.
 */
function clearSessionNaming(owned: (sessionId: string) => boolean): void {
  const { namingSessionIds } = useChatStore.getState()
  const kept = Object.fromEntries(
    Object.entries(namingSessionIds).filter(([sessionId]) => !owned(sessionId))
  )
  if (Object.keys(kept).length === Object.keys(namingSessionIds).length) return
  useChatStore.setState({ namingSessionIds: kept })
}

function restoreQueue(sessionId: string, queue: QueuedMessage[]): void {
  const { messageQueues } = useChatStore.getState()
  const current = messageQueues[sessionId] ?? []
  if (JSON.stringify(current) === JSON.stringify(queue)) return
  useChatStore.setState({
    messageQueues: { ...messageQueues, [sessionId]: queue },
  })
}

function restoreRunningTurn(sessionId: string, running: ChatMessage): void {
  const store = useChatStore.getState()
  if (!store.sendingSessionIds[sessionId]) return

  // The blocks streamed before the drop stop where the gap begins. Start
  // from the snapshot alone, as a reloaded page does.
  store.clearStreamingContentBlocks(sessionId)
  hydrateRunningSnapshot(sessionId, running, {
    allowWhileSending: true,
    dedupeReplayedOutput: true,
  })
  // The merged blocks also hold text that is newer than the snapshot.
  const text =
    (useChatStore.getState().streamingContentBlocks[sessionId] ?? [])
      .map(block => (block.type === 'text' ? block.text : ''))
      .join('') || running.content
  if (text) store.setStreamingContent(sessionId, text)
}
