import { ChevronDown, ChevronsUpDown, Zap } from '@/components/icons/reicon'
import {
  createElement,
  useCallback,
  useMemo,
  useState,
  type ReactNode,
} from 'react'
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from '@/components/ui/popover'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import {
  getModelFastInfo,
  type CliBackend,
  type CustomCliProfile,
} from '@/types/preferences'
import { useAvailableOpencodeModels } from '@/services/opencode-cli'
import { useAvailableCursorModels } from '@/services/cursor-cli'
import { useAvailablePiModels } from '@/services/pi-cli'
import { useAvailableCommandCodeModels } from '@/services/commandcode-cli'
import { useAvailableGrokModels } from '@/services/grok-cli'
import { useAvailableKimiModels } from '@/services/kimi-cli'
import { useAvailableDevinModels } from '@/services/devin-cli'
import { useAvailableAntigravityModels } from '@/services/antigravity-cli'
import { useAvailableMuseModels } from '@/services/muse-cli'
import { cn } from '@/lib/utils'
import { Kbd } from '@/components/ui/kbd'
import {
  getBackendIcon,
  getBackendPlainLabel,
} from '@/components/ui/backend-label'
import { BackendModelPickerContent } from '@/components/chat/toolbar/BackendModelPickerContent'
import {
  formatCursorModelLabel,
  formatOpencodeModelLabel,
  formatPiModelLabel,
  getProviderDisplayName,
} from '@/components/chat/toolbar/toolbar-utils'
import { ANTIGRAVITY_MODEL_OPTIONS } from '@/components/chat/toolbar/toolbar-options'
import { useToolbarDerivedState } from '@/components/chat/toolbar/useToolbarDerivedState'
import { useToolbarDropdownShortcuts } from '@/components/chat/toolbar/useToolbarDropdownShortcuts'
import { useIsMobile } from '@/hooks/use-mobile'
import { isNativeApp } from '@/lib/environment'

interface DesktopBackendModelPickerProps {
  disabled?: boolean
  sessionHasMessages?: boolean
  providerLocked?: boolean
  triggerClassName?: string
  selectedBackend: CliBackend
  selectedModel: string
  selectedProvider: string | null
  installedBackends: CliBackend[]
  customCliProfiles: CustomCliProfile[]
  onProviderChange?: (provider: string) => void
  onModelChange: (model: string) => void
  onBackendModelChange: (backend: CliBackend, model: string) => void
  /** Extra first option in every backend list, e.g. "Default model" */
  defaultModelOption?: { value: string; label: string }
  /** Replaces the backend · model text in the trigger */
  triggerLabel?: ReactNode
  /** Register the ⌘⇧M / Tab picker shortcuts (chat toolbar only) */
  keyboardShortcuts?: boolean
  /** Extra classes for the popover, e.g. a z-index above a raised dialog */
  popoverClassName?: string
  /** Column right of the model list, e.g. reasoning levels */
  sidePanel?: ReactNode
  /** Row under the model list, e.g. provider and permissions */
  footer?: ReactNode
  /** Extra text after the model name in the trigger */
  triggerSuffix?: ReactNode
  /** Text trigger without icon and box, for a row in a card */
  plainTrigger?: boolean
  /** Close after a model pick. False keeps the picker open for more changes. */
  closeOnSelect?: boolean
}

