import { useContext } from 'react'
import { getModifierSymbol } from '@/lib/platform'
import { labelPillStyle } from '@/lib/label-colors'
import {
  GitBranch,
  GitBranchPlus,
  GitPullRequest,
  Loader2,
  CircleDot,
  Shield,
  ShieldAlert,
  Wand2,
  Eye,
  MoreHorizontal,
} from '@/components/icons/reicon'
import {
  Tooltip,
  TooltipTrigger,
  TooltipContent,
} from '@/components/ui/tooltip'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { useIsMobile } from '@/hooks/use-mobile'
import { Kbd } from '@/components/ui/kbd'
import { cn } from '@/lib/utils'
import { ItemSelectCheckbox } from './ItemSelectCheckbox'
import { ContextLinkBadge } from './ContextLinkBadge'
import type { ContextLinkMatch } from '@/hooks/useContextLinkUsage'
import { isNewIssue } from '@/services/github'
import type {
  GitHubIssue,
  GitHubLabel,
  GitHubPullRequest,
  DependabotAlert,
  RepositoryAdvisory,
} from '@/types/github'
import {
  BackgroundByDefaultContext,
  useIsBackgroundClick,
} from './background-click'
import type { TabId, Tab } from './new-worktree-tabs'
import {
  AuthorAvatar,
  ROW_ACTION_BUTTON,
  RowActions,
  RowAge,
  RowNumber,
  compactRowClass,
  ROW_TYPE_ICON,
  githubAvatarUrl,
  revealOnRowHover,
} from './compact-list'

export function SessionTabBar({
  activeTab,
  onTabChange,
  tabs,
  counts,
}: {
  activeTab: TabId
  onTabChange: (tab: TabId) => void
  tabs: Tab[]
  counts?: Partial<Record<TabId, number>>
}) {
  return (
    <div className="flex min-w-0 flex-1 items-center gap-0.5 overflow-x-auto scrollbar-hide">
      {tabs.map(tab => {
        const count = counts?.[tab.id]
        return (
          <button
            type="button"
            key={tab.id}
            onClick={() => onTabChange(tab.id)}
            data-session-tab
            aria-pressed={activeTab === tab.id}
            className={cn(
              'flex h-6 shrink-0 items-center gap-1.5 rounded-md px-2 text-xs transition-colors focus:outline-none focus-visible:ring-2 focus-visible:ring-ring',
              activeTab === tab.id
                ? 'bg-muted text-foreground'
                : 'text-muted-foreground hover:bg-accent hover:text-foreground'
            )}
          >
            <tab.icon className="size-3.5" />
            {tab.label}
            {count !== undefined && (
              <span className="tabular-nums text-muted-foreground">
                {count}
              </span>
            )}
            {tab.key && (
              <Kbd modHint solid>
                {getModifierSymbol()}+{tab.key}
              </Kbd>
            )}
          </button>
        )
      })}
    </div>
  )
}

function LabelPills({
  labels,
  onLabelClick,
}: {
  labels: GitHubLabel[]
  onLabelClick?: (label: string) => void
}) {
  if (labels.length === 0) return null
  return (
    <span className="hidden min-w-0 shrink items-center gap-1 overflow-hidden sm:flex">
      {labels.map(label => (
        <button
          type="button"
          key={label.name}
          tabIndex={-1}
          onClick={e => {
            e.stopPropagation()
            onLabelClick?.(label.name)
          }}
          className="shrink-0 rounded-full px-1.5 text-2xs font-medium leading-4"
          style={labelPillStyle(label.color)}
        >
          {label.name}
        </button>
      ))}
    </span>
  )
}

/** Title button shared by issue and PR rows (the row itself handles the click). */
function RowTitle({ title, disabled }: { title: string; disabled: boolean }) {
  return (
    <button
      type="button"
      disabled={disabled}
      title={title}
      className="min-w-0 truncate text-left font-medium hover:text-primary focus:outline-none disabled:cursor-not-allowed"
    >
      {title}
    </button>
  )
}

function RowSource({ repo }: { repo?: string }) {
  if (!repo) return null
  return (
    <span className="hidden shrink-0 text-xs text-muted-foreground sm:inline">
      {repo}
    </span>
  )
}

