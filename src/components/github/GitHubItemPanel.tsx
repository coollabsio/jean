import { useEffect, useRef, useState, type ReactNode } from 'react'
import { labelPillStyle } from '@/lib/label-colors'
import {
  AlertCircle,
  Check,
  CheckCircle2,
  ChevronDown,
  CircleDot,
  Clock,
  ExternalLink,
  GitBranch,
  GitMerge,
  GitPullRequest,
  ListChecks,
  Loader2,
  MessageSquare,
  MinusCircle,
  RefreshCw,
  ShieldAlert,
  Tag,
  Users,
  X,
  XCircle,
} from '@/components/icons/reicon'
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetTitle,
} from '@/components/ui/sheet'
import { Markdown } from '@/components/ui/markdown'
import { Button } from '@/components/ui/button'
import { Textarea } from '@/components/ui/textarea'
import { toast } from 'sonner'
import { MessageThreadContextMenu } from '@/components/chat/message-thread-context-menu'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { cn } from '@/lib/utils'
import { openExternal } from '@/lib/platform'
import { formatRelative } from '@/lib/relative-time'
import { providerLabels, useProjectGitProvider } from '@/services/git-provider'
import {
  useAddGitHubComment,
  useGitHubIssue,
  useGitHubPR,
  useDependabotAlert,
  useRepositoryAdvisory,
} from '@/services/github'
import type { GitHubItemType } from '@/store/github-item-panel-store'
import type {
  GitHubIssueDetail,
  GitHubPullRequestDetail,
  GitHubComment,
  GitHubReview,
  GitHubLabel,
} from '@/types/github'
import {
  collectReviewers,
  normalizeChecks,
  prStatus,
  summarizeChecks,
  type CheckState,
  type PrStatus,
} from './github-item-utils'
import { AdvisoryContent, SecurityAlertContent } from './SecurityItemContent'

export { ADVISORY_STATE_COLORS } from './SecurityItemContent'

interface GitHubItemViewProps {
  projectPath: string
  /** Owner of `projectPath`; routes the fetch to the right Jean server */
  projectId: string | null | undefined
  type: GitHubItemType
  number: number
  ghsaId?: string
  repo?: string
  /** Shows a close button in the header */
  onClose?: () => void
  /** Renders the title as the sheet's dialog title */
  inSheet?: boolean
}

interface GitHubItemPanelProps extends Omit<
  GitHubItemViewProps,
  'onClose' | 'inSheet'
> {
  open: boolean
  onOpenChange: (open: boolean) => void
}

// Detail endpoints use serde rename_all = "camelCase", so created_at becomes createdAt at runtime
function getCreatedAt(obj: { created_at: string }): string {
  return (
    obj.created_at || (obj as unknown as { createdAt: string }).createdAt || ''
  )
}

function timeAgo(dateStr: string | undefined): string {
  const ms = dateStr ? new Date(dateStr).getTime() : NaN
  return isNaN(ms) ? '' : formatRelative(ms / 1000)
}

/** GitHub avatar with an initial-letter fallback (GitLab, bots, offline). */
function Avatar({ login, github }: { login: string; github: boolean }) {
  const [failed, setFailed] = useState(false)
  if (!github || failed || login.includes('/')) {
    return (
      <span className="flex size-5 shrink-0 items-center justify-center rounded-full bg-muted text-[10px] font-medium uppercase text-muted-foreground">
        {login.charAt(0)}
      </span>
    )
  }
  return (
    <img
      src={`https://github.com/${encodeURIComponent(login)}.png?size=40`}
      alt=""
      className="size-5 shrink-0 rounded-full bg-muted"
      onError={() => setFailed(true)}
    />
  )
}

function LabelChips({ labels }: { labels: GitHubLabel[] }) {
  if (labels.length === 0)
    return <span className="text-muted-foreground">None</span>
  return (
    <div className="flex flex-wrap gap-1.5">
      {labels.map(label => (
        <span
          key={label.name}
          className="rounded-full px-2 py-0.5 text-xs font-medium"
          style={labelPillStyle(label.color)}
        >
          {label.name}
        </span>
      ))}
    </div>
  )
}

function Property({
  icon: Icon,
  label,
  children,
}: {
  icon: typeof Tag
  label: string
  children: ReactNode
}) {
  return (
    <>
      <div className="flex h-6 items-center gap-2 text-muted-foreground">
        <Icon className="size-3.5 shrink-0" />
        {label}
      </div>
      <div className="flex min-h-6 min-w-0 items-center">{children}</div>
    </>
  )
}

