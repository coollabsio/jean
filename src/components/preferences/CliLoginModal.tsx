/**
 * CLI Login Modal
 *
 * Modal with embedded xterm terminal for CLI login flows.
 * Used for `claude` and `gh auth login` commands that require
 * interactive terminal access.
 */

import { useCallback, useEffect, useEffectEvent, useRef, useState } from 'react'
import { toast } from 'sonner'
import { invoke, listen } from '@/lib/transport'
import { useQueryClient } from '@tanstack/react-query'
import { logger } from '@/lib/logger'
import { updateTargetLabel } from '@/lib/environment'
import { claudeCliQueryKeys } from '@/services/claude-cli'
import { ghCliQueryKeys } from '@/services/gh-cli'
import { glabCliQueryKeys } from '@/services/glab-cli'
import { teaCliQueryKeys } from '@/services/tea-cli'
import { FORGE_CLIS } from '@/services/forge-cli'
import { codexCliQueryKeys } from '@/services/codex-cli'
import { opencodeCliQueryKeys } from '@/services/opencode-cli'
import { cursorCliQueryKeys } from '@/services/cursor-cli'
import { piCliQueryKeys } from '@/services/pi-cli'
import { commandcodeCliQueryKeys } from '@/services/commandcode-cli'
import { grokCliQueryKeys } from '@/services/grok-cli'
import { kimiCliQueryKeys } from '@/services/kimi-cli'
import { devinCliQueryKeys } from '@/services/devin-cli'
import { antigravityCliQueryKeys } from '@/services/antigravity-cli'
import { museCliQueryKeys } from '@/services/muse-cli'
import { kiroCliQueryKeys } from '@/services/kiro-cli'
import { copilotCliQueryKeys } from '@/services/copilot-cli'
import { coderabbitCliQueryKeys } from '@/services/coderabbit-cli'
import { githubQueryKeys } from '@/services/github'
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  MOBILE_FULLSCREEN_SAFE_AREA_CLASS,
} from '@/components/ui/dialog'
import { Button } from '@/components/ui/button'
import {
  useUIStore,
  type CliLoginModalType,
  type McpLoginContext,
} from '@/store/ui-store'
import { checkCliUpdates } from '@/hooks/useCliVersionCheck'
import { LOCAL_SERVER_ID } from '@/types/server-resource'
import { refreshMcpLoginHealth } from '@/services/mcp-auth'
import { serverResourceKey } from '@/lib/server-resource'
import { useShallow } from 'zustand/react/shallow'
import { disposeTerminal, setOnStopped } from '@/lib/terminal-instances'
import { BackendLabel } from '@/components/ui/backend-label'
import { generateId } from '@/lib/uuid'
import { StandaloneTerminalSurface } from '@/components/chat/StandaloneTerminalSurface'
import { Minus } from '@/components/icons/reicon'

export function CliLoginModal() {
  const [retryKey, setRetryKey] = useState(0)
  const {
    isOpen,
    cliType,
    command,
    commandArgs,
    action,
    mcpContext,
    serverId,
    closeModal,
  } = useUIStore(
    useShallow(state => ({
      isOpen: state.cliLoginModalOpen,
      cliType: state.cliLoginModalType,
      command: state.cliLoginModalCommand,
      commandArgs: state.cliLoginModalCommandArgs,
      action: state.cliLoginModalAction,
      mcpContext: state.cliLoginModalMcpContext,
      serverId: state.cliLoginModalServerId,
      closeModal: state.closeCliLoginModal,
    }))
  )

  // Only render when open to avoid unnecessary terminal setup
  if (!isOpen || !command) return null

  return (
    <CliLoginModalContent
      key={retryKey}
      cliType={cliType}
      command={command}
      commandArgs={commandArgs}
      action={action}
      mcpContext={mcpContext}
      serverId={serverId}
      onClose={closeModal}
      onRetry={() => setRetryKey(k => k + 1)}
    />
  )
}

