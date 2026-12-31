import { useMemo } from 'react'
import { useQuery, type QueryClient } from '@tanstack/react-query'
import { invoke } from '@/lib/transport'
import { hasBackendTransport } from '@/lib/environment'
import { logger } from '@/lib/logger'
import { preferencesQueryKeys, usePreferences } from '@/services/preferences'
import {
  defaultPreferences,
  type AppPreferences,
  type MagicCodeReviewConfig,
  type MagicCommand,
  type MagicPromptBackends,
  type MagicPromptModels,
  type MagicPromptModes,
  type MagicPromptOptions,
  type MagicPromptProviders,
  type MagicPromptReasoningEfforts,
  type MagicPrompts,
} from '@/types/preferences'
import type { ServerId } from '@/types/server-resource'

export type { MagicCommand } from '@/types/preferences'
export type {
  JeanMagic,
  JeanMagicCommand,
  MagicOverrides,
} from '@/types/projects'

export type MagicSettingSource = 'project' | 'jean_json'

export interface EffectiveMagicCommand extends MagicCommand {
  source: 'global' | 'jean_json' | 'project'
}

/**
 * Magic settings after the backend merged projects.json `magic`, the repo's
 * jean.json `magic` (prompt text only), and the global preferences.
 */
export interface EffectiveMagic {
  magic_prompts: MagicPrompts
  magic_prompt_models: MagicPromptModels
  magic_prompt_providers: MagicPromptProviders
  magic_prompt_backends: MagicPromptBackends
  magic_prompt_efforts: MagicPromptReasoningEfforts
  magic_prompt_modes: MagicPromptModes
  /** Absent on older servers. */
  magic_prompt_options?: MagicPromptOptions
  magic_code_review_configs: MagicCodeReviewConfig[]
  custom_magic_commands: EffectiveMagicCommand[]
  /** group -> key -> source. Keys from global/default are absent. */
  sources: Record<string, Record<string, MagicSettingSource>>
}

export interface MagicTarget {
  worktreeId?: string | null
  projectId?: string | null
}

export const magicQueryKeys = {
  all: ['magic'] as const,
  effective: (worktreeId?: string | null, projectId?: string | null) =>
    [...magicQueryKeys.all, worktreeId ?? null, projectId ?? null] as const,
}

const MAGIC_STALE_TIME = 30_000

/**
 * The backend resolves the project from the worktree, so a worktree id alone
 * names the target. Sending both could name two servers.
 */
function normalizeTarget({ worktreeId, projectId }: MagicTarget): MagicTarget {
  return worktreeId ? { worktreeId } : { projectId: projectId || null }
}

function effectiveMagicQuery(target: MagicTarget) {
  const { worktreeId, projectId } = normalizeTarget(target)
  return {
    queryKey: magicQueryKeys.effective(worktreeId, projectId),
    queryFn: async (): Promise<EffectiveMagic | null> => {
      try {
        // Scoped ids route the command to the server that owns the resource.
        return await invoke<EffectiveMagic>('get_effective_magic_settings', {
          worktreeId: worktreeId ?? undefined,
          projectId: projectId ?? undefined,
        })
      } catch (error) {
        // Older servers do not know the command: use the global settings.
        logger.warn('Failed to load effective magic settings', { error })
        return null
      }
    },
    staleTime: MAGIC_STALE_TIME,
  }
}

function hasTarget({ worktreeId, projectId }: MagicTarget): boolean {
  return Boolean(worktreeId || projectId)
}

export function useEffectiveMagic(target: MagicTarget) {
  return useQuery({
    ...effectiveMagicQuery(target),
    enabled: hasBackendTransport() && hasTarget(target),
  })
}

export async function fetchEffectiveMagic(
  queryClient: QueryClient,
  target: MagicTarget
): Promise<EffectiveMagic | null> {
  if (!hasBackendTransport() || !hasTarget(target)) return null
  return queryClient.fetchQuery(effectiveMagicQuery(target))
}

/** Replace the global magic fields of `prefs` with the merged values. */
export function applyEffectiveMagic<T extends AppPreferences | undefined>(
  prefs: T,
  magic: EffectiveMagic | null | undefined
): T {
  if (!prefs || !magic) return prefs
  return {
    ...prefs,
    magic_prompts: magic.magic_prompts,
    magic_prompt_models: magic.magic_prompt_models,
    magic_prompt_providers: magic.magic_prompt_providers,
    magic_prompt_backends: magic.magic_prompt_backends,
    magic_prompt_efforts: magic.magic_prompt_efforts,
    magic_prompt_modes: magic.magic_prompt_modes,
    magic_prompt_options: magic.magic_prompt_options,
    magic_code_review_configs: magic.magic_code_review_configs,
  }
}

/**
 * Preferences with the magic settings that apply to this worktree/project.
 * Returns the raw preferences while the merged settings load, and when no
 * worktree or project is given.
 */
export function useMagicPreferences(
  target: MagicTarget,
  serverIdOverride?: ServerId
): AppPreferences | undefined {
  const { data: preferences } = usePreferences(serverIdOverride)
  const { data: magic } = useEffectiveMagic(target)
  return useMemo(
    () => applyEffectiveMagic(preferences, magic),
    [preferences, magic]
  )
}

/**
 * Fresh merged preferences for async callbacks. `base` supplies the non-magic
 * fields; without it the cached local preferences are used.
 */
export async function getMagicPreferences(
  queryClient: QueryClient,
  target: MagicTarget,
  base?: AppPreferences
): Promise<AppPreferences> {
  const prefs =
    base ??
    queryClient.getQueryData<AppPreferences>(
      preferencesQueryKeys.preferences()
    ) ??
    defaultPreferences
  return applyEffectiveMagic(
    prefs,
    await fetchEffectiveMagic(queryClient, target)
  )
}