function SectionHeader({
  children,
  open,
  onToggle,
}: {
  children: ReactNode
  open?: boolean
  onToggle?: () => void
}) {
  if (!onToggle)
    return (
      <h3 className="mb-3 text-sm font-medium text-muted-foreground">
        {children}
      </h3>
    )
  return (
    <button
      type="button"
      onClick={onToggle}
      className="mb-3 flex items-center gap-1 text-sm font-medium text-muted-foreground hover:text-foreground"
    >
      {children}
      <ChevronDown
        className={cn('size-3.5 transition-transform', !open && '-rotate-90')}
      />
    </button>
  )
}

const COLLAPSED_BODY_HEIGHT = 320

/** Markdown description, clipped with "Show more" when it is long. */
function Description({ body }: { body: string | null | undefined }) {
  const ref = useRef<HTMLDivElement>(null)
  const [expanded, setExpanded] = useState(false)
  const [overflows, setOverflows] = useState(false)

  useEffect(() => {
    const el = ref.current
    if (!el) return
    const check = () =>
      setOverflows(el.scrollHeight > COLLAPSED_BODY_HEIGHT + 24)
    check()
    const observer = new ResizeObserver(check)
    observer.observe(el)
    return () => observer.disconnect()
  }, [body])

  if (!body?.trim())
    return (
      <p className="text-sm italic text-muted-foreground">
        No description provided.
      </p>
    )

  const clipped = overflows && !expanded
  return (
    <div>
      <div
        className="relative overflow-hidden"
        style={clipped ? { maxHeight: COLLAPSED_BODY_HEIGHT } : undefined}
      >
        <div ref={ref}>
          <MessageThreadContextMenu
            messageText={body}
            copyMessageLabel="Copy text"
          >
            <div>
              <Markdown compact className="text-sm">
                {body}
              </Markdown>
            </div>
          </MessageThreadContextMenu>
        </div>
        {clipped && (
          <div className="pointer-events-none absolute inset-x-0 bottom-0 h-16 bg-gradient-to-t from-background to-transparent" />
        )}
      </div>
      {overflows && (
        <button
          type="button"
          onClick={() => setExpanded(value => !value)}
          className="mt-2 flex items-center gap-1 text-sm text-muted-foreground hover:text-foreground"
        >
          {expanded ? 'Show less' : 'Show more'}
          <ChevronDown
            className={cn(
              'size-3.5 transition-transform',
              expanded && 'rotate-180'
            )}
          />
        </button>
      )}
    </div>
  )
}

const REVIEW_STATE: Record<
  string,
  { icon: typeof CheckCircle2; color: string; label: string }
> = {
  APPROVED: { icon: CheckCircle2, color: 'text-success', label: 'approved' },
  CHANGES_REQUESTED: {
    icon: XCircle,
    color: 'text-destructive',
    label: 'requested changes',
  },
  DISMISSED: { icon: AlertCircle, color: 'text-warning', label: 'dismissed' },
  PENDING: { icon: Clock, color: 'text-warning', label: 'pending review' },
}

type ActivityEntry =
  | { kind: 'comment'; date: string; comment: GitHubComment }
  | { kind: 'review'; date: string; review: GitHubReview }

/** Comments and reviews in date order. Empty "commented" reviews are inline-comment holders, so skip them. */
function buildActivity(
  comments: GitHubComment[],
  reviews: GitHubReview[] = []
): ActivityEntry[] {
  return [
    ...comments.map(
      comment =>
        ({ kind: 'comment', date: getCreatedAt(comment), comment }) as const
    ),
    ...reviews
      .filter(review => review.body?.trim() || review.state !== 'COMMENTED')
      .map(
        review =>
          ({ kind: 'review', date: review.submittedAt ?? '', review }) as const
      ),
  ].sort((a, b) => a.date.localeCompare(b.date))
}

