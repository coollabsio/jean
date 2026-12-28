import {
  codexModelOptions,
  modelOptions,
  type ClaudeModel,
} from '@/types/preferences'
import type { EffortLevel, ThinkingLevel } from '@/types/chat'
import { isGeminiModel } from '@/lib/model-utils'

export const MODEL_OPTIONS: { value: ClaudeModel; label: string }[] =
  modelOptions.map(option => ({
    value: option.value,
    label: option.label.replace(/^Claude\s+/, ''),
  }))

export const CODEX_MODEL_OPTIONS = codexModelOptions as {
  value: string
  label: string
}[]

export const OPENCODE_MODEL_OPTIONS: { value: string; label: string }[] = [
  { value: 'opencode/gpt-6.1-sol', label: 'GPT 6.1 Sol (OpenCode)' },
  { value: 'opencode/gpt-5.6-sol', label: 'GPT 5.6 Sol (OpenCode)' },
]

export const COMMANDCODE_MODEL_OPTIONS: { value: string; label: string }[] = [
  { value: 'commandcode/default', label: 'CLI default (no --model)' },
  { value: 'commandcode/claude-opus-5', label: 'Claude Opus 5' },
  { value: 'commandcode/claude-sonnet-5', label: 'Claude Sonnet 5' },
  { value: 'commandcode/claude-sonnet-4-6', label: 'Claude Sonnet 4.6' },
  { value: 'commandcode/claude-opus-4-8', label: 'Claude Opus 4.8' },
  { value: 'commandcode/claude-opus-4-7', label: 'Claude Opus 4.7' },
  { value: 'commandcode/claude-opus-4-6', label: 'Claude Opus 4.6' },
  { value: 'commandcode/claude-haiku-4-5', label: 'Claude Haiku 4.5' },
  { value: 'commandcode/gpt-5.5', label: 'GPT-5.5' },
  { value: 'commandcode/gpt-5.4', label: 'GPT-5.4' },
  { value: 'commandcode/gpt-5.3-codex', label: 'GPT-5.3 Codex' },
  { value: 'commandcode/gpt-5.4-mini', label: 'GPT-5.4 Mini' },
  { value: 'commandcode/google/gemini-3.5-flash', label: 'Gemini 3.5 Flash' },
  {
    value: 'commandcode/google/gemini-3.1-flash-lite',
    label: 'Gemini 3.1 Flash Lite',
  },
  { value: 'commandcode/moonshotai/Kimi-K2.6', label: 'Kimi K2.6' },
  { value: 'commandcode/moonshotai/Kimi-K2.5', label: 'Kimi K2.5' },
  { value: 'commandcode/zai-org/GLM-5.1', label: 'GLM-5.1' },
  { value: 'commandcode/zai-org/GLM-5', label: 'GLM-5' },
  { value: 'commandcode/MiniMaxAI/MiniMax-M3', label: 'MiniMax M3' },
  { value: 'commandcode/MiniMaxAI/MiniMax-M2.7', label: 'MiniMax M2.7' },
  { value: 'commandcode/MiniMaxAI/MiniMax-M2.5', label: 'MiniMax M2.5' },
  {
    value: 'commandcode/deepseek/deepseek-v4-pro',
    label: 'DeepSeek V4 Pro',
  },
  {
    value: 'commandcode/deepseek/deepseek-v4-flash',
    label: 'DeepSeek V4 Flash',
  },
  {
    value: 'commandcode/Qwen/Qwen3.6-Max-Preview',
    label: 'Qwen 3.6 Max Preview',
  },
  { value: 'commandcode/Qwen/Qwen3.6-Plus', label: 'Qwen 3.6 Plus' },
  { value: 'commandcode/Qwen/Qwen3.7-Max', label: 'Qwen 3.7 Max' },
  {
    value: 'commandcode/stepfun/Step-3.5-Flash',
    label: 'Step 3.5 Flash',
  },
  {
    value: 'commandcode/xiaomi/mimo-v2.5-pro',
    label: 'MiMo V2.5 Pro',
  },
  { value: 'commandcode/xiaomi/mimo-v2.5', label: 'MiMo V2.5' },
]

