import { hasLocalMachine } from '@/lib/mobile-shell'
import type { PairingLink } from '@/lib/pairing-link'
import { useCallback, useEffect, useEffectEvent, useState } from 'react'
import {
  ChevronLeft,
  Pencil,
  Plus,
  Server,
  Trash2,
  X,
} from '@/components/icons/reicon'
import { Button } from '@/components/ui/button'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { Checkbox } from '@/components/ui/checkbox'
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogTitle,
  DialogTrigger,
} from '@/components/ui/dialog'
import {
  ROW_ACTION_BUTTON,
  RowActions,
  compactRowClass,
} from '@/components/worktree/compact-list'
import { AddRemote } from './AddRemote'
import { EditRemote } from './EditRemote'
import { SshConnectSteps, sshStepsTitle } from './SshConnectSteps'
import { useSshConnect, type SshConnectRequest } from './use-ssh-connect'
import { isNativeApp } from '@/lib/environment'
import { cn } from '@/lib/utils'
import {
  removeRemoteConnection,
  setRemoteConnectionEnabled,
  setLocalDashboardEnabled,
  useRemoteConnections,
  useLocalDashboardEnabled,
  type RemoteConnection,
} from '@/lib/remote-connections'
import { getSshTransportEndpoint } from '@/lib/ssh-tunnel-endpoint'
import { DISMISS_TRANSIENT_UI_EVENT } from '@/lib/dismiss-transient-ui'
import {
  checkRemoteVersionCompatibility,
  fetchRemoteServerInfo,
  formatJeanVersionLabel,
  getLocalJeanVersion,
} from '@/lib/remote-version'
import { invoke, listenLocal } from '@/lib/transport'
import {
  CONNECTION_TONE_DOT,
  connectionTone,
  type ConnectionTone,
  type VersionState,
} from './connection-tone'

type View =
  | { kind: 'list' }
  | { kind: 'add'; pairing: PairingLink | null }
  | { kind: 'edit'; id: string }

const LIST: View = { kind: 'list' }

interface RemoteConnectionsDialogProps {
  open?: boolean
  onOpenChange?: (open: boolean) => void
  showTrigger?: boolean
  /** A pairing link from the phone app: open the add form filled with it. */
  pairing?: PairingLink | null
}

