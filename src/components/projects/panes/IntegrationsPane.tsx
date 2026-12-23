import { SettingsSection } from '@/components/preferences/SettingsSection'
import { InlineField } from '@/components/preferences/InlineField'
import { useCallback, useEffect, useMemo, useState } from 'react'
import { Loader2, RefreshCw, RotateCcw } from '@/components/icons/reicon'
import { useQueryClient } from '@tanstack/react-query'
import { toast } from 'sonner'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { cn } from '@/lib/utils'
import { useLinearTeams, linearQueryKeys } from '@/services/linear'
import { usePreferences } from '@/services/preferences'
import { useProjects, useUpdateProjectSettings } from '@/services/projects'
import {
  sentryQueryKeys,
  testSentryAuthToken,
  useSentryProjects,
} from '@/services/sentry'
import type { SentryProjectLink } from '@/types/projects'
import { overrideHint } from './override-hint'
import { PlaneProjectSection } from './PlaneProjectSection'
import { OrbitProjectSection } from './OrbitProjectSection'

function assignedSentryProjects(project: {
  sentry_projects?: SentryProjectLink[]
  sentry_organization_slug?: string | null
  sentry_project_slug?: string | null
}): SentryProjectLink[] {
  if (project.sentry_projects && project.sentry_projects.length > 0) {
    return project.sentry_projects
  }
  if (project.sentry_organization_slug && project.sentry_project_slug) {
    return [
      {
        organization_slug: project.sentry_organization_slug,
        project_slug: project.sentry_project_slug,
      },
    ]
  }
  return []
}

