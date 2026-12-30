import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { SettingsSection } from '@/components/preferences/SettingsSection'
import { InlineField } from '@/components/preferences/InlineField'
import { Check, ChevronsUpDown } from '@/components/icons/reicon'
import { BetaBadge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Command,
  CommandEmpty,
  CommandInput,
  CommandItem,
  CommandList,
} from '@/components/ui/command'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from '@/components/ui/popover'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { useProjects, useUpdateProjectSettings } from '@/services/projects'
import type { ProjectAutoFixSettings } from '@/types/projects'
import {
  codexDefaultModelOptions,
  getClaudeModelOptionsForProvider,
  type CliBackend,
  type CustomCliProfile,
  modelOptions,
} from '@/types/preferences'
import { BackendLabel } from '@/components/ui/backend-label'
import { labelPillStyle } from '@/lib/label-colors'
import { cn } from '@/lib/utils'
import { BackendModelPickerContent } from '@/components/chat/toolbar/BackendModelPickerContent'
import {
  COMMANDCODE_MODEL_OPTIONS,
  CURSOR_MODEL_OPTIONS,
  OPENCODE_MODEL_OPTIONS,
  PI_MODEL_OPTIONS,
} from '@/components/chat/toolbar/toolbar-options'
import { useInstalledBackends } from '@/hooks/useInstalledBackends'
import { useGitHubLabels } from '@/services/github'
import type { GitHubLabel } from '@/types/github'
import type { ModelCatalog } from '@/services/model-catalog'
import { useReasoningCatalog } from '@/services/opencode-variants'
import { getMagicPromptModelReasoning } from '@/components/preferences/panes/magic-prompt-reasoning'
import { resolveOverrideReasoning } from '@/components/preferences/panes/override-reasoning'
import { usePreferences } from '@/services/preferences'
import { useProjectGitProvider } from '@/services/git-provider'

const DEFAULT_EFFORT_VALUE = '__default_effort__'
const BACKEND_DEFAULT_MODEL_VALUE = '__backend_default__'
const ANTHROPIC_PROVIDER_VALUE = '__anthropic__'

/** Same width as the selects and inputs of a settings row. */
const WIDE_CONTROL_CLASS = 'w-full min-w-0 sm:w-56'

/** Structural defaults. Backend values are resolved via installed CLIs. */
const DEFAULT_AUTO_FIX_SETTINGS: ProjectAutoFixSettings = {
  enabled: false,
  interval_minutes: 30,
  issue_limit: 1,
  max_parallel_worktrees: 1,
  max_unreviewed_worktrees: 5,
  max_issues_per_day: 0,
  included_labels: [],
  excluded_labels: [],
  priority_labels: [],
  planning_backend: 'claude',
  planning_model: null,
  planning_provider: null,
  planning_effort: null,
  auto_yolo_enabled: false,
  auto_pr_enabled: false,
  yolo_backend: 'claude',
  yolo_model: null,
  yolo_provider: null,
  yolo_effort: null,
  active_hours_enabled: false,
  active_hours_start: 20,
  active_hours_end: 8,
}

/** First installed CLI backend, or Claude only as a last-resort fallback. */
export function firstAvailableBackend(
  installedBackends: CliBackend[]
): CliBackend {
  return installedBackends[0] ?? 'claude'
}

/**
 * Keep a configured backend when it is still installed; otherwise fall back to
 * the first available backend (same order as useInstalledBackends).
 */
export function resolveAutoFixBackend(
  backend: string | null | undefined,
  installedBackends: CliBackend[]
): string {
  const trimmed = backend?.trim()
  if (
    trimmed &&
    (installedBackends.length === 0 ||
      installedBackends.includes(trimmed as CliBackend))
  ) {
    return trimmed
  }
  return firstAvailableBackend(installedBackends)
}

export function buildAutoFixSettings(
  saved: Partial<ProjectAutoFixSettings> | null | undefined,
  installedBackends: CliBackend[]
): ProjectAutoFixSettings {
  const defaultBackend = firstAvailableBackend(installedBackends)
  if (!saved) {
    return {
      ...DEFAULT_AUTO_FIX_SETTINGS,
      planning_backend: defaultBackend,
      yolo_backend: defaultBackend,
    }
  }
  return {
    ...DEFAULT_AUTO_FIX_SETTINGS,
    ...saved,
    planning_backend: resolveAutoFixBackend(
      saved.planning_backend,
      installedBackends
    ),
    yolo_backend: resolveAutoFixBackend(saved.yolo_backend, installedBackends),
  }
}

