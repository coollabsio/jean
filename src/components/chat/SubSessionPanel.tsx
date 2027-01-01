import { memo, useCallback, useMemo, useState } from 'react'
import { ChevronRight, FolderGit2, GitFork } from '@/components/icons/reicon'
import { Badge } from '@/components/ui/badge'
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@/components/ui/collapsible'
import {
  StatusIndicator,
  WorkingWaveform,
} from '@/components/ui/status-indicator'
import { useIsMobile } from '@/hooks/use-mobile'
import { useVisibilityAwareTicker } from '@/hooks/useVisibilityAwareTicker'
import { formatRelative } from '@/lib/relative-time'
import { cn } from '@/lib/utils'
import {
  directSubSessions,
  useCloseSession,
  useRemoteSubSessions,
  useSessions,
} from '@/services/chat'
import { useWorktree } from '@/services/projects'
import { useChatStore } from '@/store/chat-store'
import { useSubSessionStore } from '@/store/sub-session-store'
import type { Session } from '@/types/chat'
import type { Worktree } from '@/types/projects'
import { formatAgentElapsed } from './AgentWidget'
import { COMPOSER_SURFACE_CLASS } from './composer-surface'
import { useCanvasStoreState } from './hooks/useCanvasStoreState'
import { openSessionInWorktree } from './open-session'
import { finishedSubSessionIds, isSessionBusy } from './session-lifecycle'
import {
  createSessionCardDataCache,
  statusConfig,
  type SessionCardData,
} from './session-card-utils'

interface LinkedSessionsProps {
  /** The open session */
  sessionId: string
  /** Sessions of the open session's worktree */
  sessions: readonly Session[]
  worktreeId: string
  className?: string
}

interface LinkedSession {
  session: Session
  /** Set when the session is not in the open session's worktree */
  worktree?: Worktree
}

interface LinkedSessionCard {
  card: SessionCardData
  worktree?: Worktree
}

interface LinkedSessions {
  parent: LinkedSession | null
  subSessions: LinkedSession[]
}

interface LinkedSessionCards {
  parent: LinkedSessionCard | null
  subSessions: LinkedSessionCard[]
}

/** The session that started this one, unless it is closed. */
function useParentSession({
  sessionId,
  sessions,
  worktreeId,
}: LinkedSessionsProps): LinkedSession | null {
  const origin = sessions.find(({ id }) => id === sessionId)?.delegated_by
  const parentId = origin?.origin_session_id
  const local = sessions.find(({ id }) => id === parentId)
  const remoteWorktreeId =
    origin && !local && origin.origin_worktree_id !== worktreeId
      ? origin.origin_worktree_id
      : null
  const { data: worktree } = useWorktree(remoteWorktreeId)
  const { data: remote } = useSessions(remoteWorktreeId, worktree?.path ?? null)
  return useMemo(() => {
    const session =
      local ?? remote?.sessions.find(candidate => candidate.id === parentId)
    if (!session || session.id === sessionId || session.archived_at) return null
    return local ? { session } : worktree ? { session, worktree } : null
  }, [local, remote, worktree, parentId, sessionId])
}

/** The open session's parent and sub-sessions: its own worktree's first. */
function useLinkedSessions(props: LinkedSessionsProps): LinkedSessions | null {
  const { sessionId, sessions, worktreeId } = props
  const parent = useParentSession(props)
  const remote = useRemoteSubSessions(sessionId, worktreeId)
  return useMemo(() => {
    const subSessions = [
      ...directSubSessions(sessions, sessionId).map(session => ({ session })),
      ...remote,
    ]
    return parent || subSessions.length > 0 ? { parent, subSessions } : null
  }, [sessions, sessionId, remote, parent])
}

/** Live status for each session, the same derivation the tab bar uses. */
function useLinkedSessionCards({
  parent,
  subSessions,
}: LinkedSessions): LinkedSessionCards {
  const storeState = useCanvasStoreState()
  const cache = useMemo(() => createSessionCardDataCache(), [])
  return useMemo(() => {
    const toCard = ({ session, worktree }: LinkedSession) => ({
      card: cache(session, storeState),
      worktree,
    })
    return {
      parent: parent && toCard(parent),
      subSessions: subSessions.map(toCard),
    }
  }, [cache, storeState, parent, subSessions])
}

