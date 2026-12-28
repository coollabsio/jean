import type { ComponentProps } from 'react'
import type { ModelReasoningCapability } from '@/services/model-catalog'
import type { CliBackend } from '@/types/preferences'
import { ReasoningLevelList } from './ReasoningLevelDropdown'
import {
  ANTIGRAVITY_EFFORT_LEVEL_OPTIONS,
  CODEX_EFFORT_LEVEL_OPTIONS,
  COPILOT_EFFORT_LEVEL_OPTIONS,
  EFFORT_LEVEL_OPTIONS,
  GROK_EFFORT_LEVEL_OPTIONS,
  KIMI_EFFORT_LEVEL_OPTIONS,
  MUSE_EFFORT_LEVEL_OPTIONS,
  OPENCODE_EFFORT_LEVEL_OPTIONS,
  PI_EFFORT_LEVEL_OPTIONS,
  THINKING_LEVEL_OPTIONS,
  withAdaptiveEffortOption,
} from './toolbar-options'

type LevelOption = ComponentProps<typeof ReasoningLevelList>['options'][number]

/**
 * The reasoning side panel of the model picker: an effort list, a thinking
 * list, or nothing. `value` is the level to show as selected.
 */
export type ReasoningControl =
  | { kind: 'hidden'; label: null }
  | {
      kind: 'effort' | 'thinking'
      options: LevelOption[]
      value: string
      label: string | null
    }

export function resolveReasoningControl({
  backend,
  model,
  modelReasoning,
  effortLevel,
  thinkingLevel,
  useAdaptiveThinking,
  hideThinkingLevel,
}: {
  backend: CliBackend
  model: string
  modelReasoning: ModelReasoningCapability | null | undefined
  effortLevel: string
  thinkingLevel: string
  useAdaptiveThinking?: boolean
  hideThinkingLevel?: boolean
}): ReasoningControl {
  if (hideThinkingLevel || modelReasoning === null || backend === 'commandcode')
    return { kind: 'hidden', label: null }

  const isCodex = backend === 'codex'
  const isPi = backend === 'pi'
  const isOpencode = backend === 'opencode'
  const isGrok = backend === 'grok'
  const isKimi = backend === 'kimi'
  const isAntigravity = backend === 'antigravity'
  const isMuse = backend === 'muse'
  const isCopilot = backend === 'copilot'
  const usesEffort =
    modelReasoning?.type === 'effort' ||
    (modelReasoning === undefined &&
      (useAdaptiveThinking ||
        isCodex ||
        isPi ||
        isOpencode ||
        isGrok ||
        isKimi ||
        isAntigravity ||
        isMuse ||
        isCopilot))

  if (!usesEffort) {
    const options =
      modelReasoning?.type === 'thinking'
        ? withAdaptiveEffortOption(modelReasoning.levels, model)
        : withAdaptiveEffortOption(THINKING_LEVEL_OPTIONS, model)
    const value = options.some(o => o.value === thinkingLevel)
      ? thinkingLevel
      : modelReasoning?.type === 'thinking'
        ? modelReasoning.default
        : thinkingLevel
    return {
      kind: 'thinking',
      options,
      value,
      label:
        value === 'off'
          ? null
          : (options.find(o => o.value === value)?.label ?? value),
    }
  }

  const options =
    modelReasoning?.type === 'effort'
      ? withAdaptiveEffortOption(modelReasoning.levels, model)
      : isAntigravity
        ? ANTIGRAVITY_EFFORT_LEVEL_OPTIONS
        : isMuse
          ? MUSE_EFFORT_LEVEL_OPTIONS
          : withAdaptiveEffortOption(
              isPi
                ? PI_EFFORT_LEVEL_OPTIONS
                : isCodex
                  ? CODEX_EFFORT_LEVEL_OPTIONS
                  : isKimi
                    ? KIMI_EFFORT_LEVEL_OPTIONS
                    : isGrok
                      ? GROK_EFFORT_LEVEL_OPTIONS
                      : isCopilot
                        ? COPILOT_EFFORT_LEVEL_OPTIONS
                        : isOpencode
                          ? OPENCODE_EFFORT_LEVEL_OPTIONS
                          : EFFORT_LEVEL_OPTIONS,
              model
            )
  const values = new Set(options.map(o => o.value))
  const value =
    modelReasoning?.type === 'effort'
      ? values.has(effortLevel)
        ? effortLevel
        : modelReasoning.default
      : isCodex || isPi
        ? effortLevel === 'max'
          ? 'high'
          : effortLevel === 'ultracode'
            ? 'xhigh'
            : effortLevel
        : (isGrok || isCopilot) && effortLevel === 'ultracode'
          ? 'max'
          : isMuse && !values.has(effortLevel)
            ? 'high' // Jean omits efforts Muse rejects, so Muse uses its default
            : effortLevel
  return {
    kind: 'effort',
    options,
    value,
    label: options.find(o => o.value === value)?.label ?? value,
  }
}

/** The Effort or Thinking list beside the model list. */
export function ReasoningPanel({
  reasoning,
  onEffortLevelChange,
  onThinkingLevelChange,
}: {
  reasoning: ReasoningControl
  onEffortLevelChange: (value: string) => void
  onThinkingLevelChange: (value: string) => void
}) {
  if (reasoning.kind === 'hidden') return null
  return (
    <ReasoningLevelList
      title={reasoning.kind === 'effort' ? 'Effort' : 'Thinking'}
      value={reasoning.value}
      options={reasoning.options}
      onValueChange={
        reasoning.kind === 'effort'
          ? onEffortLevelChange
          : onThinkingLevelChange
      }
    />
  )
}
