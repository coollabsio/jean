import { useMemo } from 'react'
import { useQuery } from '@tanstack/react-query'
import { invoke, invokeForOptionalServer } from '@/lib/transport'
import { isTauri } from '@/services/projects'
import { queryClient } from '@/lib/query-client'
import type {
  McpServerInfo,
  McpHealthResult,
  McpHealthStatus,
} from '@/types/chat'
import type { CliBackend } from '@/types/preferences'

/** Query key prefix for MCP server queries */
export const MCP_SERVERS_KEY = 'mcp-servers'

/**
 * Invalidate MCP server queries so they are re-fetched from disk.
 * If worktreePath is provided, only that specific query is invalidated.
 * Otherwise all mcp-servers queries are invalidated.
 */
export function invalidateMcpServers(
  worktreePath?: string | null,
  backend?: CliBackend
) {
  if (worktreePath && backend) {
    queryClient.invalidateQueries({
      queryKey: [MCP_SERVERS_KEY, worktreePath, backend],
    })
  } else if (worktreePath) {
    queryClient.invalidateQueries({
      queryKey: [MCP_SERVERS_KEY, worktreePath],
    })
  } else {
    queryClient.invalidateQueries({ queryKey: [MCP_SERVERS_KEY] })
  }
}

/** Invalidate all MCP server queries for all given backends */
export function invalidateAllMcpServers(
  worktreePath?: string | null,
  backends?: CliBackend[]
) {
  if (backends && worktreePath) {
    for (const b of backends) {
      invalidateMcpServers(worktreePath, b)
    }
  } else {
    queryClient.invalidateQueries({ queryKey: [MCP_SERVERS_KEY] })
  }
}

/**
 * Fetch available MCP servers for the given backend.
 * Reads from backend-specific config files:
 * - Claude:   ~/.claude.json + .mcp.json
 * - Codex:    ~/.codex/config.toml + .codex/config.toml
 * - OpenCode: ~/.config/opencode/opencode.json + opencode.json
 * - Cursor:   ~/.cursor/mcp.json + .cursor/mcp.json
 * - Grok:     ~/.grok/config.toml + project .grok/config.toml (+ Claude/Cursor/.mcp.json compat)
 * - Kimi:     ~/.kimi-code/mcp.json + project .kimi-code/mcp.json
 * - Antigravity:   ~/.gemini/config/mcp_config.json + project .agents/mcp_config.json
 * - Muse:     ~/.config/muse/settings.json `mcp_servers`
 */
export function useMcpServers(
  worktreePath: string | null | undefined,
  backend: CliBackend = 'claude',
  serverId = 'local'
) {
  return useQuery({
    queryKey: [MCP_SERVERS_KEY, worktreePath ?? '', backend, serverId],
    queryFn: async () => {
      if (!isTauri()) return []
      return invokeForOptionalServer<McpServerInfo[]>(
        serverId,
        'get_mcp_servers',
        {
          backend,
          worktreePath: worktreePath ?? null,
        }
      )
    },
    enabled: isTauri(),
    staleTime: 1000 * 60 * 5, // 5 min cache
  })
}

/**
 * Fetch MCP servers from ALL installed backends and merge results.
 * Each server has a `backend` field indicating which backend it belongs to.
 */