/** A tab switch in the open worktree; elsewhere it opens that worktree. */
function useOpenLinkedSession(currentWorktreeId: string) {
  return useCallback(
    (sessionId: string, worktree?: Worktree) => {
      if (worktree) openSessionInWorktree(worktree, sessionId)
      else {
        useChatStore.getState().setActiveSession(currentWorktreeId, sessionId)
      }
    },
    [currentWorktreeId]
  )
}

function isLive(card: SessionCardData): boolean {
  return statusConfig[card.status].indicatorStatus === 'running'
}

function isFinishedCard(card: SessionCardData): boolean {
  return (
    card.session.delegated_by?.outcome?.status === 'done' &&
    !isSessionBusy(card.status)
  )
}

function splitFinished(cards: LinkedSessionCard[]): {
  visible: LinkedSessionCard[]
  finished: LinkedSessionCard[]
} {
  const visible: LinkedSessionCard[] = []
  const finished: LinkedSessionCard[] = []
  for (const card of cards) {
    if (isFinishedCard(card.card)) finished.push(card)
    else visible.push(card)
  }
  return { visible, finished }
}

/**
 * Closes the finished sub-sessions of this worktree, each after its own
 * finished sub-sessions: one that lost its lead would get a tab of its own.
 * Keeps those in other worktrees (they can hold unmerged work) and those with
 * queued messages or unfinished sub-sessions.
 */
function CloseFinishedButton({
  cards,
  sessions,
  worktreeId,
}: {
  cards: LinkedSessionCard[]
  sessions: readonly Session[]
  worktreeId: string
}) {
  const { mutateAsync } = useCloseSession()
  const { data: worktree } = useWorktree(worktreeId)
  const storeState = useCanvasStoreState()
  const cache = useMemo(() => createSessionCardDataCache(), [])
  const closable = useMemo(() => {
    const isDone = (session: Session) =>
      !session.queued_messages?.length &&
      isFinishedCard(cache(session, storeState))
    return cards
      .filter(({ worktree: otherWorktree }) => !otherWorktree)
      .map(({ card }) => [
        card.session.id,
        ...finishedSubSessionIds(
          card.session.id,
          sessions,
          s => s,
          () => true
        ),
      ])
      .filter(ids =>
        ids.every(id => {
          const session = sessions.find(s => s.id === id)
          return session && isDone(session)
        })
      )
      .map(ids => ids.reverse())
  }, [cards, sessions, cache, storeState])
  const [closing, setClosing] = useState(false)

  const closeFinished = useCallback(async () => {
    const worktreePath = worktree?.path
    if (!worktreePath) return
    setClosing(true)
    try {
      for (const ids of closable) {
        const chat = useChatStore.getState()
        const worksAgain = ids.some(
          id => chat.sendingSessionIds[id] || chat.waitingForInputSessionIds[id]
        )
        if (worksAgain) continue
        for (const sessionId of ids) {
          await mutateAsync({ worktreeId, worktreePath, sessionId })
        }
      }
    } catch {
      // useCloseSession shows the error.
    } finally {
      setClosing(false)
    }
  }, [closable, worktree?.path, worktreeId, mutateAsync])

  if (closable.length === 0) return null
  return (
    <button
      type="button"
      aria-label="Close finished sub-sessions"
      title="Close finished sub-sessions"
      disabled={closing || !worktree?.path}
      onClick={closeFinished}
      className="shrink-0 rounded px-1 text-xs text-muted-foreground transition-colors hover:bg-muted hover:text-foreground disabled:opacity-50"
    >
      Close
    </button>
  )
}

function FinishedSubSessions({
  sessionId,
  cards,
  sessions,
  worktreeId,
  onOpen,
}: {
  sessionId: string
  cards: LinkedSessionCard[]
  sessions: readonly Session[]
  worktreeId: string
  onOpen: (sessionId: string, worktree?: Worktree) => void
}) {
  const open = useSubSessionStore(state =>
    state.openFinishedSessionIds.has(sessionId)
  )
  const toggleOpen = useCallback(
    () => useSubSessionStore.getState().toggleFinishedOpen(sessionId),
    [sessionId]
  )
  return (
    <Collapsible open={open} onOpenChange={toggleOpen}>
      <div className="flex items-center gap-1">
        <CollapsibleTrigger className="flex min-w-0 flex-1 cursor-pointer items-center gap-2 rounded text-left text-xs text-muted-foreground hover:bg-muted/50">
          <ChevronRight
            className={cn(
              'size-2.5 shrink-0 transition-transform',
              open && 'rotate-90'
            )}
          />
          <span className="truncate font-medium">
            Finished ({cards.length})
          </span>
        </CollapsibleTrigger>
        <CloseFinishedButton
          cards={cards}
          sessions={sessions}
          worktreeId={worktreeId}
        />
      </div>
      <CollapsibleContent>
        <div className="mt-1.5">
          <LinkedSessionList cards={cards} onOpen={onOpen} />
        </div>
      </CollapsibleContent>
    </Collapsible>
  )
}

