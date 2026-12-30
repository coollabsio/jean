/**
 * Gitea CLI management service
 *
 * Provides TanStack Query hooks for checking, installing, and managing
 * the embedded Gitea CLI (tea) binary. Mirrors `gh-cli.ts`.
 */

import {
  queryOptions,
  useQuery,
  useMutation,
  useQueryClient,
} from '@tanstack/react-query'
import { invokeForOptionalServer, useWsConnectionStatus } from '@/lib/transport'
import { listen } from '@/lib/transport'
import { toast } from 'sonner'
import { useCallback, useEffect, useState } from 'react'
import { logger } from '@/lib/logger'
import type {
  TeaCliStatus,
  TeaAuthStatus,
  TeaReleaseInfo,
  TeaInstallProgress,
} from '@/types/tea-cli'

import { hasBackendTransport } from '@/lib/environment'
import { useOptionalSettingsTargetServerId } from '@/lib/settings-target'

/**
 * Check if an error is a Gitea CLI authentication or installation error
 * (mirrors `isGlabAuthError`). The backend maps a missing tea login or a 401
 * to a message asking the user to run `tea login add`.
 */
export function isTeaAuthError(error: unknown): boolean {
  if (!error) return false
  const message = error instanceof Error ? error.message : String(error)
  const lower = message.toLowerCase()

  return (
    lower.includes('gitea cli not authenticated') ||
    lower.includes('tea login add') ||
    lower.includes('no gitea login') ||
    lower.includes('requires authentication') ||
    lower.includes('authentication required') ||
    lower.includes('invalid token') ||
    lower.includes('the system cannot find the file specified')
  )
}

// Query keys for Gitea CLI
export const teaCliQueryKeys = {
  all: ['tea-cli'] as const,
  status: () => [...teaCliQueryKeys.all, 'status'] as const,
  auth: () => [...teaCliQueryKeys.all, 'auth'] as const,
  versions: () => [...teaCliQueryKeys.all, 'versions'] as const,
}

/**
 * Hook to detect Gitea CLI in system PATH
 */
export function useTeaPathDetection(options?: { enabled?: boolean }) {
  const serverId = useOptionalSettingsTargetServerId()
  return useQuery({
    queryKey: [...teaCliQueryKeys.all, 'path-detection', serverId ?? 'local'],
    queryFn: async (): Promise<{
      found: boolean
      path: string | null
      version: string | null
      package_manager: string | null
    }> => {
      if (!hasBackendTransport()) {
        return {
          found: false,
          path: null,
          version: null,
          package_manager: null,
        }
      }
      try {
        return await invokeForOptionalServer<{
          found: boolean
          path: string | null
          version: string | null
          package_manager: string | null
        }>(serverId, 'detect_tea_in_path')
      } catch (err) {
        logger.debug('tea path detection failed', { err })
        return {
          found: false,
          path: null,
          version: null,
          package_manager: null,
        }
      }
    },
    enabled: options?.enabled ?? true,
    staleTime: 1000 * 60 * 30,
    gcTime: 1000 * 60 * 60,
  })
}

/** Installation status of the CLI on a server (default: the active one). */
export function teaCliStatusQueryOptions(serverId?: string) {
  return queryOptions({
    queryKey: [...teaCliQueryKeys.status(), serverId ?? 'local'],
    queryFn: async (): Promise<TeaCliStatus> => {
      if (!hasBackendTransport()) {
        return { installed: false, version: null, path: null }
      }

      try {
        return await invokeForOptionalServer<TeaCliStatus>(
          serverId,
          'check_tea_cli_installed'
        )
      } catch (error) {
        logger.error('Failed to check Gitea CLI status', { error })
        // Keep the last known status: a failed request is not "signed out".
        throw error
      }
    },
    staleTime: 1000 * 60 * 5, // 5 minutes
    gcTime: 1000 * 60 * 10, // 10 minutes
    refetchInterval: 1000 * 60 * 60, // Re-check every hour
  })
}

/**
 * Hook to check if Gitea CLI is installed and get its status
 */
export function useTeaCliStatus(options?: {
  enabled?: boolean
  serverId?: string
}) {
  const settingsServerId = useOptionalSettingsTargetServerId()
  return useQuery({
    ...teaCliStatusQueryOptions(options?.serverId ?? settingsServerId),
    enabled: options?.enabled ?? true,
  })
}

/**
 * Hook to check if Gitea CLI is authenticated
 */
