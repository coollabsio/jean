import type { Project } from '@/types/projects'
import { LOCAL_SERVER_ID } from '@/types/server-resource'

export const ALL_SERVERS = 'all'

export function projectServerId(project: Project): string {
  return project.serverId ?? LOCAL_SERVER_ID
}

export function filterProjectsByServer(
  projects: Project[],
  serverId: string
): Project[] {
  if (serverId === ALL_SERVERS) return projects
  return projects.filter(project => projectServerId(project) === serverId)
}

/** True when the projects come from more than one Jean server. */
export function spansMultipleServers(projects: Iterable<Project>): boolean {
  let first: string | null = null
  for (const project of projects) {
    const serverId = projectServerId(project)
    if (first === null) first = serverId
    else if (serverId !== first) return true
  }
  return false
}
