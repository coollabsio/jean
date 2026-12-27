import { useEffect, useMemo, useState, type ReactNode } from 'react'
import { toast } from 'sonner'
import {
  AlertTriangle,
  Bot,
  ChevronRight,
  CircleDot,
  EyeOff,
  Loader2,
  PauseCircle,
  Play,
  RefreshCw,
  Undo2,
} from '@/components/icons/reicon'
import { Button } from '@/components/ui/button'
import {
  Empty,
  EmptyContent,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from '@/components/ui/empty'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { GitHubItemPanel } from '@/components/github/GitHubItemPanel'
import {
  ListGroupHeader,
  ROW_ACTION_BUTTON,
  ROW_TYPE_ICON,
  RowActions,
  RowNumber,
  compactRowClass,
} from '@/components/worktree/compact-list'
import {
  useAutoFixPreview,
  useAutoFixStatus,
  useClearAutoFixFailures,
  useRequestAutoFixScan,
  useSetAutoFixIssueSkipped,
  useStartAutoFixIssue,
  useUpdateProjectSettings,
} from '@/services/projects'
import { useGitHubLabels } from '@/services/github'
import { useProjectsStore } from '@/store/projects-store'
import { labelPillStyle } from '@/lib/label-colors'
import { cn } from '@/lib/utils'
import type {
  AutoFixIssuePreview,
  AutoFixStatus,
  Project,
  Worktree,
} from '@/types/projects'
import type { SessionCardData } from '@/components/chat/session-card-utils'
import {
  formatRobotTime,
  getRobotStatus,
  getRobotWorktreeState,
  groupRobotIssues,
} from './mr-robot-state'

/** Rows of a group before "Show all"; a repository can have 1,000 issues. */
const GROUP_ROW_LIMIT = 20

export interface RobotWorktree {
  worktree: Worktree
  cards: SessionCardData[]
}

function useNowSeconds() {
  const [now, setNow] = useState(() => Date.now() / 1000)
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now() / 1000), 10_000)
    return () => clearInterval(timer)
  }, [])
  return now
}

const isLater = (time: number | null | undefined, now: number) =>
  time != null && time > now

function IconAction({
  label,
  disabled,
  onClick,
  className,
  children,
}: {
  label: string
  disabled?: boolean
  onClick: () => void
  className?: string
  children: ReactNode
}) {
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <button
          type="button"
          aria-label={label}
          disabled={disabled}
          onClick={event => {
            event.stopPropagation()
            onClick()
          }}
          className={cn(ROW_ACTION_BUTTON, className)}
        >
          {children}
        </button>
      </TooltipTrigger>
      <TooltipContent>{label}</TooltipContent>
    </Tooltip>
  )
}

function Notice({
  children,
  action,
}: {
  children: ReactNode
  action?: ReactNode
}) {
  return (
    <div className="flex min-h-8 items-center gap-2 rounded-md bg-warning/10 px-2 py-1 text-xs">
      <AlertTriangle className="size-3.5 shrink-0 text-warning" />
      <span className="min-w-0 flex-1 break-words">{children}</span>
      {action}
    </div>
  )
}