function Activity({
  entries,
  github,
}: {
  entries: ActivityEntry[]
  github: boolean
}) {
  if (entries.length === 0) return null
  return (
    <section>
      <SectionHeader>Activity</SectionHeader>
      <div className="space-y-5">
        {entries.map((entry, index) => {
          const author =
            entry.kind === 'comment'
              ? entry.comment.author.login
              : entry.review.author.login
          const body =
            entry.kind === 'comment' ? entry.comment.body : entry.review.body
          const review =
            entry.kind === 'review' ? REVIEW_STATE[entry.review.state] : null
          return (
            <div key={`${entry.kind}:${author}:${entry.date}:${index}`}>
              <div className="flex items-center gap-2 text-sm">
                <Avatar login={author} github={github} />
                <span className="font-medium">{author}</span>
                {review ? (
                  <span className={cn('flex items-center gap-1', review.color)}>
                    <review.icon className="size-3.5" />
                    {review.label}
                  </span>
                ) : (
                  <span className="text-muted-foreground">
                    {entry.kind === 'review' ? 'reviewed' : 'commented'}
                  </span>
                )}
                <span className="text-muted-foreground">
                  · {timeAgo(entry.date)}
                </span>
              </div>
              {body?.trim() && (
                <div className="ml-7 mt-1.5">
                  <MessageThreadContextMenu
                    messageText={body}
                    copyMessageLabel="Copy text"
                  >
                    <div>
                      <Markdown compact className="text-sm">
                        {body}
                      </Markdown>
                    </div>
                  </MessageThreadContextMenu>
                </div>
              )}
            </div>
          )
        })}
      </div>
    </section>
  )
}

const CHECK_ICON: Record<
  CheckState,
  { icon: typeof Check; color: string; label: string }
> = {
  failure: { icon: X, color: 'text-destructive', label: 'Failed' },
  pending: {
    icon: Loader2,
    color: 'animate-spin text-warning',
    label: 'Pending',
  },
  success: { icon: Check, color: 'text-success', label: 'Passed' },
  skipped: {
    icon: MinusCircle,
    color: 'text-muted-foreground',
    label: 'Skipped',
  },
}

const PR_STATUS: Record<PrStatus, { label: string; color: string }> = {
  merged: { label: 'Merged', color: 'text-merged' },
  closed: { label: 'Closed', color: 'text-destructive' },
  draft: { label: 'Draft', color: 'text-muted-foreground' },
  approved: { label: 'Approved', color: 'text-success' },
  changes_requested: { label: 'Changes requested', color: 'text-destructive' },
  ready: { label: 'Ready for review', color: 'text-success' },
}

function PrStateIcon({
  state,
  className,
}: {
  state: string | undefined
  className?: string
}) {
  return state === 'MERGED' ? (
    <GitMerge className={className} />
  ) : (
    <GitPullRequest className={className} />
  )
}

function ItemHeading({
  title,
  author,
  reference,
  createdAt,
  github,
}: {
  title: string
  author: string
  reference: string
  createdAt: string
  github: boolean
}) {
  return (
    <div className="space-y-2">
      <h2 className="text-xl font-semibold leading-snug">{title}</h2>
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-sm text-muted-foreground">
        <Avatar login={author} github={github} />
        <span className="font-medium text-foreground">{author}</span>
        <span>·</span>
        <span>{reference}</span>
        {createdAt && (
          <>
            <span>·</span>
            <span>{timeAgo(createdAt)}</span>
          </>
        )}
      </div>
    </div>
  )
}

