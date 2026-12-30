import { Loader2, Wand2, Eye } from '@/components/icons/reicon'
import { labelPillStyle } from '@/lib/label-colors'
import { getModifierSymbol } from '@/lib/platform'
import {
  Tooltip,
  TooltipTrigger,
  TooltipContent,
} from '@/components/ui/tooltip'
import type { LinearIssue } from '@/types/linear'
import { ItemSelectCheckbox } from './ItemSelectCheckbox'
import { ContextLinkBadge } from './ContextLinkBadge'
import type { ContextLinkMatch } from '@/hooks/useContextLinkUsage'
import { useIsBackgroundClick } from './background-click'
import {
  ROW_ACTION_BUTTON,
  RowActions,
  RowAge,
  compactRowClass,
  ROW_TYPE_ICON,
  revealOnRowHover,
} from './compact-list'

export interface LinearIssueItemProps {
  issue: LinearIssue
  /** Issue tracker name for labels (default: Linear) */
  providerLabel?: string
  index: number
  isSelected: boolean
  isCreating: boolean
  contextMatches?: ContextLinkMatch[]
  /** Matches in this worktree show only the session name */
  currentWorktreeId?: string
  isChecked?: boolean
  onCheckedChange?: (checked: boolean) => void
  onMouseEnter: () => void
  onClick: (background: boolean) => void
  onInvestigate?: (background: boolean) => void
  onPreview?: () => void
}

/** Check if issue was created in the last 7 days */
function isNewIssue(createdAt: string): boolean {
  const created = new Date(createdAt)
  const now = new Date()
  const diffDays = (now.getTime() - created.getTime()) / (1000 * 60 * 60 * 24)
  return diffDays <= 7
}

export function LinearIssueItem({
  issue,
  providerLabel = 'Linear',
  index,
  isSelected,
  isCreating,
  contextMatches,
  currentWorktreeId,
  isChecked = false,
  onCheckedChange,
  onMouseEnter,
  onClick,
  onInvestigate,
  onPreview,
}: LinearIssueItemProps) {
  const isBackgroundClick = useIsBackgroundClick()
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
          ariaLabel={`Select ${providerLabel} issue ${issue.identifier}`}
          onCheckedChange={onCheckedChange}
          className={revealOnRowHover(isChecked || isSelected)}
        />
      )}
      {isCreating ? (
        <Loader2 className="size-3.5 shrink-0 animate-spin text-muted-foreground" />
      ) : (
        <Tooltip>
          <TooltipTrigger asChild>
            <div
              className={`${ROW_TYPE_ICON} rounded-full border-2`}
              style={{ borderColor: issue.state.color }}
            />
          </TooltipTrigger>
          <TooltipContent>{issue.state.name}</TooltipContent>
        </Tooltip>
      )}
      <button
        type="button"
        onClick={e => onClick(isBackgroundClick(e))}
        disabled={isCreating}
        className="flex h-full min-w-0 flex-1 items-center gap-2 text-left focus:outline-none disabled:cursor-not-allowed"
      >
        <span className="shrink-0 font-mono text-xs text-muted-foreground">
          {issue.identifier}
        </span>
        <span className="min-w-0 truncate font-medium" title={issue.title}>
          {issue.title}
        </span>
        {isNewIssue(issue.createdAt) && (
          <span className="shrink-0 rounded-full border border-success/20 bg-success/10 px-1.5 text-2xs font-medium leading-4 text-success">
            New
          </span>
        )}
        <span className="hidden min-w-0 shrink items-center gap-1 overflow-hidden sm:flex">
          {issue.priority > 0 && (
            <span className="shrink-0 rounded-full bg-muted px-1.5 text-2xs leading-4 text-muted-foreground">
              {issue.priorityLabel}
            </span>
          )}
          {issue.labels.slice(0, 3).map(label => (
            <span
              key={label.name}
              className="shrink-0 rounded-full px-1.5 text-2xs font-medium leading-4"
              style={labelPillStyle(label.color)}
            >
              {label.name}
            </span>
          ))}
          {issue.labels.length > 3 && (
            <span className="shrink-0 text-2xs text-muted-foreground">
              +{issue.labels.length - 3}
            </span>
          )}
        </span>
        <span className="flex-1" />
        {issue.assignee && (
          <span className="hidden w-32 shrink-0 truncate text-right text-xs text-muted-foreground/70 lg:inline">
            {issue.assignee.displayName}
          </span>
        )}
      </button>
      <ContextLinkBadge
        matches={contextMatches}
        currentWorktreeId={currentWorktreeId}
      />
      {(onInvestigate || onPreview) && (
        <RowActions shown={isSelected}>
          {onPreview && (
            <Tooltip>
              <TooltipTrigger asChild>
                <button
                  type="button"
                  onClick={e => {
                    e.stopPropagation()
                    onPreview()
                  }}
                  aria-label="Preview"
                  className={ROW_ACTION_BUTTON}
                >
                  <Eye className="size-3.5" />
                </button>
              </TooltipTrigger>
              <TooltipContent>Preview ({getModifierSymbol()}+O)</TooltipContent>
            </Tooltip>
          )}
          {onInvestigate && (
            <Tooltip>
              <TooltipTrigger asChild>
                <button
                  type="button"
                  onClick={e => {
                    e.stopPropagation()
                    onInvestigate(isBackgroundClick(e))
                  }}
                  disabled={isCreating}
                  aria-label="Investigate"
                  className={ROW_ACTION_BUTTON}
                >
                  <Wand2 className="size-3.5 text-current" />
                </button>
              </TooltipTrigger>
              <TooltipContent>
                Investigate ({getModifierSymbol()}+M)
              </TooltipContent>
            </Tooltip>
          )}
        </RowActions>
      )}
      <RowAge date={issue.createdAt} />
    </div>
  )
}
