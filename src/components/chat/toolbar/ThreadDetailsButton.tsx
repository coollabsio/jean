import { useEffect, useRef, useState, type ComponentType } from 'react'
import { Kbd } from '@/components/ui/kbd'
import {
  CircleDot,
  ExternalLink,
  FolderOpen,
  GitBranch,
  GitMerge,
  GitPullRequest,
  MessagesSquare,
  PanelDown,
  Plug,
  Sentry,
  Shield,
  ShieldAlert,
} from '@/components/icons/reicon'
import { LinearIcon } from '@/components/icons/LinearIcon'
import { PlaneIcon } from '@/components/icons/PlaneIcon'
import { OrbitIcon } from '@/components/icons/OrbitIcon'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuShortcut,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { Button } from '@/components/ui/button'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import {
  UsageMenuItem,
  useUsageEntries,
} from '@/components/usage/usage-entries'
import { useIsMobile } from '@/hooks/use-mobile'
import { openExternal } from '@/lib/platform'
import { OpenInSubmenu } from '@/components/open-in/OpenInSubmenu'
import { ScriptsSubmenu } from '@/components/open-in/ScriptsSubmenu'
import { cn } from '@/lib/utils'
import { useGitStatus } from '@/services/git-status'
import { usePreferences } from '@/services/preferences'
import { useProjects, useWorktree } from '@/services/projects'
import { openWorktreePr } from '@/store/github-item-panel-store'
import { runPackageScript } from '@/lib/package-scripts'
import { useUIStore } from '@/store/ui-store'
import type { Backend, McpServerInfo, UsageData } from '@/types/chat'
import type { PrDisplayStatus } from '@/types/pr-status'
import { getPrStatusDisplay } from './toolbar-utils'
import { ServerResourceUsage } from './ServerResourceUsage'
import { SessionTokenUsage } from './SessionTokenUsage'
import type {
  AttachedSavedContext,
  LoadedAdvisoryContext,
  LoadedDiscussionContext,
  LoadedIssueContext,
  LoadedPullRequestContext,
  LoadedSecurityAlertContext,
} from '@/types/github'
import { DEFAULT_KEYBINDINGS, formatShortcutDisplay } from '@/types/keybindings'
import type { LoadedLinearIssueContext } from '@/types/linear'
import type { LoadedPlaneWorkItemContext } from '@/types/plane'
import type { LoadedOrbitTaskContext } from '@/types/orbit'
import { isBaseSession } from '@/types/projects'
import type { SentryIssueContext } from '@/types/sentry'

export interface ThreadContextItem {
  key: string
  label: string
  Icon: ComponentType<{ className?: string }>
  iconClassName: string
  onSelect: () => void
}

interface ThreadContextSources {
  issues: LoadedIssueContext[]
  prs: LoadedPullRequestContext[]
  discussions: LoadedDiscussionContext[]
  security: LoadedSecurityAlertContext[]
  advisories: LoadedAdvisoryContext[]
  linear: LoadedLinearIssueContext[]
  plane?: LoadedPlaneWorkItemContext[]
  orbit?: LoadedOrbitTaskContext[]
  sentry: SentryIssueContext[]
  saved: AttachedSavedContext[]
  onViewIssue: (ctx: LoadedIssueContext) => void
  onViewPR: (ctx: LoadedPullRequestContext) => void
  onViewDiscussion: (ctx: LoadedDiscussionContext) => void
  onViewSecurityAlert: (ctx: LoadedSecurityAlertContext) => void
  onViewAdvisory: (ctx: LoadedAdvisoryContext) => void
  onViewLinear: (ctx: LoadedLinearIssueContext) => void
  onViewPlane?: (ctx: LoadedPlaneWorkItemContext) => void
  onViewOrbit?: (ctx: LoadedOrbitTaskContext) => void
  onViewSentry: (ctx: SentryIssueContext) => void
  onViewSavedContext: (ctx: AttachedSavedContext) => void
}

