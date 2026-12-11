import { useMemo } from 'react'
import { useQueries } from '@tanstack/react-query'
import { isNativeApp } from '@/lib/environment'
import { normalizeRepoKey, stripUrlCredentials } from '@/lib/repo-key'
import {
  showsServerData,
  useServerConnectionSnapshots,
  type ServerConnectionSnapshot,
  type ServerConnectionStatus,
} from '@/lib/server-connections'
import { useLocalDashboardEnabled } from '@/lib/remote-connections'
import { invokeForServer } from '@/lib/transport'
import { useProjects } from '@/services/projects'
import { isFolder, isServerProject, type Project } from '@/types/projects'
import { LOCAL_SERVER_ID, type ServerId } from '@/types/server-resource'

export const CROSS_SERVER_CAPABILITY = 'cross_server_worktrees'
export const ENV_FILES_CAPABILITY = 'project_env_files'

/** Online copy of the repo that env files can be copied from after a clone. */
export interface EnvFileSource {
  serverId: string
  serverName: string
  projectId: string
}

export type ProjectServerTarget =
  | {
      kind: 'existing'
      serverId: string
      serverName: string
      online: boolean
      isLocal: boolean
      projectId: string
      path: string
      canStartPrompt: boolean
    }
  | {
      kind: 'clone'
      serverId: string
      serverName: string
      cloneUrl: string
      repoName: string
      /** Null when no online copy (or this server) can copy env files. */
      envSource: EnvFileSource | null
    }
  | {
      /** The local server while the local dashboard is off: listed, not selectable. */
      kind: 'turned-off'
      serverId: string
      serverName: string
    }

/** Raw project id -> origin URL, as returned by `get_project_origin_urls`. */
export type OriginUrls = Record<string, string>

export interface TargetServer {
  serverId: ServerId
  name: string
  status: ServerConnectionStatus
  /** Server answers `get_project_origin_urls` and accepts single-target prompts. */
  capable: boolean
  /** Server answers the `*_project_env_files` commands. */
  envFiles: boolean
  /** Local server with the local dashboard off: shown, but never a target. */
  turnedOff: boolean
}

export interface ProjectServerTargetsInput {
  sourceProjectId: string
  projects: Project[]
  servers: TargetServer[]
  /** Live or last-known origin URLs per server. */
  originUrls: ReadonlyMap<ServerId, OriginUrls>
}

const ORIGIN_CACHE_PREFIX = 'jean-server-origin-urls:'
const REMEMBERED_SERVERS_KEY = 'jean-run-on-servers-v1'
const ORIGIN_URLS_STALE_TIME = 5 * 60 * 1000

export const projectOriginUrlsQueryKey = (serverId: ServerId) =>
  ['project-origin-urls', serverId] as const

function isOnline(status: ServerConnectionStatus): boolean {
  return status === 'local' || status === 'online'
}

function projectServerId(project: Project): ServerId {
  return project.serverId ?? LOCAL_SERVER_ID
}

function rawProjectId(project: Project): string {
  return project.resourceId ?? project.id
}

function compareServers(
  a: { serverId: string; serverName: string },
  b: { serverId: string; serverName: string }
): number {
  const aLocal = a.serverId === LOCAL_SERVER_ID
  const bLocal = b.serverId === LOCAL_SERVER_ID
  if (aLocal !== bLocal) return aLocal ? -1 : 1
  return a.serverName.localeCompare(b.serverName)
}

/**
 * Every server the source project's repository can run on: servers that
 * already have a project with the same normalized origin, then online
 * capable servers that could clone it. Empty when fewer than two targets.
 */