function parseLabelList(value: string): string[] {
  const seen = new Set<string>()
  const labels: string[] = []
  for (const label of value.split(',')) {
    const trimmed = label.trim()
    const key = trimmed.toLowerCase()
    if (!trimmed || seen.has(key)) continue
    seen.add(key)
    labels.push(trimmed)
  }
  return labels
}

/** Normalize provider: empty/Anthropic sentinels become null; only keep for Claude. */
export function normalizeAutoFixProvider(
  backend: string,
  provider: string | null | undefined
): string | null {
  if (backend !== 'claude') return null
  const trimmed = provider?.trim()
  if (
    !trimmed ||
    trimmed === ANTHROPIC_PROVIDER_VALUE ||
    trimmed === '__default__' ||
    trimmed === 'anthropic' ||
    trimmed === 'default'
  ) {
    return null
  }
  return trimmed
}

function normalizeAutoFixSettings(
  settings: ProjectAutoFixSettings
): ProjectAutoFixSettings {
  return {
    ...DEFAULT_AUTO_FIX_SETTINGS,
    ...settings,
    planning_model: settings.planning_model?.trim() || null,
    yolo_model: settings.yolo_model?.trim() || null,
    planning_provider: normalizeAutoFixProvider(
      settings.planning_backend,
      settings.planning_provider
    ),
    yolo_provider: normalizeAutoFixProvider(
      settings.yolo_backend,
      settings.yolo_provider
    ),
    included_labels: parseLabelList((settings.included_labels ?? []).join(',')),
    excluded_labels: parseLabelList((settings.excluded_labels ?? []).join(',')),
    priority_labels: parseLabelList((settings.priority_labels ?? []).join(',')),
  }
}

export function hasAutoFixSettingsChanges(
  initialSettings: ProjectAutoFixSettings,
  settings: ProjectAutoFixSettings
) {
  return (
    JSON.stringify(normalizeAutoFixSettings(settings)) !==
    JSON.stringify(normalizeAutoFixSettings(initialSettings))
  )
}

const HOUR_OPTIONS = Array.from({ length: 24 }, (_, hour) => hour)

function formatHour(hour: number): string {
  const period = hour < 12 ? 'AM' : 'PM'
  const display = hour % 12 === 0 ? 12 : hour % 12
  return `${display}:00 ${period}`
}

