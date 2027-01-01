import { memo, useCallback, useMemo, useState } from 'react'
import {
  ChevronLeft,
  ChevronRight,
  FolderGit2,
  GitFork,
} from '@/components/icons/reicon'
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@/components/ui/collapsible'
import {
  StatusIndicator,
  WorkingWaveform,
} from '@/components/ui/status-indicator'
import { useVisibilityAwareTicker } from '@/hooks/useVisibilityAwareTicker'
import { formatRelative } from '@/lib/relative-time'
import { cn } from '@/lib/utils'
import {
  cancelChatMessage,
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

interface LinkedSessionGroup {
  label: string
  cards: LinkedSessionCard[]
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

function toGroups({
  parent,
  subSessions,
}: LinkedSessionCards): LinkedSessionGroup[] {
  return [
    { label: 'Parent session', cards: parent ? [parent] : [] },
    { label: 'Sub-sessions', cards: subSessions },
  ].filter(({ cards }) => cards.length > 0)
}

function groupsLabel(groups: LinkedSessionGroup[]): string {
  return groups.length > 1
    ? 'Parent and sub-sessions'
    : (groups[0]?.label ?? '')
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
      className="shrink-0 rounded px-1.5 py-1 text-xs text-muted-foreground transition-colors hover:bg-muted hover:text-foreground disabled:opacity-50"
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
        <CollapsibleTrigger className="flex min-w-0 flex-1 cursor-pointer items-center gap-1 rounded px-1 py-1 text-left text-xs text-muted-foreground transition-colors hover:bg-muted/50 hover:text-foreground">
          <ChevronRight
            className={cn(
              'size-3.5 shrink-0 transition-transform',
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

/** Stops the running sub-sessions while their lead is idle and has no Stop. */
function StopAllButton({
  sessionId,
  worktreeId,
}: {
  sessionId: string
  worktreeId: string
}) {
  const leadWorks = useChatStore(
    state => state.sendingSessionIds[sessionId] ?? false
  )
  if (leadWorks) return null
  return (
    <button
      type="button"
      title="Stop all running sub-sessions"
      onClick={() => void cancelChatMessage(sessionId, worktreeId)}
      className="self-end rounded px-1.5 py-1 text-xs text-muted-foreground transition-colors hover:bg-muted hover:text-foreground"
    >
      Stop all
    </button>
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
      {visible.some(({ card }) => isLive(card)) && (
        <StopAllButton
          sessionId={props.sessionId}
          worktreeId={props.worktreeId}
        />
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
      className="block w-full min-w-0 rounded-md border border-border/40 bg-muted/20 px-2.5 py-2 text-left text-xs transition-colors hover:bg-muted/40 focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring"
    >
      <span className="flex min-w-0 items-center gap-2">
        <StatusIndicator
          status={config.indicatorStatus}
          shape={config.indicatorShape}
          label={config.label}
          className="h-2 w-2"
        />
        <span className="truncate font-medium text-foreground">
          {session.name}
        </span>
        <LinkedSessionTime card={card} />
      </span>
      {worktree && (
        <span className="mt-1 flex min-w-0 items-center gap-1 text-muted-foreground">
          <FolderGit2 className="size-3 shrink-0" aria-hidden />
          <span className="truncate">{worktree.name}</span>
        </span>
      )}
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
 * The open session's parent and sub-sessions as a column of small cards docked
 * beside the messages, foldable to a rail of status dots. Nothing when the
 * session has neither.
 */
export function SubSessionPanel(props: LinkedSessionsProps) {
  const linked = useLinkedSessions(props)
  if (!linked) return null
  return <SubSessionPanelBody {...props} linked={linked} />
}

function SubSessionPanelBody({
  sessionId,
  sessions,
  linked,
  worktreeId,
  className,
}: LinkedSessionsProps & { linked: LinkedSessions }) {
  const cards = useLinkedSessionCards(linked)
  const groups = toGroups(cards)
  const { visible, finished } = useMemo(
    () => splitFinished(cards.subSessions),
    [cards.subSessions]
  )
  const rail = useSubSessionStore(state =>
    state.railPanelSessionIds.has(sessionId)
  )
  const finishedOpen = useSubSessionStore(state =>
    state.openFinishedSessionIds.has(sessionId)
  )
  const toggleRail = useCallback(
    () => useSubSessionStore.getState().togglePanelRail(sessionId),
    [sessionId]
  )
  const open = useOpenLinkedSession(worktreeId)

  if (rail) {
    const renderDot = ({ card, worktree }: LinkedSessionCard) => {
      const config = statusConfig[card.status]
      return (
        <button
          key={card.session.id}
          type="button"
          aria-label={`${card.session.name}: ${config.label}`}
          title={
            worktree
              ? `${card.session.name} (${worktree.name})`
              : card.session.name
          }
          onClick={() => open(card.session.id, worktree)}
          className="flex size-5 items-center justify-center rounded transition-colors hover:bg-muted"
        >
          <StatusIndicator
            status={config.indicatorStatus}
            shape={config.indicatorShape}
            className="h-2 w-2"
          />
        </button>
      )
    }
    const railDots = finishedOpen ? [...visible, ...finished] : visible
    return (
      <aside
        aria-label={groupsLabel(groups)}
        className={cn(
          'w-8 shrink-0 flex-col items-center gap-2 border-l border-border/30 py-2',
          className
        )}
      >
        <button
          type="button"
          aria-label="Expand session panel"
          onClick={toggleRail}
          className="rounded p-1 text-muted-foreground transition-colors hover:bg-muted hover:text-foreground"
        >
          <ChevronLeft className="size-3.5" />
        </button>
        {cards.parent && (
          <div
            role="group"
            aria-label="Parent session"
            className="flex flex-col items-center gap-2"
          >
            {renderDot(cards.parent)}
          </div>
        )}
        {cards.subSessions.length > 0 && (
          <div
            role="group"
            aria-label="Sub-sessions"
            className={cn(
              'flex flex-col items-center gap-2',
              cards.parent && 'border-t border-border/40 pt-2'
            )}
          >
            {railDots.map(renderDot)}
            {!finishedOpen && finished.length > 0 && (
              <button
                type="button"
                aria-label={`Show ${finished.length} finished ${
                  finished.length === 1 ? 'sub-session' : 'sub-sessions'
                }`}
                title="Finished sub-sessions"
                onClick={toggleRail}
                className="flex min-h-6 min-w-5 items-center justify-center rounded px-1 text-[10px] tabular-nums text-muted-foreground transition-colors hover:bg-muted hover:text-foreground"
              >
                {finished.length}
              </button>
            )}
          </div>
        )}
      </aside>
    )
  }

  return (
    <aside
      aria-label={groupsLabel(groups)}
      className={cn(
        'w-60 shrink-0 flex-col gap-1.5 overflow-y-auto border-l border-border/30 px-2 py-2',
        className
      )}
    >
      {groups.map(({ label, cards: groupCards }, index) => (
        <section
          key={label}
          aria-label={label}
          className={cn('flex flex-col gap-1.5', index > 0 && 'mt-2')}
        >
          <div className="flex items-center justify-between px-1 text-xs text-muted-foreground">
            <span className="font-medium">{label}</span>
            {index === 0 && (
              <button
                type="button"
                aria-label="Collapse session panel"
                onClick={toggleRail}
                className="rounded p-0.5 transition-colors hover:bg-muted hover:text-foreground"
              >
                <ChevronRight className="size-3.5" />
              </button>
            )}
          </div>
          {groupCards === cards.subSessions ? (
            <SubSessionList
              sessionId={sessionId}
              cards={groupCards}
              sessions={sessions}
              worktreeId={worktreeId}
              onOpen={open}
            />
          ) : (
            <LinkedSessionList cards={groupCards} onOpen={open} />
          )}
        </section>
      ))}
    </aside>
  )
}

/**
 * The same sessions as one-line strips above the composer, for chat areas too
 * narrow for the docked panel. The parent opens directly; the sub-sessions
 * expand to the same cards.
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
  const isOpen = useSubSessionStore(state =>
    state.openStripSessionIds.has(sessionId)
  )
  const toggleOpen = useCallback(
    () => useSubSessionStore.getState().toggleStripOpen(sessionId),
    [sessionId]
  )
  const runningCount = cards.filter(({ card }) => isLive(card)).length

  return (
    <Collapsible open={isOpen} onOpenChange={toggleOpen}>
      <div
        className={cn('overflow-hidden sm:rounded-lg', COMPOSER_SURFACE_CLASS)}
      >
        <CollapsibleTrigger className="flex w-full min-w-0 cursor-pointer items-center gap-2 px-3 py-1.5 text-left text-xs text-muted-foreground select-none hover:bg-muted/50">
          <GitFork className="size-4 shrink-0" />
          <span className="shrink-0 font-medium">Sub-sessions</span>
          {!isOpen && runningCount > 0 && <WorkingWaveform />}
          <span className="truncate tabular-nums">
            {runningCount > 0 ? `${runningCount} running` : cards.length}
          </span>
          <ChevronRight
            className={cn(
              'ml-auto size-3.5 shrink-0 transition-transform',
              isOpen && 'rotate-90'
            )}
          />
        </CollapsibleTrigger>
        <CollapsibleContent>
          {/* will-change-scroll: WebKit leaves rows of a scroll list inside an
              animated Collapsible unpainted until the user scrolls it */}
          <div className="will-change-scroll flex max-h-[40vh] flex-col gap-1.5 overflow-y-auto px-2 pb-2">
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
