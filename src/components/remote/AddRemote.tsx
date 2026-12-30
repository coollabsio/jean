import { useId, useRef, useState, type KeyboardEvent } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Globe, Qr, Search, Server } from '@/components/icons/reicon'
import { InlineError, errorSummary } from '@/components/onboarding/InlineError'
import { Button } from '@/components/ui/button'
import { Kbd } from '@/components/ui/kbd'
import { Spinner } from '@/components/ui/spinner'
import {
  ListGroupHeader,
  compactRowClass,
} from '@/components/worktree/compact-list'
import { isJeanMobileShell } from '@/lib/mobile-shell'
import { buildPairingLink, type PairingLink } from '@/lib/pairing-link'
import {
  filterSshHosts,
  formatSshAddress,
  parseRemoteAddress,
  type RemoteTarget,
  type SshConfigHost,
  type UrlTarget,
} from '@/lib/remote-address'
import { addRemoteConnection } from '@/lib/remote-connections'
import {
  fetchRemoteServerInfo,
  warnRemoteVersionMismatch,
} from '@/lib/remote-version'
import { invoke } from '@/lib/transport'
import { generateId } from '@/lib/uuid'
import { AdvancedOptions } from './AdvancedOptions'
import {
  EMPTY_OPTIONS,
  EditorSshFields,
  NameField,
  SshOptionFields,
  TokenField,
  editorSshInput,
  readPort,
  type ConnectionOptions,
} from './ConnectionFields'
import type { SshConnectRequest } from './use-ssh-connect'

interface Choice {
  key: string
  label: string
  detail: string
  /** Null when the SSH config names no user: the click asks for one. */
  target: RemoteTarget | null
  alias?: string
}

function hostChoice(host: SshConfigHost): Choice {
  const target: RemoteTarget | null = host.user
    ? {
        kind: 'ssh',
        user: host.user,
        host: host.alias,
        ...(host.port ? { port: host.port } : {}),
      }
    : null
  const address = { host: host.hostName ?? host.alias, port: host.port ?? 22 }
  return {
    key: `host:${host.alias}`,
    label: host.alias,
    detail: host.user
      ? formatSshAddress({ ...address, user: host.user })
      : address.host,
    target,
    alias: host.alias,
  }
}

function typedChoice(target: RemoteTarget, installs: boolean): Choice {
  if (target.kind === 'url') {
    return {
      key: 'typed',
      label: `Connect to ${new URL(target.url).host}`,
      detail: 'a Jean server that already runs',
      target,
    }
  }
  return {
    key: 'typed',
    label: `Connect to ${target.host}`,
    detail: `over SSH as ${target.user}${installs ? ', installs Jean if needed' : ''}`,
    target,
  }
}

