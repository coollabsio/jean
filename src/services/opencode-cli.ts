/**
 * OpenCode CLI management service.
 */

import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import { invokeForOptionalServer } from '@/lib/transport'
import { listen } from '@/lib/transport'
import { toast } from 'sonner'
import { useCallback, useEffect, useState } from 'react'
import { logger } from '@/lib/logger'
import type {
  OpencodeAuthStatus,
  OpencodeCliStatus,
  OpencodeInstallProgress,
  OpencodeReleaseInfo,
  OpencodeUsageSnapshot,
} from '@/types/opencode-cli'
import { hasBackendTransport } from '@/lib/environment'
import { opencodeVariantsQueryKey } from '@/services/opencode-variants'
import { useOptionalSettingsTargetServerId } from '@/lib/settings-target'

const USAGE_REFRESH_MS = 1000 * 60 * 5

export const opencodeCliQueryKeys = {
  all: ['opencode-cli'] as const,
  status: () => [...opencodeCliQueryKeys.all, 'status'] as const,
  auth: () => [...opencodeCliQueryKeys.all, 'auth'] as const,
  versions: () => [...opencodeCliQueryKeys.all, 'versions'] as const,
  models: () => [...opencodeCliQueryKeys.all, 'models'] as const,
  usage: () => [...opencodeCliQueryKeys.all, 'usage'] as const,
}

// Backward-compatible alias used by existing components.
export const openCodeCliQueryKeys = opencodeCliQueryKeys

/**
 * Hook to detect OpenCode CLI in system PATH
 */
