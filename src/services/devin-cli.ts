/**
 * Devin CLI management service.
 */

import { useCallback, useEffect, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { invokeForOptionalServer, listen } from '@/lib/transport'
import { logger } from '@/lib/logger'
import { toast } from 'sonner'
import { hasBackendTransport } from '@/lib/environment'
import { useOptionalSettingsTargetServerId } from '@/lib/settings-target'
import type {
  DevinAuthStatus,
  DevinCliStatus,
  DevinInstallCommand,
  DevinInstallProgress,
  DevinModelInfo,
  DevinReleaseInfo,
} from '@/types/devin-cli'

export const devinCliQueryKeys = {
  all: ['devin-cli'] as const,
  status: () => [...devinCliQueryKeys.all, 'status'] as const,
  auth: () => [...devinCliQueryKeys.all, 'auth'] as const,
  models: () => [...devinCliQueryKeys.all, 'models'] as const,
  versions: () => [...devinCliQueryKeys.all, 'versions'] as const,
  installCommand: () => [...devinCliQueryKeys.all, 'install-command'] as const,
}

const fallbackDevinVersions: DevinReleaseInfo[] = [
  { version: 'latest', tagName: 'latest', publishedAt: '', prerelease: false },
]

export function useDevinPathDetection(options?: { enabled?: boolean }) {
  const serverId = useOptionalSettingsTargetServerId()
  return useQuery({
    queryKey: [...devinCliQueryKeys.all, 'path-detection', serverId ?? 'local'],
    queryFn: async (): Promise<{
      found: boolean
      path: string | null
      version: string | null
      packageManager: string | null
    }> => {
      if (!hasBackendTransport()) {
        return { found: false, path: null, version: null, packageManager: null }
      }
      try {
        return await invokeForOptionalServer(serverId, 'detect_devin_in_path')
      } catch (error) {
        logger.debug('Devin path detection failed', { error })
        return { found: false, path: null, version: null, packageManager: null }
      }
    },
    enabled: options?.enabled ?? true,
    staleTime: 1000 * 60 * 30,
    gcTime: 1000 * 60 * 60,
  })
}

export function useDevinCliStatus(options?: {
  enabled?: boolean
  serverId?: string
}) {
  const settingsServerId = useOptionalSettingsTargetServerId()
  const serverId = options?.serverId ?? settingsServerId
  return useQuery({
    queryKey: [...devinCliQueryKeys.status(), serverId ?? 'local'],
    queryFn: async (): Promise<DevinCliStatus> => {
      if (!hasBackendTransport())
        return { installed: false, version: null, path: null }
      try {
        return await invokeForOptionalServer<DevinCliStatus>(
          serverId,
          'check_devin_cli_installed'
        )
      } catch (error) {
        logger.error('Failed to check Devin CLI status', { error })
        return { installed: false, version: null, path: null }
      }
    },
    enabled: options?.enabled ?? true,
    staleTime: 1000 * 60 * 5,
    gcTime: 1000 * 60 * 10,
    refetchInterval: 1000 * 60 * 60,
  })
}

export function useDevinCliAuth(options?: {
  enabled?: boolean
  serverId?: string
}) {
  const settingsServerId = useOptionalSettingsTargetServerId()
  const serverId = options?.serverId ?? settingsServerId
  return useQuery({
    queryKey: [...devinCliQueryKeys.auth(), serverId ?? 'local'],
    queryFn: async (): Promise<DevinAuthStatus> => {
      if (!hasBackendTransport()) {
        return {
          authenticated: false,
          error: 'No backend connection',
          timedOut: false,
        }
      }
      try {
        return await invokeForOptionalServer<DevinAuthStatus>(
          serverId,
          'check_devin_cli_auth'
        )
      } catch (error) {
        logger.error('Failed to check Devin CLI auth', { error })
        return {
          authenticated: false,
          error: error instanceof Error ? error.message : String(error),
          timedOut: false,
        }
      }
    },
    enabled: options?.enabled ?? true,
    staleTime: 1000 * 60 * 5,
    gcTime: 1000 * 60 * 10,
  })
}

export function useAvailableDevinModels(options?: { enabled?: boolean }) {
  const serverId = useOptionalSettingsTargetServerId()
  return useQuery({
    queryKey: [...devinCliQueryKeys.models(), serverId ?? 'local'],
    queryFn: async (): Promise<DevinModelInfo[]> => {
      if (!hasBackendTransport()) {
        return [{ id: 'default', label: 'Configured default', isDefault: true }]
      }
      try {
        const models = await invokeForOptionalServer<DevinModelInfo[]>(
          serverId,
          'list_devin_models'
        )
        return models.length
          ? models
          : [{ id: 'default', label: 'Configured default', isDefault: true }]
      } catch (error) {
        logger.error('Failed to list Devin models', { error })
        return [{ id: 'default', label: 'Configured default', isDefault: true }]
      }
    },
    enabled: options?.enabled ?? true,
    staleTime: 1000 * 60 * 30,
    gcTime: 1000 * 60 * 60,
  })
}

export function useAvailableDevinVersions(options?: { enabled?: boolean }) {
  const serverId = useOptionalSettingsTargetServerId()
  return useQuery({
    queryKey: [...devinCliQueryKeys.versions(), serverId ?? 'local'],
    queryFn: async (): Promise<DevinReleaseInfo[]> => {
      if (!hasBackendTransport()) return fallbackDevinVersions
      try {
        const versions = await invokeForOptionalServer<
          (DevinReleaseInfo & {
            tag_name?: string
            published_at?: string
          })[]
        >(serverId, 'get_available_devin_versions')
        return versions.map(v => ({
          version: v.version,
          tagName: v.tagName ?? v.tag_name ?? v.version,
          publishedAt: v.publishedAt ?? v.published_at ?? '',
          prerelease: v.prerelease,
        }))
      } catch (error) {
        logger.error('Failed to fetch Devin CLI versions', { error })
        return fallbackDevinVersions
      }
    },
    enabled: options?.enabled ?? true,
    staleTime: 1000 * 60 * 15,
    gcTime: 1000 * 60 * 30,
    refetchInterval: 1000 * 60 * 60,
  })
}

export function useInstallDevinCli() {
  const queryClient = useQueryClient()
  const serverId = useOptionalSettingsTargetServerId()
  return useMutation({
    mutationFn: async (version?: string) => {
      await invokeForOptionalServer(serverId, 'install_devin_cli', {
        version: version ?? null,
      })
    },
    retry: false,
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: devinCliQueryKeys.all })
      toast.success('Devin CLI installed successfully')
    },
    onError: error => {
      logger.error('Failed to install Devin CLI', { error })
      toast.error('Failed to install Devin CLI', {
        description: error instanceof Error ? error.message : String(error),
      })
    },
  })
}

export function useDevinInstallProgress(): [
  DevinInstallProgress | null,
  () => void,
] {
  const [progress, setProgress] = useState<DevinInstallProgress | null>(null)
  const resetProgress = useCallback(() => setProgress(null), [])

  useEffect(() => {
    if (!hasBackendTransport()) return
    let unlistenFn: (() => void) | null = null
    const setup = async () => {
      unlistenFn = await listen<DevinInstallProgress>(
        'devin-cli:install-progress',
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

function checkManualVersion(version: string, serverId?: string) {
  return invokeForOptionalServer<boolean>(
    serverId,
    'check_devin_cli_version_exists',
    { version }
  )
}

export function useDevinCliSetup() {
  const serverId = useOptionalSettingsTargetServerId()
  const status = useDevinCliStatus()
  const versions = useAvailableDevinVersions()
  const installMutation = useInstallDevinCli()
  const [progress, resetProgress] = useDevinInstallProgress()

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
    versions: versions.data?.length ? versions.data : fallbackDevinVersions,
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

export async function getDevinInstallCommand(
  serverId?: string
): Promise<DevinInstallCommand> {
  return invokeForOptionalServer<DevinInstallCommand>(
    serverId,
    'get_devin_install_command'
  )
}
