import { useMemo } from 'react'
import type {
  CliBackend,
  ClaudeModel,
  CustomCliProfile,
} from '@/types/preferences'
import {
  formatClaudeModelIdLabel,
  getProviderAliasModelOptions,
} from '@/types/preferences'
import {
  CURSOR_MODEL_OPTIONS,
  COMMANDCODE_MODEL_OPTIONS,
  GROK_MODEL_OPTIONS,
  KIMI_MODEL_OPTIONS,
  DEVIN_MODEL_OPTIONS,
  ANTIGRAVITY_MODEL_OPTIONS,
  MUSE_MODEL_OPTIONS,
  KIRO_MODEL_OPTIONS,
  COPILOT_MODEL_OPTIONS,
  OPENCODE_MODEL_OPTIONS,
  PI_MODEL_OPTIONS,
} from '@/components/chat/toolbar/toolbar-options'
import {
  formatGrokModelOptionLabel,
  formatGrokPromptModelLabel,
} from '@/components/chat/toolbar/toolbar-utils'
import { sortModelOptionsByRawModel } from '@/lib/model-utils'
import {
  getCatalogModelFastInfo,
  getCatalogModelOptions,
  getCatalogModelReasoning,
  useModelCatalog,
  type ModelCatalog,
} from '@/services/model-catalog'
import { resolvePiDefaultModel } from '@/lib/session-defaults'
import { getBackendPlainLabel } from '@/components/ui/backend-label'

interface UseToolbarDerivedStateArgs {
  selectedBackend: CliBackend
  selectedProvider: string | null
  selectedModel: string
  opencodeModelOptions?: { value: string; label: string }[]
  cursorModelOptions?: { value: string; label: string }[]
  piModelOptions?: { value: string; label: string }[]
  commandcodeModelOptions?: { value: string; label: string }[]
  grokModelOptions?: { value: string; label: string }[]
  kimiModelOptions?: { value: string; label: string }[]
  museModelOptions?: { value: string; label: string }[]
  devinModelOptions?: { value: string; label: string }[]
  kiroModelOptions?: { value: string; label: string }[]
  copilotModelOptions?: { value: string; label: string }[]
  customCliProfiles: CustomCliProfile[]
  /** Extra Claude model ids from preferences (models newer than this build) */
  customClaudeModels?: string[]
  installedBackends?: CliBackend[]
  availableMcpServers?: { name: string; backend?: string; disabled?: boolean }[]
  enabledMcpServers?: string[]
  /** Catalog with the server's real reasoning levels; default: the plain one */
  reasoningCatalog?: ModelCatalog
}

/** Stable defaults so omit/undefined doesn't allocate a new [] each call. */
const EMPTY_MCP_SERVERS: {
  name: string
  backend?: string
  disabled?: boolean
}[] = []
const EMPTY_ENABLED_MCP_SERVERS: string[] = []
const EMPTY_CUSTOM_CLAUDE_MODELS: string[] = []
const DEFAULT_INSTALLED_BACKENDS: CliBackend[] = [
  'claude',
  'codex',
  'opencode',
  'cursor',
  'pi',
  'commandcode',
  'grok',
  'kimi',
  'devin',
]

function mergeCatalogOptions(
  catalog: Parameters<typeof getCatalogModelOptions>[0],
  backend: CliBackend,
  localOptions: { value: string; label: string }[]
) {
  const catalogOptions = getCatalogModelOptions(catalog, backend)
  const catalogIds = new Set(catalogOptions.map(option => option.value))
  return [
    ...catalogOptions,
    ...localOptions.filter(option => !catalogIds.has(option.value)),
  ]
}

export interface BackendModelSection {
  backend: CliBackend
  label: string
  options: { value: string; label: string }[]
}

