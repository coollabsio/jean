import {
  queryOptions,
  useQuery,
  useMutation,
  useQueryClient,
} from '@tanstack/react-query'
import { invoke, invokeForServer } from '@/lib/transport'
import { toast } from 'sonner'
import { logger } from '@/lib/logger'
import type { AppPreferences } from '@/types/preferences'
import {
  defaultPreferences,
  normalizeClaudeModel,
  normalizeCodexModel,
} from '@/types/preferences'
import { DEFAULT_KEYBINDINGS, type KeybindingsMap } from '@/types/keybindings'
import type { ServerPreferencesEnvelope } from '@/types/server-preferences'
import {
  readClientPreferences,
  splitClientPreferencePatch,
  updateClientPreferences,
} from '@/lib/client-preferences'
import { useSettingsTargetServerId } from '@/lib/settings-target'
import { LOCAL_SERVER_ID } from '@/types/server-resource'
import type { ServerId } from '@/types/server-resource'

// Old default keybindings that have been changed - used for migration
// When a default changes, add the old value here so stored prefs get updated
const MIGRATED_KEYBINDINGS: Partial<
  Record<keyof KeybindingsMap, string | string[]>
> = {
  toggle_left_sidebar: 'mod+1', // Changed to 'mod+b'
  open_provider_dropdown: 'alt+p', // Changed to 'mod+shift+p' (macOS dead key fix)
  open_model_dropdown: 'alt+m', // Changed to 'mod+shift+m' (macOS dead key fix)
  open_thinking_dropdown: 'alt+e', // Changed to 'mod+shift+e' (macOS dead key fix)
  toggle_browser: 'mod+alt+b', // Changed to 'mod+shift+backquote'
  // Changed so Cmd+1-9 can open Recent sessions and Cmd+Arrow switches tabs.
  next_session: 'mod+alt+arrowright',
  previous_session: 'mod+alt+arrowleft',
  clear_session_context: 'mod+shift+k', // Now unbound by default
}

/**
 * Migrations that run once per client. Re-saving the old chord afterwards is
 * kept. `MIGRATED_KEYBINDINGS` still rewrites a stored old default on every
 * load, which clears a re-saved Clear Context chord.
 */
export const ONE_SHOT_KEYBINDING_MIGRATIONS: Record<
  string,
  { action: string; from: string }
> = {
  approve_plan_yolo_mod_y: { action: 'approve_plan_yolo', from: 'mod+y' },
}

// Migrate keybindings: if a stored value matches an old default, use the new default
function migrateKeybindings(
  stored: KeybindingsMap | undefined
): KeybindingsMap {
  if (!stored) return DEFAULT_KEYBINDINGS

  const migrated = { ...stored }
  for (const [action, oldDefault] of Object.entries(MIGRATED_KEYBINDINGS)) {
    const oldDefaults = Array.isArray(oldDefault) ? oldDefault : [oldDefault]
    if (oldDefaults.includes(stored[action])) {
      // User had the old default, update to new default
      const newDefault = DEFAULT_KEYBINDINGS[action]
      if (newDefault !== undefined) {
        migrated[action] = newDefault
      }
    }
  }
  return migrated
}

export function applyOneShotKeybindingMigrations(
  keybindings: KeybindingsMap,
  applied: readonly string[] | undefined
): {
  keybindings: KeybindingsMap
  appliedMigrations: string[]
  persist: boolean
} {
  const done = new Set(applied ?? [])
  let next = keybindings
  let persist = false
  for (const [id, migration] of Object.entries(
    ONE_SHOT_KEYBINDING_MIGRATIONS
  )) {
    if (done.has(id)) continue
    if (next[migration.action] === migration.from) {
      const replacement = DEFAULT_KEYBINDINGS[migration.action]
      if (replacement !== undefined && replacement !== migration.from) {
        next = { ...next, [migration.action]: replacement }
      }
    }
    done.add(id)
    persist = true
  }
  return { keybindings: next, appliedMigrations: [...done], persist }
}

import { hasBackend, hasBackendTransport } from '@/lib/environment'
import { preserveQueryCacheOnError } from '@/lib/query-error'

/** `magicQueryKeys.all` (services/magic imports this module). */
const MAGIC_QUERY_KEY = ['magic'] as const
/** `orbitQueryKeys.all`: global Orbit URL/token changes make Orbit data stale. */
const ORBIT_QUERY_KEY = ['orbit'] as const

