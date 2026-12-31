import { useCallback, useMemo, useRef } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { toast } from 'sonner'
import { invokeForServer } from '@/lib/transport'
import { logger } from '@/lib/logger'
import { parseServerResourceKey } from '@/lib/server-resource'
import {
  magicQueryKeys,
  type EffectiveMagic,
  type MagicCommand,
} from '@/services/magic'
import { LOCAL_SERVER_ID } from '@/types/server-resource'
import type { AppPreferences, MagicCodeReviewConfig } from '@/types/preferences'

/** Group names of `set_project_magic_value`, mapped to the global field. */
export const MAGIC_GROUP_FIELDS = {
  prompts: 'magic_prompts',
  models: 'magic_prompt_models',
  backends: 'magic_prompt_backends',
  providers: 'magic_prompt_providers',
  efforts: 'magic_prompt_efforts',
  modes: 'magic_prompt_modes',
  options: 'magic_prompt_options',
} as const satisfies Record<string, keyof AppPreferences & keyof EffectiveMagic>

export type MagicGroup = keyof typeof MAGIC_GROUP_FIELDS
type MagicGroupField = (typeof MAGIC_GROUP_FIELDS)[MagicGroup]

/** The magic fields of AppPreferences that MagicPromptsPane writes. */
export type MagicPatch = Partial<
  Pick<AppPreferences, MagicGroupField | 'magic_code_review_configs'>
>

export interface ProjectMagicValueWrite {
  group: MagicGroup
  key: string
  /** null removes the project override (the key inherits again). */
  value: string | null
}

type StringRecord = Record<string, string | null | undefined>

/** The global (preferences) value of one magic setting. */
export function globalMagicValue(
  prefs: AppPreferences | undefined,
  group: MagicGroup,
  key: string
): string | null {
  const values = prefs?.[MAGIC_GROUP_FIELDS[group]] as StringRecord | undefined
  return values?.[key] || null
}

/** Per-key writes that turn `current` into `current` + `patch`. */
export function diffMagicPatch(
  current: MagicPatch,
  patch: MagicPatch
): ProjectMagicValueWrite[] {
  const writes: ProjectMagicValueWrite[] = []
  for (const [group, field] of Object.entries(MAGIC_GROUP_FIELDS) as [
    MagicGroup,
    MagicGroupField,
  ][]) {
    const next = patch[field] as StringRecord | undefined
    if (!next) continue
    const prev = (current[field] ?? {}) as StringRecord
    for (const [key, raw] of Object.entries(next)) {
      const value = raw || null
      if ((prev[key] || null) !== value) writes.push({ group, key, value })
    }
  }
  return writes
}

/**
 * Optimistic cache update. A removed override keeps its old value until the
 * refetch returns the inherited one.
 */
export function applyWritesToEffective(
  magic: EffectiveMagic,
  writes: ProjectMagicValueWrite[],
  reviewConfigs: MagicCodeReviewConfig[] | null | undefined
): EffectiveMagic {
  const next: EffectiveMagic = { ...magic, sources: { ...magic.sources } }
  for (const { group, key, value } of writes) {
    const groupSources = Object.fromEntries(
      Object.entries(next.sources[group] ?? {}).filter(([k]) => k !== key)
    )
    if (value !== null) {
      const field = MAGIC_GROUP_FIELDS[group]
      next[field] = { ...next[field], [key]: value } as never
      groupSources[key] = 'project'
    }
    next.sources[group] = groupSources
  }
  if (reviewConfigs) {
    next.magic_code_review_configs = reviewConfigs
    next.sources.review_configs = { '*': 'project' }
  } else if (reviewConfigs === null) {
    next.sources.review_configs = {}
  }
  return next
}

type Call = [command: string, args: Record<string, unknown>]

/**
 * Writes to a project's local magic overrides (projects.json). Calls run one
 * at a time: the backend loads, edits, and saves projects.json per call.
 */
export function useProjectMagicWrites(projectId: string) {
  const queryClient = useQueryClient()
  const queueRef = useRef<Promise<void>>(Promise.resolve())

  const run = useCallback(
    (calls: Call[]) => {
      if (calls.length === 0) return queueRef.current
      const ref = parseServerResourceKey(projectId)
      const serverId = ref?.serverId ?? LOCAL_SERVER_ID
      const resourceId = ref?.resourceId ?? projectId
      const task = queueRef.current
        .then(async () => {
          for (const [command, args] of calls) {
            await invokeForServer(serverId, command, {
              projectId: resourceId,
              ...args,
            })
          }
        })
        .catch(error => {
          logger.error('Failed to save project magic settings', { error })
          toast.error('Failed to save magic settings', {
            description: error instanceof Error ? error.message : String(error),
          })
        })
        .finally(async () => {
          queryClient.invalidateQueries({ queryKey: magicQueryKeys.all })
          // Lazy: services/projects is large and the preferences pane loads this.
          const { invalidateProjectLists } = await import('@/services/projects')
          invalidateProjectLists(queryClient)
        })
      queueRef.current = task
      return task
    },
    [projectId, queryClient]
  )

  const applyOptimistic = useCallback(
    (
      writes: ProjectMagicValueWrite[],
      reviewConfigs?: MagicCodeReviewConfig[] | null
    ) => {
      queryClient.setQueryData<EffectiveMagic | null>(
        magicQueryKeys.effective(null, projectId),
        old => (old ? applyWritesToEffective(old, writes, reviewConfigs) : old)
      )
    },
    [queryClient, projectId]
  )

  return useMemo(
    () => ({
      /** Write only the keys of `patch` that differ from `current`. */
      applyPatch: (current: MagicPatch, patch: MagicPatch) => {
        const writes = diffMagicPatch(current, patch)
        const reviewConfigs = patch.magic_code_review_configs
        applyOptimistic(writes, reviewConfigs)
        const calls: Call[] = writes.map(write => [
          'set_project_magic_value',
          { ...write },
        ])
        if (reviewConfigs !== undefined) {
          calls.push([
            'set_project_magic_review_configs',
            { configs: reviewConfigs },
          ])
        }
        return run(calls)
      },
      resetValue: (group: MagicGroup, key: string) => {
        const write = { group, key, value: null }
        applyOptimistic([write])
        return run([['set_project_magic_value', write]])
      },
      setReviewConfigs: (configs: MagicCodeReviewConfig[] | null) => {
        applyOptimistic([], configs)
        return run([['set_project_magic_review_configs', { configs }]])
      },
      upsertCommand: (command: MagicCommand) =>
        run([['upsert_project_magic_command', { command }]]),
      deleteCommand: (commandId: string) =>
        run([['delete_project_magic_command', { commandId }]]),
    }),
    [applyOptimistic, run]
  )
}

export type ProjectMagicWrites = ReturnType<typeof useProjectMagicWrites>