export function AddRemote({
  pairing,
  sshAvailable,
  sshBusy,
  sshError,
  onSshConnect,
  onDone,
}: {
  pairing: PairingLink | null
  /** SSH needs this computer's ssh client: web access and the phone have none. */
  sshAvailable: boolean
  sshBusy: boolean
  sshError: string | null
  onSshConnect: (request: SshConnectRequest) => void
  onDone: (connectionId: string) => void
}) {
  const inputRef = useRef<HTMLInputElement>(null)
  const listId = useId()
  const [query, setQuery] = useState(pairing?.url ?? '')
  const [selected, setSelected] = useState(0)
  // Per kind: the token of a web address must not reach an SSH machine.
  const [optionsByKind, setOptionsByKind] = useState({
    ssh: EMPTY_OPTIONS,
    url: {
      ...EMPTY_OPTIONS,
      name: pairing?.name ?? '',
      token: pairing?.token ?? '',
    },
  })
  // One id per form, so a second try updates what the first one saved.
  const [profileId] = useState(generateId)
  const [connecting, setConnecting] = useState(false)
  const [urlError, setUrlError] = useState<string | null>(null)
  const busy = connecting || sshBusy
  const error = urlError ?? sshError

  const { data: sshHosts = [] } = useQuery({
    queryKey: ['ssh-config-hosts'],
    queryFn: () => invoke<SshConfigHost[]>('list_ssh_config_hosts'),
    enabled: sshAvailable,
    staleTime: 60_000,
  })

  const parsed = parseRemoteAddress(query)
  const typed = parsed?.kind === 'ssh' && !sshAvailable ? null : parsed
  // A host from the list has no visible options, so it uses none.
  const options = typed ? optionsByKind[typed.kind] : EMPTY_OPTIONS
  const choices: Choice[] = typed
    ? [typedChoice(typed, !options.token.trim())]
    : filterSshHosts(sshHosts, query).map(hostChoice)
  const activeIndex = Math.min(selected, choices.length - 1)
  const active = choices[activeIndex]

  const changeOptions = (
    kind: RemoteTarget['kind'],
    patch: Partial<ConnectionOptions>
  ) =>
    setOptionsByKind(current => ({
      ...current,
      [kind]: { ...current[kind], ...patch },
    }))

  const changeQuery = (value: string) => {
    setSelected(0)
    setUrlError(null)
    // A link or URL with a token fills the fields and leaves a clean address.
    const target = parseRemoteAddress(value)
    if (target?.kind === 'url' && (target.token || target.name)) {
      setQuery(target.url)
      changeOptions('url', {
        ...(target.token ? { token: target.token } : {}),
        ...(target.name ? { name: target.name } : {}),
      })
      return
    }
    setQuery(value)
  }

  const connectUrl = async (target: UrlTarget) => {
    setConnecting(true)
    try {
      const token = options.token.trim() || target.token
      const input = {
        name: options.name,
        url: target.url,
        token,
        ...editorSshInput(options),
      }
      try {
        const info = await fetchRemoteServerInfo(target.url, token)
        warnRemoteVersionMismatch(info.appVersion)
      } catch (probeError) {
        // An offline server can still be saved; a wrong token cannot.
        if (
          probeError instanceof Error &&
          probeError.message.includes('Invalid access token')
        ) {
          throw probeError
        }
      }
      onDone(addRemoteConnection(input).id)
    } catch (connectError) {
      setUrlError(
        connectError instanceof Error
          ? connectError.message
          : String(connectError)
      )
    } finally {
      setConnecting(false)
    }
  }

  const connect = (choice: Choice | undefined) => {
    if (busy || !choice) return
    setUrlError(null)
    const { target, alias } = choice
    if (!target) {
      // Select the guessed user, so the user can type over it.
      setQuery(`root@${alias}`)
      setSelected(0)
      requestAnimationFrame(() => {
        inputRef.current?.focus()
        inputRef.current?.setSelectionRange(0, 'root'.length)
      })
      return
    }
    if (target.kind === 'url') {
      void connectUrl(target)
      return
    }
    try {
      const configPort = sshHosts.find(h => h.alias === target.host)?.port
      onSshConnect({
        profileId,
        isNew: true,
        name: options.name.trim(),
        user: target.user,
        host: target.host,
        sshPort: readPort(
          options.sshPort,
          'SSH port',
          target.port ?? configPort ?? 22
        ),
        jeanPort: readPort(options.jeanPort, 'Jean port', 3456),
        identityFile: options.identityFile.trim(),
        token: options.token.trim(),
      })
    } catch (optionError) {
      setUrlError(
        optionError instanceof Error ? optionError.message : String(optionError)
      )
    }
  }

  const moveSelection = (event: KeyboardEvent) => {
    const step =
      event.key === 'ArrowDown' ? 1 : event.key === 'ArrowUp' ? -1 : 0
    if (!step || choices.length === 0) return
    event.preventDefault()
    setSelected((activeIndex + step + choices.length) % choices.length)
  }

  const scanPairingCode = async () => {
    setUrlError(null)
    try {
      const raw = await invoke<string>('scan_mobile_pair_code')
      if (!raw) return
      const link = parseRemoteAddress(raw)
      if (link?.kind !== 'url') {
        setUrlError('This QR code is not a Jean pairing code.')
        return
      }
      changeQuery(buildPairingLink(link.url, link.token, link.name) ?? link.url)
    } catch (scanError) {
      setUrlError(
        scanError instanceof Error ? scanError.message : String(scanError)
      )
    }
  }

  const placeholder = sshAvailable
    ? 'user@host, or paste a Jean URL…'
    : 'Paste a Jean URL…'
  const fields = {
    options,
    onChange: (patch: Partial<ConnectionOptions>) => {
      if (typed) changeOptions(typed.kind, patch)
    },
    disabled: busy,
  }

  return (
    <form
      onSubmit={event => {
        event.preventDefault()
        connect(active)
      }}
    >
      <div className="flex h-10 items-center gap-2 border-b border-border px-3 text-muted-foreground">
        <Search className="size-3.5 shrink-0" />
        <input
          ref={inputRef}
          type="text"
          role="combobox"
          aria-label="Server address"
          aria-expanded={choices.length > 0}
          aria-controls={listId}
          aria-activedescendant={
            active ? `${listId}-${activeIndex}` : undefined
          }
          autoFocus
          autoCapitalize="none"
          autoCorrect="off"
          autoComplete="off"
          spellCheck={false}
          value={query}
          onChange={event => changeQuery(event.target.value)}
          onKeyDown={moveSelection}
          placeholder={placeholder}
          disabled={busy}
          className="h-full min-w-0 flex-1 bg-transparent text-base text-foreground outline-none placeholder:text-muted-foreground md:text-sm"
        />
        {isJeanMobileShell() && (
          <Button
            type="button"
            variant="ghost"
            size="icon-sm"
            aria-label="Scan QR code"
            onClick={() => void scanPairingCode()}
            disabled={busy}
          >
            <Qr className="size-4" />
          </Button>
        )}
      </div>

      {choices.length > 0 ? (
        <div className="max-h-72 overflow-y-auto px-2 py-1">
          {!typed && (
            <ListGroupHeader
              label="From your SSH config"
              count={choices.length}
            />
          )}
          <div id={listId} role="listbox" aria-label="Servers">
            {choices.map((choice, index) => {
              const isActive = index === activeIndex
              const Icon = choice.target?.kind === 'url' ? Globe : Server
              return (
                <button
                  key={choice.key}
                  id={`${listId}-${index}`}
                  type="button"
                  role="option"
                  aria-selected={isActive}
                  tabIndex={-1}
                  disabled={busy}
                  ref={node => {
                    if (isActive) node?.scrollIntoView?.({ block: 'nearest' })
                  }}
                  onMouseMove={() => setSelected(index)}
                  onClick={() => connect(choice)}
                  className={compactRowClass(isActive, false, busy)}
                >
                  {busy && isActive ? (
                    <Spinner className="size-3.5 shrink-0" />
                  ) : (
                    <Icon className="size-3.5 shrink-0 text-muted-foreground" />
                  )}
                  <span className="min-w-0 max-w-3/5 truncate font-medium">
                    {choice.label}
                  </span>
                  <span className="min-w-0 flex-1 truncate text-xs text-muted-foreground">
                    {choice.detail}
                  </span>
                  {isActive && (
                    <span className="flex shrink-0 items-center gap-1.5 text-xs text-muted-foreground">
                      {!typed && 'Connect'}
                      <Kbd>↵</Kbd>
                    </span>
                  )}
                </button>
              )
            })}
          </div>
        </div>
      ) : (
        <p className="px-4 py-3 text-xs text-muted-foreground">
          {sshAvailable
            ? 'Type user@host to connect over SSH: Jean is installed if needed. Or paste the https:// address of a Jean server.'
            : 'Paste the https:// address of a Jean server, with its token if you have it.'}
        </p>
      )}

      {(typed || error) && (
        <div className="space-y-3 px-4 pt-1 pb-4">
          {typed?.kind === 'url' && (
            <TokenField {...fields} placeholder="Token of the Jean server" />
          )}
          {typed && (
            <AdvancedOptions
              key={typed.kind}
              hint={
                typed.kind === 'ssh'
                  ? 'name, ports, identity file, access token'
                  : 'name, SSH for editor'
              }
            >
              <NameField {...fields} />
              {typed.kind === 'ssh' ? (
                <>
                  <SshOptionFields
                    {...fields}
                    defaultSshPort={typed.port ?? 22}
                  />
                  <TokenField {...fields} placeholder="Found automatically" />
                  <p className="text-xs text-muted-foreground">
                    Needs SSH key access, not a password. Set the token only if
                    Jean cannot find it, for example with Docker. Then Jean
                    installs nothing.
                  </p>
                </>
              ) : (
                <EditorSshFields {...fields} />
              )}
            </AdvancedOptions>
          )}
          {error && (
            <InlineError message={errorSummary(error)} details={error} />
          )}
        </div>
      )}
      <button type="submit" className="sr-only" tabIndex={-1}>
        Connect
      </button>
    </form>
  )
}