export const CURSOR_MODEL_OPTIONS: { value: string; label: string }[] = [
  { value: 'cursor/composer-2.5-fast', label: 'Composer 2.5 Fast' },
  { value: 'cursor/composer-2.5', label: 'Composer 2.5' },
  { value: 'cursor/composer-2-fast', label: 'Composer 2 Fast' },
  { value: 'cursor/composer-2', label: 'Composer 2' },
  { value: 'cursor/gpt-5.5-high-fast', label: 'GPT-5.5 High Fast' },
  {
    value: 'cursor/claude-opus-4-7-thinking-high',
    label: 'Opus 4.7 1M High Thinking',
  },
  { value: 'cursor/auto', label: 'Auto' },
  { value: 'cursor/gemini-3.1-pro', label: 'Gemini 3.1 Pro' },
  { value: 'cursor/grok-4.3', label: 'Grok 4.3 1M' },
]

export const PI_MODEL_OPTIONS: { value: string; label: string }[] = [
  { value: 'pi/sonnet', label: 'Sonnet (PI)' },
  { value: 'pi/sonnet:high', label: 'Sonnet High (PI)' },
  { value: 'pi/opus', label: 'Opus (PI)' },
  { value: 'pi/haiku', label: 'Haiku (PI)' },
]

export const GROK_MODEL_OPTIONS: { value: string; label: string }[] = [
  { value: 'grok/grok-4.7-build-fast', label: 'Grok 4.7 Fast' },
  { value: 'grok/grok-4.7', label: 'Grok 4.7' },
  { value: 'grok/grok-4.6', label: 'Grok 4.6' },
  { value: 'grok/grok-4.5', label: 'Grok 4.5' },
]

export const KIMI_MODEL_OPTIONS: { value: string; label: string }[] = [
  { value: 'kimi/default', label: 'Configured default' },
]

export const DEVIN_MODEL_OPTIONS: { value: string; label: string }[] = [
  { value: 'devin/default', label: 'Configured default' },
]

// agy model ids change often and differ per account. Real ids come from
// `agy models`; this fallback lists only automatic routing.
export const ANTIGRAVITY_MODEL_OPTIONS: { value: string; label: string }[] = [
  { value: 'antigravity/auto', label: 'Auto' },
]

export const MUSE_MODEL_OPTIONS: { value: string; label: string }[] = [
  { value: 'muse/default', label: 'Default' },
  { value: 'muse/muse-spark-1.2', label: 'Muse Spark 1.2' },
]

/**
 * Kiro CLI resolves its model list dynamically via `list_kiro_models`
 * (see useAvailableKiroModels). This static list is only the fallback used
 * where a synchronous options array is required (e.g. agent config defaults).
 */
export const KIRO_MODEL_OPTIONS: { value: string; label: string }[] = [
  { value: 'kiro/auto', label: 'Auto (task-routed)' },
]

/**
 * Copilot CLI resolves its model list dynamically via `list_copilot_models`
 * (see useAvailableCopilotModels). This static list is the fallback used
 * before that list loads or where a synchronous options array is required.
 */
export const COPILOT_MODEL_OPTIONS: { value: string; label: string }[] = [
  { value: 'copilot/auto', label: 'Auto' },
]

export const KIMI_EFFORT_LEVEL_OPTIONS: {
  value: EffortLevel
  label: string
  description: string
}[] = [
  { value: 'off', label: 'Thinking Off', description: 'Disable thinking' },
  { value: 'high', label: 'Thinking On', description: 'Enable thinking' },
]

export const ADAPTIVE_EFFORT_OPTION: {
  value: EffortLevel
  label: string
  description: string
} = {
  value: 'adaptive',
  label: 'Adaptive/Default',
  description: 'Model default (no forced level)',
}

export const THINKING_LEVEL_OPTIONS: {
  value: ThinkingLevel
  label: string
  tokens: string
}[] = [
  { value: 'off', label: 'Off', tokens: 'Disabled' },
  { value: 'think', label: 'Think', tokens: '4K' },
  { value: 'megathink', label: 'Megathink', tokens: '10K' },
  { value: 'ultrathink', label: 'Ultrathink', tokens: '32K' },
]

