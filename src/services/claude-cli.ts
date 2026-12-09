/**
 * Claude CLI management service
 *
 * Provides TanStack Query hooks for checking, installing, and managing
 * the embedded Claude CLI binary.
 */

import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import { invokeForOptionalServer, useWsConnectionStatus } from '@/lib/transport'
import { listen } from '@/lib/transport'
import { toast } from 'sonner'
import { useCallback, useEffect, useState } from 'react'
import { logger } from '@/lib/logger'
import type {
  ClaudeCliStatus,
  ClaudeAuthStatus,
  ReleaseInfo,
  InstallProgress,
  ClaudeUsageSnapshot,
} from '@/types/claude-cli'

import { hasBackendTransport } from '@/lib/environment'
import { useOptionalSettingsTargetServerId } from '@/lib/settings-target'

const USAGE_REFRESH_MS = 1000 * 60 * 5

// Query keys for Claude CLI
export const claudeCliQueryKeys = {
  all: ['claude-cli'] as const,
  status: () => [...claudeCliQueryKeys.all, 'status'] as const,
  auth: () => [...claudeCliQueryKeys.all, 'auth'] as const,
  usage: () => [...claudeCliQueryKeys.all, 'usage'] as const,
  versions: () => [...claudeCliQueryKeys.all, 'versions'] as const,
}

/**
 * Hook to detect Claude CLI in system PATH
 */
export function useClaudePathDetection(options?: { enabled?: boolean }) {
  const serverId = useOptionalSettingsTargetServerId()
  return useQuery({
    queryKey: [
      ...claudeCliQueryKeys.all,
      'path-detection',
      serverId ?? 'local',
    ],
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
        }>(serverId, 'detect_claude_in_path')
        console.debug('[ONBOARDING:SVC] claude path detection:', result)
        return result
      } catch (err) {
        console.debug('[ONBOARDING:SVC] claude path detection failed:', err)
        return {
          found: false,
          path: null,
          version: null,
          package_manager: null,
        }
      }
    },
    enabled: options?.enabled ?? true,
    staleTime: 1000 * 60 * 30, // 30 min cache
    gcTime: 1000 * 60 * 60,
  })
}

function getUsageStaleTime(snapshot?: ClaudeUsageSnapshot): number {
  if (!snapshot?.fetchedAt) return 0
  const expiresAtMs = snapshot.fetchedAt * 1000 + USAGE_REFRESH_MS
  return Math.max(0, expiresAtMs - Date.now())
}

function getUsageRefetchInterval(snapshot?: ClaudeUsageSnapshot): number {
  if (!snapshot?.fetchedAt) return USAGE_REFRESH_MS
  const expiresAtMs = snapshot.fetchedAt * 1000 + USAGE_REFRESH_MS
  return Math.max(1_000, expiresAtMs - Date.now())
}

/**
 * Hook to check if Claude CLI is installed and get its status
 */
export function useClaudeCliStatus(options?: {
  enabled?: boolean
  serverId?: string
}) {
  const settingsServerId = useOptionalSettingsTargetServerId()
  const serverId = options?.serverId ?? settingsServerId
  return useQuery({
    queryKey: [...claudeCliQueryKeys.status(), serverId ?? 'local'],
    queryFn: async (): Promise<ClaudeCliStatus> => {
      if (!hasBackendTransport()) {
        logger.debug('No backend connection, returning mock CLI status')
        return {
          installed: false,
          version: null,
          path: null,
          supports_auth_command: false,
        }
      }

      try {
        console.debug('[ONBOARDING:SVC] claude: checking installed status...')
        const status = await invokeForOptionalServer<ClaudeCliStatus>(
          serverId,
          'check_claude_cli_installed'
        )
        console.debug('[ONBOARDING:SVC] claude: status =', status)
        return status
      } catch (error) {
        logger.error('Failed to check Claude CLI status', { error })
        return {
          installed: false,
          version: null,
          path: null,
          supports_auth_command: false,
        }
      }
    },
    enabled: options?.enabled ?? true,
    staleTime: 1000 * 60 * 5, // 5 minutes
    gcTime: 1000 * 60 * 10, // 10 minutes
    refetchInterval: 1000 * 60 * 60, // Re-check every hour
  })
}

/**
 * Hook to check if Claude CLI is authenticated
 */
export function useClaudeCliAuth(options?: {
  enabled?: boolean
  serverId?: string
}) {
  const settingsServerId = useOptionalSettingsTargetServerId()
  const serverId = options?.serverId ?? settingsServerId
  return useQuery({
    queryKey: [...claudeCliQueryKeys.auth(), serverId ?? 'local'],
    queryFn: async (): Promise<ClaudeAuthStatus> => {
      if (!hasBackendTransport()) {
        logger.debug('No backend connection, returning mock auth status')
        return { authenticated: false, error: 'No backend connection' }
      }

      try {
        console.debug('[ONBOARDING:SVC] claude: checking auth status...')
        const status = await invokeForOptionalServer<ClaudeAuthStatus>(
          serverId,
          'check_claude_cli_auth'
        )
        console.debug('[ONBOARDING:SVC] claude: auth =', status)
        return status
      } catch (error) {
        logger.error('Failed to check Claude CLI auth', { error })
        return {
          authenticated: false,
          error: error instanceof Error ? error.message : String(error),
        }
      }
    },
    enabled: options?.enabled ?? true,
    staleTime: 1000 * 60 * 5, // 5 minutes
    gcTime: 1000 * 60 * 10, // 10 minutes
  })
}

