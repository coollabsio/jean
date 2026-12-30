/**
 * GitHub CLI management service
 *
 * Provides TanStack Query hooks for checking, installing, and managing
 * the embedded GitHub CLI (gh) binary.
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
  GhCliStatus,
  GhAuthStatus,
  GhReleaseInfo,
  GhInstallProgress,
} from '@/types/gh-cli'

import { hasBackendTransport } from '@/lib/environment'
import { useOptionalSettingsTargetServerId } from '@/lib/settings-target'

// Query keys for GitHub CLI
export const ghCliQueryKeys = {
  all: ['gh-cli'] as const,
  status: () => [...ghCliQueryKeys.all, 'status'] as const,
  auth: () => [...ghCliQueryKeys.all, 'auth'] as const,
  versions: () => [...ghCliQueryKeys.all, 'versions'] as const,
}

/**
 * Hook to detect GitHub CLI in system PATH
 */
export function useGhPathDetection(options?: { enabled?: boolean }) {
  const serverId = useOptionalSettingsTargetServerId()
  return useQuery({
    queryKey: [...ghCliQueryKeys.all, 'path-detection', serverId ?? 'local'],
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
        const result = await invokeForOptionalServer<{
          found: boolean
          path: string | null
          version: string | null
          package_manager: string | null
        }>(serverId, 'detect_gh_in_path')
        console.debug('[ONBOARDING:SVC] gh path detection:', result)
        return result
      } catch (err) {
        console.debug('[ONBOARDING:SVC] gh path detection failed:', err)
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
export function ghCliStatusQueryOptions(serverId?: string) {
  return queryOptions({
    queryKey: [...ghCliQueryKeys.status(), serverId ?? 'local'],
    queryFn: async (): Promise<GhCliStatus> => {
      if (!hasBackendTransport()) {
        logger.debug('No backend connection, returning mock gh CLI status')
        return { installed: false, version: null, path: null }
      }

      try {
        console.debug('[ONBOARDING:SVC] gh: checking installed status...')
        const status = await invokeForOptionalServer<GhCliStatus>(
          serverId,
          'check_gh_cli_installed'
        )
        console.debug('[ONBOARDING:SVC] gh: status =', status)
        return status
      } catch (error) {
        logger.error('Failed to check GitHub CLI status', { error })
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
 * Hook to check if GitHub CLI is installed and get its status
 */
export function useGhCliStatus(options?: {
  enabled?: boolean
  serverId?: string
}) {
  const settingsServerId = useOptionalSettingsTargetServerId()
  return useQuery({
    ...ghCliStatusQueryOptions(options?.serverId ?? settingsServerId),
    enabled: options?.enabled ?? true,
  })
}

/**
 * Hook to check if GitHub CLI is authenticated
 */
export function useGhCliAuth(options?: {
  enabled?: boolean
  staleTime?: number
  gcTime?: number
  refetchOnMount?: boolean | 'always'
}) {
  const serverId = useOptionalSettingsTargetServerId()
  return useQuery({
    queryKey: [...ghCliQueryKeys.auth(), serverId ?? 'local'],
    queryFn: async (): Promise<GhAuthStatus> => {
      if (!hasBackendTransport()) {
        logger.debug('No backend connection, returning mock gh auth status')
        return { authenticated: false, error: 'No backend connection' }
      }

      try {
        console.debug('[ONBOARDING:SVC] gh: checking auth status...')
        const status = await invokeForOptionalServer<GhAuthStatus>(
          serverId,
          'check_gh_cli_auth'
        )
        console.debug('[ONBOARDING:SVC] gh: auth =', status)
        return status
      } catch (error) {
        logger.error('Failed to check GitHub CLI auth', { error })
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
 * Hook to fetch available GitHub CLI versions from GitHub releases
 */
export function useAvailableGhVersions(options?: { enabled?: boolean }) {
  const serverId = useOptionalSettingsTargetServerId()
  return useQuery({
    queryKey: [...ghCliQueryKeys.versions(), serverId ?? 'local'],
    queryFn: async (): Promise<GhReleaseInfo[]> => {
      if (!hasBackendTransport()) {
        logger.debug('No backend connection, returning empty versions list')
        return []
      }

      try {
        logger.debug('Fetching available GitHub CLI versions')
        // Transform snake_case from Rust to camelCase
        const versions = await invokeForOptionalServer<
          {
            version: string
            tag_name: string
            published_at: string
            prerelease: boolean
          }[]
        >(serverId, 'get_available_gh_versions')

        return versions.map(v => ({
          version: v.version,
          tagName: v.tag_name,
          publishedAt: v.published_at,
          prerelease: v.prerelease,
        }))
      } catch (error) {
        logger.error('Failed to fetch gh CLI versions', { error })
        throw error
      }
    },
    enabled: options?.enabled ?? true,
    staleTime: 1000 * 60 * 15, // Cache for 15 minutes to avoid rate limiting
    gcTime: 1000 * 60 * 30, // 30 minutes
    refetchInterval: 1000 * 60 * 60, // Re-check every hour
  })
}

/**
 * Hook to install GitHub CLI
 */
export function useInstallGhCli() {
  const queryClient = useQueryClient()
  const serverId = useOptionalSettingsTargetServerId()

  return useMutation({
    mutationFn: async (version?: string) => {
      logger.info('Installing GitHub CLI', { version })
      await invokeForOptionalServer(serverId, 'install_gh_cli', {
        version: version ?? null,
      })
    },
    // Disable retry - installation should not be retried automatically
    retry: false,
    onSuccess: () => {
      // Invalidate status to refetch
      queryClient.invalidateQueries({ queryKey: ghCliQueryKeys.status() })
      logger.info('GitHub CLI installed successfully')
      toast.success('GitHub CLI installed successfully')
    },
    onError: error => {
      const message = error instanceof Error ? error.message : String(error)
      logger.error('Failed to install GitHub CLI', { error })
      toast.error('Failed to install GitHub CLI', { description: message })
    },
  })
}

/**
 * Hook to listen for installation progress events
 * Returns [progress, resetProgress] tuple to allow resetting state before new install
 */
export function useGhInstallProgress(): [GhInstallProgress | null, () => void] {
  const [progress, setProgress] = useState<GhInstallProgress | null>(null)
  const wsConnected = useWsConnectionStatus()

  const resetProgress = useCallback(() => {
    setProgress(null)
  }, [])

  useEffect(() => {
    if (!hasBackendTransport()) return

    let unlistenFn: (() => void) | null = null
    const listenerId = Math.random().toString(36).substring(7)

    const setupListener = async () => {
      try {
        logger.info('[useGhInstallProgress] Setting up listener', {
          listenerId,
        })
        unlistenFn = await listen<GhInstallProgress>(
          'gh-cli:install-progress',
          event => {
            logger.info('[useGhInstallProgress] Received progress event', {
              listenerId,
              stage: event.payload.stage,
              message: event.payload.message,
              percent: event.payload.percent,
            })
            setProgress(event.payload)
          }
        )
      } catch (error) {
        logger.error('[useGhInstallProgress] Failed to setup listener', {
          listenerId,
          error,
        })
      }
    }

    setupListener()

    return () => {
      logger.info('[useGhInstallProgress] Cleaning up listener', { listenerId })
      if (unlistenFn) {
        unlistenFn()
      }
    }
  }, [wsConnected])

  return [progress, resetProgress]
}

/**
 * Combined hook for gh CLI setup flow
 */
function checkManualVersion(version: string, serverId?: string) {
  return invokeForOptionalServer<boolean>(
    serverId,
    'check_gh_cli_version_exists',
    { version }
  )
}

export function useGhCliSetup() {
  const serverId = useOptionalSettingsTargetServerId()
  const status = useGhCliStatus()
  const versions = useAvailableGhVersions()
  const installMutation = useInstallGhCli()
  const [progress, resetProgress] = useGhInstallProgress()

  const needsSetup = !status.isLoading && !status.data?.installed

  // Wrapper to support install with options (e.g., onSuccess callback)
  const install = (
    version: string,
    options?: { onSuccess?: () => void; onError?: (error: Error) => void }
  ) => {
    logger.info('[useGhCliSetup] install() called', {
      version,
      isPending: installMutation.isPending,
    })

    // Reset progress before starting new installation to prevent stale state
    resetProgress()

    logger.info('[useGhCliSetup] Calling installMutation.mutate()', { version })
    installMutation.mutate(version, {
      onSuccess: () => {
        logger.info('[useGhCliSetup] mutate onSuccess callback')
        options?.onSuccess?.()
      },
      onError: error => {
        logger.error('[useGhCliSetup] mutate onError callback', { error })
        options?.onError?.(error)
      },
    })
  }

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
    checkManualVersion: (version: string) =>
      checkManualVersion(version, serverId),
    refetchStatus: status.refetch,
  }
}
