/**
 * Kiro CLI management service.
 */

import { useCallback, useEffect, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { invokeForOptionalServer, listen } from '@/lib/transport'
import { logger } from '@/lib/logger'
import { toast } from 'sonner'
import { hasBackendTransport } from '@/lib/environment'
import { useOptionalSettingsTargetServerId } from '@/lib/settings-target'
import type {
  KiroAgentInfo,
  KiroAuthStatus,
  KiroCliStatus,
  KiroInstallCommand,
  KiroInstallProgress,
  KiroModelInfo,
  KiroReleaseInfo,
} from '@/types/kiro-cli'

const isTauri = hasBackendTransport

export const kiroCliQueryKeys = {
  all: ['kiro-cli'] as const,
  status: () => [...kiroCliQueryKeys.all, 'status'] as const,
  auth: () => [...kiroCliQueryKeys.all, 'auth'] as const,
  models: () => [...kiroCliQueryKeys.all, 'models'] as const,
  agents: () => [...kiroCliQueryKeys.all, 'agents'] as const,
  versions: () => [...kiroCliQueryKeys.all, 'versions'] as const,
  installCommand: () => [...kiroCliQueryKeys.all, 'install-command'] as const,
}

const fallbackKiroVersions: KiroReleaseInfo[] = [
  { version: 'latest', tagName: 'latest', publishedAt: '', prerelease: false },
]

/**
 * Shown before the live `list_kiro_models` result loads (or when Kiro is not
 * installed). Kiro resolves the real model list dynamically; "auto" is Kiro's
 * default — the harness routes each task to an optimal model.
 */
export const KIRO_FALLBACK_MODELS: KiroModelInfo[] = [
  { id: 'auto', label: 'Auto (task-routed)', isDefault: true },
]

export function useKiroPathDetection(options?: { enabled?: boolean }) {
  const serverId = useOptionalSettingsTargetServerId()
  return useQuery({
    queryKey: [...kiroCliQueryKeys.all, 'path-detection', serverId ?? 'local'],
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
        return await invokeForOptionalServer(serverId, 'detect_kiro_in_path')
      } catch (error) {
        logger.debug('Kiro path detection failed', { error })
        return { found: false, path: null, version: null, packageManager: null }
      }
    },
    enabled: options?.enabled ?? true,
    staleTime: 1000 * 60 * 30,
    gcTime: 1000 * 60 * 60,
  })
}

export function useKiroCliStatus(options?: {
  enabled?: boolean
  serverId?: string
}) {
  const settingsServerId = useOptionalSettingsTargetServerId()
  const serverId = options?.serverId ?? settingsServerId
  return useQuery({
    queryKey: [...kiroCliQueryKeys.status(), serverId ?? 'local'],
    queryFn: async (): Promise<KiroCliStatus> => {
      if (!isTauri()) return { installed: false, version: null, path: null }
      try {
        return await invokeForOptionalServer<KiroCliStatus>(
          serverId,
          'check_kiro_cli_installed'
        )
      } catch (error) {
        logger.error('Failed to check Kiro CLI status', { error })
        return { installed: false, version: null, path: null }
      }
    },
    enabled: options?.enabled ?? true,
    staleTime: 1000 * 60 * 5,
    gcTime: 1000 * 60 * 10,
    refetchInterval: 1000 * 60 * 60,
  })
}