function PRContent({
  detail,
  reference,
  github,
}: {
  detail: GitHubPullRequestDetail
  reference: string
  github: boolean
}) {
  const [checksOpen, setChecksOpen] = useState(true)
  const status = PR_STATUS[prStatus(detail)]
  const checks = normalizeChecks(detail.statusCheckRollup)
  const checksSummary = summarizeChecks(checks)
  const failing = checks.some(check => check.state === 'failure')
  const pending = checks.some(check => check.state === 'pending')
  const reviewers = collectReviewers(detail)

  return (
    <>
      <ItemHeading
        title={detail.title}
        author={detail.author.login}
        reference={reference}
        createdAt={getCreatedAt(detail)}
        github={github}
      />

      <div className="grid grid-cols-[7.5rem_minmax(0,1fr)] gap-x-4 gap-y-2.5 text-sm">
        <Property icon={GitPullRequest} label="Status">
          <span className={cn('flex items-center gap-1.5', status.color)}>
            <PrStateIcon state={detail.state} className="size-3.5" />
            {status.label}
          </span>
        </Property>
        <Property icon={ListChecks} label="Checks">
          {checksSummary ? (
            <span
              className={cn(
                'flex items-center gap-1.5',
                failing
                  ? 'text-destructive'
                  : pending
                    ? 'text-warning'
                    : 'text-success'
              )}
            >
              {failing ? (
                <X className="size-3.5" />
              ) : pending ? (
                <Loader2 className="size-3.5 animate-spin" />
              ) : (
                <Check className="size-3.5" />
              )}
              {checksSummary}
            </span>
          ) : (
            <span className="text-muted-foreground">No checks</span>
          )}
        </Property>
        <Property icon={GitBranch} label="Branch">
          <span className="flex min-w-0 items-center gap-1.5">
            <code className="truncate font-mono text-xs">
              {detail.headRefName}
            </code>
            <span className="text-muted-foreground">→</span>
            <code className="truncate font-mono text-xs">
              {detail.baseRefName}
            </code>
            {(detail.additions ?? 0) + (detail.deletions ?? 0) > 0 && (
              <span className="shrink-0 tabular-nums">
                <span className="text-success">+{detail.additions}</span>{' '}
                <span className="text-destructive">-{detail.deletions}</span>
              </span>
            )}
          </span>
        </Property>
        <Property icon={Users} label="Reviewers">
          {reviewers.length === 0 ? (
            <span className="text-muted-foreground">None</span>
          ) : (
            <div className="flex flex-wrap gap-x-3 gap-y-1">
              {reviewers.map(reviewer => {
                const state = reviewer.state
                  ? REVIEW_STATE[reviewer.state]
                  : null
                const Icon = state?.icon ?? Clock
                return (
                  <span
                    key={reviewer.name}
                    className="flex items-center gap-1.5"
                    title={state?.label ?? 'review requested'}
                  >
                    <Avatar login={reviewer.name} github={github} />
                    {reviewer.name}
                    <Icon
                      className={cn(
                        'size-3.5',
                        state?.color ?? 'text-muted-foreground'
                      )}
                    />
                  </span>
                )
              })}
            </div>
          )}
        </Property>
        <Property icon={Tag} label="Labels">
          <LabelChips labels={detail.labels} />
        </Property>
      </div>

      <section>
        <SectionHeader>Description</SectionHeader>
        <Description body={detail.body} />
      </section>

      {checks.length > 0 && (
        <section>
          <SectionHeader
            open={checksOpen}
            onToggle={() => setChecksOpen(value => !value)}
          >
            Checks
          </SectionHeader>
          {checksOpen && (
            <ul className="space-y-0.5">
              {checks.map((check, index) => {
                const config = CHECK_ICON[check.state]
                const url = check.url
                return (
                  <li key={`${check.name}:${index}`}>
                    <button
                      type="button"
                      disabled={!url}
                      onClick={() => url && void openExternal(url)}
                      className="group flex w-full items-center gap-2.5 rounded-md px-2 py-1.5 text-left text-sm hover:bg-muted/60 disabled:hover:bg-transparent"
                    >
                      <config.icon
                        className={cn('size-3.5 shrink-0', config.color)}
                      />
                      <span className="min-w-0 flex-1 truncate">
                        {check.name}
                      </span>
                      <span className="shrink-0 text-xs text-muted-foreground">
                        {config.label}
                      </span>
                      {url && (
                        <ExternalLink className="size-3.5 shrink-0 text-muted-foreground opacity-0 group-hover:opacity-100" />
                      )}
                    </button>
                  </li>
                )
              })}
            </ul>
          )}
        </section>
      )}

      <Activity
        entries={buildActivity(detail.comments, detail.reviews)}
        github={github}
      />
    </>
  )
}

function IssueContent({
  detail,
  reference,
  github,
}: {
  detail: GitHubIssueDetail
  reference: string
  github: boolean
}) {
  const isOpen = detail.state === 'OPEN'
  return (
    <>
      <ItemHeading
        title={detail.title}
        author={detail.author.login}
        reference={reference}
        createdAt={getCreatedAt(detail)}
        github={github}
      />

      <div className="grid grid-cols-[7.5rem_minmax(0,1fr)] gap-x-4 gap-y-2.5 text-sm">
        <Property icon={CircleDot} label="Status">
          <span
            className={cn(
              'flex items-center gap-1.5',
              isOpen ? 'text-success' : 'text-merged'
            )}
          >
            <CircleDot className="size-3.5" />
            {isOpen ? 'Open' : 'Closed'}
          </span>
        </Property>
        <Property icon={Tag} label="Labels">
          <LabelChips labels={detail.labels} />
        </Property>
        <Property icon={MessageSquare} label="Comments">
          {detail.comments.length}
        </Property>
      </div>

      <section>
        <SectionHeader>Description</SectionHeader>
        <Description body={detail.body} />
      </section>

      <Activity entries={buildActivity(detail.comments)} github={github} />
    </>
  )
}