/**
 * Hook to fetch current Claude usage.
 */
export function useClaudeUsage(options?: { enabled?: boolean }) {
  const serverId = useOptionalSettingsTargetServerId()
  return useQuery({
    queryKey: [...claudeCliQueryKeys.usage(), serverId ?? 'local'],
    queryFn: async (): Promise<ClaudeUsageSnapshot> => {
      if (!hasBackendTransport()) {
        throw new Error('Claude usage is needs a backend connection')
      }
      return invokeForOptionalServer<ClaudeUsageSnapshot>(
        serverId,
        'get_claude_usage'
      )
    },
    enabled: options?.enabled ?? true,
    staleTime: query => getUsageStaleTime(query.state.data),
    gcTime: 1000 * 60 * 10,
    refetchInterval: query => getUsageRefetchInterval(query.state.data),
  })
}

/**
 * Hook to fetch available Claude CLI versions from GitHub
 */
export function useAvailableCliVersions(options?: { enabled?: boolean }) {
  const serverId = useOptionalSettingsTargetServerId()
  return useQuery({
    queryKey: [...claudeCliQueryKeys.versions(), serverId ?? 'local'],
    queryFn: async (): Promise<ReleaseInfo[]> => {
      if (!hasBackendTransport()) {
        logger.debug('No backend connection, returning empty versions list')
        return []
      }

      try {
        logger.debug('Fetching available Claude CLI versions')
        // Transform snake_case from Rust to camelCase
        const versions = await invokeForOptionalServer<
          {
            version: string
            tag_name: string
            published_at: string
            prerelease: boolean
          }[]
        >(serverId, 'get_available_cli_versions')

        return versions.map(v => ({
          version: v.version,
          tagName: v.tag_name,
          publishedAt: v.published_at,
          prerelease: v.prerelease,
        }))
      } catch (error) {
        logger.error('Failed to fetch CLI versions', { error })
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
 * Hook to install Claude CLI
 */
export function useInstallClaudeCli() {
  const queryClient = useQueryClient()
  const serverId = useOptionalSettingsTargetServerId()

  return useMutation({
    mutationFn: async (version?: string) => {
      logger.info('Installing Claude CLI', { version })
      await invokeForOptionalServer(serverId, 'install_claude_cli', {
        version: version ?? null,
      })
    },
    // Disable retry - installation should not be retried automatically
    retry: false,
    onSuccess: () => {
      // Invalidate status to refetch
      queryClient.invalidateQueries({ queryKey: claudeCliQueryKeys.status() })
      logger.info('Claude CLI installed successfully')
      toast.success('Claude CLI installed successfully')
    },
    onError: error => {
      const message = error instanceof Error ? error.message : String(error)
      logger.error('Failed to install Claude CLI', { error })
      toast.error('Failed to install Claude CLI', { description: message })
    },
  })
}

/**
 * Hook to listen for installation progress events
 * Returns [progress, resetProgress] tuple to allow resetting state before new install
 */
export function useInstallProgress(): [InstallProgress | null, () => void] {
  const [progress, setProgress] = useState<InstallProgress | null>(null)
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
        logger.info('[useInstallProgress] Setting up listener', { listenerId })
        unlistenFn = await listen<InstallProgress>(
          'claude-cli:install-progress',
          event => {
            logger.info('[useInstallProgress] Received progress event', {
              listenerId,
              stage: event.payload.stage,
              message: event.payload.message,
              percent: event.payload.percent,
            })
            setProgress(event.payload)
          }
        )
      } catch (error) {
        logger.error('[useInstallProgress] Failed to setup listener', {
          listenerId,
          error,
        })
      }
    }

    setupListener()

    return () => {
      logger.info('[useInstallProgress] Cleaning up listener', { listenerId })
      if (unlistenFn) {
        unlistenFn()
      }
    }
  }, [wsConnected])

  return [progress, resetProgress]
}

/**
 * Combined hook for CLI setup flow
 */
function checkManualVersion(version: string, serverId?: string) {
  return invokeForOptionalServer<boolean>(
    serverId,
    'check_claude_cli_version_exists',
    { version }
  )
}

export function useClaudeCliSetup() {
  const serverId = useOptionalSettingsTargetServerId()
  const status = useClaudeCliStatus()
  const versions = useAvailableCliVersions()
  const installMutation = useInstallClaudeCli()
  const [progress, resetProgress] = useInstallProgress()

  const needsSetup = !status.isLoading && !status.data?.installed

  // Wrapper to support install with options (e.g., onSuccess callback)
  const install = (
    version: string,
    options?: { onSuccess?: () => void; onError?: (error: Error) => void }
  ) => {
    logger.info('[useClaudeCliSetup] install() called', {
      version,
      isPending: installMutation.isPending,
    })

    // Reset progress before starting new installation to prevent stale state
    resetProgress()

    logger.info('[useClaudeCliSetup] Calling installMutation.mutate()', {
      version,
    })
    installMutation.mutate(version, {
      onSuccess: () => {
        logger.info('[useClaudeCliSetup] mutate onSuccess callback')
        options?.onSuccess?.()
      },
      onError: error => {
        logger.error('[useClaudeCliSetup] mutate onError callback', { error })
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
