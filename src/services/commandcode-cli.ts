/** Command Code CLI management service. */

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useCallback, useState } from 'react'
import { toast } from 'sonner'
import { invokeForOptionalServer } from '@/lib/transport'
import { logger } from '@/lib/logger'
import { useOptionalSettingsTargetServerId } from '@/lib/settings-target'
import type {
  CommandCodeAuthStatus,
  CommandCodeCliStatus,
  CommandCodeInstallCommand,
  CommandCodeInstallProgress,
  CommandCodePathDetection,
  CommandCodeModelInfo,
  CommandCodeReleaseInfo,
} from '@/types/commandcode-cli'
import { hasBackendTransport } from '@/lib/environment'

export const commandcodeCliQueryKeys = {
  all: ['commandcode-cli'] as const,
  status: () => [...commandcodeCliQueryKeys.all, 'status'] as const,
  auth: () => [...commandcodeCliQueryKeys.all, 'auth'] as const,
  models: () => [...commandcodeCliQueryKeys.all, 'models'] as const,
  versions: () => [...commandcodeCliQueryKeys.all, 'versions'] as const,
  installCommand: () =>
    [...commandcodeCliQueryKeys.all, 'install-command'] as const,
}

export function useCommandCodePathDetection(options?: { enabled?: boolean }) {
  const serverId = useOptionalSettingsTargetServerId()
  return useQuery({
    queryKey: [
      ...commandcodeCliQueryKeys.all,
      'path-detection',
      serverId ?? 'local',
    ],
    queryFn: async (): Promise<CommandCodePathDetection> => {
      if (!hasBackendTransport()) {
        return {
          found: false,
          path: null,
          version: null,
          packageManager: null,
        }
      }
      try {
        return await invokeForOptionalServer<CommandCodePathDetection>(
          serverId,
          'detect_commandcode_in_path'
        )
      } catch (error) {
        logger.debug('Command Code path detection failed', { error })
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

export function useCommandCodeCliStatus(options?: {
  enabled?: boolean
  serverId?: string
}) {
  const settingsServerId = useOptionalSettingsTargetServerId()
  const serverId = options?.serverId ?? settingsServerId
  return useQuery({
    queryKey: [...commandcodeCliQueryKeys.status(), serverId ?? 'local'],
    queryFn: async (): Promise<CommandCodeCliStatus> => {
      if (!hasBackendTransport())
        return { installed: false, version: null, path: null }
      try {
        return await invokeForOptionalServer<CommandCodeCliStatus>(
          serverId,
          'check_commandcode_cli_installed'
        )
      } catch (error) {
        logger.error('Failed to check Command Code CLI status', { error })
        return { installed: false, version: null, path: null }
      }
    },
    enabled: options?.enabled ?? true,
    staleTime: 1000 * 60 * 5,
    gcTime: 1000 * 60 * 10,
    refetchInterval: 1000 * 60 * 60,
  })
}

export function useCommandCodeCliAuth(options?: {
  enabled?: boolean
  serverId?: string
}) {
  const settingsServerId = useOptionalSettingsTargetServerId()
  const serverId = options?.serverId ?? settingsServerId
  return useQuery({
    queryKey: [...commandcodeCliQueryKeys.auth(), serverId ?? 'local'],
    queryFn: async (): Promise<CommandCodeAuthStatus> => {
      if (!hasBackendTransport()) {
        return {
          authenticated: false,
          error: 'No backend connection',
          timedOut: false,
        }
      }
      try {
        return await invokeForOptionalServer<CommandCodeAuthStatus>(
          serverId,
          'check_commandcode_cli_auth'
        )
      } catch (error) {
        logger.error('Failed to check Command Code CLI auth', { error })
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

export function useAvailableCommandCodeModels(options?: { enabled?: boolean }) {
  const serverId = useOptionalSettingsTargetServerId()
  return useQuery({
    queryKey: [...commandcodeCliQueryKeys.models(), serverId ?? 'local'],
    queryFn: async (): Promise<CommandCodeModelInfo[]> => {
      if (!hasBackendTransport()) return []
      try {
        return await invokeForOptionalServer<CommandCodeModelInfo[]>(
          serverId,
          'list_commandcode_models'
        )
      } catch (error) {
        logger.error('Failed to list Command Code models', { error })
        return []
      }
    },
    enabled: options?.enabled ?? true,
    staleTime: 1000 * 60 * 5,
    gcTime: 1000 * 60 * 10,
  })
}

export function useAvailableCommandCodeVersions(options?: {
  enabled?: boolean
}) {
  const serverId = useOptionalSettingsTargetServerId()
  return useQuery({
    queryKey: [...commandcodeCliQueryKeys.versions(), serverId ?? 'local'],
    queryFn: async (): Promise<CommandCodeReleaseInfo[]> => {
      if (!hasBackendTransport()) return []
      try {
        const versions = await invokeForOptionalServer<
          {
            version: string
            tag_name: string
            published_at: string
            prerelease: boolean
          }[]
        >(serverId, 'get_available_commandcode_versions')
        return versions.map(v => ({
          version: v.version,
          tagName: v.tag_name,
          publishedAt: v.published_at,
          prerelease: v.prerelease,
        }))
      } catch (error) {
        logger.error('Failed to fetch Command Code CLI versions', { error })
        return []
      }
    },
    enabled: options?.enabled ?? true,
    staleTime: 1000 * 60 * 15,
    gcTime: 1000 * 60 * 30,
    refetchInterval: 1000 * 60 * 60,
  })
}

export function useInstallCommandCodeCli() {
  const queryClient = useQueryClient()
  const serverId = useOptionalSettingsTargetServerId()
  return useMutation({
    mutationFn: async (version?: string) => {
      await invokeForOptionalServer(serverId, 'install_commandcode_cli', {
        version: version ?? null,
      })
    },
    retry: false,
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: commandcodeCliQueryKeys.all })
      toast.success('Command Code CLI installed successfully')
    },
    onError: error => {
      logger.error('Failed to install Command Code CLI', { error })
      toast.error('Failed to install Command Code CLI', {
        description: String(error),
      })
    },
  })
}

export function useCommandCodeInstallProgress(): [
  CommandCodeInstallProgress | null,
  () => void,
] {
  const [progress, setProgress] = useState<CommandCodeInstallProgress | null>(
    null
  )
  const resetProgress = useCallback(() => setProgress(null), [])
  return [progress, resetProgress]
}

function checkManualVersion(version: string, serverId?: string) {
  return invokeForOptionalServer<boolean>(
    serverId,
    'check_commandcode_cli_version_exists',
    { version }
  )
}

export function useCommandCodeCliSetup() {
  const serverId = useOptionalSettingsTargetServerId()
  const status = useCommandCodeCliStatus()
  const versions = useAvailableCommandCodeVersions()
  const installMutation = useInstallCommandCodeCli()
  const [progress, resetProgress] = useCommandCodeInstallProgress()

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

export async function getCommandCodeInstallCommand(
  serverId?: string
): Promise<CommandCodeInstallCommand> {
  return invokeForOptionalServer<CommandCodeInstallCommand>(
    serverId,
    'get_commandcode_install_command'
  )
}
