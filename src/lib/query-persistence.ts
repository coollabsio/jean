import { del, get, set } from 'idb-keyval'
import type { Query, QueryClient, QueryKey } from '@tanstack/react-query'
import type {
  PersistedClient,
  PersistQueryClientOptions,
} from '@tanstack/react-query-persist-client'
import { createAsyncStoragePersister } from '@tanstack/query-async-storage-persister'
import { FALLBACK_APP_VERSION } from './app-version'
import {
  getActiveRemoteConnection,
  LOCAL_CONNECTION_ID,
} from './remote-connections'

/**
 * The query cache is kept in IndexedDB so every start shows the last known
 * projects, worktrees and session lists at once, then refreshes them.
 *
 * Only the queries in PERSISTED_QUERIES are written. Each rule may remove
 * secrets from its data before it is stored. Session message bodies
 * (['chat', 'session', id]) are not listed: they are large and change on
 * every stream chunk.
 */
interface PersistedQueryRule {
  /** Persist every query whose key starts with this prefix. */
  prefix: readonly string[]
  /** Return the data without secrets. */
  redact?: (data: unknown) => unknown
}

const PERSISTED_QUERIES: readonly PersistedQueryRule[] = [
  {
    prefix: ['projects', 'list'],
    redact: data => mapArray(data, redactProject),
  },
  { prefix: ['projects', 'worktrees'] },
  { prefix: ['projects', 'bootstrap'] },
  { prefix: ['chat', 'sessions'] },
  // Also matches ['preferences', 'server', id] of other servers.
  { prefix: ['preferences'], redact: redactPreferences },
  { prefix: ['ui-state'] },
]

const MAX_AGE_MS = 1000 * 60 * 60 * 24 * 7

/** Data written by this page load is newer than this; older data was restored. */
const PAGE_LOADED_AT = Date.now()

function ruleFor(queryKey: QueryKey): PersistedQueryRule | undefined {
  return PERSISTED_QUERIES.find(rule =>
    rule.prefix.every((part, index) => queryKey[index] === part)
  )
}

function isPersistedQuery(query: Query): boolean {
  return query.state.status === 'success' && !!ruleFor(query.queryKey)
}

const PROJECT_SECRET_FIELDS = ['linear_api_key', 'sentry_auth_token'] as const

function redactProject(project: unknown): unknown {
  if (!isRecord(project)) return project
  const next = omit(project, PROJECT_SECRET_FIELDS)
  if (isRecord(next.plane)) next.plane = omit(next.plane, ['api_key'])
  if (isRecord(next.orbit)) next.orbit = omit(next.orbit, ['api_token'])
  return next
}

const PREFERENCE_SECRET_FIELDS = [
  'http_server_token',
  'linear_api_key',
  'plane_api_key',
  'orbit_api_token',
  'sentry_auth_token',
] as const

/** Env names in custom CLI profile settings that hold credentials. */
const SECRET_ENV_NAME = /KEY|TOKEN|SECRET|PASSWORD|CREDENTIAL|AUTH/i

function redactPreferences(preferences: unknown): unknown {
  if (!isRecord(preferences)) return preferences
  const next = omit(preferences, PREFERENCE_SECRET_FIELDS)
  next.custom_cli_profiles = mapArray(next.custom_cli_profiles, profile =>
    isRecord(profile) && typeof profile.settings_json === 'string'
      ? { ...profile, settings_json: redactSettingsJson(profile.settings_json) }
      : profile
  )
  return next
}

/**
 * Drop credential env vars from Claude CLI settings JSON. Model names in the
 * same env block stay, so model pickers keep their options from cache.
 */
function redactSettingsJson(settingsJson: string): string {
  let settings: unknown
  try {
    settings = JSON.parse(settingsJson)
  } catch {
    return ''
  }
  if (!isRecord(settings)) return ''
  if (!isRecord(settings.env)) return settingsJson
  const env = Object.fromEntries(
    Object.entries(settings.env).filter(([name]) => !SECRET_ENV_NAME.test(name))
  )
  return JSON.stringify({ ...settings, env }, null, 2)
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

function omit(
  record: Record<string, unknown>,
  fields: readonly string[]
): Record<string, unknown> {
  return Object.fromEntries(
    Object.entries(record).filter(([key]) => !fields.includes(key))
  )
}

function mapArray(value: unknown, fn: (item: unknown) => unknown): unknown {
  return Array.isArray(value) ? value.map(fn) : value
}

/** Persisted client with only the whitelisted queries, secrets removed. */
function redactPersistedClient(client: PersistedClient): PersistedClient {
  return {
    ...client,
    clientState: {
      ...client.clientState,
      queries: client.clientState.queries.map(query => {
        const redact = ruleFor(query.queryKey)?.redact
        return redact
          ? {
              ...query,
              state: { ...query.state, data: redact(query.state.data) },
            }
          : query
      }),
    },
  }
}

/**
 * IndexedDB key of the cache. It names the server the data came from, so a
 * client that switches servers never shows another server's data. 'local' is
 * the native app's own core (with any remote servers it aggregates, whose
 * query keys carry their server id) or the origin that served this web page.
 */
export function queryCacheStorageKey(
  remote: { id: string; url: string } | null
): string {
  const connection = remote
    ? `remote:${remote.id}:${remote.url}`
    : LOCAL_CONNECTION_ID
  return `jean-query-cache:${connection}`
}

// Set once per page load, after main.tsx settles the active connection.
// Switching the active server reloads the page.
let storageKey: string | null = null
let persistenceStopped = false

/** Options for PersistQueryClientProvider. Call once, at startup. */
export function queryPersistOptions(): Omit<
  PersistQueryClientOptions,
  'queryClient'
> {
  storageKey = queryCacheStorageKey(getActiveRemoteConnection())
  return {
    persister: createAsyncStoragePersister({
      key: storageKey,
      // idb-keyval stores objects by structured clone, so the client is
      // stored as is instead of as a JSON string.
      storage: {
        getItem: key => get<string>(key),
        setItem: (key, value) =>
          persistenceStopped ? undefined : set(key, value),
        removeItem: key => del(key),
      },
      serialize: client => redactPersistedClient(client) as unknown as string,
      deserialize: stored => stored as unknown as PersistedClient,
    }),
    maxAge: MAX_AGE_MS,
    buster: FALLBACK_APP_VERSION,
    dehydrateOptions: {
      shouldDehydrateQuery: isPersistedQuery,
      shouldDehydrateMutation: () => false,
    },
  }
}

/**
 * Delete the stored cache and stop writing it until the page reloads. Used
 * when the session is signed out or its token is refused.
 */
export async function clearPersistedQueryCache(): Promise<void> {
  persistenceStopped = true
  if (storageKey) await del(storageKey).catch(() => undefined)
}

/**
 * True when query data came from the stored cache and was not fetched again
 * yet. Restored data can have secrets removed, so do not build a write from it.
 */
export function isRestoredFromCache(dataUpdatedAt: number): boolean {
  return dataUpdatedAt > 0 && dataUpdatedAt < PAGE_LOADED_AT
}

/**
 * Refetch, in the background, every query restored from the stored cache.
 * Queries already written by this page load (Web Access /api/init) are fresh
 * and are left alone.
 */
export function refreshRestoredQueries(queryClient: QueryClient): void {
  void queryClient.invalidateQueries({
    predicate: query =>
      !!ruleFor(query.queryKey) &&
      isRestoredFromCache(query.state.dataUpdatedAt),
  })
}