export function RemoteConnectionsDialog({
  open: controlledOpen,
  onOpenChange,
  showTrigger = true,
  pairing = null,
}: RemoteConnectionsDialogProps = {}) {
  const connections = useRemoteConnections()
  const localVersion = getLocalJeanVersion()
  const native = isNativeApp()
  const localDashboardEnabled = useLocalDashboardEnabled()
  const [internalOpen, setInternalOpen] = useState(false)
  const open = controlledOpen ?? internalOpen
  const setOpen = useCallback(
    (nextOpen: boolean) => {
      if (controlledOpen === undefined) setInternalOpen(nextOpen)
      onOpenChange?.(nextOpen)
    },
    [controlledOpen, onOpenChange]
  )
  const [view, setView] = useState<View>(LIST)
  const [error, setError] = useState<string | null>(null)
  // Lives here, not in the forms, so an install survives closing the dialog.
  const ssh = useSshConnect(() => setView(LIST))
  const editing =
    view.kind === 'edit'
      ? connections.find(connection => connection.id === view.id)
      : undefined
  const [versions, setVersions] = useState<Record<string, VersionState>>({})
  const [tunnelStatus, setTunnelStatus] = useState<Record<string, string>>({})

  const connectionIds = connections.map(connection => connection.id).join('|')

  const refreshVersions = useCallback(async (items: RemoteConnection[]) => {
    if (items.length === 0) {
      setVersions(current => (Object.keys(current).length === 0 ? current : {}))
      return
    }

    setVersions(current => {
      const next: Record<string, VersionState> = {}
      let changed = false
      for (const connection of items) {
        const existing = current[connection.id]
        next[connection.id] = existing ?? { status: 'loading' }
        if (!existing || existing.status !== next[connection.id]?.status) {
          changed = true
        }
      }
      for (const id of Object.keys(current)) {
        if (!(id in next)) changed = true
      }
      return changed ? next : current
    })

    const results = await Promise.all(
      items.map(async connection => {
        try {
          const endpoint =
            connection.transport === 'ssh'
              ? getSshTransportEndpoint(connection.id)
              : { url: connection.url, token: connection.token }
          if (!endpoint) {
            return [
              connection.id,
              {
                status: 'error' as const,
                message: 'SSH tunnel is not connected',
              },
            ] as const
          }
          const info = await fetchRemoteServerInfo(endpoint.url, endpoint.token)
          return [
            connection.id,
            {
              status: 'ready' as const,
              version: info.appVersion,
            },
          ] as const
        } catch (probeError) {
          return [
            connection.id,
            {
              status: 'error' as const,
              message:
                probeError instanceof Error
                  ? probeError.message
                  : String(probeError),
            },
          ] as const
        }
      })
    )

    setVersions(Object.fromEntries(results))
  }, [])

  useEffect(() => {
    if (!open || view.kind !== 'list') return
    void refreshVersions(connections)
    // connectionIds captures membership changes without depending on array identity
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, view.kind, connectionIds, refreshVersions])

  const showView = (next: View) => {
    // An install that still runs keeps its progress on screen.
    if (ssh.phase.kind === 'connecting' && !ssh.phase.failed) return
    ssh.reset()
    setError(null)
    setView(next)
  }

  const handleOpen = useEffectEvent((event: Event) => {
    setOpen(true)
    const id = (event as CustomEvent<{ id?: string }>).detail?.id
    if (connections.some(item => item.id === id))
      showView({ kind: 'edit', id: id as string })
  })
  useEffect(() => {
    const listener = (event: Event) => handleOpen(event)
    window.addEventListener('open-remote-connections', listener)
    return () => window.removeEventListener('open-remote-connections', listener)
  }, [])

  // Close when remote connection recovery dismisses transient UI (#623).
  const handleDismiss = useEffectEvent(() => {
    setOpen(false)
    showView(LIST)
  })
  useEffect(() => {
    const listener = () => handleDismiss()
    window.addEventListener(DISMISS_TRANSIENT_UI_EVENT, listener)
    return () =>
      window.removeEventListener(DISMISS_TRANSIENT_UI_EVENT, listener)
  }, [])

  // react-doctor-disable-next-line react-doctor/no-set-state-after-await-in-effect -- post-await setTunnelStatus is gated by the `disposed` flag set in cleanup
  useEffect(() => {
    if (!open || !native) return
    let disposed = false
    let unlisten: (() => void) | undefined
    void listenLocal<{ profileId: string; status: string }>(
      'ssh-tunnel:status',
      event => {
        if (disposed) return
        setTunnelStatus(current => ({
          ...current,
          [event.payload.profileId]: event.payload.status,
        }))
      }
    ).then(fn => {
      if (disposed) fn()
      else unlisten = fn
    })
    void (async () => {
      try {
        const listed = await invoke<{ profileId: string; status: string }[]>(
          'list_ssh_tunnel_status'
        )
        if (disposed || !Array.isArray(listed)) return
        setTunnelStatus(current => {
          const next = { ...current }
          for (const status of listed) next[status.profileId] = status.status
          return next
        })
      } catch {
        // The desktop command is absent in web access and unit tests.
      }
    })()
    return () => {
      disposed = true
      unlisten?.()
    }
  }, [open, native])

  const beginPairing = useEffectEvent((link: PairingLink) =>
    showView({ kind: 'add', pairing: link })
  )
  useEffect(() => {
    if (open && pairing) beginPairing(pairing)
  }, [open, pairing])

  const retryTunnel = async (connection: RemoteConnection) => {
    if (!connection.sshTunnel) return
    const tunnel = connection.sshTunnel
    setError(null)
    try {
      await invoke('start_ssh_tunnel', {
        profileId: connection.id,
        user: tunnel.user,
        host: tunnel.host,
        sshPort: tunnel.port ?? 22,
        identityFile: tunnel.identityFile ?? null,
        remoteHost: tunnel.remoteHost ?? '127.0.0.1',
        remotePort: tunnel.remotePort ?? 3456,
        localPort: tunnel.localPort ?? null,
        hostKeyFingerprint: tunnel.hostKeyFingerprint,
      })
    } catch (retryError) {
      setError(
        retryError instanceof Error ? retryError.message : String(retryError)
      )
    }
  }

  const { phase } = ssh
  const steps = phase.kind === 'trust' || phase.kind === 'connecting'
  const running = phase.kind === 'connecting' && !phase.failed
  const showList =
    !steps && (view.kind === 'list' || (view.kind === 'edit' && !editing))
  const title = steps
    ? sshStepsTitle(phase)
    : editing
      ? `Edit ${editing.name}`
      : view.kind === 'add'
        ? 'Add remote'
        : 'Connections'
  const sshProps = {
    sshBusy: phase.kind === 'checking',
    sshError: ssh.error,
    onSshConnect: (request: SshConnectRequest) => void ssh.begin(request),
    onDone: () => showView(LIST),
  }

  return (
    <Dialog open={open} onOpenChange={setOpen}>
      {showTrigger && (
        <DialogTrigger asChild>
          <Button
            aria-label="Connections"
            title="Connections"
            variant="ghost"
            size="icon-xs"
            className="relative rounded-none text-foreground/70 hover:text-foreground"
          >
            <Server className="size-3.5" />
          </Button>
        </DialogTrigger>
      )}
      {/* Above RemoteConnectionRecovery (z-100) so Edit connection works while offline. */}
      <DialogContent
        className="z-[110] gap-0 overflow-hidden p-0 outline-none sm:max-w-xl"
        showCloseButton={false}
        overlayClassName="z-[110]"
        onOpenAutoFocus={event => {
          // Focus the address field, or nothing: no control starts highlighted.
          event.preventDefault()
          const content = event.currentTarget as HTMLElement
          const field = content.querySelector<HTMLElement>('[role="combobox"]')
          ;(field ?? content).focus()
        }}
      >
        <div className="flex h-10 shrink-0 items-center gap-1 border-b border-border px-3">
          {!showList && !running && (
            <button
              type="button"
              aria-label="Back"
              // From the trust and progress steps, back returns to the form.
              onClick={() => (steps ? ssh.reset() : showView(LIST))}
              className="-ml-1 inline-flex size-6 shrink-0 items-center justify-center rounded-md text-muted-foreground transition-colors hover:bg-accent hover:text-foreground focus:outline-none focus-visible:ring-2 focus-visible:ring-ring"
            >
              <ChevronLeft className="size-3.5" />
            </button>
          )}
          <DialogTitle className="min-w-0 flex-1 truncate text-sm font-medium">
            {title}
          </DialogTitle>
          <DialogDescription className="sr-only">
            Manage the Jean servers used by the combined dashboard.
          </DialogDescription>
          {showList && (
            <button
              type="button"
              onClick={() => showView({ kind: 'add', pairing: null })}
              className="inline-flex h-6 shrink-0 items-center gap-1.5 rounded-md px-2 text-xs text-muted-foreground transition-colors hover:bg-accent hover:text-foreground focus:outline-none focus-visible:ring-2 focus-visible:ring-ring"
            >
              <Plus className="size-3.5" />
              Add remote
            </button>
          )}
          <DialogClose
            aria-label="Close"
            className="inline-flex size-6 shrink-0 items-center justify-center rounded-md text-muted-foreground transition-colors hover:bg-accent hover:text-foreground focus:outline-none focus-visible:ring-2 focus-visible:ring-ring"
          >
            <X className="size-3.5" />
          </DialogClose>
        </div>

        <div className="min-h-0 overflow-y-auto">
          {steps && (
            <div className="p-4">
              <SshConnectSteps
                phase={phase}
                error={ssh.error}
                onTrust={() => void ssh.trust()}
                onCancel={ssh.reset}
              />
            </div>
          )}
          {/* Stays mounted during the steps, so Back keeps what was typed. */}
          <div hidden={steps}>
            {view.kind === 'add' && (
              <AddRemote
                key={view.pairing?.url ?? 'new'}
                pairing={view.pairing}
                sshAvailable={native && hasLocalMachine()}
                {...sshProps}
              />
            )}
            {editing && (
              <div className="p-4">
                <EditRemote
                  key={editing.id}
                  connection={editing}
                  {...sshProps}
                />
              </div>
            )}
          </div>
          {showList && (
            <div className="p-2">
              {hasLocalMachine() && (
                <ConnectionRow
                  name="Local"
                  tone="success"
                  detail="This computer"
                  versionLabel={formatJeanVersionLabel(localVersion)}
                  enabled={native ? localDashboardEnabled : undefined}
                  onEnabledChange={
                    native ? setLocalDashboardEnabled : undefined
                  }
                />
              )}
              {connections.map(connection => {
                const versionState = versions[connection.id]
                const tone = connectionTone(
                  versionState,
                  tunnelStatus[connection.id]
                )
                const mismatch =
                  versionState?.status === 'ready' &&
                  !checkRemoteVersionCompatibility(versionState.version)
                    .compatible
                const versionLabel =
                  versionState?.status === 'ready'
                    ? formatJeanVersionLabel(versionState.version)
                    : versionState?.status === 'error'
                      ? 'unreachable'
                      : 'checking…'
                return (
                  <ConnectionRow
                    key={connection.id}
                    name={connection.name}
                    tone={tone}
                    detail={connectionDetail(
                      connection,
                      tunnelStatus[connection.id]
                    )}
                    onRetry={
                      connection.transport === 'ssh' &&
                      tunnelStatus[connection.id] === 'failed'
                        ? () => void retryTunnel(connection)
                        : undefined
                    }
                    versionLabel={versionLabel}
                    versionWarning={mismatch}
                    onEdit={() => showView({ kind: 'edit', id: connection.id })}
                    onDelete={() => removeRemoteConnection(connection.id)}
                    enabled={native ? connection.enabled : undefined}
                    onEnabledChange={
                      native
                        ? enabled =>
                            setRemoteConnectionEnabled(connection.id, enabled)
                        : undefined
                    }
                  />
                )
              })}
              {error && (
                <p className="px-2 py-1 text-sm text-destructive">{error}</p>
              )}
            </div>
          )}
        </div>
      </DialogContent>
    </Dialog>
  )
}

