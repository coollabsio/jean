import { DesktopBackendModelPicker } from '@/components/chat/toolbar/DesktopBackendModelPicker'
import { useInstalledBackends } from '@/hooks/useInstalledBackends'
import { resolveSelectedModelForBackend } from '@/lib/session-defaults'
import { usePreferences } from '@/services/preferences'
import type { InvestigationOverride } from '@/store/ui-store'
import {
  resolveMagicPromptBackend,
  resolveMagicPromptProvider,
} from '@/types/preferences'

/**
 * Model for "Investigate". Until the user picks one it shows the default, and
 * each session uses the defaults of its own project.
 */
export function InvestigateWithPicker({
  kind,
  serverId,
  value,
  onChange,
}: {
  kind: 'issue' | 'pr'
  serverId: string | undefined
  value: InvestigationOverride | undefined
  onChange: (value: InvestigationOverride) => void
}) {
  const { data: preferences } = usePreferences(serverId)
  const { installedBackends } = useInstalledBackends({ serverId })
  const backend =
    value?.backend ??
    resolveMagicPromptBackend(
      preferences?.magic_prompt_backends,
      `investigate_${kind}_backend`,
      preferences?.default_backend
    ) ??
    'claude'
  const provider = value
    ? (value.provider ?? null)
    : backend === 'claude'
      ? (resolveMagicPromptProvider(
          preferences?.magic_prompt_providers,
          `investigate_${kind}_provider`,
          preferences?.default_provider
        ) ?? null)
      : null
  const model =
    value?.model ??
    resolveSelectedModelForBackend(
      backend,
      preferences?.magic_prompt_models?.[`investigate_${kind}_model`],
      preferences
    )

  return (
    <div className="flex min-w-0 max-w-72 items-center gap-1.5 sm:max-w-96">
      <span className="hidden shrink-0 text-xs text-muted-foreground sm:inline">
        Investigate with
      </span>
      <DesktopBackendModelPicker
        triggerClassName="!flex h-6 min-w-0 shrink border-transparent bg-transparent px-2"
        keyboardShortcuts={false}
        selectedBackend={backend}
        selectedModel={model}
        selectedProvider={provider === '__anthropic__' ? null : provider}
        installedBackends={installedBackends}
        customCliProfiles={preferences?.custom_cli_profiles ?? []}
        onProviderChange={next =>
          onChange({
            backend: 'claude',
            provider: next === '__anthropic__' ? null : next,
            model:
              next === '__anthropic__'
                ? resolveSelectedModelForBackend(
                    'claude',
                    undefined,
                    preferences
                  )
                : 'sonnet',
          })
        }
        onModelChange={next => onChange({ backend, provider, model: next })}
        onBackendModelChange={(nextBackend, next) =>
          onChange({
            backend: nextBackend,
            provider: nextBackend === 'claude' ? provider : null,
            model: next,
          })
        }
      />
    </div>
  )
}
