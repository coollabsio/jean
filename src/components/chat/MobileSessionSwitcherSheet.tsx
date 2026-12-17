import {
  BottomSheet,
  BOTTOM_SHEET_ROW_CLASS,
} from '@/components/ui/bottom-sheet'
import { StatusIndicator } from '@/components/ui/status-indicator'
import { SwipeActionRow } from '@/components/ui/swipe-action-row'
import { isUnreadSession } from '@/components/unread/unread-utils'
import { formatRelative } from '@/lib/relative-time'
import { cn } from '@/lib/utils'
import {
  isActionableWaitingStatus,
  statusConfig,
  type SessionCardData,
} from './session-card-utils'

export type SwitcherGroup = 'attention' | 'running' | 'done'

const GROUP_LABELS: Record<SwitcherGroup, string> = {
  attention: 'Needs attention',
  running: 'Running',
  done: 'Other',
}

const GROUP_ORDER: readonly SwitcherGroup[] = ['attention', 'running', 'done']

export function switcherGroupOf(card: SessionCardData): SwitcherGroup {
  if (isActionableWaitingStatus(card.status)) return 'attention'
  if (statusConfig[card.status].indicatorStatus === 'running') return 'running'
  if (isUnreadSession(card.session)) return 'attention'
  return 'done'
}

/** Cards split into switcher groups. Each group keeps the tab order. */
export function groupSwitcherCards(
  cards: SessionCardData[]
): { group: SwitcherGroup; cards: SessionCardData[] }[] {
  return GROUP_ORDER.map(group => ({
    group,
    cards: cards.filter(card => switcherGroupOf(card) === group),
  })).filter(entry => entry.cards.length > 0)
}

export function MobileSessionSwitcherSheet({
  open,
  onOpenChange,
  title,
  cards,
  currentSessionId,
  onSelect,
  onCloseSession,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  title: string
  cards: SessionCardData[]
  currentSessionId: string | null
  onSelect: (sessionId: string) => void
  onCloseSession: (card: SessionCardData) => void
}) {
  const groups = groupSwitcherCards(cards)
  return (
    <BottomSheet
      open={open}
      onOpenChange={onOpenChange}
      title={<span className="block truncate">Sessions · {title}</span>}
      description="Switch to another session in this worktree"
    >
      {groups.map(({ group, cards: groupCards }) => (
        <div key={group} className="py-1">
          <div className="px-3 pt-2 pb-1 text-2xs font-medium uppercase tracking-wide text-muted-foreground">
            {GROUP_LABELS[group]}
          </div>
          {groupCards.map(card => {
            const { session } = card
            const config = statusConfig[card.status]
            const isCurrent = session.id === currentSessionId
            const unread = !isCurrent && isUnreadSession(session)
            return (
              <SwipeActionRow
                key={session.id}
                actionLabel="Close"
                onAction={() => onCloseSession(card)}
              >
                <button
                  type="button"
                  className={cn(
                    BOTTOM_SHEET_ROW_CLASS,
                    isCurrent && 'bg-muted'
                  )}
                  aria-current={isCurrent ? 'true' : undefined}
                  onClick={() => {
                    onSelect(session.id)
                    onOpenChange(false)
                  }}
                  data-testid="mobile-session-switcher-row"
                >
                  <StatusIndicator
                    status={config.indicatorStatus}
                    shape={config.indicatorShape}
                    label={config.label}
                    className="h-2 w-2 shrink-0"
                  />
                  <span className="flex min-w-0 flex-1 flex-col py-2">
                    <span
                      className={cn(
                        'truncate text-sm',
                        unread ? 'font-semibold' : 'font-medium'
                      )}
                    >
                      {session.name}
                    </span>
                    <span className="truncate text-xs text-muted-foreground">
                      {config.label}
                      {unread && ' · New'}
                    </span>
                  </span>
                  <span className="shrink-0 text-xs text-muted-foreground tabular-nums">
                    {formatRelative(
                      session.last_message_at ?? session.updated_at
                    )}
                  </span>
                </button>
              </SwipeActionRow>
            )
          })}
        </div>
      ))}
    </BottomSheet>
  )
}
