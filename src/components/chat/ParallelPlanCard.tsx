import { useState } from 'react'
import { GitFork } from '@/components/icons/reicon'
import { Button } from '@/components/ui/button'
import { useInstalledBackends } from '@/hooks/useInstalledBackends'
import { useReasoningCatalog } from '@/services/opencode-variants'
import { useMagicPreferences } from '@/services/magic'
import { getMagicPromptModelReasoning } from '@/components/preferences/panes/magic-prompt-reasoning'
import { parseServerResourceKey } from '@/lib/server-resource'
import { resolveBackend } from '@/lib/model-utils'
import {
  DEFAULT_MAGIC_PROMPT_MODELS,
  type CliBackend,
} from '@/types/preferences'
import { DELEGATE_BACKENDS, delegateModelId } from './model-mention'
import { parallelPlanMessage, splitPart } from './parallel-plan-utils'
import { DesktopBackendModelPicker } from './toolbar/DesktopBackendModelPicker'
import { ReasoningLevelDropdown } from './toolbar/ReasoningLevelDropdown'

/**
 * Open work from the recap that can run in parallel. One click sends a message
 * that starts one sub-session per part. The model and reasoning come from
 * Settings → Magic Prompts → Parallel Execution; a change here is for this
 * start only.
 */
export function ParallelPlanCard({
  parts,
  worktreeId,
  sessionId,
  disabled,
  onSend,
}: {
  parts: string[]
  worktreeId?: string | null
  sessionId: string
  disabled: boolean
  onSend: (text: string) => void
}) {
  const serverId = parseServerResourceKey(worktreeId ?? sessionId)?.serverId
  const preferences = useMagicPreferences({ worktreeId }, serverId)
  const { installedBackends } = useInstalledBackends({ serverId })
  const catalog = useReasoningCatalog({
    enabled: installedBackends.includes('opencode'),
  })
  const [picked, setPicked] = useState<{
    backend: CliBackend
    model: string
  } | null>(null)
  const [pickedLevel, setPickedLevel] = useState<string | null>(null)

  if (!preferences) return null

  const defaultModel =
    preferences.magic_prompt_models?.parallel_execution_model ??
    DEFAULT_MAGIC_PROMPT_MODELS.parallel_execution_model
  const model = picked?.model ?? defaultModel
  const backend =
    picked?.backend ??
    (preferences.magic_prompt_backends
      ?.parallel_execution_backend as CliBackend | null) ??
    resolveBackend(defaultModel)
  const backends = installedBackends.filter(b => DELEGATE_BACKENDS.has(b))

  const reasoning = getMagicPromptModelReasoning(
    catalog,
    backend,
    model,
    null,
    []
  )
  const wantedLevel =
    pickedLevel ?? preferences.magic_prompt_efforts?.parallel_execution_effort
  const level = reasoning
    ? (reasoning.levels.find(({ value }) => value === wantedLevel)?.value ??
      reasoning.default)
    : null

  const pickModel = (nextBackend: CliBackend, nextModel: string) => {
    setPicked({ backend: nextBackend, model: nextModel })
    setPickedLevel(null)
  }

  return (
    <section
      aria-label="Run in parallel"
      className="mt-3 flex flex-col items-start gap-2"
    >
      <div className="flex items-center gap-1.5 text-xs font-semibold uppercase tracking-wide text-muted-foreground">
        <GitFork className="size-3.5" />
        Run in parallel
      </div>
      <ol className="flex max-w-full flex-col gap-1.5 rounded-md bg-muted/60 px-3 py-2 text-sm">
        {parts.map((part, index) => {
          const { title, detail } = splitPart(part)
          return (
            <li key={`${index}-${part}`} className="flex items-start gap-2.5">
              <span className="flex size-5 shrink-0 items-center justify-center rounded bg-background/60 text-xs font-medium tabular-nums text-muted-foreground">
                {index + 1}.
              </span>
              <span className="min-w-0 flex-1 break-words">
                <span className="font-medium text-foreground">{title}</span>
                {detail && (
                  <span className="text-muted-foreground"> {detail}</span>
                )}
              </span>
            </li>
          )
        })}
      </ol>
      <div className="flex max-w-full flex-wrap items-center gap-1.5">
        <DesktopBackendModelPicker
          triggerClassName="!flex max-w-full"
          keyboardShortcuts={false}
          disabled={disabled}
          selectedBackend={backend}
          selectedModel={model}
          selectedProvider={null}
          installedBackends={backends}
          customCliProfiles={preferences.custom_cli_profiles ?? []}
          onModelChange={next => pickModel(backend, next)}
          onBackendModelChange={pickModel}
        />
        {reasoning && level && (
          <ReasoningLevelDropdown
            label={reasoning.type === 'thinking' ? 'Thinking' : 'Effort'}
            value={level}
            options={reasoning.levels}
            onValueChange={setPickedLevel}
            disabled={disabled}
          />
        )}
        <Button
          size="sm"
          disabled={disabled || !backends.includes(backend)}
          onClick={() =>
            onSend(
              parallelPlanMessage(
                parts,
                delegateModelId(backend, model),
                reasoning && level
                  ? { type: reasoning.type, value: level }
                  : null
              )
            )
          }
        >
          Start {parts.length} sub-agents
        </Button>
      </div>
    </section>
  )
}
