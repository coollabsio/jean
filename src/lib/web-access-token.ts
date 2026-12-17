import type { AppPreferences } from '@/types/preferences'

const LOOPBACK_BIND_HOSTS = new Set(['localhost', '127.0.0.1', '::1'])

/** The bind host Web Access uses: the explicit host, else the legacy flag. */
export function getConfiguredBindHost(
  preferences: AppPreferences | undefined
): string {
  const explicit = preferences?.http_server_bind_host?.trim()
  if (explicit) return explicit
  return (preferences?.http_server_localhost_only ?? true)
    ? '127.0.0.1'
    : '0.0.0.0'
}

export function isLoopbackBindHost(host: string | null | undefined): boolean {
  return host != null && LOOPBACK_BIND_HOSTS.has(host.trim().toLowerCase())
}

/**
 * Jean before issue #1028 wrote the access token into CLI config files. The
 * user must regenerate it when it is still in use and Web Access can be
 * reached from the network: on localhost only, any process that could read
 * those files can also read the token in preferences.json.
 */
export function needsTokenRegeneration(
  preferences: AppPreferences | undefined
): boolean {
  if (!preferences?.http_server_token_exposed) return false
  if (!(preferences.http_server_token_required ?? true)) return false
  return !isLoopbackBindHost(getConfiguredBindHost(preferences))
}