/** The status line above the Mr. Robot worktrees. */
export function MrRobotStatusBar({
  project,
  rows,
}: {
  project: Project
  rows: RobotWorktree[]
}) {
  const settings = project.auto_fix_settings
  const enabled = settings?.enabled ?? false
  const query = useAutoFixStatus(project.id, !project.offline)
  const scan = useRequestAutoFixScan()
  const clear = useClearAutoFixFailures()
  const update = useUpdateProjectSettings()
  const now = useNowSeconds()
  const status = query.data

  if (!settings) {
    return (
      <Empty>
        <EmptyHeader>
          <EmptyMedia variant="icon">
            <Bot />
          </EmptyMedia>
          <EmptyTitle>Mr. Robot is not set up</EmptyTitle>
          <EmptyDescription>
            It plans open GitHub issues on its own, one worktree per issue.
          </EmptyDescription>
        </EmptyHeader>
        <EmptyContent>
          <Button
            size="sm"
            onClick={() =>
              useProjectsStore
                .getState()
                .openProjectSettings(project.id, 'auto-fix')
            }
          >
            Set up
          </Button>
        </EmptyContent>
      </Empty>
    )
  }

  const states = rows.map(row =>
    getRobotWorktreeState(row.worktree, row.cards, settings, status?.heldPlans)
  )
  const label = getRobotStatus(enabled, status, states, now)
  const quotaPaused = isLater(status?.quotaPausedUntil, now)
  const rateLimited = isLater(status?.rateLimitedUntil, now)
  const facts = query.isError
    ? ['Cannot load the status']
    : [
        enabled && status?.activeNow !== false && !quotaPaused && !rateLimited
          ? status?.nextScanAt === 0
            ? 'Scan starts soon'
            : status?.nextScanAt != null
              ? `Next scan ${formatRobotTime(status.nextScanAt, now)}`
              : null
          : null,
        status?.lastScanAt != null
          ? `Last scan ${formatRobotTime(status.lastScanAt, now)}`
          : null,
        settings.max_issues_per_day
          ? `${status?.startedToday ?? 0} of ${settings.max_issues_per_day} started today`
          : null,
      ].filter(Boolean)

  const toggle = async () => {
    const id = toast.loading(
      enabled ? 'Pausing Mr. Robot...' : 'Resuming Mr. Robot...'
    )
    try {
      await update.mutateAsync({
        projectId: project.id,
        autoFixSettings: { ...settings, enabled: !enabled },
      })
      toast.success(enabled ? 'Mr. Robot paused' : 'Mr. Robot resumed', {
        id,
        description: enabled ? 'Active sessions continue.' : undefined,
      })
    } catch (error) {
      toast.error('Cannot change Mr. Robot settings', {
        id,
        description: String(error),
      })
    }
  }

  return (
    <section
      aria-label="Mr. Robot status"
      className="space-y-1 px-2 pt-2 md:px-4"
    >
      <div className="flex min-h-8 items-center gap-2 px-2 text-xs">
        <span
          className={cn(
            'mx-0.5 size-2 shrink-0 rounded-full',
            !enabled || label === 'Loading status'
              ? 'bg-muted-foreground/50'
              : ['Needs attention', 'Rate limited', 'Usage limit'].includes(
                    label
                  )
                ? 'bg-warning'
                : 'bg-success'
          )}
        />
        <div className="flex min-w-0 flex-1 flex-wrap items-center gap-x-2">
          <span className="font-medium">{enabled ? label : 'Paused'}</span>
          {facts.map((fact, index) => (
            <span
              key={fact as string}
              className={cn(
                'text-muted-foreground',
                // Mobile has room for one fact.
                index > 0 && 'hidden md:inline'
              )}
            >
              {fact}
            </span>
          ))}
        </div>
        <Button
          size="sm"
          variant="ghost"
          aria-label="Scan now"
          className="h-7 px-2 text-xs text-muted-foreground"
          disabled={
            !enabled ||
            project.offline ||
            scan.isPending ||
            query.isPending ||
            Boolean(status?.scanning) ||
            status?.activeNow === false ||
            quotaPaused ||
            rateLimited
          }
          onClick={() => scan.mutate(project.id)}
        >
          <RefreshCw
            className={cn('size-3.5', status?.scanning && 'animate-spin')}
          />
          <span className="hidden md:inline">Scan now</span>
        </Button>
        <Button
          size="sm"
          variant="ghost"
          aria-label={enabled ? 'Pause' : 'Resume'}
          className="h-7 px-2 text-xs text-muted-foreground"
          disabled={project.offline || update.isPending}
          onClick={() => void toggle()}
        >
          {enabled ? (
            <PauseCircle className="size-3.5" />
          ) : (
            <Play className="size-3.5" />
          )}
          <span className="hidden md:inline">
            {enabled ? 'Pause' : 'Resume'}
          </span>
        </Button>
      </div>
      {rateLimited && (
        <Notice>
          GitHub limits requests. Mr. Robot continues{' '}
          {formatRobotTime(status?.rateLimitedUntil, now)}.
        </Notice>
      )}
      {quotaPaused && (
        <Notice
          action={
            <Button
              size="sm"
              variant="ghost"
              className="h-6 px-2 text-xs"
              disabled={project.offline || clear.isPending}
              onClick={() => clear.mutate(project.id)}
            >
              Continue now
            </Button>
          }
        >
          Paused by the {status?.quotaBackend} usage limit. Mr. Robot continues{' '}
          {formatRobotTime(status?.quotaPausedUntil, now)}.
        </Notice>
      )}
      {status?.lastError && <Notice>{status.lastError.message}</Notice>}
    </section>
  )
}

