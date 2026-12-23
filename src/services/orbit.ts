import {
  useInfiniteQuery,
  useMutation,
  useQuery,
  useQueryClient,
} from '@tanstack/react-query'
import { toast } from 'sonner'
import { invoke } from '@/lib/transport'
import { logger } from '@/lib/logger'
import type {
  LoadedOrbitTaskContext,
  OrbitProject,
  OrbitTask,
  OrbitTaskDetail,
  OrbitTaskPage,
  OrbitWorkspace,
} from '@/types/orbit'
import type { AppPreferences } from '@/types/preferences'
import type { OrbitProjectSettings, Project } from '@/types/projects'
import { invalidateProjectLists, isTauri } from './projects'

export const orbitQueryKeys = {
  all: ['orbit'] as const,
  tasks: (projectId: string) =>
    [...orbitQueryKeys.all, 'tasks', projectId] as const,
  search: (projectId: string, query: string) =>
    [...orbitQueryKeys.all, 'search', projectId, query] as const,
  task: (projectId: string, taskId: string) =>
    [...orbitQueryKeys.all, 'task', projectId, taskId] as const,
  loadedContexts: (sessionId: string) =>
    [...orbitQueryKeys.all, 'loaded-contexts', sessionId] as const,
  workspaces: (projectId: string) =>
    [...orbitQueryKeys.all, 'workspaces', projectId] as const,
  projects: (projectId: string, workspaceId: string) =>
    [...orbitQueryKeys.all, 'projects', projectId, workspaceId] as const,
}

/** Orbit tasks loaded as context into a session (and its worktree) */
export function useLoadedOrbitTaskContexts(
  sessionId: string | null,
  worktreeId: string | null,
  projectId: string | null,
  options?: { enabled?: boolean }
) {
  return useQuery({
    queryKey: orbitQueryKeys.loadedContexts(sessionId ?? ''),
    queryFn: async (): Promise<LoadedOrbitTaskContext[]> => {
      if (!isTauri() || !sessionId || !projectId) return []
      try {
        return await invoke<LoadedOrbitTaskContext[]>(
          'list_loaded_orbit_task_contexts',
          { sessionId, worktreeId, projectId }
        )
      } catch (error) {
        logger.error('Failed to load Orbit contexts', { error, sessionId })
        return []
      }
    },
    enabled: (options?.enabled ?? true) && !!sessionId && !!projectId,
    staleTime: 1000 * 60 * 2,
    gcTime: 1000 * 60 * 10,
    retry: 1,
  })
}

/** Fetch a task with all its comments, by task UUID or identifier ("ENG-12") */
export function getOrbitTask(
  projectId: string,
  taskId: string
): Promise<OrbitTaskDetail> {
  return invoke<OrbitTaskDetail>('get_orbit_task', { projectId, taskId })
}

/** Filter tasks by identifier, title, or description (client-side) */
export function filterOrbitTasks(
  tasks: OrbitTask[],
  query: string
): OrbitTask[] {
  const q = query.trim().toLowerCase()
  if (!q) return tasks
  return tasks.filter(
    task =>
      task.identifier.toLowerCase().includes(q) ||
      task.title.toLowerCase().includes(q) ||
      !!task.description?.toLowerCase().includes(q)
  )
}

type OrbitTokenPreferences =
  | (Pick<AppPreferences, 'orbit_api_token'> & {
      orbit_api_token_configured?: boolean
    })
  | null
  | undefined

/**
 * True when a global Orbit API token is set. Remote server preferences redact
 * the token and send `orbit_api_token_configured` instead.
 */
export function hasGlobalOrbitToken(preferences: OrbitTokenPreferences) {
  return (
    !!preferences?.orbit_api_token?.trim() ||
    preferences?.orbit_api_token_configured === true
  )
}

/**
 * True when an Orbit API token is set for a project, in the project or the
 * global settings. The workspace comes from the token, so no other field is
 * required.
 */
export function hasOrbitAccess(
  project: Pick<Project, 'orbit'> | null | undefined,
  preferences: OrbitTokenPreferences
): boolean {
  if (!project) return false
  return !!project.orbit?.api_token?.trim() || hasGlobalOrbitToken(preferences)
}