function connectionDetail(
  connection: RemoteConnection,
  status?: string
): string {
  if (connection.transport !== 'ssh' || !connection.sshTunnel) {
    return connection.url
  }
  const endpoint = `${connection.sshTunnel.user}@${connection.sshTunnel.host}`
  if (status === 'ready') return `${endpoint} · tunnel ready`
  if (status === 'reconnecting') return `${endpoint} · reconnecting`
  if (status === 'failed') return `${endpoint} · tunnel failed`
  if (status === 'connecting') return `${endpoint} · connecting`
  return `${endpoint} · SSH tunnel`
}

function ConnectionRow({
  name,
  tone,
  detail,
  versionLabel,
  versionWarning,
  onEdit,
  onDelete,
  onRetry,
  enabled,
  onEnabledChange,
}: {
  name: string
  tone: ConnectionTone
  detail: string
  versionLabel: string
  versionWarning?: boolean
  onEdit?: () => void
  onDelete?: () => void
  onRetry?: () => void
  enabled?: boolean
  onEnabledChange?: (enabled: boolean) => void
}) {
  return (
    <div className={cn(compactRowClass(false, false, false), 'cursor-default')}>
      {onEnabledChange && (
        <Tooltip>
          <TooltipTrigger asChild>
            {/* The wrapper keeps the tooltip's data-state off the checkbox. */}
            <span className="inline-flex shrink-0">
              <Checkbox
                checked={enabled}
                onCheckedChange={checked => onEnabledChange(checked === true)}
                aria-label={`Show ${name} in dashboard`}
              />
            </span>
          </TooltipTrigger>
          <TooltipContent>Show in dashboard</TooltipContent>
        </Tooltip>
      )}
      <span
        className={cn(
          'size-2 shrink-0 rounded-full',
          CONNECTION_TONE_DOT[tone]
        )}
      />
      <span className="min-w-0 max-w-1/2 truncate font-medium" title={name}>
        {name}
      </span>
      <span
        className="min-w-0 flex-1 truncate text-xs text-muted-foreground"
        title={detail}
      >
        {detail}
      </span>
      {onRetry && (
        <Button
          type="button"
          variant="ghost"
          size="sm"
          className="h-6 px-2 text-xs"
          onClick={onRetry}
        >
          Retry
        </Button>
      )}
      <RowActions shown={false}>
        {onEdit && (
          <button
            type="button"
            className={ROW_ACTION_BUTTON}
            aria-label={`Edit ${name}`}
            onClick={onEdit}
          >
            <Pencil className="size-3.5" />
          </button>
        )}
        {onDelete && (
          <button
            type="button"
            className={cn(ROW_ACTION_BUTTON, 'hover:text-destructive')}
            aria-label={`Delete ${name}`}
            onClick={onDelete}
          >
            <Trash2 className="size-3.5" />
          </button>
        )}
      </RowActions>
      {versionWarning ? (
        <Tooltip>
          <TooltipTrigger asChild>
            <span className="shrink-0 text-xs tabular-nums text-warning">
              {versionLabel}
              {' · mismatch'}
            </span>
          </TooltipTrigger>
          <TooltipContent>Remote version differs from this app</TooltipContent>
        </Tooltip>
      ) : (
        <span className="shrink-0 text-xs tabular-nums text-muted-foreground">
          {versionLabel}
        </span>
      )}
    </div>
  )
}