/** Reply box at the end of an issue or PR. Posts as the `gh` user. */
function CommentForm({
  projectPath,
  projectId,
  kind,
  number,
  repo,
}: {
  projectPath: string
  projectId: string | null | undefined
  kind: 'issue' | 'pr'
  number: number
  repo?: string
}) {
  const [body, setBody] = useState('')
  const addComment = useAddGitHubComment()
  const canSend = body.trim().length > 0 && !addComment.isPending

  const send = () => {
    if (!canSend) return
    addComment.mutate(
      { projectPath, projectId, kind, number, body, repo },
      {
        onSuccess: () => setBody(''),
        onError: error => toast.error(`Failed to comment: ${error}`),
      }
    )
  }

  return (
    <section>
      <SectionHeader>Add a comment</SectionHeader>
      <div className="space-y-2">
        <Textarea
          value={body}
          onChange={e => setBody(e.target.value)}
          onKeyDown={e => {
            if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) {
              e.preventDefault()
              send()
            }
          }}
          placeholder="Write a comment (Markdown)"
          aria-label="Comment"
          data-mod-enter-submit
          className="min-h-24 text-sm"
          disabled={addComment.isPending}
        />
        <div className="flex justify-end">
          <Button size="sm" onClick={send} disabled={!canSend}>
            {addComment.isPending && (
              <Loader2 className="size-3.5 animate-spin" />
            )}
            Comment
          </Button>
        </div>
      </div>
    </section>
  )
}

const TYPE_LABELS: Record<GitHubItemType, string> = {
  issue: 'Issue',
  pr: 'Pull Request',
  security: 'Dependabot Alert',
  advisory: 'Repository Advisory',
}

/** Sheet that previews an issue, PR, alert, or advisory over a modal. */
export function GitHubItemPanel({
  open,
  onOpenChange,
  ...item
}: GitHubItemPanelProps) {
  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent
        side="right"
        showCloseButton={false}
        className="w-full gap-0 p-0 pt-[var(--safe-area-top)] pb-[var(--safe-area-bottom)] sm:max-w-2xl"
      >
        <GitHubItemView {...item} inSheet onClose={() => onOpenChange(false)} />
      </SheetContent>
    </Sheet>
  )
}

