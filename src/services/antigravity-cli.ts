/** Antigravity CLI management service. */

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { invokeForOptionalServer } from '@/lib/transport'
import { logger } from '@/lib/logger'
import { toast } from 'sonner'
import { hasBackendTransport } from '@/lib/environment'
import { useOptionalSettingsTargetServerId } from '@/lib/settings-target'
import type {
  AntigravityAuthStatus,
  AntigravityCliStatus,
  AntigravityInstallCommand,
  AntigravityModelInfo,
  AntigravityReleaseInfo,
} from '@/types/antigravity-cli'

export const antigravityCliQueryKeys = {
  all: ['antigravity-cli'] as const,
  status: () => [...antigravityCliQueryKeys.all, 'status'] as const,
  auth: () => [...antigravityCliQueryKeys.all, 'auth'] as const,
  models: () => [...antigravityCliQueryKeys.all, 'models'] as const,
  versions: () => [...antigravityCliQueryKeys.all, 'versions'] as const,
  installCommand: () =>
    [...antigravityCliQueryKeys.all, 'install-command'] as const,
}

const fallbackAntigravityVersions: AntigravityReleaseInfo[] = [
  { version: 'latest', tagName: 'latest', publishedAt: '', prerelease: false },
]

export function useAntigravityPathDetection(options?: { enabled?: boolean }) {
  const serverId = useOptionalSettingsTargetServerId()
  return useQuery({
    queryKey: [
      ...antigravityCliQueryKeys.all,
      'path-detection',
      serverId ?? 'local',
    ],
    queryFn: async (): Promise<{
      found: boolean
      path: string | null
      version: string | null
      packageManager: string | null
    }> => {
      if (!hasBackendTransport()) {
        return {
          found: false,
          path: null,
          version: null,
          packageManager: null,
        }
      }
      try {
        return await invokeForOptionalServer(
          serverId,
          'detect_antigravity_in_path'
        )
      } catch (error) {
        logger.debug('Antigravity path detection failed', { error })
        return {
          found: false,
          path: null,
          version: null,
          packageManager: null,
        }
      }
    },
    enabled: options?.enabled ?? true,
    staleTime: 1000 * 60 * 30,
    gcTime: 1000 * 60 * 60,
  })
}

export function useAntigravityCliStatus(options?: {
  enabled?: boolean
  serverId?: string
}) {
  const settingsServerId = useOptionalSettingsTargetServerId()
  const serverId = options?.serverId ?? settingsServerId
  return useQuery({
    queryKey: [...antigravityCliQueryKeys.status(), serverId ?? 'local'],
    queryFn: async (): Promise<AntigravityCliStatus> => {
      if (!hasBackendTransport())
        return { installed: false, version: null, path: null }
      try {
        return await invokeForOptionalServer<AntigravityCliStatus>(
          serverId,
          'check_antigravity_cli_installed'
        )
      } catch (error) {
        logger.error('Failed to check Antigravity CLI status', { error })
        return { installed: false, version: null, path: null }
      }
    },
    enabled: options?.enabled ?? true,
    staleTime: 1000 * 60 * 5,
    gcTime: 1000 * 60 * 10,
    refetchInterval: 1000 * 60 * 60,
  })
}

