import type { EffortLevel } from '@/types/chat'
import type { CliBackend } from '@/types/preferences'
import { DEFAULT_MODEL } from '@/store/chat-store'
import { getModelImpliedBackend } from '@/lib/model-utils'

interface BackendModelPreferences {
  selected_model?: string
  selected_codex_model?: string
  selected_opencode_model?: string
  selected_cursor_model?: string
  selected_pi_model?: string
  selected_commandcode_model?: string
  selected_grok_model?: string
  selected_kimi_model?: string
  selected_devin_model?: string
  selected_antigravity_model?: string
  selected_muse_model?: string
  selected_kiro_model?: string
  selected_copilot_model?: string
}

export interface ModelOption {
  value: string
  label: string
  is_default?: boolean
}

export function resolvePiDefaultModel(
  storedModel: string | null | undefined,
  availableModels?: ModelOption[]
): string {
  const stored = storedModel?.trim()
  if (availableModels?.length) {
    if (stored && availableModels.some(model => model.value === stored)) {
      return stored
    }
    return (
      availableModels.find(model => model.is_default)?.value ??
      availableModels[0]?.value ??
      'pi/sonnet'
    )
  }
  return stored || 'pi/sonnet'
}

export function resolveDefaultModelForBackend(
  backend: CliBackend,
  preferences: BackendModelPreferences | null | undefined,
  availableModels?: ModelOption[]
): string {
  if (backend === 'codex') {
    return preferences?.selected_codex_model ?? 'gpt-6.3-astra'
  }
  if (backend === 'opencode') {
    return preferences?.selected_opencode_model ?? 'opencode/gpt-6.1-sol'
  }
  if (backend === 'cursor') {
    return preferences?.selected_cursor_model ?? 'cursor/auto'
  }
  if (backend === 'pi') {
    return resolvePiDefaultModel(
      preferences?.selected_pi_model,
      availableModels
    )
  }
  if (backend === 'commandcode') {
    return preferences?.selected_commandcode_model ?? 'commandcode/default'
  }
  if (backend === 'grok') {
    return preferences?.selected_grok_model ?? 'grok/grok-4.6'
  }
  if (backend === 'kimi') {
    return preferences?.selected_kimi_model ?? 'kimi/default'
  }
  if (backend === 'devin') {
    return preferences?.selected_devin_model ?? 'devin/default'
  }
  if (backend === 'antigravity') {
    return preferences?.selected_antigravity_model ?? 'antigravity/auto'
  }
  if (backend === 'muse') {
    return preferences?.selected_muse_model ?? 'muse/default'
  }
  if (backend === 'kiro') {
    return preferences?.selected_kiro_model ?? 'kiro/auto'
  }
  if (backend === 'copilot') {
    return preferences?.selected_copilot_model ?? 'copilot/auto'
  }
  return preferences?.selected_model ?? DEFAULT_MODEL
}

export function resolveSelectedModelForBackend(
  backend: CliBackend,
  sessionModel: string | null | undefined,
  preferences: BackendModelPreferences | null | undefined,
  availableModels?: ModelOption[]
): string {
  const impliedBackend = getModelImpliedBackend(sessionModel)
  const isClaudeModel =
    sessionModel?.startsWith('claude-') ||
    ['opus', 'sonnet', 'haiku', 'fable'].includes(sessionModel ?? '')
  if (
    sessionModel &&
    (!impliedBackend || impliedBackend === backend) &&
    !(backend !== 'claude' && isClaudeModel)
  ) {
    return sessionModel
  }
  return resolveDefaultModelForBackend(backend, preferences, availableModels)
}

const CODEX_EFFORT_DEFAULTS: Record<string, EffortLevel> = {
  low: 'low',
  medium: 'medium',
  high: 'high',
  xhigh: 'xhigh',
}
const GROK_EFFORT_DEFAULTS: Record<string, EffortLevel> = {
  ...CODEX_EFFORT_DEFAULTS,
  max: 'max',
}

/** The effort level a new session of this backend starts with. */
export function resolveDefaultEffortLevel(
  backend: CliBackend,
  preferences:
    | {
        default_effort_level?: string | null
        default_codex_reasoning_effort?: string | null
        default_grok_reasoning_effort?: string | null
      }
    | null
    | undefined
): EffortLevel {
  if (backend === 'codex') {
    return (
      CODEX_EFFORT_DEFAULTS[
        preferences?.default_codex_reasoning_effort ?? 'high'
      ] ?? 'high'
    )
  }
  if (backend === 'grok') {
    return (
      GROK_EFFORT_DEFAULTS[
        preferences?.default_grok_reasoning_effort ?? 'high'
      ] ?? 'high'
    )
  }
  return (preferences?.default_effort_level as EffortLevel) ?? 'high'
}