export function buildBackendModelSections({
  installedBackends,
  claudeModelOptions,
  codexModelOptions,
  opencodeModelOptions,
  cursorModelOptions,
  piModelOptions,
  commandcodeModelOptions,
  grokModelOptions,
  kimiModelOptions,
  museModelOptions,
  devinModelOptions,
  kiroModelOptions,
  copilotModelOptions,
}: {
  installedBackends: CliBackend[]
  claudeModelOptions: { value: string; label: string }[]
  codexModelOptions: { value: string; label: string }[]
  opencodeModelOptions: { value: string; label: string }[]
  cursorModelOptions: { value: string; label: string }[]
  piModelOptions?: { value: string; label: string }[]
  commandcodeModelOptions?: { value: string; label: string }[]
  grokModelOptions?: { value: string; label: string }[]
  kimiModelOptions?: { value: string; label: string }[]
  museModelOptions?: { value: string; label: string }[]
  devinModelOptions?: { value: string; label: string }[]
  kiroModelOptions?: { value: string; label: string }[]
  copilotModelOptions?: { value: string; label: string }[]
}): BackendModelSection[] {
  const sections: BackendModelSection[] = []

  for (const backend of installedBackends) {
    if (backend === 'claude') {
      sections.push({
        backend,
        label: getBackendPlainLabel(backend),
        options: claudeModelOptions,
      })
    } else if (backend === 'codex') {
      sections.push({
        backend,
        label: getBackendPlainLabel(backend),
        options: codexModelOptions,
      })
    } else if (backend === 'opencode') {
      sections.push({
        backend,
        label: getBackendPlainLabel(backend),
        options: opencodeModelOptions,
      })
    } else if (backend === 'cursor') {
      sections.push({
        backend,
        label: getBackendPlainLabel(backend),
        options: cursorModelOptions,
      })
    } else if (backend === 'pi') {
      sections.push({
        backend,
        label: getBackendPlainLabel(backend),
        options: piModelOptions ?? PI_MODEL_OPTIONS,
      })
    } else if (backend === 'commandcode') {
      sections.push({
        backend,
        label: getBackendPlainLabel(backend),
        options: commandcodeModelOptions ?? COMMANDCODE_MODEL_OPTIONS,
      })
    } else if (backend === 'grok') {
      sections.push({
        backend,
        label: getBackendPlainLabel(backend),
        options: grokModelOptions ?? GROK_MODEL_OPTIONS,
      })
    } else if (backend === 'kimi') {
      sections.push({
        backend,
        label: getBackendPlainLabel(backend),
        options: kimiModelOptions ?? KIMI_MODEL_OPTIONS,
      })
    } else if (backend === 'devin') {
      sections.push({
        backend,
        label: getBackendPlainLabel(backend),
        options: devinModelOptions ?? DEVIN_MODEL_OPTIONS,
      })
    } else if (backend === 'antigravity') {
      sections.push({
        backend,
        label: getBackendPlainLabel(backend),
        options: ANTIGRAVITY_MODEL_OPTIONS,
      })
    } else if (backend === 'muse') {
      sections.push({
        backend,
        label: getBackendPlainLabel(backend),
        options: museModelOptions ?? MUSE_MODEL_OPTIONS,
      })
    } else if (backend === 'kiro') {
      sections.push({
        backend,
        label: getBackendPlainLabel(backend),
        options: kiroModelOptions ?? KIRO_MODEL_OPTIONS,
      })
    } else if (backend === 'copilot') {
      sections.push({
        backend,
        label: getBackendPlainLabel(backend),
        options: copilotModelOptions ?? COPILOT_MODEL_OPTIONS,
      })
    }
  }

  return sections
}

