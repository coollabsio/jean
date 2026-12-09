const SCHEME_URL = /^[a-z][a-z0-9+.-]*:\/\//i
// scp-style `[user@]host:path`. A one-letter host is a Windows drive (`C:\x`).
const SCP_URL = /^(?:[^@/\s]+@)?([^:/\s]{2,}):(?!\/)(.+)$/

function joinRepoKey(host: string, path: string): string | null {
  const repoPath = path
    .replace(/^\/+/, '')
    .replace(/\/+$/, '')
    .replace(/\.git$/i, '')
    .replace(/\/+$/, '')
  if (!host || !repoPath) return null
  return `${host.toLowerCase()}/${repoPath}`
}

/**
 * Identity of a git remote across servers: `host/owner/repo`. Scheme, user,
 * credentials, port, and a `.git` suffix are dropped; only the host is
 * lowercased. Null when the URL has no host (local paths, `file://`).
 */
export function normalizeRepoKey(url: string): string | null {
  const trimmed = url.trim()
  if (!trimmed) return null

  if (SCHEME_URL.test(trimmed)) {
    let parsed: URL
    try {
      parsed = new URL(trimmed)
    } catch {
      return null
    }
    return joinRepoKey(parsed.hostname, parsed.pathname)
  }

  const scp = SCP_URL.exec(trimmed)
  return scp ? joinRepoKey(scp[1] ?? '', scp[2] ?? '') : null
}

/**
 * Remove credentials from a remote URL before it leaves its server. SSH URLs
 * keep their user name (the server's key is bound to it) but lose any
 * password; every other scheme loses the whole userinfo.
 */
export function stripUrlCredentials(url: string): string {
  const trimmed = url.trim()
  const match = /^([a-z][a-z0-9+.-]*:\/\/)([^/?#]*@)(.*)$/i.exec(trimmed)
  if (!match) return trimmed
  const [, scheme = '', userinfo = '', rest = ''] = match
  if (/^(?:git\+)?ssh:\/\/$/i.test(scheme)) {
    const user = userinfo.slice(0, -1).split(':')[0] ?? ''
    return user ? `${scheme}${user}@${rest}` : `${scheme}${rest}`
  }
  return `${scheme}${rest}`
}
