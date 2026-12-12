/**
 * GitHub Copilot CLI management service.
 *
 * Jean installs a managed Copilot CLI from the GitHub release binaries
 * (`install_copilot_cli`), or runs the `copilot` binary found on PATH.
 */

import { useCallback, useEffect, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { invokeForOptionalServer, listen } from '@/lib/transport'
import { logger } from '@/lib/logger'
import { toast } from 'sonner'
import { hasBackendTransport } from '@/lib/environment'
import { useOptionalSettingsTargetServerId } from '@/lib/settings-target'
import type {
  CopilotAuthStatus,
  CopilotCliStatus,
  CopilotInstallProgress,
  CopilotModelInfo,
  CopilotReleaseInfo,
} from '@/types/copilot-cli'

const isTauri = hasBackendTransport

export const copilotCliQueryKeys = {
  all: ['copilot-cli'] as const,
  status: () => [...copilotCliQueryKeys.all, 'status'] as const,
  auth: () => [...copilotCliQueryKeys.all, 'auth'] as const,
  models: () => [...copilotCliQueryKeys.all, 'models'] as const,
  versions: () => [...copilotCliQueryKeys.all, 'versions'] as const,
}

const fallbackCopilotVersions: CopilotReleaseInfo[] = [
  { version: 'latest', tagName: 'latest', publishedAt: '', prerelease: false },
]

/**
 * Shown before the live `list_copilot_models` result loads (or when Copilot
 * is not installed). "auto" lets Copilot pick the model.
 */
export const COPILOT_FALLBACK_MODELS: CopilotModelInfo[] = [
  { id: 'auto', label: 'Auto', isDefault: true },
]

const notInstalled: CopilotCliStatus = {
  installed: false,
  version: null,
  path: null,
}

export function useCopilotPathDetection(options?: { enabled?: boolean }) {
  const serverId = useOptionalSettingsTargetServerId()
  return useQuery({
    queryKey: [
      ...copilotCliQueryKeys.all,
      'path-detection',
      serverId ?? 'local',
    ],
    queryFn: async (): Promise<{
      found: boolean
      path: string | null
      version: string | null
      packageManager: string | null
    }> => {
      if (!isTauri()) {
        return { found: false, path: null, version: null, packageManager: null }
      }
      try {
        return await invokeForOptionalServer(serverId, 'detect_copilot_in_path')
      } catch (error) {
        logger.debug('Copilot path detection failed', { error })
        return { found: false, path: null, version: null, packageManager: null }
      }
    },
    enabled: options?.enabled ?? true,
    staleTime: 1000 * 60 * 30,
    gcTime: 1000 * 60 * 60,
  })
}

async function fetchCopilotStatus(
  serverId: string | undefined
): Promise<CopilotCliStatus> {
  if (!isTauri()) return notInstalled
  try {
    return await invokeForOptionalServer<CopilotCliStatus>(
      serverId,
      'check_copilot_cli_installed'
    )
  } catch (error) {
    logger.error('Failed to check Copilot CLI status', { error })
    // Keep the last known status: a failed request is not "signed out".
    throw error
  }
}

export function useCopilotCliStatus(options?: {
  enabled?: boolean
  serverId?: string
}) {
  const settingsServerId = useOptionalSettingsTargetServerId()
  const serverId = options?.serverId ?? settingsServerId
  return useQuery({
    queryKey: [...copilotCliQueryKeys.status(), serverId ?? 'local'],
    queryFn: () => fetchCopilotStatus(serverId),
    enabled: options?.enabled ?? true,
    staleTime: 1000 * 60 * 5,
    gcTime: 1000 * 60 * 10,
    refetchInterval: 1000 * 60 * 60,
  })
}

/**
 * Copilot has no auth-status command, so Jean treats an installed CLI as
 * signed in. This query exists so Copilot fits the same readiness shape as
 * the other backends (onboarding, installed-backend detection); it reports
 * `authenticated` equal to `installed`. Sign-in problems surface as a chat
 * error, which offers the `copilot login` flow.
 */
export function useCopilotCliAuth(options?: {
  enabled?: boolean
  serverId?: string
}) {
  const settingsServerId = useOptionalSettingsTargetServerId()
  const serverId = options?.serverId ?? settingsServerId
  return useQuery({
    queryKey: [...copilotCliQueryKeys.auth(), serverId ?? 'local'],
    queryFn: async (): Promise<CopilotAuthStatus> => {
      const status = await fetchCopilotStatus(serverId)
      return { authenticated: status.installed, error: null }
    },
    enabled: options?.enabled ?? true,
    staleTime: 1000 * 60 * 5,
    gcTime: 1000 * 60 * 10,
  })
}

export function useAvailableCopilotModels(options?: { enabled?: boolean }) {
  const serverId = useOptionalSettingsTargetServerId()
  return useQuery({
    queryKey: [...copilotCliQueryKeys.models(), serverId ?? 'local'],
    queryFn: async (): Promise<CopilotModelInfo[]> => {
      if (!isTauri()) {
        return COPILOT_FALLBACK_MODELS
      }
      try {
        const models = await invokeForOptionalServer<CopilotModelInfo[]>(
          serverId,
          'list_copilot_models'
        )
        return models.length ? models : COPILOT_FALLBACK_MODELS
      } catch (error) {
        logger.error('Failed to list Copilot models', { error })
        return COPILOT_FALLBACK_MODELS
      }
    },
    enabled: options?.enabled ?? true,
    // list_copilot_models starts the CLI (several seconds); cache it.
    staleTime: 1000 * 60 * 10,
    gcTime: 1000 * 60 * 60,
  })
}

export function useAvailableCopilotVersions(options?: { enabled?: boolean }) {
  const serverId = useOptionalSettingsTargetServerId()
  return useQuery({
    queryKey: [...copilotCliQueryKeys.versions(), serverId ?? 'local'],
    queryFn: async (): Promise<CopilotReleaseInfo[]> => {
      if (!isTauri()) return fallbackCopilotVersions
      try {
        return await invokeForOptionalServer<CopilotReleaseInfo[]>(
          serverId,
          'get_available_copilot_versions'
        )
      } catch (error) {
        logger.error('Failed to fetch Copilot CLI versions', { error })
        return fallbackCopilotVersions
      }
    },
    enabled: options?.enabled ?? true,
    staleTime: 1000 * 60 * 15,
    gcTime: 1000 * 60 * 30,
    refetchInterval: 1000 * 60 * 60,
  })
}

/** Installs a version, or the latest release when `version` is omitted. */
export function useInstallCopilotCli() {
  const queryClient = useQueryClient()
  const serverId = useOptionalSettingsTargetServerId()
  return useMutation({
    mutationFn: async (version?: string) => {
      await invokeForOptionalServer(serverId, 'install_copilot_cli', {
        version: version && version !== 'latest' ? version : null,
      })
    },
    retry: false,
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: copilotCliQueryKeys.all })
      toast.success('Copilot CLI installed successfully')
    },
    onError: error => {
      logger.error('Failed to install Copilot CLI', { error })
      toast.error('Failed to install Copilot CLI', {
        description: error instanceof Error ? error.message : String(error),
      })
    },
  })
}