export function useOpencodePathDetection(options?: { enabled?: boolean }) {
  const serverId = useOptionalSettingsTargetServerId()
  return useQuery({
    queryKey: [
      ...opencodeCliQueryKeys.all,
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
        }>(serverId, 'detect_opencode_in_path')
        console.debug('[ONBOARDING:SVC] opencode path detection:', result)
        return result
      } catch (err) {
        console.debug('[ONBOARDING:SVC] opencode path detection failed:', err)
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
export const useOpenCodePathDetection = useOpencodePathDetection

export function useOpencodeCliStatus(options?: {
  enabled?: boolean
  serverId?: string
}) {
  const settingsServerId = useOptionalSettingsTargetServerId()
  const serverId = options?.serverId ?? settingsServerId
  return useQuery({
    queryKey: [...opencodeCliQueryKeys.status(), serverId ?? 'local'],
    queryFn: async (): Promise<OpencodeCliStatus> => {
      if (!hasBackendTransport())
        return { installed: false, version: null, path: null }
      try {
        console.debug('[ONBOARDING:SVC] opencode: checking installed status...')
        const status = await invokeForOptionalServer<OpencodeCliStatus>(
          serverId,
          'check_opencode_cli_installed'
        )
        console.debug('[ONBOARDING:SVC] opencode: status =', status)
        return status
      } catch (error) {
        console.debug('[ONBOARDING:SVC] opencode: status check FAILED:', error)
        logger.error('Failed to check OpenCode CLI status', { error })
        // Keep the last known status: a failed request is not "signed out".
        throw error
      }
    },
    enabled: options?.enabled ?? true,
    staleTime: 1000 * 60 * 5,
    gcTime: 1000 * 60 * 10,
    refetchInterval: 1000 * 60 * 60,
  })
}
export const useOpenCodeCliStatus = useOpencodeCliStatus

export function useOpencodeCliAuth(options?: {
  enabled?: boolean
  serverId?: string
}) {
  const settingsServerId = useOptionalSettingsTargetServerId()
  const serverId = options?.serverId ?? settingsServerId
  return useQuery({
    queryKey: [...opencodeCliQueryKeys.auth(), serverId ?? 'local'],
    queryFn: async (): Promise<OpencodeAuthStatus> => {
      if (!hasBackendTransport()) {
        return { authenticated: false, error: 'No backend connection' }
      }
      try {
        console.debug('[ONBOARDING:SVC] opencode: checking auth status...')
        const status = await invokeForOptionalServer<OpencodeAuthStatus>(
          serverId,
          'check_opencode_cli_auth'
        )
        console.debug('[ONBOARDING:SVC] opencode: auth =', status)
        return status
      } catch (error) {
        console.debug('[ONBOARDING:SVC] opencode: auth check FAILED:', error)
        logger.error('Failed to check OpenCode CLI auth', { error })
        // Keep the last known status: a failed request is not "signed out".
        throw error
      }
    },
    enabled: options?.enabled ?? true,
    staleTime: 1000 * 60 * 5,
    gcTime: 1000 * 60 * 10,
  })
}
export const useOpenCodeCliAuth = useOpencodeCliAuth

/** OpenCode Go subscription usage; `null` without a Go subscription. */
export function useOpencodeUsage(options?: { enabled?: boolean }) {
  const serverId = useOptionalSettingsTargetServerId()
  return useQuery({
    queryKey: [...opencodeCliQueryKeys.usage(), serverId ?? 'local'],
    queryFn: async (): Promise<OpencodeUsageSnapshot | null> => {
      if (!hasBackendTransport()) {
        throw new Error(
          'OpenCode usage is only available when connected to Jean'
        )
      }
      return invokeForOptionalServer<OpencodeUsageSnapshot | null>(
        serverId,
        'get_opencode_usage'
      )
    },
    enabled: options?.enabled ?? true,
    staleTime: USAGE_REFRESH_MS,
    gcTime: 1000 * 60 * 10,
    refetchInterval: USAGE_REFRESH_MS,
  })
}

export function useAvailableOpencodeVersions(options?: { enabled?: boolean }) {
  const serverId = useOptionalSettingsTargetServerId()
  return useQuery({
    queryKey: [...opencodeCliQueryKeys.versions(), serverId ?? 'local'],
    queryFn: async (): Promise<OpencodeReleaseInfo[]> => {
      if (!hasBackendTransport()) return []
      return await invokeForOptionalServer<OpencodeReleaseInfo[]>(
        serverId,
        'get_available_opencode_versions'
      )
    },
    enabled: options?.enabled ?? true,
    staleTime: 1000 * 60 * 15, // Cache for 15 minutes to avoid rate limiting
    gcTime: 1000 * 60 * 30,
    refetchInterval: 1000 * 60 * 60, // Re-check every hour
  })
}
export const useAvailableOpenCodeVersions = useAvailableOpencodeVersions

export function useAvailableOpencodeModels(options?: {
  enabled?: boolean
  serverId?: string
}) {
  const settingsServerId = useOptionalSettingsTargetServerId()
  const serverId = options?.serverId ?? settingsServerId
  return useQuery({
    queryKey: [...opencodeCliQueryKeys.models(), serverId ?? 'local'],
    queryFn: async (): Promise<string[]> => {
      if (!hasBackendTransport()) return []
      try {
        return await invokeForOptionalServer<string[]>(
          serverId,
          'list_opencode_models'
        )
      } catch (error) {
        logger.error('Failed to list OpenCode models', { error })
        throw error
      }
    },
    enabled: options?.enabled ?? true,
    staleTime: 1000 * 60 * 5,
    gcTime: 1000 * 60 * 10,
  })
}

/**
 * Force-refresh OpenCode models from the CLI (`opencode models --refresh`).
 * Updates the shared models query cache on success.
 */
export function useRefreshOpencodeModels() {
  const queryClient = useQueryClient()
  const serverId = useOptionalSettingsTargetServerId()
  const queryKey = [...opencodeCliQueryKeys.models(), serverId ?? 'local']

  return useMutation({
    mutationFn: async (): Promise<string[]> => {
      if (!hasBackendTransport()) return []
      try {
        return await invokeForOptionalServer<string[]>(
          serverId,
          'refresh_opencode_models'
        )
      } catch (error) {
        logger.error('Failed to refresh OpenCode models', { error })
        throw error
      }
    },
    onSuccess: models => {
      queryClient.setQueryData(queryKey, models)
      queryClient.invalidateQueries({ queryKey: opencodeVariantsQueryKey })
    },
  })
}

export function useInstallOpencodeCli() {
  const queryClient = useQueryClient()
  const serverId = useOptionalSettingsTargetServerId()
  return useMutation({
    mutationFn: async (version?: string) => {
      await invokeForOptionalServer(serverId, 'install_opencode_cli', {
        version: version ?? null,
      })
    },
    retry: false,
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: opencodeCliQueryKeys.status() })
      toast.success('OpenCode CLI installed successfully')
    },
    onError: error => {
      const message = error instanceof Error ? error.message : String(error)
      toast.error('Failed to install OpenCode CLI', { description: message })
    },
  })
}
export const useInstallOpenCodeCli = useInstallOpencodeCli

export function useOpencodeInstallProgress(): [
  OpencodeInstallProgress | null,
  () => void,
] {
  const [progress, setProgress] = useState<OpencodeInstallProgress | null>(null)
  const resetProgress = useCallback(() => setProgress(null), [])

  useEffect(() => {
    if (!hasBackendTransport()) return
    let unlistenFn: (() => void) | null = null

    const setup = async () => {
      unlistenFn = await listen<OpencodeInstallProgress>(
        'opencode-cli:install-progress',
        event => setProgress(event.payload)
      )
    }
    setup()

    return () => {
      if (unlistenFn) unlistenFn()
    }
  }, [])

  return [progress, resetProgress]
}
export const useOpenCodeInstallProgress = useOpencodeInstallProgress

function checkManualVersion(version: string, serverId?: string) {
  return invokeForOptionalServer<boolean>(
    serverId,
    'check_opencode_cli_version_exists',
    { version }
  )
}

export function useOpencodeCliSetup() {
  const serverId = useOptionalSettingsTargetServerId()
  const status = useOpencodeCliStatus()
  const versions = useAvailableOpencodeVersions()
  const installMutation = useInstallOpencodeCli()
  const [progress, resetProgress] = useOpencodeInstallProgress()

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
    versions: versions.data ?? [],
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

// Backward-compatible alias for existing OpenCode naming in UI components.
export const useOpenCodeCliSetup = useOpencodeCliSetup