export const EFFORT_LEVEL_OPTIONS: {
  value: EffortLevel
  label: string
  description: string
}[] = [
  { value: 'low', label: 'Low', description: 'Minimal' },
  { value: 'medium', label: 'Medium', description: 'Moderate' },
  { value: 'high', label: 'High', description: 'Deep' },
  { value: 'xhigh', label: 'xHigh', description: 'Extra high' },
  { value: 'max', label: 'Max', description: 'No limits' },
  {
    value: 'ultracode',
    label: 'Ultracode',
    description: 'xHigh + workflows',
  },
]

/** Exact values accepted by Antigravity CLI 1.5.x: --effort low|medium|high|xhigh|max. */
export const ANTIGRAVITY_EFFORT_LEVEL_OPTIONS = [
  ADAPTIVE_EFFORT_OPTION,
  ...EFFORT_LEVEL_OPTIONS.filter(option =>
    ['low', 'medium', 'high', 'xhigh', 'max'].includes(option.value)
  ),
]

/** Exact values accepted by Muse Code `reasoningEffort` (CLI default: high). */
export const MUSE_EFFORT_LEVEL_OPTIONS: {
  value: EffortLevel
  label: string
  description: string
}[] = [
  { value: 'none', label: 'None', description: 'No reasoning' },
  { value: 'minimal', label: 'Minimal', description: 'Minimal' },
  { value: 'low', label: 'Low', description: 'Low' },
  { value: 'medium', label: 'Medium', description: 'Moderate' },
  { value: 'high', label: 'High', description: 'Deep' },
  { value: 'xhigh', label: 'xHigh', description: 'Extra high' },
  { value: 'max', label: 'Max', description: 'Maximum' },
  { value: 'ultra', label: 'Ultra', description: 'Beyond max' },
]

export const CODEX_EFFORT_LEVEL_OPTIONS = EFFORT_LEVEL_OPTIONS.filter(
  option => option.value !== 'max' && option.value !== 'ultracode'
)

export const PI_EFFORT_LEVEL_OPTIONS: {
  value: EffortLevel
  label: string
  description: string
}[] = [
  { value: 'off', label: 'Off', description: 'Disabled' },
  { value: 'minimal', label: 'Minimal', description: 'Minimal' },
  { value: 'low', label: 'Low', description: 'Low' },
  { value: 'medium', label: 'Medium', description: 'Moderate' },
  { value: 'high', label: 'High', description: 'High' },
  { value: 'xhigh', label: 'xHigh', description: 'Extra high' },
]

/**
 * Prepend Adaptive/Default only for Antigravity models (native adaptive thinking
 * when no level is forced). Non-Antigravity levels are returned unchanged.
 */
export function withAdaptiveEffortOption<
  T extends { value: string; label: string; description?: string },
>(levels: T[], model?: string | null): (T | typeof ADAPTIVE_EFFORT_OPTION)[] {
  if (!isGeminiModel(model)) return levels
  if (levels.some(level => level.value === 'adaptive')) return levels
  return [ADAPTIVE_EFFORT_OPTION, ...levels]
}

// Grok supports low/medium/high/xhigh/max natively. ultracode is a Jean
// main-loop concept (xHigh + workflows), not a Grok CLI effort level.
export const GROK_EFFORT_LEVEL_OPTIONS = EFFORT_LEVEL_OPTIONS.filter(
  option => option.value !== 'ultracode'
)

/** Used until the variants of an OpenCode model are known, and on 1.x. */
export const OPENCODE_EFFORT_LEVEL_OPTIONS = GROK_EFFORT_LEVEL_OPTIONS

/** Copilot CLI reasoning efforts: low/medium/high/xhigh/max (no ultracode). */
export const COPILOT_EFFORT_LEVEL_OPTIONS = EFFORT_LEVEL_OPTIONS.filter(
  option => option.value !== 'ultracode'
)
