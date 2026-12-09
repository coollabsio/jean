import { Monitor, Server } from '@/components/icons/reicon'
import { cn } from '@/lib/utils'
import type { Project } from '@/types/projects'
import { LOCAL_SERVER_ID } from '@/types/server-resource'
import { projectServerId } from './server-filter'

/** The Jean server a project lives on: an icon, and the name unless iconOnly. */
export function ServerTag({
  project,
  iconOnly = false,
  className,
}: {
  project: Project
  iconOnly?: boolean
  className?: string
}) {
  const isLocal = projectServerId(project) === LOCAL_SERVER_ID
  const name = isLocal ? 'Local' : (project.serverName ?? 'Remote')
  const Icon = isLocal ? Monitor : Server
  return (
    <span
      className={cn(
        'flex shrink-0 items-center gap-1 text-muted-foreground',
        className
      )}
      title={iconOnly ? name : undefined}
    >
      <Icon aria-hidden="true" className="size-3 shrink-0" />
      {iconOnly ? (
        <span className="sr-only">{name}</span>
      ) : (
        <span className="max-w-24 truncate">{name}</span>
      )}
    </span>
  )
}