/** Flattens every context attached to the session into one list. */
// eslint-disable-next-line react-refresh/only-export-components
export function buildThreadContextItems(
  s: ThreadContextSources
): ThreadContextItem[] {
  return [
    ...s.issues.map(ctx => ({
      key: `issue-${ctx.number}`,
      label: `#${ctx.number} ${ctx.title}`,
      Icon: CircleDot,
      iconClassName: 'text-success',
      onSelect: () => s.onViewIssue(ctx),
    })),
    ...s.prs.map(ctx => ({
      key: `pr-${ctx.number}`,
      label: `#${ctx.number} ${ctx.title}`,
      Icon: GitPullRequest,
      iconClassName: 'text-success',
      onSelect: () => s.onViewPR(ctx),
    })),
    ...s.discussions.map(ctx => ({
      key: `discussion-${ctx.number}`,
      label: `#${ctx.number} ${ctx.title}`,
      Icon: MessagesSquare,
      iconClassName: 'text-success',
      onSelect: () => s.onViewDiscussion(ctx),
    })),
    ...s.security.map(ctx => ({
      key: `security-${ctx.number}`,
      label: `#${ctx.number} ${ctx.packageName} (${ctx.severity})`,
      Icon: Shield,
      iconClassName: 'text-warning',
      onSelect: () => s.onViewSecurityAlert(ctx),
    })),
    ...s.advisories.map(ctx => ({
      key: `advisory-${ctx.ghsaId}`,
      label: `${ctx.ghsaId} — ${ctx.summary}`,
      Icon: ShieldAlert,
      iconClassName: 'text-warning',
      onSelect: () => s.onViewAdvisory(ctx),
    })),
    ...s.linear.map(ctx => ({
      key: `linear-${ctx.identifier}`,
      label: `${ctx.identifier} ${ctx.title}`,
      Icon: LinearIcon,
      iconClassName: 'text-merged',
      onSelect: () => s.onViewLinear(ctx),
    })),
    ...(s.plane ?? []).map(ctx => ({
      key: `plane-${ctx.identifier}`,
      label: `${ctx.identifier} ${ctx.title}`,
      Icon: PlaneIcon,
      iconClassName: 'text-info',
      onSelect: () => s.onViewPlane?.(ctx),
    })),
    ...(s.orbit ?? []).map(ctx => ({
      key: `orbit-${ctx.taskId}`,
      label: `${ctx.identifier} ${ctx.title}`,
      Icon: OrbitIcon,
      iconClassName: 'text-info',
      onSelect: () => s.onViewOrbit?.(ctx),
    })),
    ...s.sentry.map(ctx => ({
      key: `sentry-${ctx.id}`,
      label: `${ctx.shortId} ${ctx.title}`,
      Icon: Sentry,
      iconClassName: 'text-warning',
      onSelect: () => s.onViewSentry(ctx),
    })),
    ...s.saved.map(ctx => ({
      key: `saved-${ctx.slug}`,
      label: ctx.name || ctx.slug,
      Icon: FolderOpen,
      iconClassName: 'text-info',
      onSelect: () => s.onViewSavedContext(ctx),
    })),
  ]
}

interface ThreadDetailsButtonProps {
  worktreeId: string | null
  /** Session-only sections below are omitted on the worktree list. */
  contexts?: ThreadContextItem[]
  availableMcpServers?: McpServerInfo[]
  enabledMcpServers?: string[]
  /** PR opened from or linked to this worktree. */
  prUrl?: string
  prNumber?: number
  prDisplayStatus?: PrDisplayStatus
  /** Latest run's token breakdown (context size). */
  latestUsage?: UsageData | null
  /** Session-wide token totals across runs. */
  totalUsage?: UsageData | null
  /** Session backend, which decides how to read the usage. */
  backend?: Backend
  /** Called each time the menu opens (e.g. to refresh MCP health). */
  onOpen?: () => void
}

const openDiff = (type: 'uncommitted' | 'branch') =>
  window.dispatchEvent(new CustomEvent('open-git-diff', { detail: { type } }))

function DiffCounts({ added, removed }: { added: number; removed: number }) {
  return (
    <span className="ml-auto pl-3 text-xs tabular-nums">
      <span className="text-success">+{added}</span>{' '}
      <span className="text-destructive">−{removed}</span>
    </span>
  )
}

/**
 * Title bar button + menu with the thread details: git state, linked PR, session
 * tokens, server CPU and memory, attached context, Open in, package scripts, MCP servers, and backend usage. Replaces the chat burger menu.
 * Without a session (worktree list) it shows only MCP servers and backend usage.
 */
