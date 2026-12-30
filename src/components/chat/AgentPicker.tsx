import { getMagicPromptModelReasoning } from '@/components/preferences/panes/magic-prompt-reasoning'
import type { useReasoningCatalog } from '@/services/opencode-variants'
import type { CliBackend, CustomCliProfile } from '@/types/preferences'
import { DesktopBackendModelPicker } from './toolbar/DesktopBackendModelPicker'
import { ReasoningLevelList } from './toolbar/ReasoningLevelDropdown'

export interface AgentChoice {
  backend: CliBackend
  model: string
  /** Null or a level the model does not have: the model's default */
  level?: string | null
}

type ReasoningCatalog = ReturnType<typeof useReasoningCatalog>

/** The levels of the chosen model and the level that applies. */
export function resolveAgentReasoning(
  catalog: ReasoningCatalog,
  { backend, model, level }: AgentChoice
) {
  const reasoning = getMagicPromptModelReasoning(
    catalog,
    backend,
    model,
    null,
    []
  )
  const value =
    reasoning?.levels.find(option => option.value === level)?.value ??
    reasoning?.default
  return reasoning && value ? { ...reasoning, value } : null
}

const NO_PROFILES: CustomCliProfile[] = []

/** The chat's model and reasoning picker for a sub-agent. */
export function AgentPicker({
  choice,
  onChange,
  catalog,
  backends,
  profiles = NO_PROFILES,
  ...picker
}: {
  choice: AgentChoice
  onChange: (next: AgentChoice) => void
  catalog: ReasoningCatalog
  backends: CliBackend[]
  profiles?: CustomCliProfile[]
  disabled?: boolean
  plainTrigger?: boolean
  triggerClassName?: string
  popoverClassName?: string
  /** First option in every backend list. It has no reasoning levels. */
  defaultModelOption?: { value: string; label: string }
}) {
  const usesDefault = choice.model === picker.defaultModelOption?.value
  const reasoning = usesDefault ? null : resolveAgentReasoning(catalog, choice)
  return (
    <DesktopBackendModelPicker
      {...picker}
      keyboardShortcuts={false}
      closeOnSelect={false}
      selectedBackend={choice.backend}
      selectedModel={choice.model}
      selectedProvider={null}
      installedBackends={backends}
      customCliProfiles={profiles}
      onModelChange={model => onChange({ ...choice, model })}
      onBackendModelChange={(backend, model) =>
        onChange({ ...choice, backend, model })
      }
      triggerLabel={usesDefault ? picker.defaultModelOption?.label : undefined}
      triggerSuffix={
        reasoning && (
          <span className="shrink-0">
            {reasoning.levels.find(({ value }) => value === reasoning.value)
              ?.label ?? reasoning.value}
          </span>
        )
      }
      sidePanel={
        reasoning && (
          <ReasoningLevelList
            title={reasoning.type === 'thinking' ? 'Thinking' : 'Effort'}
            value={reasoning.value}
            options={reasoning.levels}
            onValueChange={level => onChange({ ...choice, level })}
          />
        )
      }
    />
  )
}
