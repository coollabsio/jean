import { memo } from 'react'
import {
  ADAPTIVE_EFFORT_OPTION,
  EFFORT_LEVEL_OPTIONS,
  PI_EFFORT_LEVEL_OPTIONS,
  THINKING_LEVEL_OPTIONS,
} from '@/components/chat/toolbar/toolbar-options'
import { getMessagePromptModelLabel } from '@/components/chat/message-settings-labels'
import {
  isCodexModel,
  isGrokModel,
  isKimiModel,
  isPiModel,
} from '@/types/preferences'
import type { EffortLevel, ExecutionMode, ThinkingLevel } from '@/types/chat'

interface MessageSettingsBadgesProps {
  model: string | undefined
  executionMode: ExecutionMode | undefined
  thinkingLevel: ThinkingLevel | undefined
  effortLevel: EffortLevel | undefined
  provider?: string
  isCursor: boolean
}

export const MessageSettingsBadges = memo(function MessageSettingsBadges({
  model,
  executionMode,
  thinkingLevel,
  effortLevel,
  provider,
  isCursor,
}: MessageSettingsBadgesProps) {
  if (!model) return null

  const modelLabel = getMessagePromptModelLabel(model)
  const isCodex =
    !model.startsWith('pi/') && (isCodexModel(model) || model.includes('codex'))
  // Effort-based backends should never fall back to Claude thinking labels
  // (e.g. "Think") when effort is missing from a message/run.
  const usesEffortOnly =
    isCodex ||
    isGrokModel(model) ||
    isKimiModel(model) ||
    isPiModel(model) ||
    model.startsWith('pi/')
  const executionModeLabel = executionMode
    ? {
        plan: 'Plan',
        build: 'Auto-accept edits',
        yolo: 'Full access',
        supervised: 'Supervised',
        auto: 'Auto',
      }[executionMode]
    : null

  const effortOptions = model.startsWith('pi/')
    ? PI_EFFORT_LEVEL_OPTIONS
    : EFFORT_LEVEL_OPTIONS

  const effortLabel =
    effortLevel === 'adaptive'
      ? ADAPTIVE_EFFORT_OPTION.label
      : effortLevel
        ? (effortOptions.find(o => o.value === effortLevel)?.label ??
          effortLevel)
        : null

  const thinkingLabel =
    !usesEffortOnly && thinkingLevel && thinkingLevel !== 'off'
      ? thinkingLevel === 'adaptive'
        ? ADAPTIVE_EFFORT_OPTION.label
        : (THINKING_LEVEL_OPTIONS.find(o => o.value === thinkingLevel)?.label ??
          thinkingLevel)
      : null

  return (
    <div className="flex min-w-0 items-center whitespace-nowrap text-2xs text-muted-foreground">
      <span className="truncate" title={modelLabel}>
        {modelLabel}
      </span>
      {provider && <span className="truncate">&nbsp;· {provider}</span>}
      {executionModeLabel && (
        <span className="shrink-0">&nbsp;· {executionModeLabel}</span>
      )}
      {!isCursor && effortLabel && (
        <span className="shrink-0">&nbsp;· {effortLabel}</span>
      )}
      {!isCursor && !effortLabel && thinkingLabel && (
        <span className="shrink-0">&nbsp;· {thinkingLabel}</span>
      )}
    </div>
  )
})