/** A list group with the header that other lists use. */
function IssueGroup({
  label,
  count,
  trailing,
  collapsible = false,
  children,
}: {
  label: string
  count?: number
  trailing?: ReactNode
  /** Starts closed; the user opens it. */
  collapsible?: boolean
  children: ReactNode[]
}) {
  const [open, setOpen] = useState(!collapsible)
  const [showAll, setShowAll] = useState(false)
  const shown = showAll ? children : children.slice(0, GROUP_ROW_LIMIT)
  return (
    <section aria-label={label} className="mt-1">
      <ListGroupHeader
        label={label}
        count={count}
        leading={
          collapsible && (
            <button
              type="button"
              aria-expanded={open}
              aria-label={`${open ? 'Hide' : 'Show'} ${label.toLowerCase()}`}
              className="-ml-1 inline-flex size-6 items-center justify-center rounded text-muted-foreground hover:bg-muted hover:text-foreground"
              onClick={() => setOpen(!open)}
            >
              <ChevronRight
                className={cn(
                  'size-3.5 transition-transform',
                  open && 'rotate-90'
                )}
              />
            </button>
          )
        }
        trailing={trailing}
      />
      {open && shown}
      {open && shown.length < children.length && (
        <button
          type="button"
          className="h-8 px-2 text-xs text-muted-foreground hover:text-foreground"
          onClick={() => setShowAll(true)}
        >
          Show all {children.length}
        </button>
      )}
    </section>
  )
}

function IssueRow({
  number,
  title,
  labels = [],
  labelColors,
  note,
  noteClassName,
  busy = false,
  onOpen,
  actions,
}: {
  number: number
  title?: string
  labels?: string[]
  labelColors: Map<string, string>
  note: string
  noteClassName?: string
  busy?: boolean
  onOpen: () => void
  actions?: ReactNode
}) {
  return (
    // react-doctor-disable-next-line react-doctor/no-static-element-interactions -- pointer shortcut for the title button inside the row
    <div className={compactRowClass(false, false, false)} onClick={onOpen}>
      {busy ? (
        <Loader2 className="size-3.5 shrink-0 animate-spin text-muted-foreground" />
      ) : (
        <CircleDot className={cn(ROW_TYPE_ICON, 'text-success')} />
      )}
      <RowNumber>#{number}</RowNumber>
      <button
        type="button"
        title={title}
        aria-label={`Open issue #${number}${title ? `: ${title}` : ''}`}
        className="min-w-0 truncate text-left font-medium hover:text-primary focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring/50"
      >
        {title || `Issue #${number}`}
      </button>
      <span className="hidden min-w-0 shrink items-center gap-1 overflow-hidden sm:flex">
        {labels.map(label => (
          <span
            key={label}
            className="shrink-0 rounded-full bg-muted px-1.5 text-2xs font-medium leading-4 text-muted-foreground"
            style={
              labelColors.has(label)
                ? labelPillStyle(labelColors.get(label) ?? '')
                : undefined
            }
          >
            {label}
          </span>
        ))}
      </span>
      <span className="flex-1" />
      <span
        title={note}
        className={cn(
          'max-w-[45%] shrink-0 truncate text-xs text-muted-foreground',
          noteClassName
        )}
      >
        {note}
      </span>
      {actions && <RowActions shown={false}>{actions}</RowActions>}
    </div>
  )
}