export function useAllBackendsMcpServers(
  worktreePath: string | null | undefined,
  installedBackends: CliBackend[],
  serverId?: string
) {
  const claude = useMcpServers(worktreePath, 'claude', serverId)
  const codex = useMcpServers(worktreePath, 'codex', serverId)
  const opencode = useMcpServers(worktreePath, 'opencode', serverId)
  const cursor = useMcpServers(worktreePath, 'cursor', serverId)
  const grok = useMcpServers(worktreePath, 'grok', serverId)
  const kimi = useMcpServers(worktreePath, 'kimi', serverId)
  const devin = useMcpServers(worktreePath, 'devin', serverId)
  const antigravity = useMcpServers(worktreePath, 'antigravity', serverId)
  const muse = useMcpServers(worktreePath, 'muse', serverId)

  const has = useMemo(() => new Set(installedBackends), [installedBackends])

  const servers = useMemo(() => {
    const result: McpServerInfo[] = []
    if (has.has('claude') && claude.data) result.push(...claude.data)
    if (has.has('codex') && codex.data) result.push(...codex.data)
    if (has.has('opencode') && opencode.data) result.push(...opencode.data)
    if (has.has('cursor') && cursor.data) result.push(...cursor.data)
    if (has.has('grok') && grok.data) result.push(...grok.data)
    if (has.has('kimi') && kimi.data) result.push(...kimi.data)
    if (has.has('devin') && devin.data) result.push(...devin.data)
    if (has.has('antigravity') && antigravity.data)
      result.push(...antigravity.data)
    if (has.has('muse') && muse.data) result.push(...muse.data)
    return result
  }, [
    has,
    claude.data,
    codex.data,
    cursor.data,
    antigravity.data,
    grok.data,
    kimi.data,
    muse.data,
    devin.data,
    opencode.data,
  ])

  const isLoading =
    (has.has('claude') && claude.isLoading) ||
    (has.has('codex') && codex.isLoading) ||
    (has.has('opencode') && opencode.isLoading) ||
    (has.has('cursor') && cursor.isLoading) ||
    (has.has('grok') && grok.isLoading) ||
    (has.has('kimi') && kimi.isLoading) ||
    (has.has('antigravity') && antigravity.isLoading) ||
    (has.has('muse') && muse.isLoading) ||
    (has.has('devin') && devin.isLoading)

  return { data: servers, isLoading }
}

/** Query key for MCP health check */
export const MCP_HEALTH_KEY = 'mcp-health'

/**
 * Check health status of all MCP servers via the backend's CLI.
 * Manual trigger only (enabled: false) — call refetch() to run.
 * Results are cached for 30s to avoid redundant health checks.
 */
export function useMcpHealthCheck(
  backend: CliBackend = 'claude',
  worktreePath?: string | null,
  serverId = 'local'
) {
  return useQuery({
    queryKey: [MCP_HEALTH_KEY, backend, worktreePath ?? '', serverId],
    queryFn: async () => {
      if (!isTauri()) return { statuses: {} } as McpHealthResult
      return invokeForOptionalServer<McpHealthResult>(
        serverId,
        'check_mcp_health',
        {
          backend,
          worktreePath: worktreePath ?? null,
        }
      )
    },
    enabled: false,
    staleTime: 30_000,
    retry: 1,
  })
}

/**
 * Check health across ALL installed backends, merging statuses.
 * Returns merged statuses and a combined refetch function.
 */
export function useAllBackendsMcpHealth(
  installedBackends: CliBackend[],
  worktreePath?: string | null,
  serverId?: string
) {
  const claude = useMcpHealthCheck('claude', worktreePath, serverId)
  const codex = useMcpHealthCheck('codex', worktreePath, serverId)
  const opencode = useMcpHealthCheck('opencode', worktreePath, serverId)
  const cursor = useMcpHealthCheck('cursor', worktreePath, serverId)
  const grok = useMcpHealthCheck('grok', worktreePath, serverId)
  const kimi = useMcpHealthCheck('kimi', worktreePath, serverId)
  const devin = useMcpHealthCheck('devin', worktreePath, serverId)
  const antigravity = useMcpHealthCheck('antigravity', worktreePath, serverId)
  const muse = useMcpHealthCheck('muse', worktreePath, serverId)

  const has = useMemo(() => new Set(installedBackends), [installedBackends])

  const statuses = useMemo(() => {
    const merged: Record<string, McpHealthStatus> = {}
    const entries: [CliBackend, typeof claude.data][] = [
      ['claude', claude.data],
      ['codex', codex.data],
      ['opencode', opencode.data],
      ['cursor', cursor.data],
      ['grok', grok.data],
      ['kimi', kimi.data],
      ['devin', devin.data],
      ['antigravity', antigravity.data],
      ['muse', muse.data],
    ]
    for (const [backend, data] of entries) {
      if (has.has(backend) && data?.statuses) {
        for (const [name, status] of Object.entries(data.statuses)) {
          merged[mcpKey(backend, name)] = status
        }
      }
    }
    return merged
  }, [
    has,
    claude.data,
    codex.data,
    cursor.data,
    antigravity.data,
    grok.data,
    kimi.data,
    muse.data,
    devin.data,
    opencode.data,
  ])

  const isFetching =
    (has.has('claude') && claude.isFetching) ||
    (has.has('codex') && codex.isFetching) ||
    (has.has('opencode') && opencode.isFetching) ||
    (has.has('cursor') && cursor.isFetching) ||
    (has.has('grok') && grok.isFetching) ||
    (has.has('kimi') && kimi.isFetching) ||
    (has.has('antigravity') && antigravity.isFetching) ||
    (has.has('muse') && muse.isFetching) ||
    (has.has('devin') && devin.isFetching)

  const refetchAll = useMemo(
    () => () => {
      if (has.has('claude')) claude.refetch()
      if (has.has('codex')) codex.refetch()
      if (has.has('opencode')) opencode.refetch()
      if (has.has('cursor')) cursor.refetch()
      if (has.has('grok')) grok.refetch()
      if (has.has('kimi')) kimi.refetch()
      if (has.has('devin')) devin.refetch()
      if (has.has('antigravity')) antigravity.refetch()
      if (has.has('muse')) muse.refetch()
    },
    [
      has,
      claude.refetch,
      codex.refetch,
      cursor.refetch,
      antigravity.refetch,
      grok.refetch,
      kimi.refetch,
      muse.refetch,
      devin.refetch,
      opencode.refetch,
    ] // eslint-disable-line react-hooks/exhaustive-deps
  )

  return { statuses, isFetching, refetchAll }
}