export function DesktopBackendModelPicker({
  disabled = false,
  sessionHasMessages,
  providerLocked,
  triggerClassName,
  selectedBackend,
  selectedModel,
  selectedProvider,
  installedBackends,
  customCliProfiles,
  onProviderChange,
  onModelChange,
  onBackendModelChange,
  defaultModelOption,
  triggerLabel,
  keyboardShortcuts = true,
  popoverClassName,
  sidePanel,
  footer,
  triggerSuffix,
  plainTrigger = false,
  closeOnSelect = true,
}: DesktopBackendModelPickerProps) {
  const isMobile = useIsMobile()
  const [open, setOpen] = useState(false)
  // Keyboard-only affordances (Tab shortcut hint + handler) are native-desktop only
  const keyboardShortcutsEnabled =
    keyboardShortcuts && isNativeApp() && !isMobile

  useToolbarDropdownShortcuts({
    setModelDropdownOpen: setOpen,
    enabled: keyboardShortcutsEnabled,
  })
  // ⌘⇧E / ⌘⇧P opened standalone dropdowns before they moved in here.
  useToolbarDropdownShortcuts({
    setThinkingDropdownOpen: sidePanel ? setOpen : undefined,
    setProviderDropdownOpen: footer ? setOpen : undefined,
    enabled: keyboardShortcuts,
  })

  const { data: availableOpencodeModels, isError: opencodeModelsError } =
    useAvailableOpencodeModels({
      enabled: installedBackends.includes('opencode'),
    })
  const { data: availableCursorModels } = useAvailableCursorModels({
    enabled: installedBackends.includes('cursor'),
  })
  const { data: availablePiModels } = useAvailablePiModels({
    enabled: installedBackends.includes('pi'),
  })
  const { data: availableCommandCodeModels } = useAvailableCommandCodeModels({
    enabled: installedBackends.includes('commandcode'),
  })
  const { data: availableGrokModels } = useAvailableGrokModels({
    enabled: installedBackends.includes('grok'),
  })
  const { data: availableKimiModels } = useAvailableKimiModels({
    enabled: installedBackends.includes('kimi'),
  })
  const { data: availableDevinModels } = useAvailableDevinModels({
    enabled: installedBackends.includes('devin'),
  })
  const { data: availableAntigravityModels } = useAvailableAntigravityModels({
    enabled: installedBackends.includes('antigravity'),
  })
  const { data: availableMuseModels } = useAvailableMuseModels({
    enabled: installedBackends.includes('muse'),
  })

  const opencodeModelOptions = useMemo(() => {
    if (opencodeModelsError) return []
    return availableOpencodeModels?.map(model => ({
      value: model,
      label: formatOpencodeModelLabel(model),
    }))
  }, [availableOpencodeModels, opencodeModelsError])
  const cursorModelOptions = useMemo(
    () =>
      availableCursorModels?.length
        ? availableCursorModels.map(model => ({
            value: `cursor/${model.id}`,
            label: model.label || formatCursorModelLabel(model.id),
          }))
        : undefined,
    [availableCursorModels]
  )
  const piModelOptions = useMemo(
    () =>
      availablePiModels?.map(model => ({
        value: `pi/${model.id}`,
        label: model.label || formatPiModelLabel(model.id),
        is_default: model.is_default,
      })),
    [availablePiModels]
  )
  const commandcodeModelOptions = useMemo(
    () =>
      availableCommandCodeModels?.map(model => ({
        value: `commandcode/${model.id}`,
        label: model.label,
      })),
    [availableCommandCodeModels]
  )
  const grokModelOptions = useMemo(
    () =>
      availableGrokModels?.map(model => ({
        value: `grok/${model.id}`,
        label: model.label,
      })),
    [availableGrokModels]
  )
  const kimiModelOptions = useMemo(
    () =>
      availableKimiModels?.map(model => ({
        value: `kimi/${model.id}`,
        label: model.label,
      })),
    [availableKimiModels]
  )
  const devinModelOptions = useMemo(
    () =>
      availableDevinModels?.map(model => ({
        value: `devin/${model.id}`,
        label: model.label,
      })),
    [availableDevinModels]
  )
  const antigravityModelOptions = useMemo(
    () =>
      availableAntigravityModels?.map(model => ({
        value: `antigravity/${model.id}`,
        label: model.label,
      })),
    [availableAntigravityModels]
  )
  const museModelOptions = useMemo(
    () =>
      availableMuseModels?.map(model => ({
        value: model.id,
        label: model.label,
      })),
    [availableMuseModels]
  )

  const {
    backendModelSections,
    selectedModelLabel: derivedSelectedModelLabel,
  } = useToolbarDerivedState({
    selectedBackend,
    selectedProvider,
    selectedModel,
    opencodeModelOptions,
    cursorModelOptions,
    piModelOptions,
    commandcodeModelOptions,
    grokModelOptions,
    kimiModelOptions,
    museModelOptions,
    devinModelOptions,
    customCliProfiles,
    installedBackends,
  })

  // useToolbarDerivedState resolves Antigravity labels from the static option
  // list only — prefer the CLI-reported label for the trigger when available.
  const selectedModelLabel = useMemo(() => {
    if (defaultModelOption && selectedModel === defaultModelOption.value)
      return defaultModelOption.label
    if (selectedBackend !== 'antigravity') return derivedSelectedModelLabel
    return (
      antigravityModelOptions?.find(option => option.value === selectedModel)
        ?.label ??
      ANTIGRAVITY_MODEL_OPTIONS.find(option => option.value === selectedModel)
        ?.label ??
      derivedSelectedModelLabel
    )
  }, [
    antigravityModelOptions,
    defaultModelOption,
    derivedSelectedModelLabel,
    selectedBackend,
    selectedModel,
  ])

  const selectableChoiceCount = useMemo(() => {
    const installedBackendsSet = new Set(installedBackends)
    return backendModelSections
      .filter(section => installedBackendsSet.has(section.backend))
      .reduce((count, section) => count + section.options.length, 0)
  }, [backendModelSections, installedBackends])
  const hasMultipleChoices = selectableChoiceCount > 1

  const backendName = getBackendPlainLabel(selectedBackend)

  const handleOpenChange = useCallback(
    (nextOpen: boolean) => {
      setOpen(nextOpen)
      if (!nextOpen && keyboardShortcuts) {
        window.dispatchEvent(new CustomEvent('focus-chat-input'))
      }
    },
    [keyboardShortcuts]
  )

  return (
    <Popover open={open} onOpenChange={handleOpenChange}>
      <Tooltip>
        <TooltipTrigger asChild>
          <PopoverTrigger asChild>
            <button
              type="button"
              disabled={disabled}
              aria-label="Choose backend and model"
              className={cn(
                'hidden @xl:flex h-8 max-w-[22rem] shrink-0 items-center gap-2 rounded-md border border-border/70 bg-background px-3 text-xs font-medium text-muted-foreground transition-colors hover:bg-muted/80 hover:text-foreground disabled:pointer-events-none disabled:opacity-50',
                plainTrigger &&
                  'flex min-w-0 max-w-full shrink gap-1.5 rounded-sm border-0 bg-transparent px-0 text-sm font-normal hover:bg-transparent',
                triggerClassName
              )}
            >
              {triggerLabel ? (
                <span className="min-w-0 truncate">{triggerLabel}</span>
              ) : (
                <span className="min-w-0 flex items-center gap-1.5">
                  {!plainTrigger &&
                    createElement(getBackendIcon(selectedBackend), {
                      className: 'h-3.5 w-3.5 shrink-0',

                      role: 'img',

                      'aria-label': backendName,
                    })}
                  <span
                    className={cn(
                      'truncate',
                      plainTrigger && 'font-medium text-foreground'
                    )}
                  >
                    {selectedModelLabel}
                  </span>
                  {onProviderChange && selectedBackend === 'claude' && (
                    <span className="truncate text-muted-foreground">
                      · {getProviderDisplayName(selectedProvider)}
                    </span>
                  )}
                  {getModelFastInfo(selectedBackend, selectedModel).isFast && (
                    <Zap
                      className="h-3 w-3 shrink-0 fill-current text-warning"
                      aria-label="Fast mode"
                    />
                  )}
                  {triggerSuffix}
                </span>
              )}
              {keyboardShortcutsEnabled && installedBackends.length > 1 && (
                <Kbd className="ml-1 hidden 2xl:inline-flex">Tab</Kbd>
              )}
              {hasMultipleChoices &&
                (plainTrigger ? (
                  <ChevronDown className="h-3.5 w-3.5 shrink-0 opacity-50" />
                ) : (
                  <ChevronsUpDown
                    className="h-3.5 w-3.5 shrink-0 opacity-50"
                    data-testid="backend-model-picker-chevron"
                  />
                ))}
            </button>
          </PopoverTrigger>
        </TooltipTrigger>
        <TooltipContent>
          {`${backendName} · ${selectedModelLabel}`}
          {keyboardShortcutsEnabled &&
            (installedBackends.length > 1
              ? ' (⌘⇧M) · Tab cycles backend'
              : ' (⌘⇧M)')}
        </TooltipContent>
      </Tooltip>
      <PopoverContent
        align="end"
        className={cn(
          'flex max-h-(--radix-popover-content-available-height) flex-col overflow-y-auto p-0',
          sidePanel
            ? 'w-[min(46rem,calc(100vw-4rem))]'
            : 'w-[min(36rem,calc(100vw-4rem))]',
          popoverClassName
        )}
        onKeyDown={event => {
          if (event.key === 'Escape') {
            event.stopPropagation()
          }
        }}
      >
        <div className="flex min-h-0 max-md:shrink-0 max-md:flex-col">
          <BackendModelPickerContent
            className="min-w-0"
            commandListClassName={sidePanel ? 'max-md:max-h-52' : undefined}
            open={open}
            selectedBackend={selectedBackend}
            selectedProvider={selectedProvider}
            selectedModel={selectedModel}
            installedBackends={installedBackends}
            customCliProfiles={customCliProfiles}
            sessionHasMessages={sessionHasMessages}
            providerLocked={providerLocked}
            onProviderChange={onProviderChange}
            onModelChange={onModelChange}
            onBackendModelChange={onBackendModelChange}
            onRequestClose={() => handleOpenChange(false)}
            closeOnSelect={closeOnSelect}
            defaultModelOption={defaultModelOption}
          />
          {sidePanel}
        </div>
        {footer && (
          <div className="flex items-center gap-1 border-t px-2 py-1.5">
            {footer}
          </div>
        )}
      </PopoverContent>
    </Popover>
  )
}