function GitHubLabelMultiSelect({
  label,
  labels,
  selected: saved,
  placeholder,
  onChange,
}: {
  label: string
  labels: GitHubLabel[]
  selected: string[]
  /** What Mr. Robot does without a selection */
  placeholder: string
  onChange: (labels: string[]) => void
}) {
  // One save when the list closes, not one for each label.
  const [draft, setDraft] = useState<string[] | null>(null)
  const selected = draft ?? saved
  const handleOpenChange = (open: boolean) => {
    if (!open && draft) onChange(draft)
    setDraft(open ? saved : null)
  }
  const options = useMemo(() => {
    const byName = new Map<string, GitHubLabel>()
    for (const label of labels) {
      byName.set(label.name.toLowerCase(), label)
    }
    for (const name of selected) {
      if (!byName.has(name.toLowerCase())) {
        byName.set(name.toLowerCase(), { name, color: '6b7280' })
      }
    }
    return Array.from(byName.values()).sort((a, b) =>
      a.name.localeCompare(b.name)
    )
  }, [labels, selected])
  const selectedSet = useMemo(
    () => new Set(selected.map(name => name.toLowerCase())),
    [selected]
  )
  const toggleLabel = (name: string) => {
    const key = name.toLowerCase()
    setDraft(
      selectedSet.has(key)
        ? selected.filter(label => label.toLowerCase() !== key)
        : [...selected, name]
    )
  }

  return (
    <Popover open={draft !== null} onOpenChange={handleOpenChange}>
      <PopoverTrigger asChild>
        <Button
          type="button"
          variant="outline"
          aria-label={label}
          className="w-full justify-between font-normal"
        >
          {selected.length > 0 ? (
            <span className="flex min-w-0 items-center gap-1 overflow-hidden">
              {selected.map(name => (
                <span
                  key={name}
                  className="max-w-full shrink-0 truncate rounded-full px-1.5 text-2xs font-medium leading-4"
                  style={labelPillStyle(
                    options.find(
                      option => option.name.toLowerCase() === name.toLowerCase()
                    )?.color ?? '6b7280'
                  )}
                >
                  {name}
                </span>
              ))}
            </span>
          ) : (
            <span className="truncate text-muted-foreground">
              {placeholder}
            </span>
          )}
          <ChevronsUpDown className="h-3.5 w-3.5 shrink-0 opacity-50" />
        </Button>
      </PopoverTrigger>
      <PopoverContent align="start" className="w-[24rem] max-w-[80vw] p-0">
        <Command>
          <CommandInput placeholder="Search labels..." />
          <CommandList>
            <CommandEmpty>No GitHub labels found.</CommandEmpty>
            {options.map(option => {
              const checked = selectedSet.has(option.name.toLowerCase())
              return (
                <CommandItem
                  key={option.name}
                  value={option.name}
                  onSelect={() => toggleLabel(option.name)}
                  className="flex items-center gap-2"
                >
                  <Check
                    className={cn(
                      'h-4 w-4',
                      checked ? 'opacity-100' : 'opacity-0'
                    )}
                  />
                  <span
                    className="h-2.5 w-2.5 rounded-full border"
                    style={{ backgroundColor: `#${option.color}` }}
                  />
                  <span className="truncate">{option.name}</span>
                </CommandItem>
              )
            })}
          </CommandList>
        </Command>
      </PopoverContent>
    </Popover>
  )
}

function getModelOptions(
  backend: string,
  provider: string | null | undefined,
  customCliProfiles: CustomCliProfile[]
) {
  switch (backend) {
    case 'codex':
      return codexDefaultModelOptions
    case 'opencode':
      return OPENCODE_MODEL_OPTIONS
    case 'cursor':
      return CURSOR_MODEL_OPTIONS
    case 'pi':
      return PI_MODEL_OPTIONS
    case 'commandcode':
      return COMMANDCODE_MODEL_OPTIONS
    case 'claude':
      return getClaudeModelOptionsForProvider(provider, customCliProfiles)
    default:
      return modelOptions
  }
}

function getModelLabel(
  backend: string,
  model: string | null | undefined,
  provider: string | null | undefined,
  customCliProfiles: CustomCliProfile[]
) {
  if (!model) return 'Default'

  return (
    getModelOptions(backend, provider, customCliProfiles).find(
      option => option.value === model
    )?.label ?? model
  )
}

/** Effort levels of the model; empty when it has no effort setting. */
function getEffortLevels(
  catalog: ModelCatalog | null | undefined,
  backend: string,
  model: string | null | undefined
) {
  const known = getMagicPromptModelReasoning(
    catalog,
    backend as CliBackend,
    model ?? '',
    null,
    []
  )
  const reasoning =
    known === undefined
      ? resolveOverrideReasoning(catalog, backend, model ?? '')
      : known
  return reasoning?.type === 'effort' ? reasoning.levels : []
}