/**
 * Find newly discovered MCP servers that should be auto-enabled.
 * Returns server names that are: (1) not disabled in config,
 * (2) not already in the current enabled list, and
 * (3) not in the known servers list (i.e., truly new, not user-disabled).
 *
 * This allows newly added MCP servers to be automatically activated
 * without requiring the user to manually enable each one, while
 * respecting servers the user has explicitly disabled.
 */
export function getNewServersToAutoEnable(
  allServers: McpServerInfo[],
  currentEnabled: string[],
  knownServers: string[]
): string[] {
  const enabledSet = new Set(currentEnabled)
  const knownSet = new Set(knownServers)
  return allServers.flatMap(s => {
    const key = mcpKey(s.backend, s.name)
    return !s.disabled && !enabledSet.has(key) && !knownSet.has(key)
      ? [key]
      : []
  })
}

/**
 * Build the --mcp-config JSON string from enabled server names.
 * Returns undefined if no servers are enabled.
 *
 * When `backend` is provided, only servers belonging to that backend are included.
 * This prevents cross-backend server configs from being sent to the wrong CLI
 * (e.g., a Codex server config being passed to Claude's --mcp-config).
 * Cursor consumes the enabled server names indirectly from this JSON and syncs
 * its own CLI approval state before launch.
 */
export function buildMcpConfigJson(
  allServers: McpServerInfo[],
  enabledNames: string[],
  backend?: string
): string | undefined {
  if (enabledNames.length === 0) return undefined

  const mcpServers: Record<string, unknown> = {}
  for (const key of enabledNames) {
    const parsed = parseMcpKey(key)
    const serverName = parsed.name
    // If composite key specifies a backend, skip if it doesn't match the target
    if (parsed.backend && backend && parsed.backend !== backend) continue
    const server = allServers.find(
      s => s.name === serverName && (!backend || s.backend === backend)
    )
    if (server) mcpServers[serverName] = server.config
  }

  if (Object.keys(mcpServers).length === 0) return undefined
  return JSON.stringify({ mcpServers })
}

/**
 * Backends with no per-run MCP override: the CLI loads every enabled server
 * from its own config (`agy`, `muse serve`), so Jean must not show such a
 * server as off when the CLI will still use it.
 */
export function isAutoLoadedMcpBackend(backend: string): boolean {
  return backend === 'antigravity' || backend === 'muse'
}

/**
 * Resolve enabled MCP servers with the same cascade as ChatWindow:
 * session override → project → global defaults, then auto-enable newly
 * discovered servers (unless a session override is set).
 */
export function resolveEnabledMcpServers(options: {
  availableServers: McpServerInfo[]
  /** Explicit session override; presence (including empty array) skips auto-enable */
  sessionEnabled?: string[]
  projectEnabled?: string[] | null
  globalEnabled?: string[]
  knownServers?: string[]
}): string[] {
  const hasSessionOverride = options.sessionEnabled !== undefined
  const baseEnabled = hasSessionOverride
    ? (options.sessionEnabled ?? [])
    : options.projectEnabled != null
      ? options.projectEnabled
      : (options.globalEnabled ?? [])

  const autoLoadedEnabled = options.availableServers
    .filter(
      server => isAutoLoadedMcpBackend(server.backend) && !server.disabled
    )
    .map(server => mcpKey(server.backend, server.name))
  const effectiveBase = [...new Set([...baseEnabled, ...autoLoadedEnabled])]

  if (hasSessionOverride) return effectiveBase

  const knownServers = options.knownServers ?? []
  const newlyEnabled = getNewServersToAutoEnable(
    options.availableServers,
    effectiveBase,
    knownServers
  )
  return newlyEnabled.length > 0
    ? [...effectiveBase, ...newlyEnabled]
    : effectiveBase
}