// Query keys for preferences
export const preferencesQueryKeys = {
  all: ['preferences'] as const,
  preferences: (serverId: string = LOCAL_SERVER_ID) =>
    serverId === LOCAL_SERVER_ID
      ? ([...preferencesQueryKeys.all] as const)
      : ([...preferencesQueryKeys.all, 'server', serverId] as const),
}

export async function loadPreferencesForServer(
  serverId: ServerId
): Promise<AppPreferences> {
  if (!hasBackendTransport()) {
    logger.debug('No backend connection, using default preferences')
    return defaultPreferences
  }

  const preferences =
    serverId === LOCAL_SERVER_ID
      ? await invoke<AppPreferences>('load_preferences')
      : (
          await invokeForServer<ServerPreferencesEnvelope>(
            serverId,
            'get_server_preferences'
          )
        ).preferences
  const completePreferences = {
    ...defaultPreferences,
    ...preferences,
  } as AppPreferences
  const migratedBindings = migrateKeybindings(completePreferences.keybindings)
  const merged = { ...DEFAULT_KEYBINDINGS, ...migratedBindings }
  const validKeys = new Set(Object.keys(DEFAULT_KEYBINDINGS))
  const keybindings: KeybindingsMap = {}
  for (const [key, value] of Object.entries(merged)) {
    if (validKeys.has(key)) keybindings[key] = value
  }
  const normalized = {
    ...completePreferences,
    selected_model: normalizeClaudeModel(completePreferences.selected_model, {
      preserveProviderAliases: Boolean(completePreferences.default_provider),
    }),
    selected_codex_model: normalizeCodexModel(
      completePreferences.selected_codex_model
    ),
    keybindings,
  }
  const withClient = {
    ...normalized,
    ...readClientPreferences(normalized),
  }
  const oneShot = applyOneShotKeybindingMigrations(
    withClient.keybindings,
    withClient.applied_keybinding_migrations
  )
  if (oneShot.persist) {
    updateClientPreferences({
      keybindings: oneShot.keybindings,
      applied_keybinding_migrations: oneShot.appliedMigrations,
    })
  }
  return {
    ...withClient,
    keybindings: oneShot.keybindings,
    applied_keybinding_migrations: oneShot.appliedMigrations,
  }
}

export function useServerPreferences() {
  const serverId = useSettingsTargetServerId()
  return useQuery({
    queryKey: ['server-preferences', serverId],
    queryFn: () =>
      serverId === LOCAL_SERVER_ID
        ? invoke<ServerPreferencesEnvelope>('get_server_preferences')
        : invokeForServer<ServerPreferencesEnvelope>(
            serverId,
            'get_server_preferences'
          ),
    enabled: hasBackendTransport(),
    staleTime: 1000 * 60 * 5,
    retry: false,
  })
}

export function useUpdateServerPreferences() {
  const queryClient = useQueryClient()
  const serverId = useSettingsTargetServerId()
  return useMutation({
    mutationFn: ({
      patch,
      expectedRevision,
    }: {
      patch: Partial<AppPreferences>
      expectedRevision: string
    }) => {
      const args = { patch, expectedRevision }
      return serverId === LOCAL_SERVER_ID
        ? invoke<ServerPreferencesEnvelope>('update_server_preferences', args)
        : invokeForServer<ServerPreferencesEnvelope>(
            serverId,
            'update_server_preferences',
            args
          )
    },
    onSuccess: envelope => {
      queryClient.setQueryData(['server-preferences', serverId], envelope)
      queryClient.invalidateQueries({ queryKey: preferencesQueryKeys.all })
      queryClient.invalidateQueries({ queryKey: MAGIC_QUERY_KEY })
      queryClient.invalidateQueries({ queryKey: ORBIT_QUERY_KEY })
    },
  })
}

// TanStack Query hooks following the architectural patterns
export function preferencesQueryOptions(serverId: ServerId) {
  return queryOptions({
    queryKey: preferencesQueryKeys.preferences(serverId),
    queryFn: async (): Promise<AppPreferences> => {
      try {
        logger.debug('Loading preferences from backend')
        const preferences = await loadPreferencesForServer(serverId)
        logger.info('Preferences loaded successfully')
        return preferences
      } catch (error) {
        // Return defaults if preferences file doesn't exist yet
        logger.warn('Failed to load preferences, using defaults', { error })
        return preserveQueryCacheOnError(error)
      }
    },
    staleTime: 1000 * 60 * 5, // 5 minutes
    gcTime: 1000 * 60 * 10, // 10 minutes
  })
}