/** Author avatar; only GitHub logins resolve to a GitHub avatar image. */
function RowAuthor({
  login,
  githubAvatars,
}: {
  login?: string
  githubAvatars: boolean
}) {
  if (!login) return null
  return (
    <AuthorAvatar
      login={login}
      src={githubAvatars ? githubAvatarUrl(login) : undefined}
    />
  )
}

export interface IssueItemProps {
  issue: GitHubIssue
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
  onPreview: () => void
  onLabelClick?: (label: string) => void
  showSource?: boolean
  /** Author logins are GitHub logins (GitLab logins have no GitHub avatar) */
  githubAvatars?: boolean
}

export function IssueItem({
  issue,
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
  onLabelClick,
  showSource = false,
  githubAvatars = true,
}: IssueItemProps) {
  const isBackgroundClick = useIsBackgroundClick()
  return (
    // react-doctor-disable-next-line react-doctor/no-static-element-interactions -- pointer mirror of the parent modal's arrow/Enter list navigation (useNewWorktreeKeyboard/useLoadContextKeyboard)
    <div
      data-item-index={index}
      onMouseEnter={onMouseEnter}
      onClick={e => !isCreating && onClick(isBackgroundClick(e))}
      className={compactRowClass(isSelected, isChecked, isCreating)}
    >
      {onCheckedChange && (
        <ItemSelectCheckbox
          checked={isChecked}
          disabled={isCreating}
          ariaLabel={`Select issue #${issue.number}${
            showSource && issue.repo ? ` from ${issue.repo}` : ''
          }`}
          onCheckedChange={onCheckedChange}
          className={revealOnRowHover(isChecked || isSelected)}
        />
      )}
      {isCreating ? (
        <Loader2 className="size-3.5 shrink-0 animate-spin text-muted-foreground" />
      ) : (
        <CircleDot
          className={cn(
            ROW_TYPE_ICON,
            issue.state === 'OPEN' ? 'text-success' : 'text-merged'
          )}
        />
      )}
      <RowNumber>#{issue.number}</RowNumber>
      <RowAuthor login={issue.author?.login} githubAvatars={githubAvatars} />
      {showSource && <RowSource repo={issue.repo} />}
      <RowTitle title={issue.title} disabled={isCreating} />
      {isNewIssue(issue.createdAt) && (
        <span className="shrink-0 rounded-full border border-success/20 bg-success/10 px-1.5 text-2xs font-medium leading-4 text-success">
          New
        </span>
      )}
      <LabelPills labels={issue.labels ?? []} onLabelClick={onLabelClick} />
      <span className="flex-1" />
      <ContextLinkBadge
        matches={contextMatches}
        currentWorktreeId={currentWorktreeId}
      />
      <RowActions shown={isSelected}>
        <ItemActions
          label="Issue"
          previewLabel="Preview issue"
          investigateLabel="Investigate issue"
          isCreating={isCreating}
          onPreview={onPreview}
          onInvestigate={onInvestigate}
        />
      </RowActions>
      <RowAge date={issue.createdAt} />
    </div>
  )
}

export interface PRItemProps {
  pr: GitHubPullRequest
  index: number
  isSelected: boolean
  isCreating: boolean
  contextMatches?: ContextLinkMatch[]
  /** Matches in this worktree show only the session name */
  currentWorktreeId?: string
  isStacking?: boolean
  isChecked?: boolean
  onCheckedChange?: (checked: boolean) => void
  onMouseEnter: () => void
  onClick: (background: boolean) => void
  onInvestigate?: (background: boolean) => void
  onStack?: (background: boolean) => void
  onPreview: () => void
  onLabelClick?: (label: string) => void
  showSource?: boolean
  /** Author logins are GitHub logins (GitLab logins have no GitHub avatar) */
  githubAvatars?: boolean
}

