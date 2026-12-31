import { useCallback, useEffect, useRef } from 'react'
import { useQueryClient, type QueryClient } from '@tanstack/react-query'
import { toast } from 'sonner'
import type { ProjectCopies } from '@/components/command-palette/project-copies'
import { invokeForServer } from '@/lib/transport'
import type { MultiServerProject } from '@/services/multi-server-projects'
import { getRememberedServerForRepo } from '@/services/project-server-targets'
import { invalidateProjectLists, projectsQueryKeys } from '@/services/projects'
import { useProjectsStore } from '@/store/projects-store'
import type { Project } from '@/types/projects'
import { LOCAL_SERVER_ID } from '@/types/server-resource'

/*
 * The projects of the Issues & PRs view are shared: each Jean server saves
 * `github_view_added_at` on its own projects. All online copies of a
 * repository are marked, because a phone may not see the copy on the desktop.
 *
 * `githubViewProjectIds` is the list of this device only. Older versions used
 * it for everything; now it holds only repositories whose servers all predate
 * `set_project_github_view`.
 */

const serverIdOf = (project: Project) => project.serverId ?? LOCAL_SERVER_ID

const isUnknownCommand = (error: unknown) =>
  String(error).includes('Unknown command')

/** When the repository was added, or null when it is not in the view. */
function addedAtOf({ copies }: ProjectCopies, deviceIds: string[]) {
  const times = copies.flatMap(copy => copy.github_view_added_at ?? [])
  if (times.length > 0) return Math.min(...times)
  // Repositories of old servers come last, in the order they were added.
  const index = deviceIds.findIndex(id => copies.some(copy => copy.id === id))
  return index < 0 ? null : Number.MAX_SAFE_INTEGER - deviceIds.length + index
}

/**
 * The copy that gets the sessions: the online one on the server last chosen in
 * "Run on", else the copy that was used last.
 */
function copyToShow({ copies, primary, repoKey }: ProjectCopies): Project {
  const remembered = repoKey && getRememberedServerForRepo(repoKey)
  return (
    copies.find(copy => !copy.offline && serverIdOf(copy) === remembered) ??
    primary
  )
}

/** One project for each repository of the view, in the order they were added. */
export function githubViewProjects(
  repos: ProjectCopies[],
  deviceIds: string[]
): Project[] {
  return repos
    .flatMap(repo => {
      const addedAt = addedAtOf(repo, deviceIds)
      return addedAt === null ? [] : { project: copyToShow(repo), addedAt }
    })
    .sort((a, b) => a.addedAt - b.addedAt)
    .map(({ project }) => project)
}

/** Shows the change before the servers answer. */
async function patchProjectLists(
  queryClient: QueryClient,
  ids: string[],
  addedAt: number | undefined
) {
  const list = { queryKey: projectsQueryKeys.list() }
  const remote = { queryKey: ['multi-server', 'projects'] }
  await Promise.all([
    queryClient.cancelQueries(list),
    queryClient.cancelQueries(remote),
  ])
  queryClient.setQueriesData<Project[]>(list, old =>
    old?.map(project =>
      ids.includes(project.id)
        ? { ...project, github_view_added_at: addedAt }
        : project
    )
  )
  queryClient.setQueriesData<MultiServerProject[]>(remote, old =>
    old?.map(project =>
      ids.includes(project.key)
        ? { ...project, github_view_added_at: addedAt }
        : project
    )
  )
}

/** Saves the change on the servers of the copies. Returns the real failures. */
async function saveCopies(
  queryClient: QueryClient,
  repo: ProjectCopies,
  added: boolean
): Promise<unknown[]> {
  const addedAt = added ? (addedAtOf(repo, []) ?? Date.now()) : undefined
  const copies = repo.copies.filter(copy =>
    added ? !copy.offline : copy.github_view_added_at !== undefined
  )
  if (added && copies.length === 0) return ['The server is offline']
  await patchProjectLists(
    queryClient,
    copies.map(copy => copy.id),
    addedAt
  )
  const results = await Promise.allSettled(
    copies.map(copy =>
      invokeForServer(serverIdOf(copy), 'set_project_github_view', {
        projectId: copy.resourceId ?? copy.id,
        addedAt: addedAt ?? null,
      })
    )
  )
  const errors = results.flatMap(result =>
    result.status === 'rejected' ? [result.reason as unknown] : []
  )

  const store = useProjectsStore.getState()
  const others = store.githubViewProjectIds.filter(
    id => !repo.copies.some(copy => copy.id === id)
  )
  if (!added || errors.length < copies.length) {
    store.setGitHubViewProjectIds(others)
  } else if (errors.every(isUnknownCommand)) {
    store.setGitHubViewProjectIds([...others, copyToShow(repo).id])
  }
  void invalidateProjectLists(queryClient)
  return errors.filter(error => !isUnknownCommand(error))
}

/** Adds a repository to the view on all its servers, or removes it. */
export function useSetGitHubViewRepo() {
  const queryClient = useQueryClient()
  return useCallback(
    async (repo: ProjectCopies, added: boolean) => {
      const errors = await saveCopies(queryClient, repo, added)
      if (errors.length === 0) return
      toast.error(
        `Failed to ${added ? 'add' : 'remove'} ${repo.primary.name} on every server`,
        { description: String(errors[0]) }
      )
    },
    [queryClient]
  )
}

/** Moves the list that older versions kept on this device to the servers. */
export function useShareDeviceProjects(
  repos: ProjectCopies[],
  enabled: boolean
) {
  const queryClient = useQueryClient()
  const deviceIds = useProjectsStore(state => state.githubViewProjectIds)
  const triedIds = useRef(new Set<string>())
  useEffect(() => {
    if (!enabled) {
      triedIds.current.clear()
      return
    }
    const pending = repos.filter(({ copies }) =>
      copies.some(
        copy =>
          !copy.offline &&
          deviceIds.includes(copy.id) &&
          !triedIds.current.has(copy.id)
      )
    )
    if (pending.length === 0) return
    for (const { copies } of pending) {
      for (const copy of copies) triedIds.current.add(copy.id)
    }
    void (async () => {
      // One by one, so the projects keep their order.
      for (const repo of pending) {
        // react-doctor-disable-next-line react-doctor/async-await-in-loop -- ordered writes
        await saveCopies(queryClient, repo, true)
      }
    })()
  }, [deviceIds, enabled, queryClient, repos])
}