function AutoFixBackendModelPicker({
  label,
  backend,
  model,
  provider,
  customCliProfiles,
  onChange,
}: {
  label: string
  backend: string
  model: string | null | undefined
  provider: string | null | undefined
  customCliProfiles: CustomCliProfile[]
  onChange: (
    backend: string,
    model: string | null,
    provider: string | null
  ) => void
}) {
  const [open, setOpen] = useState(false)
  const { installedBackends } = useInstalledBackends()
  const selectedBackend = backend as CliBackend
  const selectedProvider = normalizeAutoFixProvider(backend, provider)
  const selectedModel = model ?? BACKEND_DEFAULT_MODEL_VALUE
  const modelLabel = getModelLabel(
    backend,
    model,
    selectedProvider,
    customCliProfiles
  )
  const providerLabel = selectedProvider ?? null
  const handleModelChange = useCallback(
    (nextModel: string) => {
      onChange(
        backend,
        nextModel === BACKEND_DEFAULT_MODEL_VALUE ? null : nextModel,
        selectedProvider
      )
    },
    [backend, onChange, selectedProvider]
  )
  const handleBackendModelChange = useCallback(
    (nextBackend: CliBackend, nextModel: string) => {
      // Switching backends drops Claude-only custom providers.
      const nextProvider = nextBackend === 'claude' ? selectedProvider : null
      onChange(
        nextBackend,
        nextModel === BACKEND_DEFAULT_MODEL_VALUE ? null : nextModel,
        nextProvider
      )
    },
    [onChange, selectedProvider]
  )

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>
        <Button
          type="button"
          variant="outline"
          aria-label={`Choose ${label} backend and model`}
          className="w-full justify-between gap-2 font-normal"
        >
          <span className="min-w-0 flex items-center gap-1.5">
            <BackendLabel backend={selectedBackend} className="shrink-0" />
            {providerLabel && (
              <span className="truncate text-muted-foreground">
                · {providerLabel}
              </span>
            )}
            <span className="truncate">· {modelLabel}</span>
          </span>
          <ChevronsUpDown className="h-3.5 w-3.5 shrink-0 opacity-50" />
        </Button>
      </PopoverTrigger>
      <PopoverContent
        align="start"
        className="w-[min(36rem,calc(100vw-4rem))] p-0"
      >
        <BackendModelPickerContent
          open={open}
          selectedBackend={selectedBackend}
          selectedModel={selectedModel}
          selectedProvider={selectedProvider}
          installedBackends={installedBackends}
          customCliProfiles={customCliProfiles}
          onModelChange={handleModelChange}
          onBackendModelChange={handleBackendModelChange}
          onRequestClose={() => setOpen(false)}
          defaultModelOption={{
            value: BACKEND_DEFAULT_MODEL_VALUE,
            label: 'Backend default',
          }}
        />
      </PopoverContent>
    </Popover>
  )
}

interface ModelChoice {
  backend: string
  model: string | null | undefined
  provider: string | null | undefined
  effort: string | null | undefined
}