/** Sub-sessions that need a look, then the finished ones in one folded row. */
function SubSessionList(props: {
  sessionId: string
  cards: LinkedSessionCard[]
  sessions: readonly Session[]
  worktreeId: string
  onOpen: (sessionId: string, worktree?: Worktree) => void
}) {
  const { cards, onOpen } = props
  const { visible, finished } = useMemo(() => splitFinished(cards), [cards])
  return (
    <>
      {visible.length > 0 && (
        <LinkedSessionList cards={visible} onOpen={onOpen} />
      )}
      {finished.length > 0 && (
        <FinishedSubSessions {...props} cards={finished} />
      )}
    </>
  )
}

/** Ticks on its own so the per-second update stays inside this leaf. */
function LiveElapsed({ startedAt }: { startedAt: number | undefined }) {
  const [now, setNow] = useState(() => Date.now())
  const tick = useCallback(() => setNow(Date.now()), [])
  useVisibilityAwareTicker(startedAt !== undefined, tick)
  if (startedAt === undefined) return null
  return <>{formatAgentElapsed(now - startedAt * 1000)}</>
}

/** Run time while the session works, otherwise when it last ended. */
function LinkedSessionTime({ card }: { card: SessionCardData }) {
  const { session } = card
  return (
    <span className="ml-auto shrink-0 tabular-nums text-muted-foreground">
      {isLive(card) ? (
        <LiveElapsed startedAt={session.last_run_started_at} />
      ) : (
        formatRelative(
          session.delegated_by?.outcome?.ended_at ?? session.updated_at
        )
      )}
    </span>
  )
}

const LinkedSessionRow = memo(function LinkedSessionRow({
  card,
  worktree,
  onOpen,
}: LinkedSessionCard & {
  onOpen: (sessionId: string, worktree?: Worktree) => void
}) {
  const { session } = card
  const config = statusConfig[card.status]
  return (
    <button
      type="button"
      onClick={() => onOpen(session.id, worktree)}
      data-testid="linked-session-card"
      className="flex w-full min-w-0 cursor-pointer items-center gap-2 rounded text-left text-xs hover:bg-muted/50 focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring"
    >
      <span className="flex w-2.5 shrink-0 justify-center">
        <StatusIndicator
          status={config.indicatorStatus}
          shape={config.indicatorShape}
          label={config.label}
          className="h-1.5 w-1.5"
        />
      </span>
      <span
        className={cn(
          'truncate font-semibold text-muted-foreground',
          isFinishedCard(card) && 'text-muted-foreground/70'
        )}
      >
        {session.name}
      </span>
      {worktree && (
        <span className="flex min-w-0 items-center gap-1 text-muted-foreground">
          <FolderGit2 className="size-3 shrink-0" aria-hidden />
          <span className="truncate">{worktree.name}</span>
        </span>
      )}
      <LinkedSessionTime card={card} />
      <ChevronRight className="h-3 w-3 shrink-0 text-muted-foreground" />
    </button>
  )
})

function LinkedSessionList({
  cards,
  onOpen,
}: {
  cards: LinkedSessionCard[]
  onOpen: (sessionId: string, worktree?: Worktree) => void
}) {
  return (
    <ul className="flex flex-col gap-1.5">
      {cards.map(({ card, worktree }) => (
        <li key={card.session.id}>
          <LinkedSessionRow card={card} worktree={worktree} onOpen={onOpen} />
        </li>
      ))}
    </ul>
  )
}

/**
 * The open session's parent and sub-sessions as strips above the composer. The
 * parent opens directly; the sub-sessions unfold to rows like
 * the subagents (`AgentWidget`), and start unfolded
 * on desktop. Nothing when the session has neither.
 */