export interface ResolveMcpConfigForSendOptions {
  /** Owner of `worktreePath`; routes discovery to the right Jean server. */
  worktreeId: string
  worktreePath: string
  backend: CliBackend
  sessionEnabled?: string[]
  projectEnabled?: string[] | null
  globalEnabled?: string[]
  knownServers?: string[]
}

/**
 * Fetch MCP servers and build the config JSON used by send_chat_message.
 * Safe to call outside React (magic commands, background automation).
 *
 * Always attempts discovery via invoke (no isTauri gate) so fire-and-forget
 * magic paths work in the same environments as create_session/send_chat_message.
 */
export async function resolveMcpConfigForSend(
  options: ResolveMcpConfigForSendOptions
): Promise<{ mcpConfig?: string; enabledServers: string[] }> {
  let availableServers: McpServerInfo[] = []
  try {
    availableServers = await invoke<McpServerInfo[]>('get_mcp_servers', {
      backend: options.backend,
      worktreeId: options.worktreeId,
      worktreePath: options.worktreePath,
    })
    if (!Array.isArray(availableServers)) {
      availableServers = []
    }
  } catch {
    // Proceed with empty discovery — Claude still gets Jean MCP via backend merge
    availableServers = []
  }

  const enabledServers = resolveEnabledMcpServers({
    availableServers,
    sessionEnabled: options.sessionEnabled,
    projectEnabled: options.projectEnabled,
    globalEnabled: options.globalEnabled,
    knownServers: options.knownServers,
  })

  return {
    enabledServers,
    mcpConfig: buildMcpConfigJson(
      availableServers,
      enabledServers,
      options.backend
    ),
  }
}

// ── Composite key helpers ──────────────────────────────────────────────
// MCP servers are identified by "backend:name" composite keys to avoid
// collisions when different backends have servers with the same name.

/** Create a composite key for an MCP server: "backend:name" */
export function mcpKey(backend: string, name: string): string {
  return `${backend}:${name}`
}

/** Parse a composite key back into backend + name. Legacy bare names return empty backend. */
export function parseMcpKey(key: string): { backend: string; name: string } {
  const idx = key.indexOf(':')
  if (idx === -1) return { backend: '', name: key }
  return { backend: key.slice(0, idx), name: key.slice(idx + 1) }
}

/**
 * Migrate legacy bare-name keys to composite keys.
 * For each bare name, expands to all backends that have a server with that name.
 * Returns the migrated array and whether any changes were made.
 */
export function migrateLegacyMcpKeys(
  keys: string[],
  allServers: McpServerInfo[]
): { migrated: string[]; changed: boolean } {
  const result: string[] = []
  let changed = false
  for (const key of keys) {
    if (key.includes(':')) {
      result.push(key)
      continue
    }
    // Legacy bare name — expand to all backends that have this server
    const matches = allServers.filter(s => s.name === key)
    if (matches.length > 0) {
      for (const s of matches) result.push(mcpKey(s.backend, s.name))
    } else {
      result.push(mcpKey('claude', key)) // fallback: assume claude
    }
    changed = true
  }
  return { migrated: [...new Set(result)], changed }
}

/** Backend display labels */
export const BACKEND_LABELS: Record<CliBackend, string> = {
  claude: 'Claude',
  codex: 'Codex',
  opencode: 'OpenCode',
  cursor: 'Cursor',
  pi: 'PI',
  commandcode: 'Command Code',
  grok: 'Grok',
  kimi: 'Kimi Code',
  devin: 'Devin',
  antigravity: 'Antigravity CLI',
  muse: 'Muse',
  kiro: 'Kiro',
  copilot: 'Copilot',
}

/** Group servers by their backend field */
export function groupServersByBackend(
  servers: McpServerInfo[]
): Record<string, McpServerInfo[]> {
  const groups: Record<string, McpServerInfo[]> = {}
  for (const server of servers) {
    const key = server.backend || 'claude'
    if (!groups[key]) groups[key] = []
    groups[key].push(server)
  }
  return groups
}