/** Issue, PR, Dependabot alert, or advisory details with a link to GitHub. */
export function GitHubItemView({
  projectPath,
  projectId,
  type,
  number,
  ghsaId,
  repo,
  onClose,
  inSheet = false,
}: GitHubItemViewProps) {
  const { data: gitProviderInfo } = useProjectGitProvider(projectPath, {
    projectId,
  })
  const provider = gitProviderInfo?.provider ?? 'github'
  const forgeLabels = providerLabels(provider)
  const github = provider === 'github'
  const issueQuery = useGitHubIssue(
    projectPath,
    projectId,
    type === 'issue' ? number : null,
    repo
  )
  const prQuery = useGitHubPR(
    projectPath,
    projectId,
    type === 'pr' ? number : null,
    repo
  )
  const securityQuery = useDependabotAlert(
    projectPath,
    projectId,
    type === 'security' ? number : null
  )
  const advisoryQuery = useRepositoryAdvisory(
    projectPath,
    projectId,
    type === 'advisory' ? (ghsaId ?? null) : null
  )

  const activeQuery =
    type === 'issue'
      ? issueQuery
      : type === 'pr'
        ? prQuery
        : type === 'advisory'
          ? advisoryQuery
          : securityQuery
  const { isLoading, isFetching, error, refetch } = activeQuery

  const typeLabel = type === 'pr' ? forgeLabels.pullRequest : TYPE_LABELS[type]

  const headerTitle: string | null =
    type === 'issue'
      ? (issueQuery.data?.title ?? null)
      : type === 'pr'
        ? (prQuery.data?.title ?? null)
        : type === 'security'
          ? (securityQuery.data?.summary ?? null)
          : (advisoryQuery.data?.summary ?? null)

  const headerUrl: string | null =
    type === 'issue'
      ? (issueQuery.data?.url ?? null)
      : type === 'pr'
        ? (prQuery.data?.url ?? null)
        : type === 'security'
          ? (securityQuery.data?.htmlUrl ?? null)
          : (advisoryQuery.data?.htmlUrl ?? null)

  const reference =
    type === 'advisory'
      ? (ghsaId ?? '')
      : repo
        ? `${repo}#${number}`
        : `#${number}`

  const headerIconColor =
    type === 'pr'
      ? prQuery.data
        ? PR_STATUS[prStatus(prQuery.data)].color
        : 'text-muted-foreground'
      : type === 'issue'
        ? issueQuery.data?.state === 'OPEN'
          ? 'text-success'
          : 'text-merged'
        : 'text-warning'

  const Title = inSheet ? SheetTitle : 'h2'

  return (
    <div className="flex h-full min-h-0 flex-col">
      <div className="flex h-12 shrink-0 items-center gap-2 border-b border-border pl-4 pr-2">
        {type === 'pr' ? (
          <PrStateIcon
            state={prQuery.data?.state}
            className={cn('size-4 shrink-0', headerIconColor)}
          />
        ) : type === 'issue' ? (
          <CircleDot className={cn('size-4 shrink-0', headerIconColor)} />
        ) : (
          <ShieldAlert className={cn('size-4 shrink-0', headerIconColor)} />
        )}
        <Title className="min-w-0 flex-1 truncate text-sm font-medium">
          {headerTitle ?? typeLabel}{' '}
          <span className="font-normal text-muted-foreground">{reference}</span>
        </Title>
        {inSheet && (
          <SheetDescription className="sr-only">
            {typeLabel} details
          </SheetDescription>
        )}
        <Tooltip>
          <TooltipTrigger asChild>
            <button
              type="button"
              onClick={() => void refetch()}
              disabled={isFetching}
              className="inline-flex size-8 shrink-0 items-center justify-center rounded-md text-muted-foreground transition-colors hover:bg-muted hover:text-foreground disabled:opacity-60"
              aria-label="Refresh"
            >
              <RefreshCw
                className={cn('size-4', isFetching && 'animate-spin')}
              />
            </button>
          </TooltipTrigger>
          <TooltipContent>Refresh</TooltipContent>
        </Tooltip>
        {headerUrl && (
          <Tooltip>
            <TooltipTrigger asChild>
              <button
                type="button"
                onClick={() => void openExternal(headerUrl)}
                className="inline-flex size-8 shrink-0 items-center justify-center rounded-md text-muted-foreground transition-colors hover:bg-muted hover:text-foreground"
                aria-label={`Open on ${forgeLabels.name}`}
              >
                <ExternalLink className="size-4" />
              </button>
            </TooltipTrigger>
            <TooltipContent>Open on {forgeLabels.name}</TooltipContent>
          </Tooltip>
        )}
        {onClose && (
          <button
            type="button"
            onClick={onClose}
            className="inline-flex size-8 shrink-0 items-center justify-center rounded-md text-muted-foreground transition-colors hover:bg-muted hover:text-foreground"
            aria-label="Close"
          >
            <X className="size-4" />
          </button>
        )}
      </div>

      <div className="min-h-0 flex-1 overflow-y-auto">
        <div className="select-text space-y-8 px-6 py-6">
          {isLoading && (
            <div className="flex items-center justify-center py-12">
              <Loader2 className="size-6 animate-spin text-muted-foreground" />
            </div>
          )}

          {error && (
            <div className="flex flex-col items-center gap-2 py-12 text-sm text-muted-foreground">
              <AlertCircle className="size-6" />
              <p>Failed to load {typeLabel.toLowerCase()} details.</p>
              <p className="text-xs">{String(error)}</p>
            </div>
          )}

          {!isLoading && !error && type === 'issue' && issueQuery.data && (
            <IssueContent
              detail={issueQuery.data}
              reference={reference}
              github={github}
            />
          )}

          {!isLoading && !error && type === 'pr' && prQuery.data && (
            <PRContent
              detail={prQuery.data}
              reference={reference}
              github={github}
            />
          )}

          {github &&
            ((type === 'issue' && issueQuery.data) ||
              (type === 'pr' && prQuery.data)) && (
              <CommentForm
                key={`${type}:${repo ?? ''}#${number}`}
                projectPath={projectPath}
                projectId={projectId}
                kind={type}
                number={number}
                repo={repo}
              />
            )}

          {!isLoading &&
            !error &&
            type === 'security' &&
            securityQuery.data && (
              <div className="space-y-4">
                <SecurityAlertContent alert={securityQuery.data} />
              </div>
            )}

          {!isLoading &&
            !error &&
            type === 'advisory' &&
            advisoryQuery.data && (
              <div className="space-y-4">
                <AdvisoryContent advisory={advisoryQuery.data} />
                <Activity
                  entries={buildActivity(advisoryQuery.data.comments ?? [])}
                  github={github}
                />
              </div>
            )}
        </div>
      </div>
    </div>
  )
}