export function useTeaCliAuth(options?: {
  enabled?: boolean
  staleTime?: number
  gcTime?: number
  refetchOnMount?: boolean | 'always'
  /** Project or remote Gitea host. Omit to accept any configured host. */
  hostname?: string | null
}) {
  const serverId = useOptionalSettingsTargetServerId()
  const hostname = options?.hostname?.trim() || null
  return useQuery({
    queryKey: hostname
      ? [...teaCliQueryKeys.auth(), serverId ?? 'local', hostname]
      : [...teaCliQueryKeys.auth(), serverId ?? 'local'],
    queryFn: async (): Promise<TeaAuthStatus> => {
      if (!hasBackendTransport()) {
        return { authenticated: false, error: 'No backend connection' }
      }

      try {
        return await invokeForOptionalServer<TeaAuthStatus>(
          serverId,
          'check_tea_cli_auth',
          hostname ? { hostname } : {}
        )
      } catch (error) {
        logger.error('Failed to check Gitea CLI auth', { error })
        // Keep the last known status: a failed request is not "signed out".
        throw error
      }
    },
    enabled: options?.enabled ?? true,
    staleTime: options?.staleTime ?? 1000 * 60 * 5, // 5 minutes
    gcTime: options?.gcTime ?? 1000 * 60 * 10, // 10 minutes
    refetchOnMount: options?.refetchOnMount,
  })
}

/**
 * Hook to fetch available Gitea CLI versions from Gitea releases
 */
export function useAvailableTeaVersions(options?: { enabled?: boolean }) {
  const serverId = useOptionalSettingsTargetServerId()
  return useQuery({
    queryKey: [...teaCliQueryKeys.versions(), serverId ?? 'local'],
    queryFn: async (): Promise<TeaReleaseInfo[]> => {
      if (!hasBackendTransport()) {
        return []
      }

      try {
        // Transform snake_case from the backend to camelCase
        const versions = await invokeForOptionalServer<
          {
            version: string
            tag_name: string
            published_at: string
            prerelease: boolean
          }[]
        >(serverId, 'get_available_tea_versions')

        return versions.map(v => ({
          version: v.version,
          tagName: v.tag_name,
          publishedAt: v.published_at,
          prerelease: v.prerelease,
        }))
      } catch (error) {
        logger.error('Failed to fetch tea CLI versions', { error })
        throw error
      }
    },
    enabled: options?.enabled ?? true,
    staleTime: 1000 * 60 * 15, // Cache for 15 minutes
    gcTime: 1000 * 60 * 30, // 30 minutes
    refetchInterval: 1000 * 60 * 60, // Re-check every hour
  })
}

/**
 * Hook to install Gitea CLI
 */
export function useInstallTeaCli() {
  const queryClient = useQueryClient()
  const serverId = useOptionalSettingsTargetServerId()

  return useMutation({
    mutationFn: async (version?: string) => {
      logger.info('Installing Gitea CLI', { version })
      await invokeForOptionalServer(serverId, 'install_tea_cli', {
        version: version ?? null,
      })
    },
    // Disable retry - installation should not be retried automatically
    retry: false,
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: teaCliQueryKeys.status() })
      logger.info('Gitea CLI installed successfully')
      toast.success('Gitea CLI installed successfully')
    },
    onError: error => {
      const message = error instanceof Error ? error.message : String(error)
      logger.error('Failed to install Gitea CLI', { error })
      toast.error('Failed to install Gitea CLI', { description: message })
    },
  })
}

/**
 * Hook to listen for installation progress events.
 * Returns [progress, resetProgress] tuple to allow resetting state before new install.
 */
export function useTeaInstallProgress(): [
  TeaInstallProgress | null,
  () => void,
] {
  const [progress, setProgress] = useState<TeaInstallProgress | null>(null)
  const wsConnected = useWsConnectionStatus()

  const resetProgress = useCallback(() => {
    setProgress(null)
  }, [])

  useEffect(() => {
    if (!hasBackendTransport()) return

    let unlistenFn: (() => void) | null = null

    const setupListener = async () => {
      try {
        unlistenFn = await listen<TeaInstallProgress>(
          'tea-cli:install-progress',
          event => {
            setProgress(event.payload)
          }
        )
      } catch (error) {
        logger.error('[useTeaInstallProgress] Failed to setup listener', {
          error,
        })
      }
    }

    setupListener()

    return () => {
      if (unlistenFn) {
        unlistenFn()
      }
    }
  }, [wsConnected])

  return [progress, resetProgress]
}

/**
 * Combined hook for tea CLI setup flow
 */
export function useTeaCliSetup() {
  const serverId = useOptionalSettingsTargetServerId()
  const status = useTeaCliStatus()
  const versions = useAvailableTeaVersions()
  const installMutation = useInstallTeaCli()
  const [progress, resetProgress] = useTeaInstallProgress()

  const needsSetup = !status.isLoading && !status.data?.installed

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

  const checkManualVersion = (version: string) =>
    invokeForOptionalServer<boolean>(serverId, 'check_tea_cli_version_exists', {
      version,
    })

  return {
    status: status.data,
    isStatusLoading: status.isLoading,
    versions: versions.data ?? [],
    isVersionsLoading: versions.isFetching,
    isVersionsError: versions.isError,
    refetchVersions: versions.refetch,
    needsSetup,
    isInstalling: installMutation.isPending,
    installError: installMutation.error,
    progress,
    install,
    checkManualVersion,
    refetchStatus: status.refetch,
  }
}