export function PRItem({
  pr,
  index,
  isSelected,
  isCreating,
  contextMatches,
  currentWorktreeId,
  isStacking = false,
  isChecked = false,
  onCheckedChange,
  onMouseEnter,
  onClick,
  onInvestigate,
  onStack,
  onPreview,
  onLabelClick,
  showSource = false,
  githubAvatars = true,
}: PRItemProps) {
  const isBackgroundClick = useIsBackgroundClick()
  const busy = isCreating || isStacking
  return (
    // react-doctor-disable-next-line react-doctor/no-static-element-interactions -- pointer mirror of the parent modal's arrow/Enter list navigation (useNewWorktreeKeyboard/useLoadContextKeyboard)
    <div
      data-item-index={index}
      onMouseEnter={onMouseEnter}
      onClick={e => !busy && onClick(isBackgroundClick(e))}
      className={compactRowClass(isSelected, isChecked, busy)}
    >
      {onCheckedChange && (
        <ItemSelectCheckbox
          checked={isChecked}
          disabled={busy}
          ariaLabel={`Select PR #${pr.number}${
            showSource && pr.repo ? ` from ${pr.repo}` : ''
          }`}
          onCheckedChange={onCheckedChange}
          className={revealOnRowHover(isChecked || isSelected)}
        />
      )}
      {busy ? (
        <Loader2 className="size-3.5 shrink-0 animate-spin text-muted-foreground" />
      ) : (
        <GitPullRequest
          className={cn(
            ROW_TYPE_ICON,
            pr.isDraft
              ? 'text-muted-foreground'
              : pr.state === 'OPEN'
                ? 'text-success'
                : pr.state === 'MERGED'
                  ? 'text-merged'
                  : 'text-destructive'
          )}
        />
      )}
      <RowNumber>#{pr.number}</RowNumber>
      <RowAuthor login={pr.author?.login} githubAvatars={githubAvatars} />
      {showSource && <RowSource repo={pr.repo} />}
      <RowTitle title={pr.title} disabled={busy} />
      {pr.isDraft && (
        <span className="hidden shrink-0 rounded-full border border-border px-1.5 text-2xs font-medium leading-4 text-muted-foreground sm:inline">
          Draft
        </span>
      )}
      <LabelPills labels={pr.labels ?? []} onLabelClick={onLabelClick} />
      <span className="flex-1" />
      <ContextLinkBadge
        matches={contextMatches}
        currentWorktreeId={currentWorktreeId}
      />
      <RowActions shown={isSelected}>
        <ItemActions
          label="PR"
          previewLabel="Preview PR"
          investigateLabel="Investigate PR"
          isCreating={busy}
          onPreview={onPreview}
          onInvestigate={onInvestigate}
          stackLabel={`New worktree based on ${pr.headRefName}`}
          isStacking={isStacking}
          onStack={onStack}
        />
      </RowActions>
      <span className="hidden w-44 shrink-0 truncate text-right text-xs text-muted-foreground/70 lg:inline">
        {pr.headRefName}
      </span>
      <RowAge date={pr.createdAt} />
    </div>
  )
}

export interface BranchItemProps {
  branch: string
  remote?: string
  index: number
  isSelected: boolean
  isCreating: boolean
  onMouseEnter: () => void
  onClick: (background: boolean) => void
}

export function BranchItem({
  branch,
  remote,
  index,
  isSelected,
  isCreating,
  onMouseEnter,
  onClick,
}: BranchItemProps) {
  const isBackgroundClick = useIsBackgroundClick()
  return (
    <div
      data-item-index={index}
      onMouseEnter={onMouseEnter}
      className={compactRowClass(isSelected, false, isCreating)}
    >
      {isCreating ? (
        <Loader2 className="size-3.5 shrink-0 animate-spin text-muted-foreground" />
      ) : (
        <GitBranch className={cn(ROW_TYPE_ICON, 'text-muted-foreground')} />
      )}
      <button
        type="button"
        onClick={e => onClick(isBackgroundClick(e))}
        disabled={isCreating}
        className="h-full min-w-0 flex-1 truncate text-left focus:outline-none disabled:cursor-not-allowed"
      >
        {branch}
      </button>
      {remote && (
        <span className="shrink-0 rounded-full border border-border px-1.5 text-2xs font-medium leading-4 text-muted-foreground">
          {remote}
        </span>
      )}
    </div>
  )
}

// =============================================================================
// Security Alert Item
// =============================================================================

const SEVERITY_COLORS: Record<string, string> = {
  critical: 'bg-destructive/10 text-destructive border-destructive/20',
  high: 'bg-warning/10 text-warning border-warning/20',
  medium: 'bg-warning/10 text-warning border-warning/20',
  low: 'bg-info/10 text-info border-info/20',
}

