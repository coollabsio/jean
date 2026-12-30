import { AlertTriangle, Loader2, Wand2 } from '@/components/icons/reicon'
import { getModifierSymbol } from '@/lib/platform'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import type { ContextLinkMatch } from '@/hooks/useContextLinkUsage'
import type { SentryIssue } from '@/types/sentry'
import { ContextLinkBadge } from './ContextLinkBadge'
import { ItemSelectCheckbox } from './ItemSelectCheckbox'
import { useIsBackgroundClick } from './background-click'
import {
  ROW_ACTION_BUTTON,
  RowActions,
  RowAge,
  compactRowClass,
  ROW_TYPE_ICON,
  revealOnRowHover,
} from './compact-list'

interface SentryIssueItemProps {
  issue: SentryIssue
  index: number
  isSelected: boolean
  isCreating: boolean
  /** Shared issue-id column, in characters, so every row lines up. */
  idColumnChars?: number
  contextMatches?: ContextLinkMatch[]
  isChecked?: boolean
  onCheckedChange?: (checked: boolean) => void
  onMouseEnter: () => void
  onClick: (background: boolean) => void
  onInvestigate: (background: boolean) => void
}

const COMPACT_COUNT_FORMAT = new Intl.NumberFormat('en', {
  notation: 'compact',
  maximumFractionDigits: 1,
})

function formatCompactCount(value: string | number): string {
  const count = Number(value)
  if (!Number.isFinite(count)) return String(value)
  return COMPACT_COUNT_FORMAT.format(count)
}

export function SentryIssueItem({
  issue,
  index,
  isSelected,
  isCreating,
  idColumnChars,
  contextMatches,
  isChecked = false,
  onCheckedChange,
  onMouseEnter,
  onClick,
  onInvestigate,
}: SentryIssueItemProps) {
  const isBackgroundClick = useIsBackgroundClick()
  const idColumn = Math.max(idColumnChars ?? issue.shortId.length, 1)
  const users = `${formatCompactCount(issue.userCount)} ${issue.userCount === 1 ? 'user' : 'users'}`
  return (
    <div
      data-item-index={index}
      onMouseEnter={onMouseEnter}
      className={compactRowClass(isSelected, isChecked, isCreating)}
    >
      {onCheckedChange && (
        <ItemSelectCheckbox
          checked={isChecked}
          disabled={isCreating}
          ariaLabel={`Select Sentry issue ${issue.shortId}`}
          onCheckedChange={onCheckedChange}
          className={revealOnRowHover(isChecked || isSelected)}
        />
      )}
      {isCreating ? (
        <Loader2 className="size-3.5 shrink-0 animate-spin text-muted-foreground" />
      ) : (
        <AlertTriangle className={`${ROW_TYPE_ICON} text-warning`} />
      )}
      <button
        type="button"
        onClick={event => onClick(isBackgroundClick(event))}
        disabled={isCreating}
        className="flex h-full min-w-0 flex-1 items-center gap-2 text-left focus:outline-none disabled:cursor-not-allowed"
      >
        <span
          className="hidden shrink-0 truncate font-mono text-xs text-muted-foreground sm:inline"
          style={{ width: `${idColumn}ch` }}
          title={issue.shortId}
        >
          {issue.shortId}
        </span>
        <span className="min-w-0 truncate font-medium" title={issue.title}>
          {issue.title}
        </span>
        <span className="hidden shrink-0 text-2xs capitalize text-muted-foreground md:inline">
          {issue.level}
        </span>
        <span className="flex-1" />
        {issue.culprit && (
          <span
            className="hidden w-44 shrink-0 truncate text-right text-xs text-muted-foreground/70 lg:inline"
            title={issue.culprit}
          >
            {issue.culprit}
          </span>
        )}
        <span
          className="shrink-0 text-right text-xs tabular-nums text-muted-foreground"
          title={`${issue.count} events, ${issue.userCount} ${issue.userCount === 1 ? 'user' : 'users'}`}
        >
          {formatCompactCount(issue.count)} events
          <span className="hidden sm:inline"> · {users}</span>
        </span>
      </button>
      <ContextLinkBadge matches={contextMatches} />
      <RowActions shown={isSelected}>
        <Tooltip>
          <TooltipTrigger asChild>
            <button
              type="button"
              onClick={event => {
                event.stopPropagation()
                onInvestigate(isBackgroundClick(event))
              }}
              disabled={isCreating}
              aria-label="Investigate"
              className={ROW_ACTION_BUTTON}
            >
              <Wand2 className="size-3.5" />
            </button>
          </TooltipTrigger>
          <TooltipContent>Investigate ({getModifierSymbol()}+M)</TooltipContent>
        </Tooltip>
      </RowActions>
      <RowAge date={issue.lastSeen} />
    </div>
  )
}
