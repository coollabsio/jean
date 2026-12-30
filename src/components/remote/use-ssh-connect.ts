import { useEffect, useRef, useState } from 'react'
import {
  addSshRemoteConnection,
  getRemoteConnections,
  updateSshRemoteConnection,
  type SshRemoteConnectionInput,
} from '@/lib/remote-connections'
import { invoke, listenLocal } from '@/lib/transport'

export interface SshHostKeyPreview {
  host: string
  canonicalHost: string
  port: number
  keyType: string
  publicKey: string
  fingerprint: string
}

export interface InstallRemoteResult {
  name: string
  url: string
  token: string
  alreadyInstalled: boolean
  installMode: string
  ready: boolean
  log: string
  transport?: string
  localUrl?: string | null
  hostKeyFingerprint?: string | null
  tokenStored?: boolean
  profileId?: string | null
  pendingTunnel?: boolean
}

export interface SshConnectRequest {
  /** Fixed for the whole request, so a retry updates the same connection. */
  profileId: string
  isNew: boolean
  name: string
  user: string
  host: string
  sshPort: number
  jeanPort: number
  identityFile: string
  /** With a token, Jean opens the tunnel only and installs nothing. */
  token: string
}

export const CONNECT_STEPS = ['ssh', 'probe', 'install', 'tunnel'] as const
export type ConnectStep = (typeof CONNECT_STEPS)[number]

export type SshPhase =
  | { kind: 'idle' }
  | { kind: 'checking'; request: SshConnectRequest }
  | { kind: 'trust'; request: SshConnectRequest; hostKey: SshHostKeyPreview }
  | {
      kind: 'connecting'
      request: SshConnectRequest
      hostKey: SshHostKeyPreview
      /** Steps reported so far; the last one is active, or failed. */
      reached: ConnectStep[]
      failed: boolean
    }

const IDLE: SshPhase = { kind: 'idle' }

export const installsJean = (request: SshConnectRequest) =>
  request.isNew && !request.token

function localPortFromUrl(url: string | null | undefined): number | undefined {
  if (!url) return undefined
  try {
    const port = Number(new URL(url).port)
    return Number.isInteger(port) && port > 0 ? port : undefined
  } catch {
    return undefined
  }
}

const errorText = (error: unknown) =>
  error instanceof Error ? error.message : String(error)

/** An earlier try can have saved the connection before its tunnel failed. */
function saveConnection(id: string, input: SshRemoteConnectionInput): string {
  const exists = getRemoteConnections().some(item => item.id === id)
  const saved = exists
    ? updateSshRemoteConnection(id, input)
    : addSshRemoteConnection(input)
  return saved.id
}

/** Returns the id of the saved connection. */
async function installAndSave(
  request: SshConnectRequest,
  fingerprint: string
): Promise<string> {
  const { user, host, sshPort, jeanPort } = request
  const result = await invoke<InstallRemoteResult>(
    'install_remote_jean_server',
    {
      name: request.name || null,
      user,
      host,
      sshPort,
      jeanPort,
      userInstall: null,
      viaTunnel: true,
      hostKeyFingerprint: fingerprint,
      identityFile: request.identityFile || null,
      profileId: request.profileId,
    }
  )
  if (!result.ready || !result.profileId) {
    throw new Error(result.log || 'The SSH tunnel did not become ready.')
  }
  return saveConnection(result.profileId, {
    id: result.profileId,
    name: result.name,
    user,
    host,
    sshPort,
    identityFile: request.identityFile || undefined,
    remotePort: jeanPort,
    hostKeyFingerprint: result.hostKeyFingerprint || fingerprint,
    localPort: localPortFromUrl(result.localUrl),
  })
}

/** Returns the id of the saved connection. */
async function saveAndOpenTunnel(
  request: SshConnectRequest,
  fingerprint: string
): Promise<string> {
  const { profileId, user, host, sshPort, jeanPort, token } = request
  if (token) await invoke('store_ssh_profile_secret', { profileId, token })
  const input = {
    id: profileId,
    name: request.name,
    token: token || undefined,
    user,
    host,
    sshPort,
    identityFile: request.identityFile || undefined,
    remotePort: jeanPort,
    hostKeyFingerprint: fingerprint,
  }
  const id = saveConnection(profileId, input)
  await invoke('start_ssh_tunnel', {
    profileId,
    user,
    host,
    sshPort,
    identityFile: request.identityFile || null,
    remoteHost: '127.0.0.1',
    remotePort: jeanPort,
    localPort: null,
    hostKeyFingerprint: fingerprint,
  })
  return id
}

/** Connect to an SSH machine: read the host key, let the user trust it, connect. */
export function useSshConnect(onDone: (connectionId: string) => void) {
  const [phase, setPhase] = useState<SshPhase>(IDLE)
  const [error, setError] = useState<string | null>(null)
  // A host key that arrives after the user went back must not open the trust step.
  const attempt = useRef(0)
  const connecting = phase.kind === 'connecting'

  useEffect(() => {
    if (!connecting) return
    let disposed = false
    let unlisten: (() => void) | undefined
    void listenLocal<{ step: string }>('remote-install:progress', event => {
      const step = CONNECT_STEPS.find(item => item === event.payload.step)
      if (disposed || !step) return
      setPhase(current =>
        current.kind !== 'connecting' || current.reached.includes(step)
          ? current
          : { ...current, reached: [...current.reached, step] }
      )
    }).then(fn => {
      if (disposed) fn()
      else unlisten = fn
    })
    return () => {
      disposed = true
      unlisten?.()
    }
  }, [connecting])

  const reset = () => {
    attempt.current += 1
    setPhase(IDLE)
    setError(null)
  }

  const begin = async (request: SshConnectRequest) => {
    const id = ++attempt.current
    setError(null)
    setPhase({ kind: 'checking', request })
    try {
      const hostKey = await invoke<SshHostKeyPreview>('preview_ssh_host_key', {
        user: request.user,
        host: request.host,
        sshPort: request.sshPort,
      })
      if (attempt.current !== id) return
      if (!hostKey?.fingerprint) {
        throw new Error('Could not read an SSH host key for this server.')
      }
      setPhase({ kind: 'trust', request, hostKey })
    } catch (previewError) {
      if (attempt.current !== id) return
      setPhase(IDLE)
      setError(errorText(previewError))
    }
  }

  const trust = async () => {
    if (phase.kind !== 'trust' && phase.kind !== 'connecting') return
    if (phase.kind === 'connecting' && !phase.failed) return
    const { request, hostKey } = phase
    const install = installsJean(request)
    setError(null)
    setPhase({
      kind: 'connecting',
      request,
      hostKey,
      reached: [install ? 'ssh' : 'tunnel'],
      failed: false,
    })
    try {
      await invoke('trust_ssh_host_key', {
        host: hostKey.host,
        canonicalHost: hostKey.canonicalHost,
        port: hostKey.port,
        keyType: hostKey.keyType,
        publicKey: hostKey.publicKey,
        fingerprint: hostKey.fingerprint,
      })
      const connect = install ? installAndSave : saveAndOpenTunnel
      const id = await connect(request, hostKey.fingerprint)
      setPhase(IDLE)
      onDone(id)
    } catch (connectError) {
      setPhase(current =>
        current.kind === 'connecting' ? { ...current, failed: true } : current
      )
      setError(errorText(connectError))
    }
  }

  return { phase, error, begin, trust, reset }
}
