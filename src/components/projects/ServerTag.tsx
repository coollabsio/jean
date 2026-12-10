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

/** The name of the Jean server a project lives on, as a tag. */
export function ServerTag({
  project,
  className,
}: {
  project: Project
  className?: string
}) {
  const name = serverTagName(project)
  return (
    <span
      className={cn(
        'flex shrink-0 items-center gap-1 text-muted-foreground',
        className
      )}
      title={name}
    >
      <span className="max-w-24 truncate">{name}</span>
    </span>
  )
}
