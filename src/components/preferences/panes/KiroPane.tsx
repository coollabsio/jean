import { NativeSelect } from '@/components/ui/native-select'
import { Button } from '@/components/ui/button'
import { SettingsSection } from '../SettingsSection'
import { BackendCliSourceSelect } from '../BackendCliSourceSelect'
import {
  KIRO_FALLBACK_MODELS,
  kiroCliQueryKeys,
  useAvailableKiroAgents,
  useAvailableKiroModels,
  useInstallKiroCli,
  useKiroCliAuth,
  useKiroCliStatus,
  useKiroPathDetection,
  useUninstallKiroCli,
  useUpdateKiroCli,
} from '@/services/kiro-cli'
import { usePatchPreferences, usePreferences } from '@/services/preferences'
import { useQueryClient } from '@tanstack/react-query'
import { useSettingsCliLoginModal } from '@/hooks/useSettingsCliLoginModal'

export function KiroPane() {
  const status = useKiroCliStatus()
  const installed = !!status.data?.installed
  const auth = useKiroCliAuth({ enabled: installed })
  const models = useAvailableKiroModels({ enabled: installed })
  const agents = useAvailableKiroAgents({ enabled: installed })
  const install = useInstallKiroCli()
  const update = useUpdateKiroCli()
  const uninstall = useUninstallKiroCli()
  const openCliLoginModal = useSettingsCliLoginModal()
  const pathDetection = useKiroPathDetection()
  const { data: preferences } = usePreferences()
  const patch = usePatchPreferences()
  const queryClient = useQueryClient()
  const source = preferences?.kiro_cli_source ?? 'jean'
  const selectedModel = preferences?.selected_kiro_model ?? 'kiro/auto'
  const rawModels = models.data?.length ? models.data : KIRO_FALLBACK_MODELS
  // Namespace ids as `kiro/<id>` so the stored value matches the toolbar
  // picker's format (prevents `auto` colliding with other backends). The ACP
  // engine strips the prefix; the label stays the bare id for readability.
  const modelOptions = rawModels.map(model => ({
    value: `kiro/${model.id}`,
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
          label: selectedModel.replace(/^kiro\//, ''),
        },
      ]
  // An empty string means "no override" — Kiro picks its own default agent.
  const selectedAgent = preferences?.selected_kiro_agent ?? ''
  const agentOptions = (agents.data ?? []).map(agent => ({
    value: agent.name,
    label: agent.name,
  }))
  // Keep a saved agent selectable before the live agent list has loaded (or
  // when it is no longer advertised), mirroring visibleModelOptions.
  const visibleAgentOptions =
    selectedAgent &&
    !agentOptions.some(option => option.value === selectedAgent)
      ? [...agentOptions, { value: selectedAgent, label: selectedAgent }]
      : agentOptions
  const managedBusy =
    install.isPending || update.isPending || uninstall.isPending

  const setSource = (value: 'jean' | 'path') => {
    patch.mutate(
      { kiro_cli_source: value },
      {
        onSuccess: () => {
          queryClient.invalidateQueries({ queryKey: kiroCliQueryKeys.all })
        },
      }
    )
  }

  return (
    <div className="w-full max-w-3xl space-y-6">
      <p className="text-sm text-muted-foreground">
        Kiro CLI, running over its Agent Client Protocol (ACP) server.
      </p>
      <SettingsSection title="CLI source">
        <BackendCliSourceSelect
          value={source}
          onValueChange={setSource}
          backendName="Kiro CLI"
          managedDescription="Jean installs an isolated Kiro CLI. Its launcher keeps itself up to date."
          path={pathDetection.data?.path}
          pathVersion={pathDetection.data?.version}
          pathFound={!!pathDetection.data?.found}
        />
      </SettingsSection>

      <SettingsSection title="CLI installation">
        {source === 'jean' ? (
          <div className="space-y-2">
            <div className="flex flex-wrap items-center gap-2">
              {installed ? (
                <>
                  <Button
                    size="sm"
                    disabled={managedBusy}
                    onClick={() => update.mutate()}
                  >
                    {update.isPending ? 'Updating…' : 'Update'}
                  </Button>
                  <Button
                    size="sm"
                    variant="outline"
                    disabled={managedBusy}
                    onClick={() => uninstall.mutate()}
                  >
                    {uninstall.isPending ? 'Removing…' : 'Remove'}
                  </Button>
                </>
              ) : (
                <Button
                  size="sm"
                  disabled={managedBusy || status.isLoading}
                  onClick={() => install.mutate('latest')}
                >
                  {install.isPending ? 'Installing…' : 'Install latest'}
                </Button>
              )}
            </div>
            <p className="text-xs text-muted-foreground">
              {status.isLoading
                ? 'Checking Jean-managed installation…'
                : installed
                  ? `Installed ${status.data?.version ?? 'version unknown'} · ${status.data?.path ?? 'managed path'}`
                  : 'Jean-managed Kiro CLI is not installed.'}
            </p>
          </div>
        ) : (
          <div className="space-y-2 text-sm">
            {pathDetection.data?.found ? (
              `Using ${pathDetection.data.path}${pathDetection.data.version ? ` · ${pathDetection.data.version}` : ''}`
            ) : (
              <>Install Kiro CLI on your PATH, then select Refresh.</>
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
              {!installed
                ? 'Select an installed Kiro CLI source first.'
                : auth.isLoading
                  ? 'Checking authentication…'
                  : auth.data?.authenticated
                    ? 'Authenticated'
                    : auth.data?.timedOut
                      ? 'Auth check timed out. Try again or run `kiro-cli login` manually.'
                      : `Not authenticated${auth.data?.error ? ` · ${auth.data.error}` : ''}`}
            </span>
            {installed && (
              <div className="flex items-center gap-2">
                {auth.data?.timedOut && (
                  <Button
                    size="sm"
                    variant="outline"
                    disabled={auth.isFetching}
                    onClick={() => auth.refetch()}
                  >
                    {auth.isFetching ? 'Retrying…' : 'Retry'}
                  </Button>
                )}
                <Button
                  size="sm"
                  onClick={() =>
                    openCliLoginModal(
                      'kiro',
                      status.data?.path ?? 'kiro-cli',
                      ['login'],
                      'login'
                    )
                  }
                >
                  {auth.data?.authenticated ? 'Relogin' : 'Login'}
                </Button>
              </div>
            )}
          </div>
          <p className="text-xs text-muted-foreground">
            Login runs{' '}
            <code className="rounded bg-muted px-1 py-0.5">kiro-cli login</code>
            .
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
            patch.mutate({ selected_kiro_model: event.target.value })
          }
        >
          {visibleModelOptions.map(model => (
            <option key={model.value} value={model.value}>
              {model.label}
            </option>
          ))}
        </NativeSelect>
      </SettingsSection>

      <SettingsSection title="Default agent">
        <NativeSelect
          aria-label="Default agent"
          fullWidth
          className="bg-background py-0"
          value={selectedAgent}
          onChange={event =>
            patch.mutate({
              selected_kiro_agent: event.target.value || null,
            })
          }
        >
          <option value="">Kiro default (no override)</option>
          {visibleAgentOptions.map(agent => (
            <option key={agent.value} value={agent.value}>
              {agent.label}
            </option>
          ))}
        </NativeSelect>
        <p className="text-xs text-muted-foreground">
          Agents come from{' '}
          <code className="rounded bg-muted px-1 py-0.5">
            kiro-cli agent list
          </code>
          . A selected agent only applies if this Kiro build advertises it in
          the session mode selector; otherwise Kiro uses its default.
        </p>
      </SettingsSection>
    </div>
  )
}