export function SeverityBadge({ severity }: { severity: string }) {
  return (
    <span
      className={cn(
        'shrink-0 rounded-full border px-1.5 text-2xs font-medium leading-4',
        SEVERITY_COLORS[severity.toLowerCase()] ??
          'bg-muted text-muted-foreground border-border'
      )}
    >
      {severity}
    </span>
  )
}

function ItemActions({
  label,
  previewLabel,
  investigateLabel,
  isCreating,
  onPreview,
  onInvestigate,
  stackLabel,
  isStacking = false,
  onStack,
}: {
  label: string
  previewLabel: string
  investigateLabel: string
  isCreating: boolean
  onPreview: () => void
  onInvestigate?: (background: boolean) => void
  stackLabel?: string
  isStacking?: boolean
  onStack?: (background: boolean) => void
}) {
  const isMobile = useIsMobile()
  const isBackgroundClick = useIsBackgroundClick()
  const backgroundByDefault = useContext(BackgroundByDefaultContext)

  const previewButton = (
    <Tooltip>
      <TooltipTrigger asChild>
        <button
          type="button"
          aria-label={previewLabel}
          onClick={e => {
            e.stopPropagation()
            onPreview()
          }}
          className={ROW_ACTION_BUTTON}
        >
          <Eye className="size-3.5" />
        </button>
      </TooltipTrigger>
      <TooltipContent>
        {previewLabel} ({getModifierSymbol()}O)
      </TooltipContent>
    </Tooltip>
  )

  const stackButton = onStack && (
    <Tooltip>
      <TooltipTrigger asChild>
        <button
          type="button"
          onClick={e => {
            e.stopPropagation()
            onStack(isBackgroundClick(e))
          }}
          disabled={isCreating}
          aria-label={stackLabel}
          className={ROW_ACTION_BUTTON}
        >
          {isStacking ? (
            <Loader2 className="size-3.5 animate-spin" />
          ) : (
            <GitBranchPlus className="size-3.5" />
          )}
        </button>
      </TooltipTrigger>
      <TooltipContent>{stackLabel}</TooltipContent>
    </Tooltip>
  )

  if (!onInvestigate) {
    return (
      <>
        {previewButton}
        {stackButton}
      </>
    )
  }

  if (isMobile) {
    return (
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <button
            type="button"
            aria-label={`${label} actions`}
            disabled={isCreating}
            className="inline-flex h-8 w-8 items-center justify-center rounded px-1 text-foreground/80 transition-colors hover:bg-muted hover:text-foreground disabled:opacity-30 disabled:cursor-not-allowed"
          >
            <MoreHorizontal className="h-4 w-4" />
          </button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end" className="w-56">
          <DropdownMenuItem onClick={onPreview}>
            <Eye className="h-4 w-4" />
            Preview
          </DropdownMenuItem>
          <DropdownMenuItem onClick={() => onInvestigate(false)}>
            <Wand2 className="h-4 w-4 text-current" />
            Investigate
          </DropdownMenuItem>
          <DropdownMenuItem onClick={() => onInvestigate(true)}>
            <Wand2 className="h-4 w-4 text-current" />
            Investigate in Background
          </DropdownMenuItem>
          {onStack && (
            <DropdownMenuItem onClick={() => onStack(backgroundByDefault)}>
              <GitBranchPlus className="h-4 w-4" />
              <span className="min-w-0 break-words">{stackLabel}</span>
            </DropdownMenuItem>
          )}
        </DropdownMenuContent>
      </DropdownMenu>
    )
  }

  return (
    <>
      {previewButton}
      <Tooltip>
        <TooltipTrigger asChild>
          <button
            type="button"
            aria-label={investigateLabel}
            onClick={e => {
              e.stopPropagation()
              onInvestigate(isBackgroundClick(e))
            }}
            disabled={isCreating}
            className={ROW_ACTION_BUTTON}
          >
            <Wand2 className="size-3.5 text-current" />
          </button>
        </TooltipTrigger>
        <TooltipContent>
          Create worktree and {investigateLabel.toLowerCase()} (
          {getModifierSymbol()}M)
        </TooltipContent>
      </Tooltip>
      {stackButton}
    </>
  )
}

