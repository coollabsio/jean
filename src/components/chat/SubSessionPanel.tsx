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
  directSubSessions,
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
function useLinkedSessionGroups({
  parent,
  subSessions,
}: LinkedSessions): LinkedSessionGroup[] {
  const storeState = useCanvasStoreState()
  const cache = useMemo(() => createSessionCardDataCache(), [])
  return useMemo(() => {
    const toCard = ({ session, worktree }: LinkedSession) => ({
      card: cache(session, storeState),
      worktree,
    })
    return [
      { label: 'Parent session', cards: parent ? [toCard(parent)] : [] },
      { label: 'Sub-sessions', cards: subSessions.map(toCard) },
    ].filter(({ cards }) => cards.length > 0)
  }, [cache, storeState, parent, subSessions])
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

/** Ticks on its own so the per-second update stays inside this leaf. */
function LiveElapsed({ startedAt }: { startedAt: number | undefined }) {
  const [now, setNow] = useState(() => Date.now())
  const tick = useCallback(() => setNow(Date.now()), [])
  useVisibilityAwareTicker(startedAt !== undefined, tick)
  if (startedAt === undefined) return null
  return <>{formatAgentElapsed(now - startedAt * 1000)}</>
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
  const live = isLive(card)
  const outcome = session.delegated_by?.outcome ?? null
  // A running session's outcome is from its previous run
  const preview = live ? '' : (outcome?.body ?? '')
  return (
    // block: WebKitGTK sizes an inline-block button's parent by the
    // unclamped preview text, which leaves a large gap below the card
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
        <span className="ml-auto shrink-0 tabular-nums text-muted-foreground">
          {live ? (
            <LiveElapsed startedAt={session.last_run_started_at} />
          ) : (
            formatRelative(outcome?.ended_at ?? session.updated_at)
          )}
        </span>
      </span>
      {worktree && (
        <span className="mt-1 flex min-w-0 items-center gap-1 text-muted-foreground">
          <FolderGit2 className="size-3 shrink-0" aria-hidden />
          <span className="truncate">{worktree.name}</span>
        </span>
      )}
      {preview && (
        <span className="mt-1 line-clamp-2 break-words text-muted-foreground">
          {preview}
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
  linked,
  worktreeId,
  className,
}: LinkedSessionsProps & { linked: LinkedSessions }) {
  const groups = useLinkedSessionGroups(linked)
  const rail = useSubSessionStore(state =>
    state.railPanelSessionIds.has(sessionId)
  )
  const toggleRail = useCallback(
    () => useSubSessionStore.getState().togglePanelRail(sessionId),
    [sessionId]
  )
  const open = useOpenLinkedSession(worktreeId)

  if (rail) {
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
        {groups.map(({ label, cards }, index) => (
          <div
            key={label}
            role="group"
            aria-label={label}
            className={cn(
              'flex flex-col items-center gap-2',
              index > 0 && 'border-t border-border/40 pt-2'
            )}
          >
            {cards.map(({ card, worktree }) => {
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
            })}
          </div>
        ))}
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
      {groups.map(({ label, cards }, index) => (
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
          <LinkedSessionList cards={cards} onOpen={open} />
        </section>
      ))}
    </aside>
  )
}

/**
 * The same sessions as a one-line strip above the composer, for chat areas
 * too narrow for the docked panel. Expands to the same cards.
 */
export function SubSessionStrip(props: LinkedSessionsProps) {
  const linked = useLinkedSessions(props)
  if (!linked) return null
  return <SubSessionStripBody {...props} linked={linked} />
}

function SubSessionStripBody({
  sessionId,
  linked,
  worktreeId,
  className,
}: LinkedSessionsProps & { linked: LinkedSessions }) {
  const groups = useLinkedSessionGroups(linked)
  const isOpen = useSubSessionStore(state =>
    state.openStripSessionIds.has(sessionId)
  )
  const toggleOpen = useCallback(
    () => useSubSessionStore.getState().toggleStripOpen(sessionId),
    [sessionId]
  )
  const open = useOpenLinkedSession(worktreeId)
  const cards = groups.flatMap(group => group.cards)
  const runningCount = cards.filter(({ card }) => isLive(card)).length
  const summary =
    linked.subSessions.length === 0
      ? linked.parent?.session.name
      : runningCount > 0
        ? `${runningCount} running`
        : cards.length

  return (
    <Collapsible
      open={isOpen}
      onOpenChange={toggleOpen}
      className={className}
      data-testid="sub-session-strip"
    >
      <div
        className={cn('overflow-hidden sm:rounded-lg', COMPOSER_SURFACE_CLASS)}
      >
        <CollapsibleTrigger className="flex w-full min-w-0 cursor-pointer items-center gap-2 px-3 py-1.5 text-left text-xs text-muted-foreground select-none hover:bg-muted/50">
          <GitFork className="size-4 shrink-0" />
          <span className="shrink-0 font-medium">{groupsLabel(groups)}</span>
          {!isOpen && runningCount > 0 && <WorkingWaveform />}
          <span className="truncate tabular-nums">{summary}</span>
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
            {groups.map(({ label, cards: groupCards }) => (
              <section
                key={label}
                aria-label={label}
                className="flex flex-col gap-1.5"
              >
                {groups.length > 1 && (
                  <span className="px-1 text-xs font-medium text-muted-foreground">
                    {label}
                  </span>
                )}
                <LinkedSessionList cards={groupCards} onOpen={open} />
              </section>
            ))}
          </div>
        </CollapsibleContent>
      </div>
    </Collapsible>
  )
}
