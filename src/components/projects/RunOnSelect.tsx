import { useCallback, useState } from 'react'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuShortcut,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import {
  Check,
  ChevronsUpDown,
  Download,
  Monitor,
  Server,
} from '@/components/icons/reicon'
import { CloneToServerDialog } from '@/components/projects/CloneToServerDialog'
import { isNativeApp } from '@/lib/environment'
import { cn } from '@/lib/utils'
import {
  rememberServerForRepo,
  useProjectServerTargets,
  type ProjectServerTarget,
} from '@/services/project-server-targets'
import { LOCAL_SERVER_ID } from '@/types/server-resource'

type CloneTarget = Extract<ProjectServerTarget, { kind: 'clone' }>

// One text line high and at the top: the icon is level with the server name,
// not with the middle of the name and the path below it.
const MENU_ICON_CLASS = 'size-4 h-lh self-start text-muted-foreground'

export interface RunOnSelectProps {
  sourceProjectId: string | null
  /** Selected target project id (scoped). */
  value: string
  /** Called on select, and after a successful clone with the new project's id. */
  onChange: (projectId: string) => void
  /** header = NewWorktreeModal header; strip = under the draft composer. */
  variant: 'header' | 'strip'
  disabled?: boolean
}

function TargetIcon({
  serverId,
  className,
}: {
  serverId: string
  className?: string
}) {
  const Icon = serverId === LOCAL_SERVER_ID ? Monitor : Server
  return <Icon className={cn('size-3.5 shrink-0', className)} />
}

export function RunOnSelect({
  sourceProjectId,
  value,
  onChange,
  variant,
  disabled,
}: RunOnSelectProps) {
  const { targets, repoKey } = useProjectServerTargets(sourceProjectId)
  const [cloneTarget, setCloneTarget] = useState<CloneTarget | null>(null)

  const select = useCallback(
    (serverId: string, projectId: string) => {
      if (repoKey) rememberServerForRepo(repoKey, serverId)
      onChange(projectId)
    },
    [onChange, repoKey]
  )

  const handleCloneOpenChange = useCallback((open: boolean) => {
    if (!open) setCloneTarget(null)
  }, [])

  if (!isNativeApp() || targets.length < 2) return null

  const existing = targets.filter(
    (t): t is Extract<ProjectServerTarget, { kind: 'existing' }> =>
      t.kind === 'existing'
  )
  const clones = targets.filter((t): t is CloneTarget => t.kind === 'clone')
  const turnedOff = targets.filter(t => t.kind === 'turned-off')
  const current =
    existing.find(t => t.projectId === value) ??
    existing.find(t => t.projectId === sourceProjectId) ??
    existing[0]
  const repoName = repoKey?.slice(repoKey.lastIndexOf('/') + 1)

  return (
    <>
      <DropdownMenu modal={false}>
        <DropdownMenuTrigger asChild disabled={disabled}>
          <button
            type="button"
            aria-label="Run on"
            disabled={disabled}
            className={cn(
              'flex shrink-0 items-center gap-1.5 rounded-md text-xs transition-colors hover:bg-accent hover:text-foreground focus:outline-none disabled:pointer-events-none disabled:opacity-50',
              variant === 'header'
                ? 'h-6 border border-border/70 px-2 text-foreground'
                : 'h-7 px-2 text-muted-foreground'
            )}
          >
            {variant === 'strip' && (
              <span className="text-muted-foreground/80">Run on</span>
            )}
            {current && <TargetIcon serverId={current.serverId} />}
            <span className="font-medium text-foreground">
              {current?.serverName}
            </span>
            <ChevronsUpDown className="size-3 opacity-50" />
          </button>
        </DropdownMenuTrigger>
        <DropdownMenuContent
          align={variant === 'header' ? 'end' : 'start'}
          className="w-72"
        >
          <DropdownMenuLabel className="text-xs text-muted-foreground font-normal">
            Run {repoName} on
          </DropdownMenuLabel>
          {existing.map(t => (
            <DropdownMenuItem
              key={t.projectId}
              disabled={!t.online}
              onSelect={() => select(t.serverId, t.projectId)}
              className="gap-2"
            >
              <TargetIcon serverId={t.serverId} className={MENU_ICON_CLASS} />
              <span className="flex min-w-0 flex-1 flex-col">
                <span className="flex items-center gap-1.5 truncate">
                  {t.serverName}
                  <span
                    className={cn(
                      'size-1.5 shrink-0 rounded-full',
                      t.online ? 'bg-success' : 'bg-muted-foreground/40'
                    )}
                  />
                </span>
                <span className="truncate text-2xs text-muted-foreground">
                  {t.online ? t.path : 'Offline'}
                </span>
              </span>
              {t.projectId === current?.projectId ? (
                <Check className="size-3.5" />
              ) : (
                t.projectId === sourceProjectId && (
                  <DropdownMenuShortcut>Default</DropdownMenuShortcut>
                )
              )}
            </DropdownMenuItem>
          ))}
          {turnedOff.map(t => (
            <DropdownMenuItem key={t.serverId} disabled className="gap-2">
              <TargetIcon serverId={t.serverId} className={MENU_ICON_CLASS} />
              <span className="flex min-w-0 flex-1 flex-col">
                <span className="flex items-center gap-1.5 truncate">
                  {t.serverName}
                  <span className="size-1.5 shrink-0 rounded-full bg-muted-foreground/40" />
                </span>
                <span className="truncate text-2xs text-muted-foreground">
                  Turned off · Local dashboard is off
                </span>
              </span>
            </DropdownMenuItem>
          ))}
          {clones.length > 0 && (
            <>
              <DropdownMenuSeparator />
              <DropdownMenuLabel className="text-xs text-muted-foreground font-normal">
                Not on these servers yet
              </DropdownMenuLabel>
              {clones.map(t => (
                <DropdownMenuItem
                  key={t.serverId}
                  onSelect={() => setCloneTarget(t)}
                  className="gap-2"
                >
                  <Download className={MENU_ICON_CLASS} />
                  <span className="flex min-w-0 flex-1 flex-col">
                    <span className="truncate">Clone to {t.serverName}…</span>
                    <span className="truncate text-2xs text-muted-foreground">
                      {repoKey}
                    </span>
                  </span>
                </DropdownMenuItem>
              ))}
            </>
          )}
        </DropdownMenuContent>
      </DropdownMenu>
      <CloneToServerDialog
        target={cloneTarget}
        onOpenChange={handleCloneOpenChange}
        onCloned={select}
      />
    </>
  )
}