export function buildProjectServerTargets({
  sourceProjectId,
  projects,
  servers,
  originUrls,
}: ProjectServerTargetsInput): {
  targets: ProjectServerTarget[]
  repoKey: string | null
} {
  const source = projects.find(project => project.id === sourceProjectId)
  if (!source) return { targets: [], repoKey: null }
  const sourceServerId = projectServerId(source)
  const sourceOrigin = originUrls.get(sourceServerId)?.[rawProjectId(source)]
  const repoKey = sourceOrigin ? normalizeRepoKey(sourceOrigin) : null
  if (!sourceOrigin || !repoKey) return { targets: [], repoKey }

  const activeServers = servers.filter(server => !server.turnedOff)
  const serverById = new Map(
    activeServers.map(server => [server.serverId, server])
  )
  const existing: Extract<ProjectServerTarget, { kind: 'existing' }>[] = []
  for (const project of projects) {
    if (isFolder(project) || isServerProject(project)) continue
    const serverId = projectServerId(project)
    const server = serverById.get(serverId)
    if (!server) continue
    const origin = originUrls.get(serverId)?.[rawProjectId(project)]
    if (!origin || normalizeRepoKey(origin) !== repoKey) continue
    existing.push({
      kind: 'existing',
      serverId,
      serverName: project.serverName ?? server.name,
      online: isOnline(server.status) && !project.offline,
      isLocal: serverId === LOCAL_SERVER_ID,
      projectId: project.id,
      path: project.path,
      canStartPrompt: server.capable,
    })
  }
  existing.sort((a, b) => {
    if (a.projectId === sourceProjectId) return -1
    if (b.projectId === sourceProjectId) return 1
    const aSource = a.serverId === sourceServerId
    const bSource = b.serverId === sourceServerId
    if (aSource !== bSource) return aSource ? -1 : 1
    return compareServers(a, b) || a.path.localeCompare(b.path)
  })

  const envCopy = existing.find(
    target => target.online && serverById.get(target.serverId)?.envFiles
  )
  const envSource: EnvFileSource | null = envCopy
    ? {
        serverId: envCopy.serverId,
        serverName: envCopy.serverName,
        projectId: envCopy.projectId,
      }
    : null

  const serversWithProject = new Set(existing.map(target => target.serverId))
  const repoName = repoKey.slice(repoKey.lastIndexOf('/') + 1)
  const cloneUrl = stripUrlCredentials(sourceOrigin)
  const clones: ProjectServerTarget[] = activeServers
    .filter(
      server =>
        isOnline(server.status) &&
        server.capable &&
        !serversWithProject.has(server.serverId)
    )
    .map(server => ({
      kind: 'clone' as const,
      serverId: server.serverId,
      serverName: server.name,
      cloneUrl,
      repoName,
      envSource: server.envFiles ? envSource : null,
    }))
    .sort(compareServers)

  const targets = [...existing, ...clones]
  if (targets.length < 2) return { targets: [], repoKey }
  // Turned-off servers explain themselves in the menu, but they do not make
  // the menu show: they are not a choice.
  const turnedOff: ProjectServerTarget[] = servers
    .filter(server => server.turnedOff)
    .map(server => ({
      kind: 'turned-off' as const,
      serverId: server.serverId,
      serverName: server.name,
    }))
  return { targets: [...targets, ...turnedOff], repoKey }
}

function readStorage(key: string): string | null {
  try {
    return window.localStorage.getItem(key)
  } catch {
    return null
  }
}

function writeStorage(key: string, value: string): void {
  try {
    window.localStorage.setItem(key, value)
  } catch {
    // Continue without persistence when browser storage is unavailable.
  }
}

function readJsonRecord(key: string): Record<string, string> {
  try {
    const value = JSON.parse(readStorage(key) ?? '{}')
    return value && typeof value === 'object' && !Array.isArray(value)
      ? (value as Record<string, string>)
      : {}
  } catch {
    return {}
  }
}

export function loadCachedOriginUrls(serverId: ServerId): OriginUrls | null {
  const raw = readStorage(`${ORIGIN_CACHE_PREFIX}${serverId}`)
  return raw ? readJsonRecord(`${ORIGIN_CACHE_PREFIX}${serverId}`) : null
}

function saveCachedOriginUrls(serverId: ServerId, urls: OriginUrls): void {
  // Credentials never need to sit in storage; matching ignores them.
  const safe = Object.fromEntries(
    Object.entries(urls).map(([id, url]) => [id, stripUrlCredentials(url)])
  )
  writeStorage(`${ORIGIN_CACHE_PREFIX}${serverId}`, JSON.stringify(safe))
}

export function getRememberedServerForRepo(repoKey: string): string | null {
  return readJsonRecord(REMEMBERED_SERVERS_KEY)[repoKey] ?? null
}

export function rememberServerForRepo(repoKey: string, serverId: string): void {
  const remembered = readJsonRecord(REMEMBERED_SERVERS_KEY)
  if (remembered[repoKey] === serverId) return
  writeStorage(
    REMEMBERED_SERVERS_KEY,
    JSON.stringify({ ...remembered, [repoKey]: serverId })
  )
}

/** Remembered server when it has an online copy of the repo, else the source. */
export function resolveDefaultTargetProjectId(
  targets: ProjectServerTarget[],
  sourceProjectId: string,
  repoKey: string | null
): string {
  const remembered = repoKey ? getRememberedServerForRepo(repoKey) : null
  if (!remembered) return sourceProjectId
  const match = targets.find(
    target =>
      target.kind === 'existing' &&
      target.online &&
      target.serverId === remembered
  )
  return match?.kind === 'existing' ? match.projectId : sourceProjectId
}