/** Provider, model, and effort rows of one Mr. Robot step. */
function AutoFixModelFields({
  label,
  defaultEffortLabel,
  choice,
  profiles,
  onChange,
}: {
  label: string
  defaultEffortLabel: string
  choice: ModelChoice
  profiles: CustomCliProfile[]
  onChange: (choice: ModelChoice) => void
}) {
  const catalog = useReasoningCatalog({
    enabled: choice.backend === 'opencode',
  })
  const efforts = getEffortLevels(catalog, choice.backend, choice.model)

  return (
    <>
      {choice.backend === 'claude' && profiles.length > 0 && (
        <InlineField label="Provider" description="Claude custom CLI profile">
          <Select
            value={choice.provider ?? ANTHROPIC_PROVIDER_VALUE}
            onValueChange={value => {
              const provider = value === ANTHROPIC_PROVIDER_VALUE ? null : value
              const needsAlias =
                provider &&
                choice.model &&
                !['opus', 'sonnet', 'haiku'].includes(choice.model)
              onChange({
                ...choice,
                provider,
                model: needsAlias ? 'opus' : choice.model,
              })
            }}
          >
            <SelectTrigger aria-label={`Choose ${label} provider`}>
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value={ANTHROPIC_PROVIDER_VALUE}>
                Anthropic
              </SelectItem>
              {profiles.map(profile => (
                <SelectItem key={profile.name} value={profile.name}>
                  {profile.name}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </InlineField>
      )}
      <InlineField
        label="Model"
        description="Default is the model from the Jean settings"
      >
        <div className={WIDE_CONTROL_CLASS}>
          <AutoFixBackendModelPicker
            label={label}
            backend={choice.backend}
            model={choice.model}
            provider={choice.provider}
            customCliProfiles={profiles}
            onChange={(backend, model, provider) =>
              onChange({
                backend,
                model,
                provider: backend === 'claude' ? provider : null,
                // Drops an effort that the new model does not have.
                effort: getEffortLevels(catalog, backend, model).some(
                  level => level.value === choice.effort
                )
                  ? choice.effort
                  : null,
              })
            }
          />
        </div>
      </InlineField>
      {efforts.length > 0 && (
        <InlineField label="Reasoning effort">
          <Select
            value={choice.effort ?? DEFAULT_EFFORT_VALUE}
            onValueChange={value =>
              onChange({
                ...choice,
                effort: value === DEFAULT_EFFORT_VALUE ? null : value,
              })
            }
          >
            <SelectTrigger aria-label={`Choose ${label} effort`}>
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value={DEFAULT_EFFORT_VALUE}>
                {defaultEffortLabel}
              </SelectItem>
              {efforts.map(level => (
                <SelectItem key={level.value} value={level.value}>
                  {level.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </InlineField>
      )}
    </>
  )
}

/** Saves on blur or Enter, like the text fields of the other panes. */
function NumberField({
  id,
  label,
  description,
  help,
  min = 1,
  placeholder,
  value,
  onCommit,
}: {
  id: string
  label: string
  description: string
  help?: string
  /** With 0, the field shows 0 as blank. */
  min?: 0 | 1
  placeholder?: string
  value: number
  onCommit: (value: number) => void
}) {
  const [draft, setDraft] = useState<string | null>(null)
  const commit = () => {
    if (draft === null) return
    const parsed = Number.parseInt(draft, 10)
    onCommit(Number.isFinite(parsed) ? Math.max(min, parsed) : min)
    setDraft(null)
  }

  return (
    <InlineField
      label={label}
      description={description}
      help={help}
      htmlFor={id}
      // Keeps the short input on the label line on mobile too.
      className="flex-row items-center"
    >
      <Input
        id={id}
        type="number"
        inputMode="numeric"
        min={min}
        placeholder={placeholder}
        value={draft ?? (value || '')}
        onChange={event => setDraft(event.target.value)}
        onBlur={commit}
        onKeyDown={event => {
          if (event.key === 'Enter') event.currentTarget.blur()
        }}
        className="text-base md:text-sm"
      />
    </InlineField>
  )
}

function HourSelect({
  label,
  hour,
  onChange,
}: {
  label: string
  hour: number
  onChange: (hour: number) => void
}) {
  return (
    <Select value={String(hour)} onValueChange={value => onChange(+value)}>
      <SelectTrigger aria-label={label} className="sm:w-28!">
        <SelectValue />
      </SelectTrigger>
      <SelectContent>
        {HOUR_OPTIONS.map(option => (
          <SelectItem key={option} value={String(option)}>
            {formatHour(option)}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  )
}

/** Shows a change at once and saves it. */
function useAutoFixSettings(
  projectId: string,
  saved: ProjectAutoFixSettings
): [ProjectAutoFixSettings, (patch: Partial<ProjectAutoFixSettings>) => void] {
  const { mutateAsync } = useUpdateProjectSettings()
  const [draft, setDraft] = useState<ProjectAutoFixSettings | null>(null)
  const draftRef = useRef<ProjectAutoFixSettings | null>(null)
  const savingRef = useRef(false)

  const reset = () => {
    draftRef.current = null
    setDraft(null)
  }

  // A refetch during a save can hold older values than the draft.
  useEffect(() => {
    if (!savingRef.current) reset()
  }, [saved])

  const update = async (patch: Partial<ProjectAutoFixSettings>) => {
    const current = draftRef.current ?? saved
    const next = normalizeAutoFixSettings({ ...current, ...patch })
    if (!hasAutoFixSettingsChanges(current, next)) return
    draftRef.current = next
    setDraft(next)
    // Each save sends all settings, so two saves must not run together.
    if (savingRef.current) return
    savingRef.current = true
    try {
      let sent: ProjectAutoFixSettings | null = null
      while (draftRef.current && draftRef.current !== sent) {
        sent = draftRef.current
        await mutateAsync({ projectId, autoFixSettings: sent })
      }
    } catch {
      // The mutation shows the error. Show the saved values again.
      reset()
    } finally {
      savingRef.current = false
    }
  }

  return [draft ?? saved, patch => void update(patch)]
}

export function AutoFixPane({ projectId }: { projectId: string }) {
  const { data: projects = [] } = useProjects()
  const project = projects.find(p => p.id === projectId)
  const { data: gitProviderInfo } = useProjectGitProvider(project?.path, {
    projectId,
  })
  const isGitHub = (gitProviderInfo?.provider ?? 'github') === 'github'
  const { installedBackends } = useInstalledBackends()
  const { data: preferences } = usePreferences()
  const profiles = preferences?.custom_cli_profiles ?? []
  const { data: githubLabels = [] } = useGitHubLabels(
    project?.path ?? null,
    project?.id,
    { enabled: Boolean(project?.path && !project?.is_folder && isGitHub) }
  )
  const saved = useMemo(
    () => buildAutoFixSettings(project?.auto_fix_settings, installedBackends),
    [project?.auto_fix_settings, installedBackends]
  )
  const [settings, update] = useAutoFixSettings(projectId, saved)

  if (!isGitHub) {
    return (
      <div className="space-y-10">
        <SettingsSection
          title={
            <span className="inline-flex items-center gap-2">
              Automation
              <BetaBadge />
            </span>
          }
        >
          <p className="text-sm text-muted-foreground">
            Auto-Fix is available only for GitHub projects.
          </p>
          {settings.enabled && (
            <InlineField
              label="Enable Mr. Robot"
              description="Plans open GitHub issues, one worktree per issue"
              htmlFor="mr-robot-enabled"
            >
              <Switch
                id="mr-robot-enabled"
                checked={settings.enabled}
                onCheckedChange={enabled => update({ enabled })}
              />
            </InlineField>
          )}
        </SettingsSection>
      </div>
    )
  }

  return (
    <div className="space-y-10">
      <SettingsSection
        title={
          <span className="inline-flex items-center gap-2">
            Automation
            <BetaBadge />
          </span>
        }
      >
        <InlineField
          label="Enable Mr. Robot"
          description="Plans open GitHub issues, one worktree per issue"
          htmlFor="mr-robot-enabled"
        >
          <Switch
            id="mr-robot-enabled"
            checked={settings.enabled}
            onCheckedChange={enabled => update({ enabled })}
          />
        </InlineField>
      </SettingsSection>

      <SettingsSection title="Issues">
        <InlineField
          label="Included labels"
          description="Issues need one of these labels"
          help="Without a label, only issues from repository owners, members, and collaborators start. An issue from an unknown author starts only after a maintainer adds one of these labels. Labels from the author, a bot, or an issue template do not count. If the author edits the issue later, a maintainer must remove the label and add it again. Mr. Robot does not send comments from unknown authors to the agent."
        >
          <div className={WIDE_CONTROL_CLASS}>
            <GitHubLabelMultiSelect
              label="Included labels"
              labels={githubLabels}
              selected={settings.included_labels ?? []}
              placeholder="Trusted authors only"
              onChange={included_labels => update({ included_labels })}
            />
          </div>
        </InlineField>
        <InlineField
          label="Excluded labels"
          description="Issues with one of these labels never start"
        >
          <div className={WIDE_CONTROL_CLASS}>
            <GitHubLabelMultiSelect
              label="Excluded labels"
              labels={githubLabels}
              selected={settings.excluded_labels ?? []}
              placeholder="None"
              onChange={excluded_labels => update({ excluded_labels })}
            />
          </div>
        </InlineField>
        <InlineField
          label="Priority labels"
          description="These issues start first"
          help="The order is the order in which you select the labels. After that, the oldest issue starts first."
        >
          <div className={WIDE_CONTROL_CLASS}>
            <GitHubLabelMultiSelect
              label="Priority labels"
              labels={githubLabels}
              selected={settings.priority_labels ?? []}
              placeholder="Oldest first"
              onChange={priority_labels => update({ priority_labels })}
            />
          </div>
        </InlineField>
      </SettingsSection>

      <SettingsSection title="Planning">
        <AutoFixModelFields
          label="planning"
          defaultEffortLabel="Default"
          choice={{
            backend: settings.planning_backend,
            model: settings.planning_model,
            provider: settings.planning_provider,
            effort: settings.planning_effort,
          }}
          profiles={profiles}
          onChange={choice =>
            update({
              planning_backend: choice.backend,
              planning_model: choice.model,
              planning_provider: choice.provider,
              planning_effort: choice.effort,
            })
          }
        />
      </SettingsSection>

      <SettingsSection title="Building">
        <InlineField
          label="Approve plans automatically"
          description="Builds ready plans with Full access"
          help="Plans that need information or are too large wait for you."
          htmlFor="mr-robot-auto-yolo"
        >
          <Switch
            id="mr-robot-auto-yolo"
            checked={settings.auto_yolo_enabled ?? false}
            onCheckedChange={auto_yolo_enabled => update({ auto_yolo_enabled })}
          />
        </InlineField>
        {settings.auto_yolo_enabled && (
          <>
            <InlineField
              label="Open draft PRs"
              description="Reviews the build, then pushes the branch"
              help="Mr. Robot fixes blocking review findings one time before it opens the draft pull request."
              htmlFor="mr-robot-auto-pr"
            >
              <Switch
                id="mr-robot-auto-pr"
                checked={settings.auto_pr_enabled ?? false}
                onCheckedChange={auto_pr_enabled => update({ auto_pr_enabled })}
              />
            </InlineField>
            <AutoFixModelFields
              label="Full access"
              defaultEffortLabel="Default (Medium)"
              choice={{
                backend: settings.yolo_backend,
                model: settings.yolo_model,
                provider: settings.yolo_provider,
                effort: settings.yolo_effort,
              }}
              profiles={profiles}
              onChange={choice =>
                update({
                  yolo_backend: choice.backend,
                  yolo_model: choice.model,
                  yolo_provider: choice.provider,
                  yolo_effort: choice.effort,
                })
              }
            />
          </>
        )}
      </SettingsSection>

      <SettingsSection title="Schedule">
        <NumberField
          id="mr-robot-interval"
          label="Scan interval"
          description="Minutes between scans"
          value={settings.interval_minutes}
          onCommit={interval_minutes => update({ interval_minutes })}
        />
        <InlineField
          label="Active hours"
          description="Starts issues only in this window (server time)"
          help="The window can go past midnight, for example 8:00 PM to 8:00 AM."
          htmlFor="mr-robot-active-hours"
        >
          <Switch
            id="mr-robot-active-hours"
            checked={settings.active_hours_enabled ?? false}
            onCheckedChange={active_hours_enabled =>
              update({ active_hours_enabled })
            }
          />
        </InlineField>
        {settings.active_hours_enabled && (
          <InlineField label="Hours">
            <div className="flex min-w-0 flex-1 items-center gap-2">
              <HourSelect
                label="From"
                hour={settings.active_hours_start ?? 20}
                onChange={active_hours_start => update({ active_hours_start })}
              />
              <span className="text-sm text-muted-foreground">to</span>
              <HourSelect
                label="To"
                hour={settings.active_hours_end ?? 8}
                onChange={active_hours_end => update({ active_hours_end })}
              />
            </div>
          </InlineField>
        )}
      </SettingsSection>

      <SettingsSection title="Limits">
        <NumberField
          id="mr-robot-issue-limit"
          label="Issues per scan"
          description="New issues that one scan starts"
          value={settings.issue_limit}
          onCommit={issue_limit => update({ issue_limit })}
        />
        <NumberField
          id="mr-robot-max-per-day"
          label="Issues per day"
          description="Blank means no limit"
          help="The day changes at midnight on the Jean server. Issues that you start yourself count too, but the limit does not stop them."
          min={0}
          placeholder="No limit"
          value={settings.max_issues_per_day ?? 0}
          onCommit={max_issues_per_day => update({ max_issues_per_day })}
        />
        <NumberField
          id="mr-robot-max-worktrees"
          label="Active worktrees"
          description="Worktrees that work or wait for your answer"
          value={settings.max_parallel_worktrees}
          onCommit={max_parallel_worktrees =>
            update({ max_parallel_worktrees })
          }
        />
        <NumberField
          id="mr-robot-max-unreviewed"
          label="Unreviewed results"
          description="New work stops at this number"
          help="A finished worktree counts until its issue closes, you skip the issue, or you archive or delete the worktree."
          value={settings.max_unreviewed_worktrees ?? 5}
          onCommit={max_unreviewed_worktrees =>
            update({ max_unreviewed_worktrees })
          }
        />
      </SettingsSection>
    </div>
  )
}
