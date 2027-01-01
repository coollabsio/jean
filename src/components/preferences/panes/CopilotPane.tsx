import { useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { NativeSelect } from '@/components/ui/native-select'
import { Button } from '@/components/ui/button'
import { SettingsSection } from '../SettingsSection'
import { InlineField } from '../InlineField'
import { MaxSubagentsInput } from './MaxSubagentsInput'
import { BackendCliSourceSelect } from '../BackendCliSourceSelect'
import {
  COPILOT_FALLBACK_MODELS,
  copilotCliQueryKeys,
  useAvailableCopilotModels,
  useAvailableCopilotVersions,
  useCopilotCliStatus,
  useCopilotInstallProgress,
  useCopilotPathDetection,
  useInstallCopilotCli,
  useUninstallCopilotCli,
} from '@/services/copilot-cli'
import { usePatchPreferences, usePreferences } from '@/services/preferences'
import { useSettingsCliLoginModal } from '@/hooks/useSettingsCliLoginModal'

const LATEST = 'latest'

export function CopilotPane() {
  const status = useCopilotCliStatus()
  const installed = !!status.data?.installed
  const models = useAvailableCopilotModels({ enabled: installed })
  const versions = useAvailableCopilotVersions()
  const install = useInstallCopilotCli()
  const uninstall = useUninstallCopilotCli()
  const [progress, resetProgress] = useCopilotInstallProgress()
  const openCliLoginModal = useSettingsCliLoginModal()
  const pathDetection = useCopilotPathDetection()
  const { data: preferences } = usePreferences()
  const patch = usePatchPreferences()
  const queryClient = useQueryClient()
  const [selectedVersion, setSelectedVersion] = useState(LATEST)

  const source = preferences?.copilot_cli_source ?? 'jean'
  const selectedModel = preferences?.selected_copilot_model ?? 'copilot/auto'
  const rawModels = models.data?.length ? models.data : COPILOT_FALLBACK_MODELS
  // Namespace ids as `copilot/<id>` so the stored value matches the toolbar
  // picker's format (prevents `auto` colliding with other backends).
  const modelOptions = rawModels.map(model => ({
    value: `copilot/${model.id}`,
    label: model.label,
  }))
  // Keep a saved model selectable before the live model list has loaded.
  const visibleModelOptions = modelOptions.some(
    option => option.value === selectedModel
  )
    ? modelOptions
    : [
        ...modelOptions,
        {
          value: selectedModel,
          label: selectedModel.replace(/^copilot\//, ''),
        },
      ]
  const stableVersions = (versions.data ?? []).filter(
    release => !release.prerelease && release.version !== LATEST
  )
  const managedBusy = install.isPending || uninstall.isPending

  const runInstall = (version: string) => {
    resetProgress()
    install.mutate(version)
  }

  const setSource = (value: 'jean' | 'path') => {
    patch.mutate(
      { copilot_cli_source: value },
      {
        onSuccess: () => {
          queryClient.invalidateQueries({ queryKey: copilotCliQueryKeys.all })
        },
      }
    )
  }

  return (
    <div className="w-full max-w-3xl space-y-6">
      <p className="text-sm text-muted-foreground">
        GitHub Copilot CLI, running over its Agent Client Protocol (ACP) server.
      </p>
      <SettingsSection title="CLI source">
        <BackendCliSourceSelect
          value={source}
          onValueChange={setSource}
          backendName="Copilot CLI"
          managedDescription="Jean installs an isolated Copilot CLI from the GitHub release binaries."
          path={pathDetection.data?.path}
          pathVersion={pathDetection.data?.version}
          pathFound={!!pathDetection.data?.found}
        />
      </SettingsSection>

      <SettingsSection title="CLI installation">
        {source === 'jean' ? (
          <div className="space-y-2">
            <div className="flex flex-wrap items-center gap-2">
              <NativeSelect
                aria-label="Version"
                compact
                className="h-8 bg-background py-0 pl-2 pr-7 text-sm"
                value={selectedVersion}
                disabled={managedBusy}
                onChange={event => setSelectedVersion(event.target.value)}
              >
                <option value={LATEST}>Latest</option>
                {stableVersions.map(release => (
                  <option key={release.version} value={release.version}>
                    {release.version}
                  </option>
                ))}
              </NativeSelect>
              {installed ? (
                <>
                  <Button
                    size="sm"
                    variant="outline"
                    disabled={managedBusy}
                    onClick={() => runInstall(selectedVersion)}
                  >
                    {selectedVersion === LATEST
                      ? 'Update'
                      : `Install ${selectedVersion}`}
                  </Button>
                  <Button
                    size="sm"
                    variant="ghost"
                    disabled={managedBusy}
                    onClick={() => uninstall.mutate()}
                  >
                    {uninstall.isPending ? 'Removing…' : 'Uninstall'}
                  </Button>
                </>
              ) : (
                <Button
                  size="sm"
                  disabled={managedBusy || status.isLoading}
                  onClick={() => runInstall(selectedVersion)}
                >
                  {install.isPending ? 'Installing…' : 'Install'}
                </Button>
              )}
            </div>
            <p className="text-xs text-muted-foreground">
              {install.isPending
                ? (progress?.message ?? 'Installing Copilot CLI…')
                : status.isLoading
                  ? 'Checking Jean-managed installation…'
                  : installed
                    ? `Installed ${status.data?.version ?? 'version unknown'} · ${status.data?.path ?? 'managed path'}`
                    : 'Jean-managed Copilot CLI is not installed.'}
            </p>
          </div>
        ) : (
          <div className="space-y-2 text-sm">
            {pathDetection.data?.found ? (
              `Using ${pathDetection.data.path}${pathDetection.data.version ? ` · ${pathDetection.data.version}` : ''}`
            ) : (
              <>Install Copilot CLI on your PATH, then select Refresh.</>
            )}
            <div>
              <Button
                size="sm"
                variant="outline"
                disabled={pathDetection.isFetching}
                onClick={() => pathDetection.refetch()}
              >
                {pathDetection.isFetching ? 'Refreshing…' : 'Refresh'}
              </Button>
            </div>
          </div>
        )}
      </SettingsSection>

      <SettingsSection title="Authentication">
        <div className="space-y-2">
          <div className="flex items-center justify-between gap-4 text-sm">
            <span>
              {installed
                ? 'Sign in to GitHub Copilot before the first session.'
                : 'Select an installed Copilot CLI source first.'}
            </span>
            {installed && (
              <Button
                size="sm"
                onClick={() =>
                  openCliLoginModal(
                    'copilot',
                    status.data?.path ?? 'copilot',
                    ['login'],
                    'login'
                  )
                }
              >
                Login
              </Button>
            )}
          </div>
          <p className="text-xs text-muted-foreground">
            Login runs{' '}
            <code className="rounded bg-muted px-1 py-0.5">copilot login</code>.
            Jean does not check the sign-in state.
          </p>
        </div>
      </SettingsSection>

      <SettingsSection title="Default model">
        <NativeSelect
          aria-label="Default model"
          fullWidth
          className="bg-background py-0"
          value={selectedModel}
          onChange={event =>
            patch.mutate({ selected_copilot_model: event.target.value })
          }
        >
          {visibleModelOptions.map(model => (
            <option key={model.value} value={model.value}>
              {model.label}
            </option>
          ))}
        </NativeSelect>
      </SettingsSection>

      <SettingsSection title="Subagents">
        <InlineField
          label="Max subagents"
          description="Subagents Copilot can run at once (1-256)"
          help="Sets COPILOT_SUBAGENT_MAX_CONCURRENT for Jean's Copilot runs. Empty uses Copilot's default, which depends on your plan. Your plan's limit may still apply."
        >
          <MaxSubagentsInput
            ariaLabel="Copilot max subagents"
            placeholder="Plan default"
            max={256}
            value={preferences?.copilot_max_concurrent_subagents ?? null}
            onCommit={value =>
              patch.mutate({ copilot_max_concurrent_subagents: value })
            }
            onReset={() =>
              patch.mutate({ copilot_max_concurrent_subagents: null })
            }
          />
        </InlineField>
      </SettingsSection>
    </div>
  )
}
