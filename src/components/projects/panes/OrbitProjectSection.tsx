import { RefreshCw } from '@/components/icons/reicon'
import { useQueryClient } from '@tanstack/react-query'
import { SettingsSection } from '@/components/preferences/SettingsSection'
import { InlineField } from '@/components/preferences/InlineField'
import { OrbitSettingsForm } from '@/components/shared/OrbitSettingsForm'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { cn } from '@/lib/utils'
import { usePreferences } from '@/services/preferences'
import { useProjects } from '@/services/projects'
import {
  hasGlobalOrbitToken,
  hasOrbitAccess,
  isOrbitAuthError,
  orbitQueryKeys,
  useOrbitProjects,
  useOrbitWorkspaces,
  useUpdateProjectOrbitSettings,
} from '@/services/orbit'
import type { OrbitProjectSettings } from '@/types/projects'
import { overrideHint } from './override-hint'

const TOKEN_WORKSPACE = '__token__'

function errorText(error: unknown): string {
  const message = error instanceof Error ? error.message : String(error)
  return isOrbitAuthError(error)
    ? message
    : `Could not load from Orbit: ${message}`
}

/** Per-project Orbit overrides, workspace, and project filter. */
export function OrbitProjectSection({ projectId }: { projectId: string }) {
  const { data: projects = [] } = useProjects()
  const project = projects.find(candidate => candidate.id === projectId)
  const { data: preferences } = usePreferences(project?.serverId)
  const updateOrbit = useUpdateProjectOrbitSettings()
  const queryClient = useQueryClient()

  const settings: OrbitProjectSettings = project?.orbit ?? {}
  const workspaceId = settings.workspace_id ?? ''
  const selectedIds = settings.project_ids ?? []
  const hasAccess = hasOrbitAccess(project, preferences)
  const {
    data: workspaces = [],
    isFetching: workspacesLoading,
    error: workspacesError,
  } = useOrbitWorkspaces(projectId, { enabled: hasAccess })
  const {
    data: orbitProjects = [],
    isFetching: projectsLoading,
    error: projectsError,
  } = useOrbitProjects(projectId, workspaceId, { enabled: hasAccess })

  const save = (patch: Partial<OrbitProjectSettings>) =>
    updateOrbit.mutateAsync({
      projectId,
      settings: { ...settings, ...patch },
    })

  const toggleProject = (id: string, checked: boolean) => {
    const next = checked
      ? [...selectedIds, id]
      : selectedIds.filter(existing => existing !== id)
    void save({ project_ids: next.length > 0 ? next : null })
  }

  const refresh = () => {
    queryClient.invalidateQueries({
      queryKey: orbitQueryKeys.workspaces(projectId),
    })
    queryClient.invalidateQueries({
      queryKey: [...orbitQueryKeys.all, 'projects', projectId],
    })
  }

  const loading = workspacesLoading || projectsLoading
  const busy = loading || updateOrbit.isPending

  return (
    <SettingsSection title="Orbit Integration">
      <OrbitSettingsForm
        key={projectId}
        saved={{
          apiToken: settings.api_token ?? '',
          baseUrl: settings.base_url ?? '',
        }}
        hints={{
          apiToken: overrideHint(
            !!settings.api_token,
            hasGlobalOrbitToken(preferences) ? 'token set' : 'none'
          ),
          baseUrl: overrideHint(
            !!settings.base_url,
            preferences?.orbit_base_url || 'Orbit Cloud'
          ),
        }}
        isSaving={updateOrbit.isPending}
        onSave={changes =>
          save({
            // A new token or instance can point at another workspace, so
            // the old workspace and project IDs no longer apply
            ...(Object.keys(changes).length > 0 && {
              workspace_id: null,
              project_ids: null,
            }),
            ...(changes.apiToken !== undefined && {
              api_token: changes.apiToken || null,
            }),
            ...(changes.baseUrl !== undefined && {
              base_url: changes.baseUrl || null,
            }),
          })
        }
      />

      {hasAccess && (
        <>
          <InlineField
            label="Workspace"
            description={
              workspacesError
                ? errorText(workspacesError)
                : "Defaults to the token's workspace"
            }
          >
            <div className="flex min-w-0 flex-1 items-center gap-2">
              <Select
                value={workspaceId || TOKEN_WORKSPACE}
                onValueChange={value =>
                  void save({
                    workspace_id: value === TOKEN_WORKSPACE ? null : value,
                    // Project IDs belong to one workspace
                    project_ids: null,
                  })
                }
                disabled={busy}
              >
                <SelectTrigger>
                  <SelectValue placeholder="Token workspace" />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value={TOKEN_WORKSPACE}>
                    Token workspace
                  </SelectItem>
                  {workspaces.map(workspace => (
                    <SelectItem key={workspace.id} value={workspace.id}>
                      {workspace.name}
                    </SelectItem>
                  ))}
                  {workspaceId &&
                    !workspaces.some(w => w.id === workspaceId) && (
                      <SelectItem value={workspaceId}>{workspaceId}</SelectItem>
                    )}
                </SelectContent>
              </Select>
              <Button
                variant="outline"
                size="icon"
                onClick={refresh}
                disabled={loading}
                aria-label="Refresh Orbit workspaces and projects"
              >
                <RefreshCw
                  className={cn('h-4 w-4', loading && 'animate-spin')}
                />
              </Button>
            </div>
          </InlineField>

          <InlineField
            label="Projects"
            description="Tasks from every selected project are shown together. None selected = all projects the token can use."
            layout="stacked"
          >
            <div className="space-y-2">
              {projectsLoading && (
                <p className="text-xs text-muted-foreground">
                  Loading Orbit projects...
                </p>
              )}
              {projectsError != null && (
                <p className="text-xs text-destructive">
                  {errorText(projectsError)}
                </p>
              )}
              {!projectsLoading &&
                projectsError == null &&
                orbitProjects.length === 0 && (
                  <p className="text-xs text-muted-foreground">
                    The token cannot use any project in this workspace.
                  </p>
                )}
              {orbitProjects.map(orbitProject => (
                <label
                  key={orbitProject.id}
                  className="flex items-center gap-2 text-sm"
                >
                  <Checkbox
                    checked={selectedIds.includes(orbitProject.id)}
                    disabled={updateOrbit.isPending}
                    onCheckedChange={value =>
                      toggleProject(orbitProject.id, value === true)
                    }
                  />
                  <span>
                    {orbitProject.key} — {orbitProject.name}
                  </span>
                </label>
              ))}
            </div>
          </InlineField>
        </>
      )}
    </SettingsSection>
  )
}