export function useAntigravityCliAuth(options?: {
  enabled?: boolean
  serverId?: string
}) {
  const settingsServerId = useOptionalSettingsTargetServerId()
  const serverId = options?.serverId ?? settingsServerId
  return useQuery({
    queryKey: [...antigravityCliQueryKeys.auth(), serverId ?? 'local'],
    queryFn: async (): Promise<AntigravityAuthStatus> => {
      if (!hasBackendTransport()) {
        return {
          authenticated: false,
          error: 'No backend connection',
          timedOut: false,
        }
      }
      try {
        return await invokeForOptionalServer<AntigravityAuthStatus>(
          serverId,
          'check_antigravity_cli_auth'
        )
      } catch (error) {
        logger.error('Failed to check Antigravity CLI auth', { error })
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

export function useAvailableAntigravityModels(options?: {
  enabled?: boolean
  serverId?: string
}) {
  const settingsServerId = useOptionalSettingsTargetServerId()
  const serverId = options?.serverId ?? settingsServerId
  return useQuery({
    queryKey: [...antigravityCliQueryKeys.models(), serverId ?? 'local'],
    queryFn: async (): Promise<AntigravityModelInfo[]> => {
      if (!hasBackendTransport()) {
        return [{ id: 'default', label: 'Configured default', isDefault: true }]
      }
      try {
        const models = await invokeForOptionalServer<AntigravityModelInfo[]>(
          serverId,
          'list_antigravity_models'
        )
        return models.length
          ? models
          : [{ id: 'default', label: 'Configured default', isDefault: true }]
      } catch (error) {
        logger.error('Failed to list Antigravity models', { error })
        return [{ id: 'default', label: 'Configured default', isDefault: true }]
      }
    },
    enabled: options?.enabled ?? true,
    staleTime: 1000 * 60 * 30,
    gcTime: 1000 * 60 * 60,
  })
}

export function useAvailableAntigravityVersions(options?: {
  enabled?: boolean
}) {
  const serverId = useOptionalSettingsTargetServerId()
  return useQuery({
    queryKey: [...antigravityCliQueryKeys.versions(), serverId ?? 'local'],
    queryFn: async (): Promise<AntigravityReleaseInfo[]> => {
      if (!hasBackendTransport()) return fallbackAntigravityVersions
      try {
        const versions = await invokeForOptionalServer<
          {
            version: string
            tag_name: string
            published_at: string
            prerelease: boolean
          }[]
        >(serverId, 'get_available_antigravity_versions')
        return versions.map(v => ({
          version: v.version,
          tagName: v.tag_name,
          publishedAt: v.published_at,
          prerelease: v.prerelease,
        }))
      } catch (error) {
        logger.error('Failed to fetch Antigravity CLI versions', { error })
        return fallbackAntigravityVersions
      }
    },
    enabled: options?.enabled ?? true,
    staleTime: 1000 * 60 * 15,
    gcTime: 1000 * 60 * 30,
    refetchInterval: 1000 * 60 * 60,
  })
}

export function useInstallAntigravityCli() {
  const queryClient = useQueryClient()
  const serverId = useOptionalSettingsTargetServerId()
  return useMutation({
    mutationFn: async (version?: string) => {
      await invokeForOptionalServer(serverId, 'install_antigravity_cli', {
        version: version ?? null,
      })
    },
    retry: false,
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: antigravityCliQueryKeys.all })
      toast.success('Antigravity CLI installed successfully')
    },
    onError: error => {
      logger.error('Failed to install Antigravity CLI', { error })
      toast.error('Failed to install Antigravity CLI', {
        description: error instanceof Error ? error.message : String(error),
      })
    },
  })
}

export function useUninstallAntigravityCli() {
  const queryClient = useQueryClient()
  const serverId = useOptionalSettingsTargetServerId()
  return useMutation({
    mutationFn: () =>
      invokeForOptionalServer<null>(serverId, 'uninstall_antigravity_cli'),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: antigravityCliQueryKeys.all })
      toast.success('Jean-managed Antigravity CLI removed')
    },
    onError: error => {
      toast.error('Failed to remove Antigravity CLI', {
        description: error instanceof Error ? error.message : String(error),
      })
    },
  })
}

function checkManualVersion(version: string, serverId?: string) {
  return invokeForOptionalServer<boolean>(
    serverId,
    'check_antigravity_cli_version_exists',
    { version }
  )
}

export function useAntigravityCliSetup() {
  const serverId = useOptionalSettingsTargetServerId()
  const status = useAntigravityCliStatus()
  const versions = useAvailableAntigravityVersions()
  const installMutation = useInstallAntigravityCli()

  const install = (
    version: string,
    options?: { onSuccess?: () => void; onError?: (error: Error) => void }
  ) => {
    installMutation.mutate(version, {
      onSuccess: () => options?.onSuccess?.(),
      onError: error => options?.onError?.(error),
    })
  }
  return {
    status: status.data,
    isStatusLoading: status.isLoading,
    versions: versions.data?.length
      ? versions.data
      : fallbackAntigravityVersions,
    isVersionsLoading: versions.isFetching,
    isVersionsError: versions.isError,
    refetchVersions: versions.refetch,
    needsSetup: !status.isLoading && !status.data?.installed,
    isInstalling: installMutation.isPending,
    installError: installMutation.error,
    progress: null,
    install,
    checkManualVersion: (version: string) =>
      checkManualVersion(version, serverId),
    refetchStatus: status.refetch,
  }
}

export async function getAntigravityInstallCommand(
  serverId?: string
): Promise<AntigravityInstallCommand> {
  return invokeForOptionalServer<AntigravityInstallCommand>(
    serverId,
    'get_antigravity_install_command'
  )
}