export function SubSessionStrip(props: LinkedSessionsProps) {
  const linked = useLinkedSessions(props)
  if (!linked) return null
  return <SubSessionStripBody {...props} linked={linked} />
}

function SubSessionStripBody({
  sessionId,
  sessions,
  linked,
  worktreeId,
  className,
}: LinkedSessionsProps & { linked: LinkedSessions }) {
  const { parent, subSessions } = useLinkedSessionCards(linked)
  const open = useOpenLinkedSession(worktreeId)

  return (
    <div
      className={cn('flex flex-col sm:gap-1', className)}
      data-testid="sub-session-strip"
    >
      {parent && <ParentSessionLink {...parent} onOpen={open} />}
      {subSessions.length > 0 && (
        <SubSessionDropdown
          sessionId={sessionId}
          cards={subSessions}
          sessions={sessions}
          worktreeId={worktreeId}
          onOpen={open}
        />
      )}
    </div>
  )
}

function ParentSessionLink({
  card,
  worktree,
  onOpen,
}: LinkedSessionCard & {
  onOpen: (sessionId: string, worktree?: Worktree) => void
}) {
  const config = statusConfig[card.status]
  return (
    <button
      type="button"
      onClick={() => onOpen(card.session.id, worktree)}
      className={cn(
        'flex w-full min-w-0 cursor-pointer items-center gap-2 px-3 py-1.5 text-left text-xs text-muted-foreground select-none hover:bg-muted/50 sm:rounded-lg',
        COMPOSER_SURFACE_CLASS
      )}
    >
      <GitFork className="size-4 shrink-0" />
      <span className="shrink-0 font-medium">Parent session</span>
      <StatusIndicator
        status={config.indicatorStatus}
        shape={config.indicatorShape}
        label={config.label}
        className="h-2 w-2 shrink-0"
      />
      <span className="truncate text-foreground">{card.session.name}</span>
      {worktree && (
        <span className="flex min-w-0 items-center gap-1">
          <FolderGit2 className="size-3 shrink-0" aria-hidden />
          <span className="truncate">{worktree.name}</span>
        </span>
      )}
      <LinkedSessionTime card={card} />
    </button>
  )
}

function SubSessionDropdown({
  sessionId,
  cards,
  sessions,
  worktreeId,
  onOpen,
}: {
  sessionId: string
  cards: LinkedSessionCard[]
  sessions: readonly Session[]
  worktreeId: string
  onOpen: (sessionId: string, worktree?: Worktree) => void
}) {
  const isMobile = useIsMobile()
  const isOpen = useSubSessionStore(
    state => state.stripOpenBySessionId[sessionId] ?? !isMobile
  )
  const setOpen = useCallback(
    (open: boolean) =>
      useSubSessionStore.getState().setStripOpen(sessionId, open),
    [sessionId]
  )
  const runningCount = cards.filter(({ card }) => isLive(card)).length
  const finishedCount = cards.filter(({ card }) => isFinishedCard(card)).length

  return (
    <Collapsible open={isOpen} onOpenChange={setOpen}>
      <div
        className={cn('overflow-hidden sm:rounded-lg', COMPOSER_SURFACE_CLASS)}
      >
        <CollapsibleTrigger className="flex w-full min-w-0 cursor-pointer items-center gap-2 px-3 py-1.5 text-left text-xs text-muted-foreground select-none hover:bg-muted/50">
          <GitFork className="size-4 shrink-0" />
          <span className="shrink-0 font-medium">Sub-sessions</span>
          {!isOpen && runningCount > 0 && <WorkingWaveform />}
          <Badge variant="subtle">
            {runningCount > 0
              ? `${runningCount} running`
              : `${finishedCount}/${cards.length} done`}
          </Badge>
        </CollapsibleTrigger>
        <CollapsibleContent>
          {/* will-change-scroll: WebKit leaves rows of a scroll list inside an
              animated Collapsible unpainted until the user scrolls it */}
          <div className="will-change-scroll flex max-h-[40vh] flex-col gap-1.5 overflow-y-auto px-3 pb-2">
            <SubSessionList
              sessionId={sessionId}
              cards={cards}
              sessions={sessions}
              worktreeId={worktreeId}
              onOpen={onOpen}
            />
          </div>
        </CollapsibleContent>
      </div>
    </Collapsible>
  )
}