export function IntegrationsPane({ projectId }: { projectId: string }) {
  const { data: projects = [] } = useProjects()
  const project = projects.find(candidate => candidate.id === projectId)
  const { data: preferences } = usePreferences()
  const updateSettings = useUpdateProjectSettings()
  const queryClient = useQueryClient()

  const [localLinearApiKey, setLocalLinearApiKey] = useState<string | null>(
    null
  )
  const [showLinearApiKey, setShowLinearApiKey] = useState(false)
  const [localSentryAuthToken, setLocalSentryAuthToken] = useState<
    string | null
  >(null)
  const [showSentryAuthToken, setShowSentryAuthToken] = useState(false)
  const [isTestingSentry, setIsTestingSentry] = useState(false)

  const hasLinearAccess =
    !!project?.linear_api_key || !!preferences?.linear_api_key
  const hasSentryAccess =
    !!project?.sentry_auth_token || !!preferences?.sentry_auth_token
  const { data: linearTeams = [], isLoading: teamsLoading } = useLinearTeams(
    projectId,
    { enabled: hasLinearAccess }
  )
  const {
    data: sentryProjects = [],
    isLoading: sentryProjectsLoading,
    error: sentryProjectsError,
  } = useSentryProjects(projectId, { enabled: hasSentryAccess })

  const displayedLinearApiKey =
    localLinearApiKey ?? project?.linear_api_key ?? ''
  const linearApiKeyChanged =
    localLinearApiKey !== null &&
    localLinearApiKey !== (project?.linear_api_key ?? '')

  const handleSaveLinearApiKey = useCallback(() => {
    if (localLinearApiKey === null) return
    updateSettings.mutate(
      { projectId, linearApiKey: localLinearApiKey.trim() },
      { onSuccess: () => setLocalLinearApiKey(null) }
    )
  }, [localLinearApiKey, projectId, updateSettings])

  const handleClearLinearApiKey = useCallback(() => {
    updateSettings.mutate(
      { projectId, linearApiKey: '' },
      { onSuccess: () => setLocalLinearApiKey(null) }
    )
  }, [projectId, updateSettings])

  const handleTeamChange = useCallback(
    (value: string) => {
      updateSettings.mutate(
        { projectId, linearTeamId: value === 'all' ? '' : value },
        {
          onSuccess: () => {
            queryClient.invalidateQueries({
              queryKey: linearQueryKeys.issues(projectId),
            })
            queryClient.invalidateQueries({
              queryKey: ['linear', 'issue-search', projectId],
            })
          },
        }
      )
    },
    [projectId, queryClient, updateSettings]
  )

  const handleRefreshTeams = useCallback(() => {
    queryClient.invalidateQueries({
      queryKey: linearQueryKeys.teams(projectId),
    })
  }, [projectId, queryClient])

  const displayedSentryAuthToken =
    localSentryAuthToken ?? project?.sentry_auth_token ?? ''
  const sentryAuthTokenChanged =
    localSentryAuthToken !== null &&
    localSentryAuthToken !== (project?.sentry_auth_token ?? '')
  const assignedLinks = useMemo(
    () => (project ? assignedSentryProjects(project) : []),
    [project]
  )

  const handleSaveSentryAuthToken = useCallback(async () => {
    if (localSentryAuthToken === null) return
    const authToken = localSentryAuthToken.trim()
    if (!authToken) return

    setIsTestingSentry(true)
    try {
      const accessibleProjects = await testSentryAuthToken(
        authToken,
        project?.serverId
      )
      const onlyProject =
        assignedLinks.length === 0 && accessibleProjects.length === 1
          ? accessibleProjects[0]
          : null
      updateSettings.mutate(
        {
          projectId,
          sentryAuthToken: authToken,
          ...(onlyProject && {
            sentryProjects: [
              {
                organization_slug: onlyProject.organization.slug,
                project_slug: onlyProject.slug,
              },
            ],
          }),
        },
        {
          onSuccess: () => {
            setLocalSentryAuthToken(null)
            queryClient.invalidateQueries({ queryKey: sentryQueryKeys.all })
            toast.success(
              onlyProject
                ? `Sentry connected to ${onlyProject.organization.slug}/${onlyProject.slug}`
                : `Sentry token verified — ${accessibleProjects.length} projects available`
            )
          },
        }
      )
    } catch (error) {
      toast.error('Sentry token test failed', {
        description: error instanceof Error ? error.message : String(error),
      })
    } finally {
      setIsTestingSentry(false)
    }
  }, [
    assignedLinks.length,
    localSentryAuthToken,
    project?.serverId,
    projectId,
    queryClient,
    updateSettings,
  ])

  const handleClearSentryAuthToken = useCallback(() => {
    updateSettings.mutate(
      { projectId, sentryAuthToken: '' },
      {
        onSuccess: () => {
          setLocalSentryAuthToken(null)
          queryClient.invalidateQueries({ queryKey: sentryQueryKeys.all })
        },
      }
    )
  }, [projectId, queryClient, updateSettings])

  const handleSentryProjectToggle = useCallback(
    (sentryProjectId: string, checked: boolean) => {
      const sentryProject = sentryProjects.find(
        candidate => candidate.id === sentryProjectId
      )
      if (!sentryProject) return
      const link = {
        organization_slug: sentryProject.organization.slug,
        project_slug: sentryProject.slug,
      }
      const next = checked
        ? [...assignedLinks, link]
        : assignedLinks.filter(
            assigned =>
              assigned.organization_slug !== link.organization_slug ||
              assigned.project_slug !== link.project_slug
          )
      updateSettings.mutate(
        { projectId, sentryProjects: next },
        {
          onSuccess: () =>
            queryClient.invalidateQueries({ queryKey: sentryQueryKeys.all }),
        }
      )
    },
    [assignedLinks, projectId, queryClient, sentryProjects, updateSettings]
  )

  useEffect(() => {
    const onlyProject = sentryProjects.length === 1 ? sentryProjects[0] : null
    if (
      onlyProject &&
      assignedLinks.length === 0 &&
      !updateSettings.isPending
    ) {
      handleSentryProjectToggle(onlyProject.id, true)
    }
  }, [
    assignedLinks.length,
    handleSentryProjectToggle,
    sentryProjects,
    updateSettings.isPending,
  ])

  return (
    <div className="space-y-10">
      <SettingsSection title="Linear Integration">
        <InlineField
          label="API Key"
          description={overrideHint(
            !!project?.linear_api_key,
            preferences?.linear_api_key ? 'key set' : 'none'
          )}
          help="Overrides the key from Settings → Integrations for this project only. Leave empty to use the global key."
          layout="stacked"
        >
          <div className="flex items-center gap-2">
            <Input
              type={showLinearApiKey ? 'text' : 'password'}
              placeholder="lin_api_..."
              value={displayedLinearApiKey}
              onChange={event => setLocalLinearApiKey(event.target.value)}
              className="flex-1 text-base md:text-sm font-mono"
            />
            <Button
              variant="outline"
              size="sm"
              onClick={() => setShowLinearApiKey(!showLinearApiKey)}
            >
              {showLinearApiKey ? 'Hide' : 'Show'}
            </Button>
          </div>
          <div className="flex items-center gap-2">
            <Button
              size="sm"
              onClick={handleSaveLinearApiKey}
              disabled={!linearApiKeyChanged || updateSettings.isPending}
            >
              Save
            </Button>
            {project?.linear_api_key && (
              <Button
                variant="ghost"
                size="sm"
                onClick={handleClearLinearApiKey}
                disabled={updateSettings.isPending}
              >
                <RotateCcw className="h-4 w-4" /> Remove
              </Button>
            )}
          </div>
        </InlineField>

        {hasLinearAccess && (
          <InlineField
            label="Team Filter"
            description="Only show issues from this team"
          >
            <div className="flex min-w-0 flex-1 items-center gap-2">
              <Select
                value={project?.linear_team_id ?? 'all'}
                onValueChange={handleTeamChange}
                disabled={teamsLoading || updateSettings.isPending}
              >
                <SelectTrigger>
                  <SelectValue
                    placeholder={
                      teamsLoading ? 'Loading teams...' : 'All teams'
                    }
                  />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="all">All teams</SelectItem>
                  {linearTeams.map(team => (
                    <SelectItem key={team.id} value={team.id}>
                      {team.key} — {team.name}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
              <Button
                variant="outline"
                size="icon"
                onClick={handleRefreshTeams}
                disabled={teamsLoading}
                aria-label="Refresh Linear teams"
              >
                <RefreshCw
                  className={cn('h-4 w-4', teamsLoading && 'animate-spin')}
                />
              </Button>
            </div>
          </InlineField>
        )}
      </SettingsSection>

      <PlaneProjectSection projectId={projectId} />

      <OrbitProjectSection projectId={projectId} />

      <SettingsSection title="Sentry Integration">
        <InlineField
          label="Auth Token"
          description={overrideHint(
            !!project?.sentry_auth_token,
            preferences?.sentry_auth_token ? 'token set' : 'none'
          )}
          help="Overrides the token from Settings → Integrations for this project only. Leave empty to use the global token."
          layout="stacked"
        >
          <div className="flex items-center gap-2">
            <Input
              type={showSentryAuthToken ? 'text' : 'password'}
              placeholder="sntrys_..."
              value={displayedSentryAuthToken}
              onChange={event => setLocalSentryAuthToken(event.target.value)}
              className="flex-1 text-base md:text-sm font-mono"
            />
            <Button
              variant="outline"
              size="sm"
              onClick={() => setShowSentryAuthToken(!showSentryAuthToken)}
            >
              {showSentryAuthToken ? 'Hide' : 'Show'}
            </Button>
          </div>
          <div className="flex items-center gap-2">
            <Button
              size="sm"
              onClick={handleSaveSentryAuthToken}
              disabled={
                !sentryAuthTokenChanged ||
                updateSettings.isPending ||
                isTestingSentry
              }
            >
              {isTestingSentry && <Loader2 className="h-4 w-4 animate-spin" />}
              Save & Test
            </Button>
            {project?.sentry_auth_token && (
              <Button
                variant="ghost"
                size="sm"
                onClick={handleClearSentryAuthToken}
                disabled={updateSettings.isPending}
              >
                <RotateCcw className="h-4 w-4" /> Remove
              </Button>
            )}
          </div>
        </InlineField>

        <InlineField
          label="Projects"
          description="Issues from every selected project are shown together"
          layout="stacked"
        >
          {hasSentryAccess ? (
            <div className="space-y-2">
              <div className="flex items-start gap-2">
                <div className="flex-1 space-y-2">
                  {sentryProjectsLoading && (
                    <p className="text-xs text-muted-foreground">
                      Loading Sentry projects...
                    </p>
                  )}
                  {sentryProjects.map(sentryProject => {
                    const checked = assignedLinks.some(
                      link =>
                        link.organization_slug ===
                          sentryProject.organization.slug &&
                        link.project_slug === sentryProject.slug
                    )
                    const label = `${sentryProject.organization.slug}/${sentryProject.slug}`
                    return (
                      <label
                        key={sentryProject.id}
                        className="flex items-center gap-2 text-sm"
                      >
                        <Checkbox
                          checked={checked}
                          disabled={updateSettings.isPending}
                          onCheckedChange={value =>
                            handleSentryProjectToggle(
                              sentryProject.id,
                              value === true
                            )
                          }
                        />
                        <span>{label}</span>
                      </label>
                    )
                  })}
                </div>
                <Button
                  variant="outline"
                  size="icon"
                  onClick={() =>
                    queryClient.invalidateQueries({
                      queryKey: sentryQueryKeys.projects(projectId),
                    })
                  }
                  disabled={sentryProjectsLoading}
                  aria-label="Refresh Sentry projects"
                >
                  <RefreshCw
                    className={cn(
                      'h-4 w-4',
                      sentryProjectsLoading && 'animate-spin'
                    )}
                  />
                </Button>
              </div>
              {sentryProjectsError && (
                <p className="text-xs text-destructive">
                  {sentryProjectsError instanceof Error
                    ? sentryProjectsError.message
                    : String(sentryProjectsError)}
                </p>
              )}
              {!sentryProjectsLoading &&
                !sentryProjectsError &&
                sentryProjects.length === 0 && (
                  <p className="text-xs text-muted-foreground">
                    No accessible projects found. Check that the token has the{' '}
                    <code>org:read</code> scope.
                  </p>
                )}
            </div>
          ) : (
            <p className="text-xs text-muted-foreground">
              Add a global Sentry token in Settings → Integrations, or add an
              override above.
            </p>
          )}
        </InlineField>
      </SettingsSection>
    </div>
  )
}
