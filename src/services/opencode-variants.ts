import { useMemo } from 'react'
import { useQuery } from '@tanstack/react-query'
import { hasBackendTransport } from '@/lib/environment'
import { useOptionalSettingsTargetServerId } from '@/lib/settings-target'
import { invokeForOptionalServer } from '@/lib/transport'
import {
  useModelCatalog,
  type ModelCatalog,
  type ModelReasoningCapability,
  type ModelReasoningLevel,
} from '@/services/model-catalog'

/** `provider/model` -> variant ids, as the OpenCode 2.x server reports them. */
export type OpencodeModelVariants = Record<string, string[]>

export const opencodeVariantsQueryKey = ['opencode-model-variants'] as const

/** OpenCode variants as Jean effort levels, weakest first. */
const VARIANT_LEVELS: (ModelReasoningLevel & { variant: string })[] = [
  { variant: 'none', value: 'off', label: 'Off', description: 'No reasoning' },
  {
    variant: 'minimal',
    value: 'minimal',
    label: 'Minimal',
    description: 'Lightest',
  },
  { variant: 'low', value: 'low', label: 'Low', description: 'Light' },
  {
    variant: 'medium',
    value: 'medium',
    label: 'Medium',
    description: 'Moderate',
  },
  { variant: 'high', value: 'high', label: 'High', description: 'Deep' },
  {
    variant: 'xhigh',
    value: 'xhigh',
    label: 'xHigh',
    description: 'Extra high',
  },
  { variant: 'max', value: 'max', label: 'Max', description: 'No limits' },
]

/** The effort setting of a model with `variants`; null when it has none. */
export function reasoningFromVariants(
  variants: string[]
): ModelReasoningCapability | null {
  const levels = VARIANT_LEVELS.filter(level =>
    variants.includes(level.variant)
  ).map(({ value, label, description }) => ({ value, label, description }))
  const fallback = levels.find(level => level.value === 'high') ?? levels.at(-1)
  return fallback ? { type: 'effort', default: fallback.value, levels } : null
}

/** `catalog` with the real effort levels of each OpenCode model. */
export function withOpencodeVariants(
  catalog: ModelCatalog | undefined,
  variants: OpencodeModelVariants | undefined
): ModelCatalog | undefined {
  if (!variants || Object.keys(variants).length === 0) return catalog
  const known = catalog?.backends.opencode?.models ?? []
  return {
    version: 1,
    updated_at: catalog?.updated_at ?? '',
    defaults: catalog?.defaults ?? {},
    backends: {
      ...catalog?.backends,
      opencode: {
        models: [
          ...Object.entries(variants).map(([id, ids]) => ({
            id,
            label: id,
            reasoning: reasoningFromVariants(ids),
          })),
          ...known.filter(model => !(model.id in variants)),
        ],
      },
    },
  }
}

/**
 * The model catalog for reasoning lookups only (its OpenCode labels are raw
 * ids). Set `enabled` only while OpenCode is in use: the query starts the
 * OpenCode server.
 */
export function useReasoningCatalog({
  enabled,
  serverId: explicitServerId,
}: {
  enabled: boolean
  serverId?: string
}): ModelCatalog | undefined {
  const settingsServerId = useOptionalSettingsTargetServerId()
  const serverId = explicitServerId ?? settingsServerId
  const { data: catalog } = useModelCatalog()
  const { data: variants } = useQuery({
    queryKey: [...opencodeVariantsQueryKey, serverId ?? 'local'],
    queryFn: () =>
      invokeForOptionalServer<OpencodeModelVariants>(
        serverId,
        'list_opencode_model_variants'
      ),
    enabled: enabled && hasBackendTransport(),
    staleTime: 1000 * 60 * 5,
    retry: false,
  })
  return useMemo(
    () => withOpencodeVariants(catalog, variants),
    [catalog, variants]
  )
}