export function ThreadDetailsButton({
  worktreeId,
  contexts = [],
  availableMcpServers,
  enabledMcpServers = [],
  prUrl,
  prNumber,
  prDisplayStatus,
  latestUsage,
  totalUsage,
  backend,
  onOpen,
}: ThreadDetailsButtonProps) {
  const isMobile = useIsMobile()
  const { data: preferences } = usePreferences()
  const [open, setOpen] = useState(false)

  const { data: worktree } = useWorktree(worktreeId)
  const { data: gitStatus } = useGitStatus(worktreeId)
  const usageEntries = useUsageEntries(open)

  const { data: projects = [] } = useProjects()
  const project = worktree
    ? projects.find(p => p.id === worktree.project_id)
    : undefined
  const worktreePath = worktree?.path ?? null
  const showScripts = !isMobile && !project?.server && !!worktreePath

  useEffect(() => {
    const handler = () => setOpen(prev => !prev)
    window.addEventListener('toggle-quick-menu', handler)
    return () => window.removeEventListener('toggle-quick-menu', handler)
  }, [])

  // Ref: `onOpen` may change identity on every render (query results)
  const onOpenRef = useRef(onOpen)
  useEffect(() => {
    onOpenRef.current = onOpen
  })
  useEffect(() => {
    if (open) onOpenRef.current?.()
  }, [open])

  const isBase = worktree ? isBaseSession(worktree) : false
  const branch = gitStatus?.current_branch || worktree?.branch
  const baseBranch = isBase
    ? undefined
    : gitStatus?.base_branch || worktree?.base_branch
  const uncommittedAdded =
    gitStatus?.uncommitted_added ?? worktree?.cached_uncommitted_added ?? 0
  const uncommittedRemoved =
    gitStatus?.uncommitted_removed ?? worktree?.cached_uncommitted_removed ?? 0
  const branchAdded = isBase
    ? 0
    : (gitStatus?.branch_diff_added ?? worktree?.cached_branch_diff_added ?? 0)
  const branchRemoved = isBase
    ? 0
    : (gitStatus?.branch_diff_removed ??
      worktree?.cached_branch_diff_removed ??
      0)
  const hasUncommitted = uncommittedAdded > 0 || uncommittedRemoved > 0
  const hasBranchDiff = branchAdded > 0 || branchRemoved > 0
  const ahead = gitStatus?.ahead_count ?? 0
  const behind = gitStatus?.behind_count ?? 0

  const enabledKeys = new Set(enabledMcpServers)
  const activeMcpServers = (availableMcpServers ?? []).filter(
    server =>
      !server.disabled &&
      (enabledKeys.has(`${server.backend || 'claude'}:${server.name}`) ||
        enabledKeys.has(server.name))
  )

  const menuShortcut = formatShortcutDisplay(
    (preferences?.keybindings?.open_quick_menu ??
      DEFAULT_KEYBINDINGS.open_quick_menu) as string
  )

  return (
    <DropdownMenu open={open} onOpenChange={setOpen}>
      <Tooltip>
        <TooltipTrigger asChild>
          <DropdownMenuTrigger asChild>
            <Button
              variant="ghost"
              size="icon-xs"
              aria-label="Details"
              data-testid="thread-details-button"
              className={cn(
                'relative rounded-none text-foreground/70 hover:text-foreground',
                open && 'bg-muted/50 text-foreground'
              )}
            >
              <PanelDown className="size-3.5" />
              {hasUncommitted && (
                <span
                  data-testid="thread-details-uncommitted-dot"
                  className="pointer-events-none absolute top-0.5 right-0.5 size-1.5 rounded-full bg-destructive"
                />
              )}
            </Button>
          </DropdownMenuTrigger>
        </TooltipTrigger>
        <TooltipContent>
          Details
          {!isMobile && <Kbd className="ml-1">{menuShortcut}</Kbd>}
        </TooltipContent>
      </Tooltip>
      <DropdownMenuContent
        align="end"
        // Mobile: focus returning to the trigger opens its tooltip, which then stays open
        onCloseAutoFocus={isMobile ? e => e.preventDefault() : undefined}
        className="w-80 max-h-[min(80vh,var(--radix-dropdown-menu-content-available-height))] overflow-y-auto"
      >
        {worktree && (
          <>
            <div
              className={cn(
                'flex items-center gap-2 px-2 py-1.5 text-sm',
                isMobile && 'min-h-12 gap-3 px-3'
              )}
            >
              <GitBranch className="h-4 w-4 shrink-0 text-muted-foreground" />
              <span className="min-w-0 truncate" title={branch ?? undefined}>
                {branch ?? 'Detached HEAD'}
              </span>
              {baseBranch && baseBranch !== branch && (
                <span
                  className="flex max-w-[50%] min-w-0 shrink-0 items-center gap-1 text-muted-foreground"
                  title={baseBranch}
                >
                  <span className="shrink-0">→</span>
                  <span className="truncate">{baseBranch}</span>
                </span>
              )}
              {(ahead > 0 || behind > 0) && (
                <span className="ml-auto flex gap-2 pl-3 text-xs tabular-nums text-muted-foreground">
                  {ahead > 0 && <span>↑&nbsp;{ahead}</span>}
                  {behind > 0 && <span>↓&nbsp;{behind}</span>}
                </span>
              )}
            </div>
            {hasUncommitted && (
              <DropdownMenuItem onClick={() => openDiff('uncommitted')}>
                <span className="text-muted-foreground">Uncommitted</span>
                <DiffCounts
                  added={uncommittedAdded}
                  removed={uncommittedRemoved}
                />
              </DropdownMenuItem>
            )}
            {!isBase && hasBranchDiff && (
              <DropdownMenuItem onClick={() => openDiff('branch')}>
                <span className="truncate text-muted-foreground">
                  vs {gitStatus?.base_branch || 'base'}
                </span>
                <DiffCounts added={branchAdded} removed={branchRemoved} />
              </DropdownMenuItem>
            )}
            {prUrl && prNumber && (
              <DropdownMenuItem
                onClick={() =>
                  worktree ? openWorktreePr(worktree) : openExternal(prUrl)
                }
              >
                {prDisplayStatus === 'merged' ? (
                  <GitMerge
                    className={cn(
                      'h-4 w-4 shrink-0',
                      getPrStatusDisplay(prDisplayStatus).className
                    )}
                  />
                ) : (
                  <GitPullRequest
                    className={cn(
                      'h-4 w-4 shrink-0',
                      prDisplayStatus
                        ? getPrStatusDisplay(prDisplayStatus).className
                        : 'text-muted-foreground'
                    )}
                  />
                )}
                <span className="truncate">PR #{prNumber}</span>
                {prDisplayStatus && (
                  <span className="text-xs text-muted-foreground">
                    {getPrStatusDisplay(prDisplayStatus).label}
                  </span>
                )}
                <ExternalLink className="ml-auto h-3.5 w-3.5 shrink-0 opacity-60" />
              </DropdownMenuItem>
            )}
            <DropdownMenuSeparator />
          </>
        )}

        <SessionTokenUsage
          latest={latestUsage}
          total={totalUsage}
          backend={backend}
        />
        {worktree && <ServerResourceUsage serverId={worktree.serverId} />}

        {contexts.map(({ key, label, Icon, iconClassName, onSelect }) => (
          <DropdownMenuItem key={key} onClick={onSelect}>
            <Icon className={cn('h-4 w-4 shrink-0', iconClassName)} />
            <span className="truncate">{label}</span>
          </DropdownMenuItem>
        ))}
        {/* Mobile session view: MCP lives in the settings menu. The mobile
            worktree list keeps it, so the menu is never empty and the
            button never comes and goes (a changing title bar repaints on iOS). */}
        {!isMobile && contexts.length > 0 && <DropdownMenuSeparator />}
        {!isMobile && worktreeId && worktreePath && (
          <>
            <OpenInSubmenu
              worktreeId={worktreeId}
              worktreePath={worktreePath}
              serverId={worktree?.serverId}
              branch={worktree?.branch}
              server={project?.server}
            />
            {showScripts && (
              <ScriptsSubmenu
                projectId={project?.id}
                owner={{ worktreeId }}
                worktreePath={worktreePath}
                onRun={script => runPackageScript(worktreeId, script)}
              />
            )}
          </>
        )}
        {(!isMobile || !worktreeId) && (
          <DropdownMenuItem
            onClick={() =>
              useUIStore.getState().openPreferencesPane('mcp-servers')
            }
          >
            <Plug
              className={cn(
                'h-4 w-4',
                activeMcpServers.length > 0 && 'text-success'
              )}
            />
            MCP Servers
            {availableMcpServers && (
              <DropdownMenuShortcut>
                {activeMcpServers.length}
              </DropdownMenuShortcut>
            )}
          </DropdownMenuItem>
        )}

        {usageEntries.length > 0 && (
          <>
            <DropdownMenuSeparator />
            {usageEntries.map(entry => (
              <UsageMenuItem key={entry.id} entry={entry} />
            ))}
          </>
        )}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
