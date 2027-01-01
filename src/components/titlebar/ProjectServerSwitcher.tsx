import { Badge } from '@/components/ui/badge'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import {
  Check,
  ChevronsUpDown,
  Layers,
  Monitor,
  Server,
} from '@/components/icons/reicon'
import { cn } from '@/lib/utils'
import { existingServerTargets } from '@/lib/canvas-server-members'
import {
  useProjectServerTargets,
  type ProjectServerTarget,
} from '@/services/project-server-targets'
import { useChatStore } from '@/store/chat-store'
import { useProjectsStore } from '@/store/projects-store'
import { useUIStore } from '@/store/ui-store'

type ExistingTarget = Extract<ProjectServerTarget, { kind: 'existing' }>

/**
 * The title bar's server badge. When the selected repo is also on other Jean
 * servers, the badge filters the project canvas: "All servers" lists the
 * worktrees of every copy, a server lists only that copy and selects it.
 */
export function ProjectServerSwitcher({
  label,
  className,
}: {
  label: string
  className?: string
}) {
  const selectedProjectId = useProjectsStore(state => state.selectedProjectId)
  const { targets, repoKey } = useProjectServerTargets(selectedProjectId)
  const filter = useProjectsStore(state =>
    repoKey ? (state.canvasServerFilters[repoKey] ?? 'all') : 'all'
  )
  // The filter is about the worktree list: in a session, show its server.
  const inSession = useUIStore(state => state.sessionChatModalOpen)
  const inChatWindow = useChatStore(state => state.activeWorktreeId !== null)
  const servers = existingServerTargets(targets)

  if (servers.length < 2 || !repoKey || inSession || inChatWindow) {
    return (
      <Badge
        variant="subtle"
        className={className}
        aria-label={`Current Jean server: ${label}`}
      >
        {label}
      </Badge>
    )
  }

  const showAll = () => {
    useProjectsStore.getState().setCanvasServerFilter(repoKey, 'all')
  }
  const showServer = (target: ExistingTarget) => {
    useProjectsStore.getState().setCanvasServerFilter(repoKey, 'selected')
    if (target.projectId === selectedProjectId) return
    useChatStore.getState().clearActiveWorktree()
    useProjectsStore.getState().selectProject(target.projectId)
  }
  const repoName = repoKey.slice(repoKey.lastIndexOf('/') + 1)
  const badgeLabel = filter === 'all' ? 'All servers' : label

  return (
    <DropdownMenu modal={false}>
      <DropdownMenuTrigger asChild>
        <button
          type="button"
          aria-label={`Showing worktrees from: ${badgeLabel}. Choose server`}
          className="rounded-md focus:outline-none focus-visible:ring-1 focus-visible:ring-ring"
        >
          <Badge
            variant="subtle"
            className={cn(className, 'gap-1 hover:bg-accent')}
          >
            {badgeLabel}
            <ChevronsUpDown className="size-3 opacity-50" />
          </Badge>
        </button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="start" className="w-72">
        <DropdownMenuLabel className="text-xs font-normal text-muted-foreground">
          Show {repoName} worktrees from
        </DropdownMenuLabel>
        <DropdownMenuItem onSelect={showAll} className="gap-2">
          <Layers className="size-4 text-muted-foreground" />
          <span className="flex-1">All servers</span>
          {filter === 'all' && <Check className="size-3.5" />}
        </DropdownMenuItem>
        <DropdownMenuSeparator />
        {servers.map(target => {
          const Icon = target.isLocal ? Monitor : Server
          return (
            <DropdownMenuItem
              key={target.projectId}
              disabled={!target.online}
              onSelect={() => showServer(target)}
              className="gap-2"
            >
              <Icon className="size-4 h-lh self-start text-muted-foreground" />
              <span className="flex min-w-0 flex-1 flex-col">
                <span className="flex items-center gap-1.5 truncate">
                  {target.serverName}
                  <span
                    className={cn(
                      'size-1.5 shrink-0 rounded-full',
                      target.online ? 'bg-success' : 'bg-muted-foreground/40'
                    )}
                  />
                </span>
                <span className="truncate font-mono text-2xs text-muted-foreground">
                  {target.online ? target.path : 'Offline'}
                </span>
              </span>
              {filter === 'selected' &&
                target.projectId === selectedProjectId && (
                  <Check className="size-3.5" />
                )}
            </DropdownMenuItem>
          )
        })}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