/**
 * Servers for the menu. With the local dashboard off, the user does not use
 * the local server: it stays listed as turned off, but it is not a target.
 */
export function targetServersFromSnapshots(
  snapshots: Iterable<ServerConnectionSnapshot>,
  localDashboardEnabled: boolean
): TargetServer[] {
  return [...snapshots].map(snapshot => ({
    serverId: snapshot.serverId,
    name: snapshot.name,
    // A reconnecting server keeps its place in the canvas and menus.
    status:
      snapshot.status === 'connecting' && showsServerData(snapshot)
        ? 'online'
        : snapshot.status,
    // The local backend is this build, so it always has the command.
    capable:
      snapshot.status === 'local' ||
      (snapshot.capabilities[CROSS_SERVER_CAPABILITY] ?? 0) >= 1,
    envFiles:
      snapshot.status === 'local' ||
      (snapshot.capabilities[ENV_FILES_CAPABILITY] ?? 0) >= 1,
    turnedOff: snapshot.status === 'local' && !localDashboardEnabled,
  }))
}

/** Live or last-known origin URLs of every connected server. */
function useServerOriginUrls(enabled: boolean): {
  servers: TargetServer[]
  originUrls: ReadonlyMap<ServerId, OriginUrls>
} {
  const snapshots = useServerConnectionSnapshots()
  const localDashboardEnabled = useLocalDashboardEnabled()

  const servers = useMemo<TargetServer[]>(
    () => targetServersFromSnapshots(snapshots.values(), localDashboardEnabled),
    [snapshots, localDashboardEnabled]
  )

  const originQueries = useQueries({
    queries: servers.map(server => ({
      queryKey: projectOriginUrlsQueryKey(server.serverId),
      queryFn: async (): Promise<OriginUrls> => {
        const urls = await invokeForServer<OriginUrls>(
          server.serverId,
          'get_project_origin_urls'
        )
        saveCachedOriginUrls(server.serverId, urls ?? {})
        return urls ?? {}
      },
      enabled:
        enabled &&
        server.capable &&
        !server.turnedOff &&
        isOnline(server.status),
      staleTime: ORIGIN_URLS_STALE_TIME,
      retry: false,
    })),
  })
  const originDataKey = originQueries
    .map(query => query.dataUpdatedAt)
    .join('|')

  const originUrls = useMemo(() => {
    const urlsByServer = new Map<ServerId, OriginUrls>()
    if (!enabled) return urlsByServer
    servers.forEach((server, index) => {
      const urls =
        originQueries[index]?.data ?? loadCachedOriginUrls(server.serverId)
      if (urls) urlsByServer.set(server.serverId, urls)
    })
    return urlsByServer
    // originQueries is a new array each render; originDataKey tracks its data.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [enabled, servers, originDataKey])

  return { servers, originUrls }
}

export function useProjectServerTargets(sourceProjectId: string | null): {
  targets: ProjectServerTarget[]
  repoKey: string | null
} {
  const enabled = isNativeApp() && sourceProjectId !== null
  const { data: projects } = useProjects()
  const { servers, originUrls } = useServerOriginUrls(enabled)

  return useMemo(() => {
    if (!enabled || !sourceProjectId || !projects) {
      return { targets: [], repoKey: null }
    }
    return buildProjectServerTargets({
      sourceProjectId,
      projects,
      servers,
      originUrls,
    })
  }, [enabled, sourceProjectId, projects, servers, originUrls])
}

/**
 * Repo key (normalized origin) of each project, by project ID. Copies of one
 * repository on several Jean servers share a key. Native app only.
 */
export function useProjectRepoKeys(
  projects: Project[],
  enabled: boolean
): ReadonlyMap<string, string> {
  const active = isNativeApp() && enabled
  const { originUrls } = useServerOriginUrls(active)
  return useMemo(() => {
    const keys = new Map<string, string>()
    if (!active) return keys
    for (const project of projects) {
      if (isFolder(project) || isServerProject(project)) continue
      const origin = originUrls.get(projectServerId(project))?.[
        rawProjectId(project)
      ]
      const repoKey = origin ? normalizeRepoKey(origin) : null
      if (repoKey) keys.set(project.id, repoKey)
    }
    return keys
  }, [active, projects, originUrls])
}