interface CliLoginModalContentProps {
  cliType: CliLoginModalType
  command: string
  commandArgs: string[] | null
  action: 'login' | 'update' | 'install'
  mcpContext: McpLoginContext | null
  serverId: string | null
  onClose: () => void
  onRetry: () => void
}

function CliLoginModalContent({
  cliType,
  command,
  commandArgs,
  action,
  mcpContext,
  serverId,
  onClose,
  onRetry,
}: CliLoginModalContentProps) {
  const ownerServerId = mcpContext?.serverId ?? serverId ?? undefined
  const queryClient = useQueryClient()
  const [exitStatus, setExitStatus] = useState<{
    exitCode: number | null
    signal: string | null
  } | null>(null)
  const minimized = useUIStore(
    state =>
      state.minimizedCliUpdate?.kind === 'terminal' &&
      state.minimizedCliUpdate.type === cliType
  )
  const minimizedRef = useRef(minimized)
  useEffect(() => {
    minimizedRef.current = minimized
  }, [minimized])

  const cliName =
    cliType === 'claude'
      ? 'Claude CLI'
      : cliType === 'codex'
        ? 'Codex CLI'
        : cliType === 'coderabbit'
          ? 'CodeRabbit CLI'
          : cliType === 'opencode'
            ? 'OpenCode CLI'
            : cliType === 'cursor'
              ? 'Cursor CLI'
              : cliType === 'pi'
                ? 'PI CLI'
                : cliType === 'commandcode'
                  ? 'Command Code CLI'
                  : cliType === 'grok'
                    ? 'Grok CLI'
                    : cliType === 'kimi'
                      ? 'Kimi Code'
                      : cliType === 'devin'
                        ? 'Devin CLI'
                        : cliType === 'antigravity'
                          ? 'Antigravity CLI'
                          : cliType === 'muse'
                            ? 'Muse CLI'
                            : cliType === 'kiro'
                              ? 'Kiro CLI'
                              : cliType === 'copilot'
                                ? 'Copilot CLI'
                                : FORGE_CLIS[cliType ?? 'gh'].name
  const cliTitle =
    cliType === 'cursor' ||
    cliType === 'pi' ||
    cliType === 'commandcode' ||
    cliType === 'grok' ||
    cliType === 'copilot' ? (
      <span className="inline-flex items-center gap-2">
        <BackendLabel backend={cliType} />
        <span>CLI</span>
      </span>
    ) : cliType === 'kimi' ||
      cliType === 'devin' ||
      cliType === 'antigravity' ||
      cliType === 'muse' ||
      cliType === 'kiro' ? (
      <BackendLabel backend={cliType} />
    ) : (
      cliName
    )

  const target = updateTargetLabel(ownerServerId)

  // Generate unique terminal ID for this login session
  const [terminalId] = useState(() => {
    const id = `cli-login-${generateId()}`
    return ownerServerId && ownerServerId !== 'local'
      ? serverResourceKey({ serverId: ownerServerId, resourceId: id })
      : id
  })

  // Buffer last N lines of terminal output for debug logging on error
  const outputBufferRef = useRef<string[]>([])
  const MAX_OUTPUT_LINES = 50

  // Cleanup terminal on unmount (needed for retry remount)
  useEffect(() => {
    return () => {
      invoke('stop_terminal', { terminalId }).catch(() => {
        // Terminal may already be stopped
      })
      disposeTerminal(terminalId)
    }
  }, [terminalId])

  // Cleanup terminal when modal closes
  const handleOpenChange = useCallback(
    async (open: boolean) => {
      if (!open) {
        // Stop PTY process
        try {
          await invoke('stop_terminal', { terminalId })
        } catch {
          // Terminal may already be stopped
        }
        // Dispose xterm instance
        disposeTerminal(terminalId)

        if (mcpContext && (cliType === 'claude' || cliType === 'codex')) {
          void refreshMcpLoginHealth(cliType, mcpContext).catch(error => {
            toast.error(`Could not refresh MCP status: ${error}`)
          })
        }

        // Invalidate caches so views auto-refetch after login/update
        if (cliType === 'claude') {
          queryClient.invalidateQueries({ queryKey: claudeCliQueryKeys.all })
        } else if (cliType === 'gh') {
          queryClient.invalidateQueries({ queryKey: ghCliQueryKeys.all })
          queryClient.invalidateQueries({ queryKey: githubQueryKeys.all })
        } else if (cliType === 'glab') {
          queryClient.invalidateQueries({ queryKey: glabCliQueryKeys.all })
          queryClient.invalidateQueries({ queryKey: githubQueryKeys.all })
        } else if (cliType === 'tea') {
          queryClient.invalidateQueries({ queryKey: teaCliQueryKeys.all })
          queryClient.invalidateQueries({ queryKey: githubQueryKeys.all })
        } else if (cliType === 'codex') {
          queryClient.invalidateQueries({ queryKey: codexCliQueryKeys.all })
        } else if (cliType === 'opencode') {
          queryClient.invalidateQueries({ queryKey: opencodeCliQueryKeys.all })
        } else if (cliType === 'cursor') {
          queryClient.invalidateQueries({ queryKey: cursorCliQueryKeys.all })
        } else if (cliType === 'pi') {
          queryClient.invalidateQueries({ queryKey: piCliQueryKeys.all })
        } else if (cliType === 'commandcode') {
          queryClient.invalidateQueries({
            queryKey: commandcodeCliQueryKeys.all,
          })
        } else if (cliType === 'grok') {
          queryClient.invalidateQueries({ queryKey: grokCliQueryKeys.all })
        } else if (cliType === 'kimi') {
          queryClient.invalidateQueries({ queryKey: kimiCliQueryKeys.all })
        } else if (cliType === 'devin') {
          queryClient.invalidateQueries({ queryKey: devinCliQueryKeys.all })
        } else if (cliType === 'antigravity') {
          queryClient.invalidateQueries({
            queryKey: antigravityCliQueryKeys.all,
          })
        } else if (cliType === 'muse') {
          queryClient.invalidateQueries({ queryKey: museCliQueryKeys.all })
        } else if (cliType === 'kiro') {
          queryClient.invalidateQueries({ queryKey: kiroCliQueryKeys.all })
        } else if (cliType === 'copilot') {
          queryClient.invalidateQueries({ queryKey: copilotCliQueryKeys.all })
        } else if (cliType === 'coderabbit') {
          queryClient.invalidateQueries({
            queryKey: coderabbitCliQueryKeys.all,
          })
        }

        // Dismiss any lingering update toast for this CLI type
        toast.dismiss(`cli-update-${cliType}`)
        if (action !== 'login') {
          void checkCliUpdates(ownerServerId ?? LOCAL_SERVER_ID).catch(
            () => undefined
          )
        }

        onClose()
      }
    },
    [
      terminalId,
      onClose,
      cliType,
      queryClient,
      mcpContext,
      action,
      ownerServerId,
    ]
  )

  // Auto-close modal on success, show error on failure
  const onLoginSuccessClose = useEffectEvent(() => {
    handleOpenChange(false)
  })

  useEffect(() => {
    const unlisten = listen<{ terminal_id: string; data: string }>(
      'terminal:output',
      event => {
        if (event.payload.terminal_id !== terminalId) return
        if (mcpContext) return // OAuth URLs/callbacks must not enter debug logs.
        const lines = event.payload.data.split('\n')
        outputBufferRef.current.push(...lines)
        if (outputBufferRef.current.length > MAX_OUTPUT_LINES) {
          outputBufferRef.current =
            outputBufferRef.current.slice(-MAX_OUTPUT_LINES)
        }
      }
    )
    return () => {
      unlisten.then(fn => fn())
    }
  }, [terminalId, mcpContext])

  useEffect(() => {
    let closeTimeout: ReturnType<typeof setTimeout> | undefined
    setOnStopped(terminalId, (exitCode, signal) => {
      const output = outputBufferRef.current.join('\n').trim()
      const logBase =
        `[CliLoginModal] ${cliName} exited code=${exitCode} signal=${signal ?? 'none'}` +
        ` command=${command} args=${JSON.stringify(commandArgs)}`
      const logOutput = output
        ? `\nTerminal output (last ${MAX_OUTPUT_LINES} lines):\n${output}`
        : '\nNo terminal output captured'

      if (exitCode === 0) {
        logger.debug(logBase + logOutput)
        if (minimizedRef.current) {
          toast.success(
            `${cliName} (${target}) ${action === 'install' ? 'installed' : 'updated'} successfully`
          )
          onLoginSuccessClose()
        } else {
          closeTimeout = setTimeout(() => onLoginSuccessClose(), 1500)
        }
      } else {
        logger.error(logBase + logOutput)
        if (minimizedRef.current) {
          toast.error(
            `Failed to ${action === 'install' ? 'install' : 'update'} ${cliName} (${target})`,
            {
              description: signal
                ? `Process stopped by signal ${signal}`
                : `Process exited with code ${exitCode ?? 'unknown'}`,
            }
          )
          onLoginSuccessClose()
        } else {
          setExitStatus({ exitCode, signal })
        }
      }
    })
    return () => {
      clearTimeout(closeTimeout)
      setOnStopped(terminalId, undefined)
    }
  }, [terminalId, cliName, target, command, commandArgs, action])

  const handleMinimize = useCallback(() => {
    if (!cliType) return
    useUIStore.getState().setMinimizedCliUpdate({
      type: cliType,
      name: cliName,
      target,
      kind: 'terminal',
      progress: null,
    })
  }, [cliType, cliName, target])

  return (
    <Dialog open={!minimized} onOpenChange={handleOpenChange}>
      <DialogContent
        className={`!w-screen !h-dvh !max-w-screen !rounded-none sm:!w-[calc(100vw-64px)] sm:!max-w-[calc(100vw-64px)] sm:!h-[calc(100vh-64px)] sm:!rounded-lg flex flex-col ${MOBILE_FULLSCREEN_SAFE_AREA_CLASS}`}
        showCloseButton
      >
        {action !== 'login' && (
          <Button
            type="button"
            variant="ghost"
            size="icon-sm"
            onClick={handleMinimize}
            aria-label={`Minimize ${cliName} update`}
            className="absolute right-14 top-4"
          >
            <Minus className="size-4" />
          </Button>
        )}
        <DialogHeader>
          <DialogTitle>
            {mcpContext ? `${mcpContext.serverName} — MCP sign-in` : cliTitle}{' '}
            {action === 'update'
              ? 'Update'
              : action === 'install'
                ? 'Install'
                : mcpContext
                  ? ''
                  : 'Login'}
          </DialogTitle>
        </DialogHeader>

        {mcpContext && (
          <p className="text-sm text-muted-foreground">
            Open the sign-in link in the terminal below. After approval, copy
            the full return URL from your browser and paste it here when asked.
            If the browser cannot load the return page, you can still copy its
            URL.
          </p>
        )}

        <StandaloneTerminalSurface
          terminalId={terminalId}
          command={command}
          commandArgs={commandArgs}
          worktreePath={mcpContext?.worktreePath}
          allowPasteInput={action === 'login'}
          className="min-h-0 flex-1"
        />

        {exitStatus && (
          <div className="flex items-center justify-between gap-3 rounded-md border border-destructive/40 bg-destructive/5 p-3">
            <div>
              <p className="text-sm font-medium text-destructive">
                {action === 'update'
                  ? 'Update'
                  : action === 'install'
                    ? 'Install'
                    : 'Login'}{' '}
                process exited unexpectedly
              </p>
              <p className="mt-0.5 text-xs text-muted-foreground">
                {exitStatus.signal
                  ? `Signal: ${exitStatus.signal}`
                  : `Exit code: ${exitStatus.exitCode ?? 'unknown'}`}
              </p>
            </div>
            <Button onClick={onRetry} variant="outline" size="sm">
              Retry
            </Button>
          </div>
        )}
      </DialogContent>
    </Dialog>
  )
}
