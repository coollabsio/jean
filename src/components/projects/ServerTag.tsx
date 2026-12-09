import { Monitor, Server } from '@/components/icons/reicon'
import { cn } from '@/lib/utils'
import type { Project } from '@/types/projects'
import { LOCAL_SERVER_ID } from '@/types/server-resource'
import { projectServerId } from './server-filter'

/** The name of the Jean server a project lives on. */
export function serverTagName(project: Project): string {
  return projectServerId(project) === LOCAL_SERVER_ID
    ? 'Local'
    : (project.serverName ?? 'Remote')
}

/**
 * The Jean server a project lives on: its name, or only an icon when
 * iconOnly (compact rows have no room for text).
 */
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
  const name = serverTagName(project)
  const Icon = isLocal ? Monitor : Server
  return (
    <span
      className={cn(
        'flex shrink-0 items-center gap-1 text-muted-foreground',
        className
      )}
      title={name}
    >
      {iconOnly ? (
        <>
          <Icon aria-hidden="true" className="size-3 shrink-0" />
          <span className="sr-only">{name}</span>
        </>
      ) : (
        <span className="max-w-24 truncate">{name}</span>
      )}
    </span>
  )
}
