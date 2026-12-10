import React, { useCallback, useEffect, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import {
  CheckCircle,
  Download,
  Loader2,
  RefreshCw,
  XCircle,
} from '@/components/icons/reicon'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { cn } from '@/lib/utils'
import { invokeForOptionalServer, listen } from '@/lib/transport'
import { useOptionalSettingsTargetServerId } from '@/lib/settings-target'
import { useInstalledBackends } from '@/hooks/useInstalledBackends'
import { invalidateAllMcpServers } from '@/services/mcp'
import { usePatchPreferences, usePreferences } from '@/services/preferences'
import type { McpServerInfo } from '@/types/chat'
import type { CliBackend } from '@/types/preferences'
import { ExtensionDetail, ExtensionRow } from '../ExtensionRow'

interface JeanMcpSnippet {
  enabled: boolean
  serverRunning: boolean
  mode: 'dev' | 'prod'
  serverName: string
  url: string | null
  token: string | null
  claude: string | null
  cursor: string | null
  codexToml: string | null
  grokToml: string | null
  kimi: string | null
  opencodeJson: string | null
}

interface JeanMcpInstallResult {
  backend: CliBackend
  status: 'installed' | 'error'
  path: string | null
  backupPath: string | null
  serverName: string
  mode: 'dev' | 'prod'
  message: string
}

type InstallState = 'idle' | 'installing' | 'success' | 'error'

/** Backends that support persistent Jean MCP config install. */
const INSTALLABLE_BACKENDS = [
  'claude',
  'codex',
  'opencode',
  'cursor',
  'grok',
  'kimi',
  'devin',
  'antigravity',
] as const satisfies readonly CliBackend[]

const BACKEND_LABELS: Record<(typeof INSTALLABLE_BACKENDS)[number], string> = {
  claude: 'Claude',
  codex: 'Codex',
  opencode: 'OpenCode',
  cursor: 'Cursor',
  grok: 'Grok',
  kimi: 'Kimi',
  devin: 'Devin',
  antigravity: 'Antigravity',
}

function installButtonContent(state: InstallState, message: string) {
  switch (state) {
    case 'installing':
      return (
        <>
          <Loader2 className="size-3.5 animate-spin" />
          <span>Adding...</span>
        </>
      )
    case 'success':
      return (
        <>
          <CheckCircle className="size-3.5" />
          <span className="truncate">{message || 'Added'}</span>
        </>
      )
    case 'error':
      return (
        <>
          <XCircle className="size-3.5" />
          <span className="truncate">{message}</span>
        </>
      )
    default:
      return null
  }
}

interface JeanMcpRowProps {
  mcpServers: McpServerInfo[]
}

export const JeanMcpRow: React.FC<JeanMcpRowProps> = ({ mcpServers }) => {
  const { data: preferences } = usePreferences()
  const patchPreferences = usePatchPreferences()
  const { installedBackends } = useInstalledBackends()
  const queryClient = useQueryClient()
  const serverId = useOptionalSettingsTargetServerId()
  const [installState, setInstallState] = useState<InstallState>('idle')
  const [installMessage, setInstallMessage] = useState('')
  const {
    data: snippet,
    refetch: refreshSnippet,
    isLoading: isSnippetLoading,
    isFetching: isSnippetFetching,
  } = useQuery<JeanMcpSnippet>({
    queryKey: ['jeanMcpSnippet', serverId ?? 'local'],
    queryFn: () =>
      invokeForOptionalServer<JeanMcpSnippet>(
        serverId,
        'get_jean_mcp_config_snippet'
      ),
  })

  const serverRunning = snippet?.serverRunning ?? false
  const checkingServer = !snippet && (isSnippetLoading || isSnippetFetching)
  const installableBackends = installedBackends.filter(
    (backend): backend is (typeof INSTALLABLE_BACKENDS)[number] =>
      (INSTALLABLE_BACKENDS as readonly CliBackend[]).includes(backend)
  )
  const configuredBackends = installableBackends.filter(backend =>
    mcpServers.some(
      server =>
        server.backend === backend && server.name === snippet?.serverName
    )
  )
  const setTemporaryInstallState = useCallback(
    (state: InstallState, message = '') => {
      setInstallState(state)
      setInstallMessage(message)
      if (state === 'success' || state === 'error') {
        window.setTimeout(() => {
          setInstallState('idle')
          setInstallMessage('')
        }, 5000)
      }
    },
    []
  )

  useEffect(() => {
    let unlisten: (() => void) | undefined
    let disposed = false
    listen('jean-mcp-socket-status', () => {
      queryClient.invalidateQueries({ queryKey: ['jeanMcpSnippet'] })
    }).then(fn => {
      if (disposed) fn()
      else unlisten = fn
    })
    return () => {
      disposed = true
      unlisten?.()
    }
  }, [queryClient])

  const handleInstall = useCallback(async () => {
    if (!serverRunning) {
      setTemporaryInstallState('error', 'Jean MCP socket is not running')
      return
    }
    if (installableBackends.length === 0) {
      setTemporaryInstallState(
        'error',
        'Install a supported CLI first (Claude, Codex, Cursor, Grok, Kimi, Antigravity, or OpenCode)'
      )
      return
    }

    setTemporaryInstallState('installing')
    try {
      const results = await invokeForOptionalServer<JeanMcpInstallResult[]>(
        serverId,
        'install_jean_mcp_config',
        {
          backends: installableBackends,
          mode: 'current',
        }
      )
      const successes = results.filter(r => r.status === 'installed')
      const failures = results.filter(r => r.status === 'error')
      invalidateAllMcpServers(undefined, installableBackends)
      await refreshSnippet()
      setTemporaryInstallState(
        failures.length > 0 ? 'error' : 'success',
        failures.length > 0
          ? `Added ${successes.length}/${results.length}; ${failures.length} failed`
          : 'Added'
      )
    } catch (e) {
      setTemporaryInstallState('error', 'Failed to add Jean MCP')
      console.error('Failed to add Jean MCP config', e)
    }
  }, [
    installableBackends,
    refreshSnippet,
    serverId,
    serverRunning,
    setTemporaryInstallState,
  ])

  const transientButton = installButtonContent(installState, installMessage)

  const activeLabel = configuredBackends
    .map(backend => BACKEND_LABELS[backend])
    .join(', ')

  return (
    <ExtensionRow
      name="Jean MCP"
      anchorId="pref-mcp-section-jean"
      status={
        checkingServer ? null : !serverRunning ? (
          <Badge variant="warning" className="max-w-full shrink">
            <span className="truncate">MCP socket not running</span>
          </Badge>
        ) : (
          <Badge
            variant="success"
            title={activeLabel ? `Active in ${activeLabel}` : undefined}
            className="w-auto min-w-0 max-w-full shrink justify-start overflow-hidden"
          >
            <span className="min-w-0 truncate">
              {activeLabel
                ? `Active in ${activeLabel}`
                : 'Required · Automatic'}
            </span>
          </Badge>
        )
      }
      iconAction={
        checkingServer ? (
          <Loader2 className="h-4 w-4 animate-spin text-muted-foreground" />
        ) : (
          <Button
            variant="ghost"
            size="sm"
            aria-label="Refresh Jean MCP status"
            onClick={() => void refreshSnippet()}
            disabled={installState === 'installing'}
          >
            <RefreshCw className="h-4 w-4" />
          </Button>
        )
      }
      actions={
        checkingServer ? null : (
          <>
            <Button
              size="sm"
              variant="outline"
              onClick={() => handleInstall()}
              disabled={
                installState === 'installing' ||
                installState === 'success' ||
                !serverRunning ||
                installableBackends.length === 0
              }
              className={cn(
                'flex-1 sm:flex-none',
                installState === 'success' &&
                  'border-success/30 bg-success/10 text-success disabled:opacity-100 dark:border-success/30 dark:bg-success/10'
              )}
              aria-live="polite"
              title={installMessage}
            >
              {transientButton ?? (
                <>
                  <Download className="h-4 w-4" />
                  <span>Repair config</span>
                </>
              )}
            </Button>
          </>
        )
      }
    >
      <div className="space-y-1">
        <div className="text-2xs text-muted-foreground">
          Applies to:{' '}
          <span className="text-foreground/70">
            {installableBackends.length > 0
              ? installableBackends
                  .map(backend => BACKEND_LABELS[backend])
                  .join(', ')
              : 'No supported CLI installed'}
          </span>
        </div>
        <p className="text-xs text-muted-foreground">
          Required. Lets agents manage Jean projects, worktrees, and sessions.
          Jean adds it to every supported CLI automatically. Use Repair config
          if a CLI does not show the server.
        </p>
      </div>
      <ExtensionDetail title="Advanced limits">
        <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
          <div className="space-y-1.5">
            <Label htmlFor="jean-mcp-max-depth" className="text-xs">
              Max recursion depth
            </Label>
            <Input
              id="jean-mcp-max-depth"
              type="number"
              min={0}
              max={10}
              value={preferences?.jean_mcp_max_depth ?? 3}
              onChange={e =>
                patchPreferences.mutate({
                  jean_mcp_max_depth: Math.max(
                    0,
                    Math.min(10, Number(e.target.value) || 0)
                  ),
                })
              }
            />
          </div>
          <div className="space-y-1.5">
            <Label htmlFor="jean-mcp-rate-limit" className="text-xs">
              Spawn rate limit (per minute)
            </Label>
            <Input
              id="jean-mcp-rate-limit"
              type="number"
              min={0}
              max={1000}
              value={preferences?.jean_mcp_rate_limit_per_minute ?? 20}
              onChange={e =>
                patchPreferences.mutate({
                  jean_mcp_rate_limit_per_minute: Math.max(
                    0,
                    Math.min(1000, Number(e.target.value) || 0)
                  ),
                })
              }
            />
          </div>
        </div>
      </ExtensionDetail>
    </ExtensionRow>
  )
}