export function useKiroCliAuth(options?: {
  enabled?: boolean
  serverId?: string
}) {
  const settingsServerId = useOptionalSettingsTargetServerId()
  const serverId = options?.serverId ?? settingsServerId
  return useQuery({
    queryKey: [...kiroCliQueryKeys.auth(), serverId ?? 'local'],
    queryFn: async (): Promise<KiroAuthStatus> => {
      if (!isTauri()) {
        return {
          authenticated: false,
          error: 'Not in Tauri context',
          timedOut: false,
        }
      }
      try {
        return await invokeForOptionalServer<KiroAuthStatus>(
          serverId,
          'check_kiro_cli_auth'
        )
      } catch (error) {
        logger.error('Failed to check Kiro CLI auth', { error })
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

export function useAvailableKiroModels(options?: { enabled?: boolean }) {
  const serverId = useOptionalSettingsTargetServerId()
  return useQuery({
    queryKey: [...kiroCliQueryKeys.models(), serverId ?? 'local'],
    queryFn: async (): Promise<KiroModelInfo[]> => {
      if (!isTauri()) {
        return KIRO_FALLBACK_MODELS
      }
      try {
        const models = await invokeForOptionalServer<KiroModelInfo[]>(
          serverId,
          'list_kiro_models'
        )
        return models.length ? models : KIRO_FALLBACK_MODELS
      } catch (error) {
        logger.error('Failed to list Kiro models', { error })
        return KIRO_FALLBACK_MODELS
      }
    },
    enabled: options?.enabled ?? true,
    staleTime: 1000 * 60 * 30,
    gcTime: 1000 * 60 * 60,
  })
}

export function useAvailableKiroAgents(options?: { enabled?: boolean }) {
  const serverId = useOptionalSettingsTargetServerId()
  return useQuery({
    queryKey: [...kiroCliQueryKeys.agents(), serverId ?? 'local'],
    queryFn: async (): Promise<KiroAgentInfo[]> => {
      if (!isTauri()) {
        return []
      }
      try {
        return await invokeForOptionalServer<KiroAgentInfo[]>(
          serverId,
          'list_kiro_agents'
        )
      } catch (error) {
        logger.error('Failed to list Kiro agents', { error })
        return []
      }
    },
    enabled: options?.enabled ?? true,
    staleTime: 1000 * 60 * 30,
    gcTime: 1000 * 60 * 60,
  })
}

export function useAvailableKiroVersions(options?: { enabled?: boolean }) {
  const serverId = useOptionalSettingsTargetServerId()
  return useQuery({
    queryKey: [...kiroCliQueryKeys.versions(), serverId ?? 'local'],
    queryFn: async (): Promise<KiroReleaseInfo[]> => {
      if (!isTauri()) return fallbackKiroVersions
      try {
        const versions = await invokeForOptionalServer<
          (KiroReleaseInfo & {
            tag_name?: string
            published_at?: string
          })[]
        >(serverId, 'get_available_kiro_versions')
        return versions.map(v => ({
          version: v.version,
          tagName: v.tagName ?? v.tag_name ?? v.version,
          publishedAt: v.publishedAt ?? v.published_at ?? '',
          prerelease: v.prerelease,
        }))
      } catch (error) {
        logger.error('Failed to fetch Kiro CLI versions', { error })
        return fallbackKiroVersions
      }
    },
    enabled: options?.enabled ?? true,
    staleTime: 1000 * 60 * 15,
    gcTime: 1000 * 60 * 30,
    refetchInterval: 1000 * 60 * 60,
  })
}

export function useInstallKiroCli() {
  const queryClient = useQueryClient()
  const serverId = useOptionalSettingsTargetServerId()
  return useMutation({
    mutationFn: async (version?: string) => {
      await invokeForOptionalServer(serverId, 'install_kiro_cli', {
        version: version ?? null,
      })
    },
    retry: false,
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: kiroCliQueryKeys.all })
      toast.success('Kiro CLI installed successfully')
    },
    onError: error => {
      logger.error('Failed to install Kiro CLI', { error })
      toast.error('Failed to install Kiro CLI', {
        description: error instanceof Error ? error.message : String(error),
      })
    },
  })
}

export function useUpdateKiroCli() {
  const queryClient = useQueryClient()
  const serverId = useOptionalSettingsTargetServerId()
  return useMutation({
    mutationFn: async () => {
      await invokeForOptionalServer(serverId, 'update_kiro_cli')
    },
    retry: false,
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: kiroCliQueryKeys.all })
      toast.success('Kiro CLI updated successfully')
    },
    onError: error => {
      logger.error('Failed to update Kiro CLI', { error })
      toast.error('Failed to update Kiro CLI', {
        description: error instanceof Error ? error.message : String(error),
      })
    },
  })
}

export function useUninstallKiroCli() {
  const queryClient = useQueryClient()
  const serverId = useOptionalSettingsTargetServerId()
  return useMutation({
    mutationFn: async () => {
      await invokeForOptionalServer(serverId, 'uninstall_kiro_cli')
    },
    retry: false,
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: kiroCliQueryKeys.all })
      toast.success('Kiro CLI removed')
    },
    onError: error => {
      logger.error('Failed to remove Kiro CLI', { error })
      toast.error('Failed to remove Kiro CLI', {
        description: error instanceof Error ? error.message : String(error),
      })
    },
  })
}

export function useKiroInstallProgress(): [
  KiroInstallProgress | null,
  () => void,
] {
  const [progress, setProgress] = useState<KiroInstallProgress | null>(null)
  const resetProgress = useCallback(() => setProgress(null), [])

  useEffect(() => {
    if (!isTauri()) return
    let unlistenFn: (() => void) | null = null
    const setup = async () => {
      unlistenFn = await listen<KiroInstallProgress>(
        'kiro-cli:install-progress',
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
    'check_kiro_cli_version_exists',
    { version }
  )
}

export function useKiroCliSetup() {
  const serverId = useOptionalSettingsTargetServerId()
  const status = useKiroCliStatus()
  const versions = useAvailableKiroVersions()
  const installMutation = useInstallKiroCli()
  const [progress, resetProgress] = useKiroInstallProgress()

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
    versions: versions.data?.length ? versions.data : fallbackKiroVersions,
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

export async function getKiroInstallCommand(
  serverId?: string
): Promise<KiroInstallCommand> {
  return invokeForOptionalServer<KiroInstallCommand>(
    serverId,
    'get_kiro_install_command'
  )
}