export function useUninstallCopilotCli() {
  const queryClient = useQueryClient()
  const serverId = useOptionalSettingsTargetServerId()
  return useMutation({
    mutationFn: async () => {
      await invokeForOptionalServer(serverId, 'uninstall_copilot_cli')
    },
    retry: false,
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: copilotCliQueryKeys.all })
      toast.success('Copilot CLI removed')
    },
    onError: error => {
      logger.error('Failed to remove Copilot CLI', { error })
      toast.error('Failed to remove Copilot CLI', {
        description: error instanceof Error ? error.message : String(error),
      })
    },
  })
}

export function useCopilotInstallProgress(): [
  CopilotInstallProgress | null,
  () => void,
] {
  const [progress, setProgress] = useState<CopilotInstallProgress | null>(null)
  const resetProgress = useCallback(() => setProgress(null), [])

  useEffect(() => {
    if (!isTauri()) return
    let cancelled = false
    let unlistenFn: (() => void) | null = null
    void listen<CopilotInstallProgress>('copilot-cli:install-progress', event =>
      setProgress(event.payload)
    ).then(unlisten => {
      if (cancelled) unlisten()
      else unlistenFn = unlisten
    })
    return () => {
      cancelled = true
      unlistenFn?.()
    }
  }, [])

  return [progress, resetProgress]
}

function checkManualVersion(version: string, serverId?: string) {
  return invokeForOptionalServer<boolean>(
    serverId,
    'check_copilot_cli_version_exists',
    { version }
  )
}

export function useCopilotCliSetup() {
  const serverId = useOptionalSettingsTargetServerId()
  const status = useCopilotCliStatus()
  const versions = useAvailableCopilotVersions()
  const installMutation = useInstallCopilotCli()
  const [progress, resetProgress] = useCopilotInstallProgress()

  const install = (
    version: string,
    options?: { onSuccess?: () => void; onError?: (error: Error) => void }
  ) => {
    resetProgress()
    installMutation.mutate(version, {
      onSuccess: () => options?.onSuccess?.(),
      onError: error => options?.onError?.(error),
    })
  }

  return {
    status: status.data,
    isStatusLoading: status.isLoading,
    versions: versions.data?.length ? versions.data : fallbackCopilotVersions,
    isVersionsLoading: versions.isFetching,
    isVersionsError: versions.isError,
    refetchVersions: versions.refetch,
    needsSetup: !status.isLoading && !status.data?.installed,
    isInstalling: installMutation.isPending,
    installError: installMutation.error,
    progress,
    install,
    checkManualVersion: (version: string) =>
      checkManualVersion(version, serverId),
    refetchStatus: status.refetch,
  }
}