/** The issues Mr. Robot can start, leaves alone, or failed to start. */
export function MrRobotQueue({
  project,
  searchQuery,
}: {
  project: Project
  searchQuery: string
}) {
  const settings = project.auto_fix_settings
  const { data: status } = useAutoFixStatus(project.id, !project.offline)
  const preview = useAutoFixPreview(
    project.id,
    Boolean(settings) && !project.offline
  )
  const { data: githubLabels } = useGitHubLabels(project.path, project.id, {
    enabled: Boolean(settings) && !project.offline,
  })
  const skip = useSetAutoFixIssueSkipped()
  const startNow = useStartAutoFixIssue()
  const clear = useClearAutoFixFailures()
  const now = useNowSeconds()
  const [openIssue, setOpenIssue] = useState<number | null>(null)

  const labelColors = useMemo(
    () => new Map((githubLabels ?? []).map(l => [l.name, l.color])),
    [githubLabels]
  )
  const groups = useMemo(
    () => groupRobotIssues(preview.data, status, searchQuery),
    [preview.data, status, searchQuery]
  )
  if (!settings) return null

  const canStart =
    settings.enabled &&
    !isLater(status?.quotaPausedUntil, now) &&
    !isLater(status?.rateLimitedUntil, now)

  const startAction = (issue: AutoFixIssuePreview) =>
    issue.canStart && (
      <IconAction
        label={`Start issue #${issue.issueNumber} now`}
        disabled={!canStart || startNow.isPending}
        onClick={() =>
          startNow.mutate({
            projectId: project.id,
            issueNumber: issue.issueNumber,
          })
        }
      >
        <Play className="size-3.5" />
      </IconAction>
    )
  const skipAction = (issueNumber: number, skipped: boolean) => (
    <IconAction
      label={`${skipped ? 'Allow' : 'Skip'} issue #${issueNumber}`}
      disabled={skip.isPending}
      onClick={() =>
        skip.mutate({ projectId: project.id, issueNumber, skipped: !skipped })
      }
    >
      {skipped ? (
        <Undo2 className="size-3.5" />
      ) : (
        <EyeOff className="size-3.5" />
      )}
    </IconAction>
  )
  const issueRow = (issue: AutoFixIssuePreview) => (
    <IssueRow
      key={issue.issueNumber}
      number={issue.issueNumber}
      title={issue.title}
      labels={issue.labels}
      labelColors={labelColors}
      note={issue.selected ? 'Next scan' : issue.reason}
      // The order already shows this; mobile needs the room for the title.
      noteClassName={issue.selected ? 'hidden md:inline' : undefined}
      busy={issue.reason === 'Starting'}
      onOpen={() => setOpenIssue(issue.issueNumber)}
      actions={
        <>
          {startAction(issue)}
          {skipAction(issue.issueNumber, issue.reason === 'Skipped')}
        </>
      }
    />
  )

  return (
    <>
      {groups.failed.length > 0 && (
        <IssueGroup
          label="Failed to start"
          count={groups.failed.length}
          trailing={
            <IconAction
              label="Retry failed issues"
              disabled={project.offline || clear.isPending}
              onClick={() => clear.mutate(project.id)}
            >
              <RefreshCw className="size-3.5" />
            </IconAction>
          }
        >
          {groups.failed.map(({ failure, issue }) => (
            <IssueRow
              key={failure.issueNumber}
              number={failure.issueNumber}
              title={issue?.title}
              labels={issue?.labels}
              labelColors={labelColors}
              note={
                failure.gaveUp ? `Gave up: ${failure.error}` : failure.error
              }
              noteClassName="text-destructive"
              onOpen={() => setOpenIssue(failure.issueNumber)}
              actions={
                <>
                  {issue && startAction(issue)}
                  {skipAction(failure.issueNumber, false)}
                </>
              }
            />
          ))}
        </IssueGroup>
      )}

      <IssueGroup
        label="Up next"
        count={preview.data && groups.upNext.length}
        trailing={
          <IconAction
            label="Refresh issues"
            disabled={preview.isFetching || project.offline}
            onClick={() => void preview.refetch()}
          >
            <RefreshCw
              className={cn('size-3.5', preview.isFetching && 'animate-spin')}
            />
          </IconAction>
        }
      >
        {groups.upNext.length > 0
          ? groups.upNext.map(issueRow)
          : [
              <p
                key="empty"
                className={cn(
                  'px-2 py-2 text-xs text-muted-foreground',
                  preview.isError && 'text-destructive'
                )}
              >
                {preview.isError
                  ? String(preview.error)
                  : preview.isPending
                    ? project.offline
                      ? 'The server is offline'
                      : 'Loading issues...'
                    : searchQuery
                      ? 'No issues match your search'
                      : groups.notEligible.length > 0
                        ? 'No issue can start. Check the labels in the settings.'
                        : 'No more open issues'}
              </p>,
            ]}
      </IssueGroup>

      {groups.notEligible.length > 0 && (
        <IssueGroup
          label="Not eligible"
          count={groups.notEligible.length}
          collapsible
        >
          {groups.notEligible.map(issueRow)}
        </IssueGroup>
      )}

      {Boolean(status?.activity?.length) && !searchQuery && (
        <RobotActivity
          activity={status?.activity ?? []}
          now={now}
          onOpenIssue={setOpenIssue}
        />
      )}

      {openIssue !== null && (
        <GitHubItemPanel
          open
          onOpenChange={open => {
            if (!open) setOpenIssue(null)
          }}
          projectPath={project.path}
          projectId={project.id}
          type="issue"
          number={openIssue}
        />
      )}
    </>
  )
}

function RobotActivity({
  activity,
  now,
  onOpenIssue,
}: {
  activity: NonNullable<AutoFixStatus['activity']>
  now: number
  onOpenIssue: (issueNumber: number) => void
}) {
  return (
    <IssueGroup label="Recent activity" collapsible>
      {activity.map((entry, index) => {
        const { issueNumber } = entry
        return (
          <div
            // react-doctor-disable-next-line react-doctor/no-array-index-as-key -- stateless text rows; timestamps can collide so the index disambiguates
            key={`${entry.at}-${index}`}
            className="flex min-h-8 items-center gap-2 px-2 py-1 text-xs"
          >
            {issueNumber != null ? (
              <button
                type="button"
                className="min-w-10 shrink-0 text-left tabular-nums text-muted-foreground hover:text-foreground"
                onClick={() => onOpenIssue(issueNumber)}
              >
                #{issueNumber}
              </button>
            ) : (
              <span className="min-w-10 shrink-0" />
            )}
            <span className="min-w-0 flex-1 break-words">{entry.message}</span>
            <span className="shrink-0 text-muted-foreground">
              {formatRobotTime(entry.at, now)}
            </span>
          </div>
        )
      })}
    </IssueGroup>
  )
}