export function usePreferences(serverIdOverride?: ServerId) {
  const settingsTargetServerId = useSettingsTargetServerId()
  return useQuery(
    preferencesQueryOptions(serverIdOverride ?? settingsTargetServerId)
  )
}

/**
 * Atomically patch preferences on the backend (read-merge-write).
 * Use this for single/few-field updates to avoid race conditions.
 */
export function usePatchPreferences() {
  const queryClient = useQueryClient()
  const serverId = useSettingsTargetServerId()
  const queryKey = preferencesQueryKeys.preferences(serverId)

  return useMutation({
    onMutate: patch => {
      // Keep every consumer of this server's preferences in sync immediately.
      // New-session creation can run before the persistence request and its
      // follow-up refetch finish, especially when this client controls a
      // remote Jean instance.
      queryClient.setQueryData<AppPreferences>(queryKey, current =>
        current ? { ...current, ...patch } : current
      )
    },
    mutationFn: async (patch: Partial<AppPreferences>) => {
      const [clientPatch, serverPatch] = splitClientPreferencePatch(patch)
      if (Object.keys(clientPatch).length > 0) {
        updateClientPreferences(clientPatch)
      }
      if (Object.keys(serverPatch).length === 0) return
      if (!hasBackend()) {
        logger.debug(
          'No backend connection, preferences not persisted to disk',
          { keys: Object.keys(serverPatch) }
        )
        return
      }

      try {
        logger.debug('Patching preferences on backend', {
          keys: Object.keys(serverPatch),
        })
        if (serverId === LOCAL_SERVER_ID) {
          await invoke('patch_preferences', { patch: serverPatch })
        } else {
          const current = await invokeForServer<ServerPreferencesEnvelope>(
            serverId,
            'get_server_preferences'
          )
          await invokeForServer(serverId, 'update_server_preferences', {
            patch: serverPatch,
            expectedRevision: current.revision,
          })
        }
        logger.info('Preferences patched successfully')
      } catch (error) {
        const message =
          error instanceof Error
            ? error.message
            : typeof error === 'string'
              ? error
              : 'Unknown error occurred'
        // Log only key names: values can hold API tokens.
        logger.error('Failed to patch preferences', {
          error,
          keys: Object.keys(patch),
        })
        toast.error('Failed to save preferences', { description: message })
        throw error
      }
    },
    onSuccess: () => {
      queryClient.invalidateQueries({
        queryKey,
      })
      queryClient.invalidateQueries({ queryKey: MAGIC_QUERY_KEY })
      queryClient.invalidateQueries({ queryKey: ORBIT_QUERY_KEY })
      logger.info('Preferences cache invalidated after patch')
    },
    onError: () => {
      // The optimistic values were not saved. Reload the authoritative values
      // instead of leaving defaults that only appear to be active.
      queryClient.invalidateQueries({ queryKey })
    },
  })
}

export function useSavePreferences() {
  const queryClient = useQueryClient()

  return useMutation({
    mutationFn: async (preferences: AppPreferences) => {
      const [clientPreferences] = splitClientPreferencePatch(preferences)
      updateClientPreferences(clientPreferences)
      // Skip persistence when running without a backend (e.g., bun run dev in browser)
      if (!hasBackend()) {
        logger.debug('No backend connection, preferences not persisted to disk')
        return
      }

      try {
        logger.debug('Saving preferences to backend')
        await invoke('save_preferences', { preferences })
        logger.info('Preferences saved successfully')
      } catch (error) {
        const message =
          error instanceof Error
            ? error.message
            : typeof error === 'string'
              ? error
              : 'Unknown error occurred'
        logger.error('Failed to save preferences', { error })
        toast.error('Failed to save preferences', { description: message })
        throw error
      }
    },
    onSuccess: (_, preferences) => {
      // Optimistically update cache, then refetch to get backend-populated fields (e.g., file_path)
      queryClient.setQueryData(preferencesQueryKeys.preferences(), preferences)
      queryClient.invalidateQueries({
        queryKey: preferencesQueryKeys.preferences(),
      })
      queryClient.invalidateQueries({ queryKey: MAGIC_QUERY_KEY })
      queryClient.invalidateQueries({ queryKey: ORBIT_QUERY_KEY })
      logger.info('Preferences cache updated')
    },
  })
}
