/**
 * The one address field of the Connections dialog: `user@host` is an SSH
 * machine, `http(s)://…` or a `jean://pair` link is a Jean web address.
 */
import { parsePairingLink } from '@/lib/pairing-link'
import { parseRemoteConnectionInput } from '@/lib/remote-connections'

/** Concrete host alias from the local `~/.ssh/config`. */
export interface SshConfigHost {
  alias: string
  hostName: string | null
  user: string | null
  port: number | null
}

export interface UrlTarget {
  kind: 'url'
  url: string
  token: string
  name: string
}

export interface SshTarget {
  kind: 'ssh'
  user: string
  host: string
  port?: number
}

export type RemoteTarget = UrlTarget | SshTarget

const SSH_ADDRESS =
  /^(?:ssh:\/\/)?([\w.][\w.$-]*)@(?:\[([\da-f:.]+)\]|([a-z\d_][\w.-]*))(?::(\d{1,5}))?\/?$/i

/** Null while the text is not a complete address. */
export function parseRemoteAddress(raw: string): RemoteTarget | null {
  const text = raw.trim()
  const link = parsePairingLink(text)
  if (link) return { kind: 'url', ...link }
  if (/^https?:\/\//i.test(text)) {
    try {
      return { kind: 'url', name: '', ...parseRemoteConnectionInput(text, '') }
    } catch {
      return null
    }
  }
  const match = SSH_ADDRESS.exec(text)
  const user = match?.[1]
  const host = match?.[2] ?? match?.[3]
  if (!user || !host) return null
  const port = match?.[4] ? Number(match[4]) : undefined
  if (port !== undefined && (port < 1 || port > 65535)) return null
  return { kind: 'ssh', user, host, ...(port ? { port } : {}) }
}

export function formatSshAddress(target: Omit<SshTarget, 'kind'>): string {
  const host = target.host.includes(':') ? `[${target.host}]` : target.host
  const port = target.port && target.port !== 22 ? `:${target.port}` : ''
  return `${target.user}@${host}${port}`
}

/** Hosts whose alias or host name contains the typed text. */
export function filterSshHosts(
  hosts: SshConfigHost[],
  query: string
): SshConfigHost[] {
  const text = query.trim().toLowerCase()
  if (!text) return hosts
  return hosts.filter(host =>
    [host.alias, host.hostName].some(value =>
      value?.toLowerCase().includes(text)
    )
  )
}