export function useToolbarDerivedState({
  selectedBackend,
  selectedProvider,
  selectedModel,
  opencodeModelOptions,
  cursorModelOptions,
  piModelOptions,
  commandcodeModelOptions,
  customCliProfiles,
  customClaudeModels = EMPTY_CUSTOM_CLAUDE_MODELS,
  grokModelOptions,
  kimiModelOptions,
  museModelOptions,
  devinModelOptions,
  kiroModelOptions,
  copilotModelOptions,
  installedBackends = DEFAULT_INSTALLED_BACKENDS,
  availableMcpServers = EMPTY_MCP_SERVERS,
  enabledMcpServers = EMPTY_ENABLED_MCP_SERVERS,
  reasoningCatalog,
}: UseToolbarDerivedStateArgs) {
  const isCodex = selectedBackend === 'codex'
  const isOpencode = selectedBackend === 'opencode'
  const isCursor = selectedBackend === 'cursor'
  const isPi = selectedBackend === 'pi'
  const isCommandCode = selectedBackend === 'commandcode'
  const isGrok = selectedBackend === 'grok'
  const isKimi = selectedBackend === 'kimi'
  const isMuse = selectedBackend === 'muse'
  const isDevin = selectedBackend === 'devin'
  const isKiro = selectedBackend === 'kiro'
  const isCopilot = selectedBackend === 'copilot'

  const { data: modelCatalog } = useModelCatalog()

  const activeMcpCount = useMemo(() => {
    const availableNames = new Set<string>()
    for (const server of availableMcpServers) {
      if (server.disabled) continue
      availableNames.add(server.name)
      availableNames.add(`${server.backend || 'claude'}:${server.name}`)
    }
    return enabledMcpServers.filter(name => availableNames.has(name)).length
  }, [availableMcpServers, enabledMcpServers])

  const claudeModelOptions = useMemo(() => {
    if (!selectedProvider || selectedProvider === '__anthropic__') {
      const catalogOptions = getCatalogModelOptions(modelCatalog, 'claude').map(
        option => ({
          ...option,
          label: option.label.replace(/^Claude\s+/, ''),
        })
      )
      // Custom ids come first so a just-released model is easy to find, and
      // are skipped when the catalog already knows them.
      const known = new Set(catalogOptions.map(option => option.value))
      const customOptions = customClaudeModels
        .filter(model => !known.has(model))
        .map(model => ({
          value: model as ClaudeModel,
          label: `${model} (custom)`,
        }))
      return [...customOptions, ...catalogOptions]
    }

    const profile = customCliProfiles.find(p => p.name === selectedProvider)
    return getProviderAliasModelOptions(profile?.settings_json)
  }, [selectedProvider, customCliProfiles, modelCatalog, customClaudeModels])

  const codexModelOptions = sortModelOptionsByRawModel(
    getCatalogModelOptions(modelCatalog, 'codex')
  )
  const resolvedOpencodeModelOptions = sortModelOptionsByRawModel(
    mergeCatalogOptions(
      modelCatalog,
      'opencode',
      opencodeModelOptions ?? OPENCODE_MODEL_OPTIONS
    )
  )
  const resolvedCursorModelOptions = sortModelOptionsByRawModel(
    mergeCatalogOptions(
      modelCatalog,
      'cursor',
      cursorModelOptions ?? CURSOR_MODEL_OPTIONS
    )
  )
  const resolvedPiModelOptions = sortModelOptionsByRawModel(
    mergeCatalogOptions(modelCatalog, 'pi', piModelOptions ?? PI_MODEL_OPTIONS)
  )
  const resolvedCommandCodeModelOptions = mergeCatalogOptions(
    modelCatalog,
    'commandcode',
    commandcodeModelOptions ?? COMMANDCODE_MODEL_OPTIONS
  )
  const resolvedGrokModelOptions = mergeCatalogOptions(
    modelCatalog,
    'grok',
    grokModelOptions ?? GROK_MODEL_OPTIONS
  ).map(option => ({
    ...option,
    label: formatGrokModelOptionLabel(option.value, option.label),
  }))
  const resolvedKimiModelOptions = mergeCatalogOptions(
    modelCatalog,
    'kimi',
    kimiModelOptions ?? KIMI_MODEL_OPTIONS
  )
  const resolvedMuseModelOptions = museModelOptions ?? MUSE_MODEL_OPTIONS
  const resolvedKiroModelOptions = kiroModelOptions ?? KIRO_MODEL_OPTIONS
  const resolvedCopilotModelOptions =
    copilotModelOptions ?? COPILOT_MODEL_OPTIONS
  const resolvedDevinModelOptions = mergeCatalogOptions(
    modelCatalog,
    'devin',
    devinModelOptions ?? DEVIN_MODEL_OPTIONS
  )

  const backendModelSections = useMemo(
    () =>
      buildBackendModelSections({
        installedBackends,
        claudeModelOptions,
        codexModelOptions,
        opencodeModelOptions: resolvedOpencodeModelOptions,
        cursorModelOptions: resolvedCursorModelOptions,
        piModelOptions: resolvedPiModelOptions,
        commandcodeModelOptions: resolvedCommandCodeModelOptions,
        grokModelOptions: resolvedGrokModelOptions,
        kimiModelOptions: resolvedKimiModelOptions,
        museModelOptions: resolvedMuseModelOptions,
        devinModelOptions: resolvedDevinModelOptions,
        kiroModelOptions: resolvedKiroModelOptions,
        copilotModelOptions: resolvedCopilotModelOptions,
      }),
    [
      claudeModelOptions,
      codexModelOptions,
      installedBackends,
      resolvedCursorModelOptions,
      resolvedCommandCodeModelOptions,
      resolvedGrokModelOptions,
      resolvedKimiModelOptions,
      resolvedMuseModelOptions,
      resolvedDevinModelOptions,
      resolvedKiroModelOptions,
      resolvedCopilotModelOptions,
      resolvedOpencodeModelOptions,
      resolvedPiModelOptions,
    ]
  )

  const filteredModelOptions = useMemo(() => {
    if (isCodex) return codexModelOptions
    if (isOpencode) return resolvedOpencodeModelOptions
    if (isCursor) return resolvedCursorModelOptions
    if (isPi) return resolvedPiModelOptions
    if (isCommandCode) return resolvedCommandCodeModelOptions
    if (isGrok) return resolvedGrokModelOptions
    if (isKimi) return resolvedKimiModelOptions
    if (isMuse) return resolvedMuseModelOptions
    if (isDevin) return resolvedDevinModelOptions
    if (isKiro) return resolvedKiroModelOptions
    if (isCopilot) return resolvedCopilotModelOptions
    return claudeModelOptions
  }, [
    claudeModelOptions,
    codexModelOptions,
    isCodex,
    isCursor,
    isPi,
    isCommandCode,
    isGrok,
    isKimi,
    isMuse,
    isDevin,
    isKiro,
    isCopilot,
    isOpencode,
    resolvedCommandCodeModelOptions,
    resolvedCursorModelOptions,
    resolvedGrokModelOptions,
    resolvedKimiModelOptions,
    resolvedMuseModelOptions,
    resolvedDevinModelOptions,
    resolvedKiroModelOptions,
    resolvedCopilotModelOptions,
    resolvedOpencodeModelOptions,
    resolvedPiModelOptions,
  ])

  // Fast variants share a label with their base model (the Zap indicator
  // distinguishes them visually). Applies to both Codex and Claude.
  const effectiveSelectedModel = isPi
    ? resolvePiDefaultModel(selectedModel, resolvedPiModelOptions)
    : selectedModel

  const fastInfo = getCatalogModelFastInfo(
    modelCatalog,
    selectedBackend,
    effectiveSelectedModel
  )
  const labelLookupKey = fastInfo.isFast
    ? fastInfo.baseModel
    : effectiveSelectedModel

  // A custom provider lists only the opus/sonnet/haiku aliases, but the
  // session can hold a full Claude id (the default `claude-opus-5-5`).
  // Show its short name instead of the raw id.
  const matchedModelLabel =
    filteredModelOptions.find(option => option.value === labelLookupKey)
      ?.label ??
    (selectedBackend === 'claude'
      ? formatClaudeModelIdLabel(labelLookupKey)
      : undefined)
  const grokShortLabel = formatGrokPromptModelLabel(labelLookupKey)
  const selectedModelLabel = !isGrok
    ? (matchedModelLabel ?? labelLookupKey)
    : !matchedModelLabel ||
        matchedModelLabel === grokShortLabel ||
        matchedModelLabel === `Grok ${grokShortLabel}`
      ? grokShortLabel
      : matchedModelLabel
  const selectedModelReasoning = getCatalogModelReasoning(
    reasoningCatalog ?? modelCatalog,
    selectedBackend,
    effectiveSelectedModel
  )

  return {
    isCodex,
    isCursor,
    isPi,
    isCommandCode,
    isOpencode,
    activeMcpCount,
    backendModelSections,
    claudeModelOptions,
    cursorModelOptions: resolvedCursorModelOptions,
    commandcodeModelOptions: resolvedCommandCodeModelOptions,
    filteredModelOptions,
    opencodeModelOptions: resolvedOpencodeModelOptions,
    piModelOptions: resolvedPiModelOptions,
    grokModelOptions: resolvedGrokModelOptions,
    kimiModelOptions: resolvedKimiModelOptions,
    devinModelOptions: resolvedDevinModelOptions,
    kiroModelOptions: resolvedKiroModelOptions,
    copilotModelOptions: resolvedCopilotModelOptions,
    isGrok,
    isKimi,
    isDevin,
    isKiro,
    isCopilot,
    selectedModelLabel,
    selectedModelReasoning,
  }
}