/** A missing, invalid, or unauthorized Orbit API token */
export function isOrbitAuthError(error: unknown): boolean {
  if (!error) return false
  const message = (
    error instanceof Error ? error.message : String(error)
  ).toLowerCase()
  return (
    message.includes('no orbit api token') ||
    message.includes('orbit api token is invalid') ||
    message.includes('orbit api token has no access')
  )
}

/**
 * Open tasks of the Orbit projects selected for a Jean project, newest
 * updated first, 50 per page. Missing or invalid settings surface as errors
 * so the UI can show OrbitAuthError.
 */
export function useOrbitTasks(
  projectId: string | null,
  options?: { enabled?: boolean }
) {
  return useInfiniteQuery({
    queryKey: orbitQueryKeys.tasks(projectId ?? ''),
    queryFn: async ({ pageParam }): Promise<OrbitTaskPage> => {
      if (!projectId) return { items: [], nextCursor: null }
      try {
        return await invoke<OrbitTaskPage>('list_orbit_tasks', {
          projectId,
          cursor: pageParam,
        })
      } catch (error) {
        logger.error('Failed to load Orbit tasks', { error, projectId })
        throw error
      }
    },
    initialPageParam: null as string | null,
    getNextPageParam: lastPage => lastPage.nextCursor ?? undefined,
    select: data => data.pages.flatMap(page => page.items),
    enabled: (options?.enabled ?? true) && !!projectId,
    staleTime: 1000 * 60 * 2,
    gcTime: 1000 * 60 * 10,
    retry: 1,
  })
}

/** Server-side Orbit search (open and closed tasks) */
export function useSearchOrbitTasks(
  projectId: string | null,
  query: string,
  options?: { enabled?: boolean }
) {
  return useQuery({
    queryKey: orbitQueryKeys.search(projectId ?? '', query),
    queryFn: async (): Promise<OrbitTask[]> => {
      if (!projectId || !query.trim()) return []
      try {
        return await invoke<OrbitTask[]>('search_orbit_tasks', {
          projectId,
          query,
        })
      } catch (error) {
        logger.error('Failed to search Orbit tasks', { error, projectId })
        throw error
      }
    },
    enabled: (options?.enabled ?? true) && !!projectId && !!query.trim(),
    staleTime: 1000 * 60,
    gcTime: 1000 * 60 * 5,
    retry: 1,
  })
}

/** Workspaces the configured token can use */
export function useOrbitWorkspaces(
  projectId: string | null,
  options?: { enabled?: boolean }
) {
  return useQuery({
    queryKey: orbitQueryKeys.workspaces(projectId ?? ''),
    queryFn: async (): Promise<OrbitWorkspace[]> => {
      if (!projectId) return []
      return invoke<OrbitWorkspace[]>('list_orbit_workspaces', { projectId })
    },
    enabled: (options?.enabled ?? true) && !!projectId,
    staleTime: 1000 * 60 * 5,
    gcTime: 1000 * 60 * 30,
    retry: 0,
  })
}

/**
 * Projects of an Orbit workspace that the token can use. An empty
 * `workspaceId` uses the configured (or the token's) workspace.
 */
export function useOrbitProjects(
  projectId: string | null,
  workspaceId: string,
  options?: { enabled?: boolean }
) {
  return useQuery({
    queryKey: orbitQueryKeys.projects(projectId ?? '', workspaceId),
    queryFn: async (): Promise<OrbitProject[]> => {
      if (!projectId) return []
      return invoke<OrbitProject[]>('list_orbit_projects', {
        projectId,
        workspaceId: workspaceId || undefined,
      })
    },
    enabled: (options?.enabled ?? true) && !!projectId,
    staleTime: 1000 * 60 * 5,
    gcTime: 1000 * 60 * 30,
    retry: 0,
  })
}

/** Replace the per-project Orbit settings */
export function useUpdateProjectOrbitSettings() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: ({
      projectId,
      settings,
    }: {
      projectId: string
      settings: OrbitProjectSettings
    }) =>
      invoke<Project>('update_project_orbit_settings', {
        projectId,
        settings,
      }),
    // Stay pending until the project list refetches: the next save spreads
    // the cached settings, so a stale cache would drop this save's changes.
    onSuccess: async () => {
      void queryClient.invalidateQueries({ queryKey: orbitQueryKeys.all })
      await invalidateProjectLists(queryClient)
    },
    onError: error => {
      toast.error('Failed to save Orbit settings', {
        description: error instanceof Error ? error.message : String(error),
      })
    },
  })
}