export interface SecurityAlertItemProps {
  alert: DependabotAlert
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
  onPreview: () => void
}

export function SecurityAlertItem({
  alert,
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
}: SecurityAlertItemProps) {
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
          ariaLabel={`Select security alert #${alert.number}`}
          onCheckedChange={onCheckedChange}
          className={revealOnRowHover(isChecked || isSelected)}
        />
      )}
      {isCreating ? (
        <Loader2 className="size-3.5 shrink-0 animate-spin text-muted-foreground" />
      ) : (
        <Shield
          className={cn(
            ROW_TYPE_ICON,
            alert.state === 'open' ? 'text-warning' : 'text-muted-foreground'
          )}
        />
      )}
      <button
        type="button"
        onClick={e => onClick(isBackgroundClick(e))}
        disabled={isCreating}
        className="flex h-full min-w-0 flex-1 items-center gap-2 text-left focus:outline-none disabled:cursor-not-allowed"
      >
        <RowNumber>#{alert.number}</RowNumber>
        <SeverityBadge severity={alert.severity} />
        <span className="shrink-0 font-medium">{alert.packageName}</span>
        <span className="min-w-0 truncate text-xs text-muted-foreground">
          {alert.summary}
        </span>
        <span className="flex-1" />
        <span className="hidden shrink-0 text-xs text-muted-foreground/70 lg:inline">
          {alert.cveId ?? alert.ghsaId}
        </span>
      </button>
      <ContextLinkBadge
        matches={contextMatches}
        currentWorktreeId={currentWorktreeId}
      />
      <RowActions shown={isSelected}>
        <ItemActions
          label="Alert"
          previewLabel="Preview alert"
          investigateLabel="Investigate alert"
          isCreating={isCreating}
          onPreview={onPreview}
          onInvestigate={onInvestigate}
        />
      </RowActions>
      <RowAge date={alert.createdAt} />
    </div>
  )
}

// =============================================================================
// Advisory Item
// =============================================================================

export interface AdvisoryItemProps {
  advisory: RepositoryAdvisory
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
  onPreview: () => void
}

export function AdvisoryItem({
  advisory,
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
}: AdvisoryItemProps) {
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
          ariaLabel={`Select advisory ${advisory.ghsaId}`}
          onCheckedChange={onCheckedChange}
          className={revealOnRowHover(isChecked || isSelected)}
        />
      )}
      {isCreating ? (
        <Loader2 className="size-3.5 shrink-0 animate-spin text-muted-foreground" />
      ) : (
        <ShieldAlert
          className={cn(
            ROW_TYPE_ICON,
            advisory.state === 'published'
              ? 'text-warning'
              : 'text-muted-foreground'
          )}
        />
      )}
      <button
        type="button"
        onClick={e => onClick(isBackgroundClick(e))}
        disabled={isCreating}
        className="flex h-full min-w-0 flex-1 items-center gap-2 text-left focus:outline-none disabled:cursor-not-allowed"
      >
        <SeverityBadge severity={advisory.severity} />
        <span className="min-w-0 truncate font-medium">{advisory.summary}</span>
        {advisory.vulnerabilities.length > 0 && (
          <span className="hidden shrink-0 rounded-full border border-border bg-muted px-1.5 text-2xs font-medium leading-4 text-muted-foreground sm:inline">
            {advisory.vulnerabilities.length} vuln
            {advisory.vulnerabilities.length !== 1 && 's'}
          </span>
        )}
        <span className="flex-1" />
        <span className="hidden shrink-0 text-xs text-muted-foreground/70 lg:inline">
          {advisory.cveId ?? advisory.ghsaId}
        </span>
      </button>
      <ContextLinkBadge
        matches={contextMatches}
        currentWorktreeId={currentWorktreeId}
      />
      <RowActions shown={isSelected}>
        <ItemActions
          label="Advisory"
          previewLabel="Preview advisory"
          investigateLabel="Investigate advisory"
          isCreating={isCreating}
          onPreview={onPreview}
          onInvestigate={onInvestigate}
        />
      </RowActions>
      <RowAge date={advisory.createdAt} />
    </div>
  )
}
