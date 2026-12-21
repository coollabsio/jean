/**
 * Transport abstraction layer.
 *
 * invoke() and listen() route through the MyGo native bridge (Go core in
 * process) when running as the desktop app, or WebSocket in a browser.
 */

import { useSyncExternalStore } from 'react'
import {
  isNativeApp,
  isNativeOpenAllowed,
  setWebAccessEnabled,
  setWsConnected,
} from './environment'
import { generateId } from './uuid'
import { isServerWindows } from './platform'
import {
  getActiveRemoteConnection,
  getRemoteConnections,
} from './remote-connections'
import { getSshTransportEndpoint } from './ssh-tunnel-endpoint'
import type { ServerId } from '@/types/server-resource'
import type { RunState } from '@/types/chat'
import {
  prepareRemoteEditorOpenArgs,
  prepareRemoteTerminalOpenArgs,
} from './remote-editor'
import { warnRemoteVersionMismatch } from './remote-version'
import { clearPersistedQueryCache } from './query-persistence'

/**
 * Why the browser session is not authenticated yet.
 *
 * - `signed-out`  — no token has been presented; this is the normal first
 *   visit and a sign-in prompt, not a failure.
 * - `rejected`    — a token was presented and the server refused it.
 * - `unreachable` — the server could not be reached or dropped the session.
 */
export type WsAuthReason = 'signed-out' | 'rejected' | 'unreachable'

export function usesWebSocketBackend(): boolean {
  return !isNativeApp() || getActiveRemoteConnection() !== null
}

function getWebBackendBaseUrl(): string {
  return getActiveRemoteConnection()?.url ?? window.location.origin
}

/**
 * Where older versions kept the web access token. Read once to migrate the
 * browser to a session cookie, then deleted. Never written.
 */
const LEGACY_WEB_TOKEN_KEY = 'jean-http-token'

/** Remove the access token from browser storage and from the page URL. */
function forgetBrowserWebToken(): void {
  localStorage.removeItem(LEGACY_WEB_TOKEN_KEY)
  const url = new URL(window.location.href)
  if (!url.searchParams.has('token')) return
  url.searchParams.delete('token')
  window.history.replaceState({}, '', url.toString())
}

/**
 * Sign this browser in: load the page with `?token=` so the normal connect
 * flow exchanges it for a session cookie, reports a refused token, and
 * removes the token from the URL.
 */
export function signInToWebAccess(token: string): void {
  const url = new URL(window.location.href)
  url.searchParams.set('token', token)
  window.location.replace(url.toString())
}

function getWebBackendToken(): string {
  const remote = getActiveRemoteConnection()
  if (remote) return remote.token
  const urlToken = new URLSearchParams(window.location.search).get('token')
  return urlToken || localStorage.getItem(LEGACY_WEB_TOKEN_KEY) || ''
}

function backendUrl(path: string): string {
  const base = `${getWebBackendBaseUrl().replace(/\/+$/, '')}/`
  return new URL(path.replace(/^\/+/, ''), base).toString()
}

function fetchBackend(url: string): Promise<Response> {
  if (!getActiveRemoteConnection()) return fetch(url)

  const controller = new AbortController()
  const timeout = setTimeout(() => controller.abort(), 12_000)
  return fetch(url, { signal: controller.signal }).finally(() =>
    clearTimeout(timeout)
  )
}

// ---------------------------------------------------------------------------
// File source URL conversion
// ---------------------------------------------------------------------------

// Cache for the server's app data directory path (set from init data or hook).
// Used by convertFileSrc in browser mode to build /api/files/ URLs.
let _appDataDir: string | null = null

/** Set the app data directory path for browser-mode file URL conversion. */
export function setAppDataDir(dir: string): void {
  // Normalize: ensure trailing separator for reliable startsWith matching
  _appDataDir = dir.endsWith('/') || dir.endsWith('\\') ? dir : `${dir}/`
}

function nativeAssetSrc(filePath: string): string {
  const path = encodeURIComponent(filePath)
  return isServerWindows()
    ? `http://asset.localhost/${path}`
    : `asset://localhost/${path}`
}

/**
 * Convert a filesystem path to a URL loadable by the webview.
 *
 * The desktop window loads local images through the `asset` scheme
 * (internal/desktop/window/asset.go), which WebView2 serves at
 * http://asset.localhost on Windows. In browser mode, converts to
 * /api/files/ URLs served by the HTTP server.
 */
function convertFileSrc(filePath: string): string {
  if (!usesWebSocketBackend()) return nativeAssetSrc(filePath)

  // Browser mode: convert server filesystem path to /api/files/ URL
  const token = getWebBackendToken()
  const params = token ? `?token=${encodeURIComponent(token)}` : ''
  const base = getActiveRemoteConnection()?.url ?? ''

  // Try exact prefix match with cached app data dir
  if (_appDataDir && filePath.startsWith(_appDataDir)) {
    const relativePath = filePath.substring(_appDataDir.length)
    return `${base}/api/files/${encodeURI(relativePath)}${params}`
  }

  // Fallback: detect app data dir marker in path (works before _appDataDir is set)
  for (const marker of ['com.jean.desktop/', 'com.jean.desktop\\']) {
    const idx = filePath.indexOf(marker)
    if (idx !== -1) {
      const relativePath = filePath.substring(idx + marker.length)
      return `${base}/api/files/${encodeURI(relativePath)}${params}`
    }
  }

  // Last resort: return as-is (will likely not render, but won't crash)
  return filePath
}

/** Project-file URL on the active transport. */
function activeProjectFileSrc(filePath: string): string {
  if (!usesWebSocketBackend()) {
    return convertFileSrc(filePath)
  }

  const token = getWebBackendToken()
  const params = token ? `?token=${encodeURIComponent(token)}` : ''
  const base = getActiveRemoteConnection()?.url ?? ''
  return `${base}/api/project-files/${encodeURIComponent(filePath)}${params}`
}

function remoteHttpEndpoint(
  connection:
    | {
        id: string
        url: string
        token: string
        transport?: string
      }
    | null
    | undefined
): { url: string; token: string } | null {
  if (!connection) return null
  if (connection.transport === 'ssh')
    return getSshTransportEndpoint(connection.id)
  if (!connection.url) return null
  return { url: connection.url, token: connection.token }
}

/**
 * Browser-loadable URL for an absolute project/worktree file. The owner is
 * required: `undefined` deliberately means the active transport. Remote
 * servers serve it through the authenticated project-file endpoint, which
 * validates the path against known project/worktree roots.
 */
export function convertProjectFileSrc(
  serverId: ServerId | undefined,
  filePath: string
): string {
  if (serverId === 'local' && isNativeApp()) return nativeAssetSrc(filePath)
  if (!serverId || serverId === 'local') return activeProjectFileSrc(filePath)

  const connection = getRemoteConnections().find(item => item.id === serverId)
  const endpoint = remoteHttpEndpoint(connection)
  if (!endpoint) return filePath
  const base = endpoint.url.replace(/\/+$/, '')
  const token = endpoint.token
    ? `?token=${encodeURIComponent(endpoint.token)}`
    : ''
  return `${base}/api/project-files/${encodeURIComponent(filePath)}${token}`
}

/**
 * Browser-loadable URL for an app-data file (pasted images, avatars). The
 * owner is required: `undefined` deliberately means the active transport.
 */
export function convertServerFileSrc(
  serverId: ServerId | undefined,
  filePath: string
): string {
  if (!serverId || serverId === 'local') return convertFileSrc(filePath)

  const connection = getRemoteConnections().find(item => item.id === serverId)
  const endpoint = remoteHttpEndpoint(connection)
  if (!endpoint) return filePath
  const base = endpoint.url.replace(/\/+$/, '')
  const token = endpoint.token
    ? `?token=${encodeURIComponent(endpoint.token)}`
    : ''
  const encodedPath = /^[/\\]|^[A-Za-z]:[/\\]/.test(filePath)
    ? encodeURIComponent(filePath)
    : encodeURI(filePath.replace(/^\/+/, ''))
  return `${base}/api/files/${encodedPath}${token}`
}

/** Unlisten function type. */
export type UnlistenFn = () => void

function containNativeUnlisten(
  unlisten: () => void | Promise<void>
): UnlistenFn {
  let active = true
  return () => {
    if (!active) return
    active = false
    try {
      void Promise.resolve(unlisten()).catch(() => {
        // Page teardown can tear down the listener registry first.
      })
    } catch {
      // Page teardown can tear down the listener registry first.
    }
  }
}

const DESKTOP_ONLY_COMMANDS = new Set([
  'set_window_vibrancy',
  'send_native_notification',
  'read_clipboard_image',
  'write_clipboard_text',
  'read_clipboard_text',
  'save_dropped_image',
  'open_file_in_default_app',
  'open_worktree_in_finder',
  'open_project_worktrees_folder',
  'open_worktree_in_terminal',
  'open_worktree_in_editor',
  'open_project_on_github',
  'open_branch_on_github',
  'open_log_directory',
  'save_file_as',
  'start_http_server',
  'stop_http_server',
  'install_remote_jean_server',
  'list_ssh_config_hosts',
  'test_ssh_connection',
  'preview_ssh_host_key',
  'trust_ssh_host_key',
  'test_ssh_tunnel_auth',
  'start_ssh_tunnel',
  'stop_ssh_tunnel',
  'list_ssh_tunnel_status',
  'store_ssh_profile_secret',
  'delete_ssh_profile_secret',
  'load_ssh_profile_secrets',
  'ensure_ssh_preview_forward',
  'release_ssh_preview_forwards',
  'browser_create',
  'browser_navigate',
  'browser_back',
  'browser_forward',
  'browser_reload',
  'browser_stop',
  'browser_set_bounds',
  'browser_set_visible',
  'browser_set_focus',
  'browser_get_url',
  'browser_close',
  'browser_report_title',
  'browser_enable_grab',
  'browser_report_grab_context',
  'get_active_browser_tabs',
  'has_active_browser_tab',
])

// These commands belong to the local desktop shell even when its application
// content is connected to a remote Jean backend.
const LOCAL_SHELL_COMMANDS = new Set([
  // This installation's UI client id must stay on the desktop, even while the
  // window is connected to a remote Jean server.
  'get_native_client_id',
  'set_window_vibrancy',
  'send_native_notification',
  'read_clipboard_image',
  'write_clipboard_text',
  'read_clipboard_text',
  // Quit confirmation must query the local process registry — remote sessions
  // survive client exit, and the remote WS may be down while loading/switching.
  'has_running_sessions',
  'install_remote_jean_server',
  'list_ssh_config_hosts',
  'test_ssh_connection',
  'preview_ssh_host_key',
  'trust_ssh_host_key',
  'test_ssh_tunnel_auth',
  'start_ssh_tunnel',
  'stop_ssh_tunnel',
  'list_ssh_tunnel_status',
  'store_ssh_profile_secret',
  'delete_ssh_profile_secret',
  'load_ssh_profile_secrets',
  'ensure_ssh_preview_forward',
  'release_ssh_preview_forwards',
  'browser_create',
  'browser_navigate',
  'browser_back',
  'browser_forward',
  'browser_reload',
  'browser_stop',
  'browser_set_bounds',
  'browser_set_visible',
  'browser_set_focus',
  'browser_get_url',
  'browser_close',
  'browser_report_title',
  'browser_enable_grab',
  'browser_report_grab_context',
  'get_active_browser_tabs',
  'has_active_browser_tab',
])

// ---------------------------------------------------------------------------
// Public API
// ---------------------------------------------------------------------------

/**
 * Call a backend command: the native bridge in the desktop app, WebSocket in
 * a browser.
 */
export function invoke<T>(
  command: string,
  args?: Record<string, unknown>
): Promise<T> {
  return invokeCommand<T>(command, args, false)
}

async function invokeCommand<T>(
  command: string,
  args: Record<string, unknown> | undefined,
  ownerDeclared: boolean
): Promise<T> {
  // E2E mock transport — route to in-memory handlers
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  const e2eMock = (window as any).__JEAN_E2E_MOCK__
  if (e2eMock) {
    const handler = e2eMock.invokeHandlers[command]
    if (handler) return handler(args) as T
    console.warn(`[E2E] No mock for command: ${command}`)
    return null as T
  }

  if (isNativeApp() && args) {
    const { routeServerCommand, decorateServerResult } =
      await import('./server-command-routing')
    const routes = routeServerCommand(command, args, ownerDeclared)
    if (routes.length > 1) {
      const results = await Promise.all(
        routes.map(route =>
          route.serverId
            ? invokeForServer(route.serverId, command, route.args)
            : invokeCommand(command, route.args, true)
        )
      )
      // List results from each server merge into one list; mutations return void.
      return (results.every(Array.isArray) ? results.flat() : undefined) as T
    }
    const [route] = routes
    const routed =
      route?.serverId && route.args
        ? { serverId: route.serverId, args: route.args }
        : null
    if (routed) {
      // Path ownership can route local worktree actions before the normal
      // desktop-only branch below. Keep local shell actions on the native
      // bridge instead of sending them through the guarded HTTP
      // dispatcher.
      if (routed.serverId === 'local' && DESKTOP_ONLY_COMMANDS.has(command)) {
        const { nativeInvoke } = await import('./native-bridge')
        return nativeInvoke<T>(command, routed.args)
      }
      // Editor opens are local desktop actions even when path ownership routes
      // the remaining worktree commands to a remote Jean server.
      if (routed.serverId !== 'local' && !isNativeOpenAllowed()) {
        const remote = getRemoteConnections().find(
          connection => connection.id === routed.serverId
        )
        if (remote) {
          const remapped =
            prepareRemoteEditorOpenArgs(command, routed.args, remote) ??
            prepareRemoteTerminalOpenArgs(command, routed.args, remote)
          if (remapped) {
            const { nativeInvoke } = await import('./native-bridge')
            return nativeInvoke<T>(command, remapped)
          }
        }
      }
      const { invokeOnServer } = await import('./server-connections')
      const result = await invokeOnServer<T>(
        routed.serverId,
        command,
        routed.args
      )
      // Local IDs stay raw, matching invokeForServer. A base session shares
      // its project's registered path, so scoping here returned `local:` IDs
      // for some session calls and raw IDs for others.
      if (routed.serverId === 'local') return result
      return decorateServerResult(routed.serverId, command, result)
    }
  }

  // Native app + remote Jean: open remote paths in local Zed via ssh://
  // when the remote host cannot launch apps itself. Prefer the backend's
  // native-open path when available (e.g. headless on WSL, --allow-native-open)
  // so we don't bypass the WSL launcher with a broken Windows-side ssh:// remap.
  if (isNativeApp() && usesWebSocketBackend() && !isNativeOpenAllowed()) {
    const remote = getActiveRemoteConnection()
    if (remote) {
      const remapped =
        prepareRemoteEditorOpenArgs(command, args, remote) ??
        prepareRemoteTerminalOpenArgs(command, args, remote)
      if (remapped) {
        const { nativeInvoke } = await import('./native-bridge')
        return nativeInvoke<T>(command, remapped)
      }
    }
  }

  if (
    !usesWebSocketBackend() ||
    (isNativeApp() && LOCAL_SHELL_COMMANDS.has(command))
  ) {
    // Desktop-only and core commands share one Go registry (Jean.Invoke).
    const { nativeInvoke } = await import('./native-bridge')
    return nativeInvoke<T>(command, args)
  }
  return wsTransport.invoke<T>(command, args)
}

/**
 * Save a chat attachment on the server that owns the session. Remote and
 * browser clients POST raw bytes over HTTP. The native JSON bridge sends
 * large attachments in sequential 1 MiB chunks.
 */
export async function savePastedFile<T>(
  file: File,
  sessionId: string
): Promise<T> {
  const target = await resolveUploadTarget(sessionId)
  if (!target) {
    const { fileToBase64 } = await import('./file-base64')
    const chunkSize = 1 << 20
    if (file.size > chunkSize) {
      const { nativeInvoke } = await import('./native-bridge')
      let id: string | undefined
      try {
        for (let offset = 0; offset < file.size; offset += chunkSize) {
          const chunk = file.slice(offset, offset + chunkSize)
          const args = {
            id,
            filename: file.name,
            size: file.size,
            offset,
            data: await fileToBase64(chunk),
          }
          if (offset + chunk.size === file.size) {
            return await nativeInvoke<T>('upload_attachment_chunk', args)
          }
          const next = await nativeInvoke<{ uploadId: string }>(
            'upload_attachment_chunk',
            args
          )
          id = next.uploadId
        }
      } catch (error) {
        if (id)
          await nativeInvoke('upload_attachment_chunk', {
            id,
            cancel: true,
          }).catch(() => undefined)
        throw error
      }
    }
    return invoke<T>('save_pasted_file', {
      data: await fileToBase64(file),
      filename: file.name,
      sessionId,
    })
  }

  const base = `${target.url.replace(/\/+$/, '')}/`
  const url = new URL('api/pasted-files', base)
  url.searchParams.set('filename', file.name)
  // Query token, not a Bearer header: CORS `Allow-Headers: *` does not cover
  // Authorization, so native clients could not reach remote servers.
  if (target.token) url.searchParams.set('token', target.token)
  const response = await fetch(url, { method: 'POST', body: file })
  if (response.status === 413) throw new Error('File too large')
  if (!response.ok) {
    throw new Error((await response.text()) || 'Failed to upload file')
  }
  return response.json() as Promise<T>
}

/** HTTP server for an upload, or null when the native bridge owns it. */
async function resolveUploadTarget(
  sessionId: string
): Promise<{ url: string; token: string } | null> {
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  if ((window as any).__JEAN_E2E_MOCK__) return null
  if (!isNativeApp()) {
    return { url: getWebBackendBaseUrl(), token: getWebBackendToken() }
  }

  const { resolveServerCommand } = await import('./server-command-routing')
  const serverId = resolveServerCommand({ sessionId })?.serverId
  if (serverId === 'local') return null
  const remote = serverId
    ? getRemoteConnections().find(connection => connection.id === serverId)
    : getActiveRemoteConnection()
  const endpoint = remoteHttpEndpoint(remote)
  if ((serverId || remote) && !endpoint) {
    throw new Error('Cannot connect to the attachment server')
  }
  return endpoint
}

/** Invoke through the active transport unless a specific server owns the request. */
export function invokeForOptionalServer<T>(
  serverId: string | undefined,
  command: string,
  args?: Record<string, unknown>
): Promise<T> {
  return serverId
    ? invokeForServer<T>(serverId, command, args)
    : invokeCommand<T>(command, args, true)
}

/** Invoke a server command when no resource id can carry its ownership. */
export async function invokeForServer<T>(
  serverId: string,
  command: string,
  args?: Record<string, unknown>
): Promise<T> {
  if (!isNativeApp()) return invoke<T>(command, args)

  if (serverId !== 'local' && !isNativeOpenAllowed()) {
    const remote = getRemoteConnections().find(
      connection => connection.id === serverId
    )
    if (remote) {
      const remapped =
        prepareRemoteEditorOpenArgs(command, args, remote) ??
        prepareRemoteTerminalOpenArgs(command, args, remote)
      if (remapped) {
        const { nativeInvoke } = await import('./native-bridge')
        return nativeInvoke<T>(command, remapped)
      }
    }
  }

  const [{ invokeOnServer }, { stripServerScope }] = await Promise.all([
    import('./server-connections'),
    import('./server-command-routing'),
  ])
  const serverArgs = stripServerScope(serverId, args)
  // The local core dispatcher rejects desktop-only commands. Explicitly local
  // shell actions (editor, Finder, terminal opens) use their native handlers.
  if (serverId === 'local' && DESKTOP_ONLY_COMMANDS.has(command)) {
    const { nativeInvoke } = await import('./native-bridge')
    return nativeInvoke<T>(command, serverArgs)
  }
  let value: T
  try {
    value = await invokeOnServer<T>(serverId, command, serverArgs)
  } catch (error) {
    const { getActiveConnectionId } = await import('./remote-connections')
    if (
      getActiveConnectionId() !== serverId ||
      !(error instanceof Error) ||
      !error.message.includes('is not connected')
    ) {
      throw error
    }
    value = await invokeCommand<T>(command, args, true)
  }
  if (serverId === 'local') return value
  const { decorateServerResult } = await import('./server-command-routing')
  return decorateServerResult(serverId, command, value)
}

/**
 * Listen for backend events.
 * Returns an unlisten function.
 */
export async function listen<T>(
  event: string,
  handler: (event: { payload: T }) => void
): Promise<() => void> {
  // E2E mock transport — route to in-memory event emitter
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  const e2eMock = (window as any).__JEAN_E2E_MOCK__
  if (e2eMock) {
    const et = e2eMock.eventEmitter as EventTarget
    const wrapped = (e: Event) =>
      handler({ payload: (e as CustomEvent).detail })
    et.addEventListener(event, wrapped)
    return () => et.removeEventListener(event, wrapped)
  }

  if (isNativeApp()) {
    const { getEnabledServerConnections } = await import('./remote-connections')
    if (getEnabledServerConnections().length > 0) {
      const { nativeListen } = await import('./native-bridge')
      const containedLocal = containNativeUnlisten(
        await nativeListen<T>(event, handler)
      )
      const { listenOnRemoteServers } = await import('./server-connections')
      const unlistenRemotes = listenOnRemoteServers<T>(event, handler)
      return () => {
        containedLocal()
        unlistenRemotes()
      }
    }
  }

  if (!usesWebSocketBackend()) {
    const { nativeListen } = await import('./native-bridge')
    const unlisten = await nativeListen<T>(event, handler)
    return containNativeUnlisten(unlisten)
  }
  return wsTransport.listen<T>(event, handler)
}

/** Listen for events emitted by the local desktop shell, even when connected
 * to a remote Jean backend. Browser clients have no local shell. */
export async function listenLocal<T>(
  event: string,
  handler: (event: { payload: T }) => void
): Promise<() => void> {
  if (!isNativeApp()) return listen(event, handler)
  const { nativeListen } = await import('./native-bridge')
  const unlisten = await nativeListen<T>(event, handler)
  return containNativeUnlisten(unlisten)
}

/**
 * Request buffered terminal events from the backend. Used by browser-mode
 * terminal reattachment after a full page refresh, when in-memory sequence
 * tracking was lost but the Rust PTY and replay buffer are still alive.
 */
export function requestTerminalReplay(terminalId: string, lastSeq = 0): void {
  if (!usesWebSocketBackend()) return
  wsTransport.requestTerminalReplay(terminalId, lastSeq)
}

// ---------------------------------------------------------------------------
// Initial data preloading (used in browser mode)
// ---------------------------------------------------------------------------

export interface InitialData {
  projects?: unknown[]
  // Tiered payload: worktrees/sessions are present only for the selected
  // project; other projects are lazy-loaded by TanStack Query hooks on
  // navigation.
  worktreesByProject?: Record<string, unknown[]>
  sessionsByWorktree?: Record<string, unknown> // worktreeId -> WorktreeSessions
  activeSessions?: Record<string, unknown> // sessionId -> Session (with messages)
  runStates?: RunState[] // versioned run state of every live session
  replayEvents?: BootstrapEvent[]
  preferences?: unknown
  uiState?: unknown
  appDataDir?: string
  serverPlatform?: 'mac' | 'windows' | 'linux'
  /** Server can launch host editor/finder/terminal (WSL or --allow-native-open). */
  nativeOpenAllowed?: boolean
  webBuildId?: string
  appVersion?: string
  serverName?: string
}

let initialDataPromise: Promise<InitialData | null> | null = null
let initialDataResolved = false

/**
 * Build the /api/init URL with the given query params.
 * Centralizes token and selected_project encoding.
 */
function buildInitUrl(opts: {
  selectedProjectId?: string | null
  clientId: string
}): string {
  const token = getWebBackendToken()
  const params = new URLSearchParams()
  if (token) params.set('token', token)
  if (opts.clientId) params.set('client_id', opts.clientId)
  if (opts.selectedProjectId) {
    params.set('selected_project', opts.selectedProjectId)
  }
  const qs = params.toString()
  const url = backendUrl('api/init')
  return qs ? `${url}?${qs}` : url
}

/**
 * Preload initial data via HTTP before WebSocket connects.
 * This allows the web view to show content immediately instead of
 * waiting for WebSocket connection + command round-trip.
 *
 * Returns null if preloading fails (app will fall back to WebSocket).
 *
 * @param selectedProjectId - Browser's currently-selected project id.
 *   Sent so the server scopes the init payload to just that project's
 *   worktrees/sessions. When absent, the server uses this client's saved
 *   project, not another client's navigation snapshot.
 */
export async function preloadInitialData(
  selectedProjectId?: string | null
): Promise<InitialData | null> {
  if (!usesWebSocketBackend()) return null
  setWebAccessEnabled(true)
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  if (typeof window !== 'undefined' && (window as any).__JEAN_E2E_MOCK__)
    return null
  if (initialDataPromise) return initialDataPromise

  initialDataPromise = (async () => {
    try {
      const { getClientId } = await import('./client-session')
      const clientId = await getClientId()
      const url = buildInitUrl({ selectedProjectId, clientId })
      const response = await fetchBackend(url)
      if (!response.ok) {
        return null
      }
      const data = await response.json()
      initialDataResolved = true
      return data as InitialData
    } catch {
      return null
    }
  })()

  return initialDataPromise
}

/**
 * Check if initial data has been preloaded.
 */
export function hasPreloadedData(): boolean {
  return initialDataResolved
}

/**
 * Get the preloaded initial data if available (non-blocking).
 */
export function getPreloadedData(): InitialData | null {
  if (!initialDataResolved || !initialDataPromise) return null
  // Since initialDataResolved is true, the promise has resolved
  let result: InitialData | null = null
  initialDataPromise.then(data => {
    result = data
  })
  return result
}

// ---------------------------------------------------------------------------
// WebSocket Transport (used in browser mode)
// ---------------------------------------------------------------------------

interface PendingRequest {
  resolve: (data: unknown) => void
  reject: (error: Error) => void
  timeout: ReturnType<typeof setTimeout>
}

interface WsMessage {
  type: 'response' | 'error' | 'event' | 'heartbeat'
  id?: string
  data?: unknown
  error?: string
  event?: string
  payload?: unknown
  /** Monotonic sequence number for replay deduplication. */
  seq?: number
  /** Heartbeat interval announced by the server. Older servers omit it. */
  interval_ms?: number
  /** Identifies the server process. Older servers omit it. */
  boot_id?: string
}

/** How the app follows an established Web Access socket that dropped. */
export interface WsRecoveryHandlers {
  /** The established socket closed. */
  disconnected: () => void
  /** The socket is open again. Stream events are held until this settles, so
   *  the app can load fresh state before events newer than it arrive. */
  reconnected?: () => Promise<void> | void
  /** The server was restarted or serves a new build: reload the page. */
  reloadRequired?: () => void
}

interface NetworkInformationLike extends EventTarget {
  readonly type?: string
}

/** Inbound timeout for older servers that send a heartbeat every 20s without
 *  announcing the interval. */
const LEGACY_INBOUND_TIMEOUT = 50_000
/** Inbound timeout until the first heartbeat. Current servers send one at
 *  once; this covers the oldest servers, whose first beat comes after 20s. */
const FIRST_HEARTBEAT_TIMEOUT = 25_000

function getNetworkInformation(): NetworkInformationLike | undefined {
  if (typeof navigator === 'undefined') return undefined
  return (navigator as Navigator & { connection?: NetworkInformationLike })
    .connection
}

export interface WsTransportConfig {
  serverId: string
  baseUrl: string
  getToken: () => string
  syncGlobalState?: boolean
}

export interface BootstrapEvent {
  type: 'event'
  event: string
  payload: unknown
  seq?: number
}

export class WsTransport {
  private ws: WebSocket | null = null
  private pending = new Map<string, PendingRequest>()
  private listeners = new Map<
    string,
    Set<(event: { payload: unknown }) => void>
  >()
  private connectRetryAttempt = 0
  private connectRetryTimer: ReturnType<typeof setTimeout> | null = null
  private manualReconnectPending = false
  private connectWatchdog: ReturnType<typeof setTimeout> | null = null
  /** Periodic check that we're seeing inbound traffic from the server.
   *  The server sends app-level heartbeats because browser JS cannot observe
   *  protocol ping/pong frames, so a gap of a few heartbeats means the
   *  connection is dead. */
  private livenessTimer: ReturnType<typeof setInterval> | null = null
  private _lastInbound = 0
  private inboundFrames = 0
  /** Derived from the server's announced heartbeat interval; older servers
   *  send no interval and keep the legacy timeout. */
  private inboundTimeout = FIRST_HEARTBEAT_TIMEOUT
  private networkType = getNetworkInformation()?.type
  private queue: { id: string; data: string }[] = []
  /** Events received while the app resyncs after a reconnect. */
  private heldEvents: WsMessage[] | null = null
  private openedAt = 0
  /** Sign in over HTTP before the socket opens. A remote adapter that
   *  reconnects after a socket that was open skips it, which saves a round
   *  trip: the socket upgrade checks the token too. Web Access keeps it to
   *  learn of a new web build. A socket that fails to open turns it back on, so
   *  the next attempt can tell a refused token from a dead server. */
  private probeAuthFirst = true
  private authAbort: AbortController | null = null
  private serverBuildId: string | null = null
  private serverBootId: string | null = null
  // Buffer for events that arrive before listeners are registered.
  // Covers the ~16ms gap between WS onopen and React effect listener setup.
  private eventBuffer = new Map<
    string,
    { msg: WsMessage; bufferedAt: number }[]
  >()
  private static readonly EVENT_BUFFER_MAX_AGE = 5_000
  private static readonly EVENT_BUFFER_MAX_SIZE = 50
  private _connected = false
  private _checkingConnection = false
  private _hasConnectedOnce = false
  private _connecting = false
  private _authError: string | null = null
  private _authReason: WsAuthReason | null = null
  private _subscribers = new Set<() => void>()
  private _recoveryHandlers = new Set<WsRecoveryHandlers>()
  private _connectEnabled = false
  /** Track last seen sequence numbers to deduplicate bootstrap replay. */
  private _lastSeqBySession = new Map<string, number>()
  /** Track terminal sequence numbers for explicit full-refresh replay. */
  private _lastSeqByTerminal = new Map<string, number>()

  constructor(private readonly config?: WsTransportConfig) {
    // Mobile browsers suspend background tabs and freeze JS timers. Check the
    // socket immediately on wake so a stale established connection is
    // replaced without waiting for the periodic liveness timer.
    if (typeof window !== 'undefined') {
      document.addEventListener('visibilitychange', this.handleWake)
      window.addEventListener('online', this.handleWake)
      window.addEventListener('pageshow', this.handleWake)
      getNetworkInformation()?.addEventListener(
        'change',
        this.handleNetworkChange
      )
    }
  }

  get connected(): boolean {
    return this._connected
  }

  get authError(): string | null {
    return this._authError
  }

  getCheckingConnectionSnapshot(): boolean {
    return this._checkingConnection
  }

  private setCheckingConnection(value: boolean): void {
    if (this._checkingConnection === value) return
    this._checkingConnection = value
    this.notifySubscribers()
  }

  private setConnected(value: boolean): void {
    this._connected = value
    if (this.config?.syncGlobalState !== false) setWsConnected(value)
    this.notifySubscribers()
  }

  // Overloads force every caller that sets a message to also classify it —
  // otherwise the UI cannot tell a first visit from a refused token or a
  // dead server, and silently picks the wrong screen.
  private setAuthError(error: null): void
  private setAuthError(error: string, reason: WsAuthReason): void
  private setAuthError(error: string | null, reason?: WsAuthReason): void {
    this._authError = error
    this._authReason = error === null ? null : (reason as WsAuthReason)
    this.notifySubscribers()
  }

  private notifySubscribers(): void {
    for (const cb of this._subscribers) cb()
  }

  /** Subscribe to state changes. Returns an unsubscribe function. */
  subscribe(callback: () => void): () => void {
    this._subscribers.add(callback)
    return () => this._subscribers.delete(callback)
  }

  onRecovery(handlers: WsRecoveryHandlers): () => void {
    this._recoveryHandlers.add(handlers)
    // The socket may have dropped before these handlers registered (it opens
    // in parallel with preload). Report the drop that is still in progress.
    if (this.isWebAccess && this._hasConnectedOnce && !this._connected) {
      handlers.disconnected()
    }
    return () => this._recoveryHandlers.delete(handlers)
  }

  /** The browser client of this server. Native selected-server mode uses the
   *  same singleton but recovers through RemoteConnectionRecovery. */
  private get isWebAccess(): boolean {
    return !this.config && !isNativeApp()
  }

  /** Web Access and parallel remote adapters reopen a dropped socket
   *  themselves. */
  private get reconnectsInMemory(): boolean {
    return !!this.config || !isNativeApp()
  }

  private notifyDisconnected(): void {
    for (const handlers of this._recoveryHandlers) {
      try {
        handlers.disconnected()
      } catch (error) {
        console.error('[WsTransport] Disconnect handler failed:', error)
      }
    }
  }

  private async notifyReconnected(): Promise<void> {
    await Promise.all(
      [...this._recoveryHandlers].map(async handlers => {
        try {
          await handlers.reconnected?.()
        } catch (error) {
          console.error('[WsTransport] Reconnect handler failed:', error)
        }
      })
    )
  }

  /** Sequence numbers and terminals belong to one server process, and a new
   *  build needs new client code. Neither can be resynced in this page. */
  private requireReload(reason: string): void {
    console.warn(`[WsTransport] ${reason}, reloading app`)
    for (const handlers of this._recoveryHandlers) handlers.reloadRequired?.()
  }

  /** Get current connection snapshot for useSyncExternalStore. */
  getSnapshot(): boolean {
    return this._connected
  }

  /** Get current auth error snapshot for useSyncExternalStore. */
  getAuthErrorSnapshot(): string | null {
    return this._authError
  }

  /** Get why authentication is pending, for useSyncExternalStore. */
  getAuthReasonSnapshot(): WsAuthReason | null {
    return this._authReason
  }

  /** Connect to the WebSocket server (validates token first). */
  connect(): void {
    if (!this._connectEnabled) return
    if (this._hasConnectedOnce && !this._connected) {
      // Native selected-server mode reconnects from its recovery UI only.
      if (!this.reconnectsInMemory) return
      // Commands sent while disconnected must not bypass the backoff.
      if (this.isWebAccess && this.connectRetryTimer) return
    }
    if (
      this._connecting ||
      this.ws?.readyState === WebSocket.OPEN ||
      this.ws?.readyState === WebSocket.CONNECTING
    )
      return

    const remote = this.config ? null : getActiveRemoteConnection()
    // Browsers sign in once with a `?token=` link (or a token saved by an
    // older version) and then use the HttpOnly session cookie that
    // /api/auth sets. Remote connections keep sending their token.
    const urlToken = new URLSearchParams(window.location.search).get('token')
    const token = this.config
      ? this.config.getToken()
      : remote?.token ||
        urlToken ||
        localStorage.getItem(LEGACY_WEB_TOKEN_KEY) ||
        ''

    if (this.config && this._hasConnectedOnce && !this.probeAuthFirst) {
      this.connectWs(token, WsTransport.UNPROBED_CONNECT_TIMEOUT)
      return
    }

    this._connecting = true

    this.validateAndConnect(token).finally(() => {
      this._connecting = false
    })
  }

  enableConnect(): void {
    if (this._connectEnabled) return
    this._connectEnabled = true
    this.connect()
  }

  reconnect(): void {
    if (!this._connectEnabled) {
      this.enableConnect()
      return
    }

    this.setAuthError(null)
    if (this.connectRetryTimer) clearTimeout(this.connectRetryTimer)
    this.connectRetryTimer = null
    this.connectRetryAttempt = 0

    if (this.ws) {
      this.manualReconnectPending = true
      this.dropSocket()
      return
    }

    this.connect()
  }

  private async validateAndConnect(token: string): Promise<void> {
    const authBaseUrl = this.backendUrl('api/auth')
    const authUrl = token
      ? `${authBaseUrl}?token=${encodeURIComponent(token)}`
      : authBaseUrl
    const remote = this.config ? true : getActiveRemoteConnection()

    try {
      const res = await this.fetchAuth(authUrl)
      // A proxy in front of Jean answers 5xx while the server is away. Only
      // the server's own refusals (401, 403, 429) need the user.
      if (res.status >= 500) throw new Error(`Server answered ${res.status}`)
      // The server answered: the token is now either in the session cookie or
      // refused. Drop it from browser storage and the URL either way.
      if (!remote) forgetBrowserWebToken()
      if (!res.ok) {
        this.setAuthError(
          token
            ? "That access token was refused. Check the token in Jean's Web Access settings."
            : "Enter the access token from Jean's Web Access settings.",
          token ? 'rejected' : 'signed-out'
        )
        return
      }

      // Native desktop UI is bundled with the client; warn (do not block)
      // when remote appVersion differs so users can still connect.
      if (!this.config && remote && isNativeApp()) {
        try {
          const body = (await res.json()) as { appVersion?: string | null }
          warnRemoteVersionMismatch(body.appVersion)
        } catch {
          // Older servers or non-JSON auth bodies: allow connect.
        }
      }

      if (this.isWebAccess) {
        let buildId: string | null = null
        try {
          const body = (await res.json()) as { webBuildId?: string | null }
          buildId = body.webBuildId || null
        } catch {
          // Non-JSON auth body: no build to compare.
        }
        if (buildId && this.serverBuildId && buildId !== this.serverBuildId) {
          this.requireReload('Server serves a new web build')
          return
        }
        this.serverBuildId ??= buildId
      }
    } catch {
      if (remote && !this.config) {
        this.setAuthError(
          "Jean could not reach the server's authentication endpoint. Check that the server is running and the URL and port are correct. If the address opens in a browser, update and restart the remote Jean server so it allows desktop connections (CORS).",
          'unreachable'
        )
        return
      }
      // The initial page load may race server startup, and a dropped socket
      // often means the network is still switching. Retry with backoff.
      this.setAuthError(null)
      this.scheduleConnectRetry()
      return
    }

    // Token valid (or not required) — clear any previous auth error and connect
    this.setAuthError(null)
    this.connectWs(token)
  }

  private connectWs(
    token: string,
    connectTimeout = WsTransport.CONNECT_TIMEOUT
  ): void {
    const base = new URL(this.backendUrl('ws'))
    base.protocol = base.protocol === 'https:' ? 'wss:' : 'ws:'
    base.searchParams.set('token', token)
    const url = base.toString()

    const socket = new WebSocket(url)
    this.ws = socket
    this.clearConnectWatchdog()
    this.connectWatchdog = setTimeout(() => {
      if (this.ws?.readyState === WebSocket.CONNECTING) {
        console.warn(
          '[WsTransport] WebSocket connect watchdog fired, retrying connection'
        )
        this.dropSocket()
      }
    }, connectTimeout)

    socket.onopen = () => {
      const reconnected = this._hasConnectedOnce
      this.openedAt = Date.now()
      this.probeAuthFirst = false
      this.clearConnectWatchdog()
      this._lastInbound = Date.now()
      this.inboundTimeout = FIRST_HEARTBEAT_TIMEOUT
      this.startLivenessTimer()
      this._hasConnectedOnce = true
      // Hold events before any subscriber learns the socket is open, so none
      // reaches the app ahead of its resync.
      const held: WsMessage[] | null =
        reconnected &&
        this.reconnectsInMemory &&
        this._recoveryHandlers.size > 0
          ? []
          : null
      this.heldEvents = held
      this.setConnected(true)
      this.setCheckingConnection(false)
      this.connectRetryAttempt = 0

      // Flush queued messages
      for (const item of this.queue) {
        this.ws?.send(item.data)
      }
      this.queue = []

      if (!held) return
      // Ask for the terminal output this client missed while disconnected.
      for (const [terminalId, lastSeq] of this._lastSeqByTerminal) {
        this.ws?.send(
          JSON.stringify({
            type: 'terminal_replay',
            terminal_id: terminalId,
            last_seq: lastSeq,
          })
        )
      }
      let timeout: ReturnType<typeof setTimeout> | undefined
      void Promise.race([
        this.notifyReconnected(),
        new Promise<void>(resolve => {
          timeout = setTimeout(resolve, WsTransport.RESYNC_HOLD_MAX)
        }),
      ]).then(() => {
        clearTimeout(timeout)
        if (this.heldEvents !== held) return // socket dropped during resync
        this.heldEvents = null
        this.dispatchInSeqOrder(held)
      })
    }

    socket.onmessage = event => {
      this._lastInbound = Date.now()
      this.inboundFrames++
      try {
        const msg: WsMessage = JSON.parse(event.data)
        this.handleMessage(msg)
      } catch {
        // Ignore malformed messages
      }
    }

    socket.onclose = () => {
      // A socket replaced while it was closing must not end its successor.
      if (this.ws === socket) this.handleSocketClosed()
    }
  }

  /** Give up on the current socket now, without its `close` event. A socket
   *  that died while the phone slept can stay CLOSING for minutes, and until
   *  `close` fires nothing marks the server offline, reconnects, or resyncs. */
  private dropSocket(): void {
    const socket = this.ws
    if (!socket) return
    socket.onopen = null
    socket.onmessage = null
    socket.onerror = null
    socket.onclose = null
    try {
      socket.close()
    } catch {
      // Ignore close errors; the socket is no longer used.
    }
    this.handleSocketClosed()
  }

  private handleSocketClosed(): void {
    const wasConnected = this._connected
    if (!wasConnected) this.probeAuthFirst = true

    if (wasConnected) this.notifyDisconnected()

    this.clearConnectWatchdog()
    this.stopLivenessTimer()
    this.ws = null
    // Held events were never dispatched, so the next resync covers them.
    this.heldEvents = null

    this.setConnected(false)
    if (wasConnected && !this.config && getActiveRemoteConnection()) {
      this.setAuthError(
        'Connection to the selected Jean server was lost.',
        'unreachable'
      )
    }

    // Clear event buffer — stale events from a dead connection
    // must not be delivered when the next connection opens.
    this.eventBuffer.clear()

    // Reject all pending command promises immediately — the server
    // response will never arrive on this socket. Prevents waiting
    // the full timeout (up to 10 min for long-running commands).
    for (const [, pending] of this.pending.entries()) {
      clearTimeout(pending.timeout)
      pending.reject(new Error('WebSocket disconnected'))
    }
    this.pending.clear()

    // Their callers were just rejected above. Drop the unsent messages so
    // the next connection cannot run commands nobody waits for.
    this.queue = []

    if (this.manualReconnectPending) {
      this.manualReconnectPending = false
      this.connect()
    } else {
      this.scheduleConnectRetry()
    }
  }

  // Commands that spawn/attach to long-lived processes or are critical to
  // terminal lifecycle. These get an extended timeout instead of the default
  // 60s so idle connection edges do not falsely fail terminal sessions.
  private static readonly LONG_RUNNING_COMMANDS: ReadonlySet<string> = new Set([
    'send_chat_message',
    'run_review_with_ai',
    'create_pr_with_ai_content',
    'create_commit_with_ai',
    'execute_summarization',
    'install_claude_cli',
    'install_codex_cli',
    'install_opencode_cli',
    'install_copilot_cli',
    'install_pi_cli',
    'install_gh_cli',
    'install_coderabbit_cli',
    'update_coderabbit_cli',
    'run_coderabbit_review',
    'trigger_coderabbit_pr_review',
    'start_terminal',
    'terminal_write',
    'terminal_resize',
    'stop_terminal',
    'get_active_terminals',
    'has_active_terminal',
    'get_terminal_listening_ports',
  ])
  private static readonly LONG_TIMEOUT = 30 * 60_000
  private static readonly DEFAULT_TIMEOUT = 60_000
  private static readonly CONNECT_TIMEOUT = 12_000
  /** A socket opened without the sign-in probe gets the probe's short
   *  timeout: on a dead network path it fails fast and the next attempt,
   *  which probes, gets the full CONNECT_TIMEOUT. */
  private static readonly UNPROBED_CONNECT_TIMEOUT = 5_000
  private static readonly MAX_QUEUE_SIZE = 500
  /** No inbound traffic for this many heartbeat intervals means the
   *  connection is dead; protocol ping/pong is not visible to browser JS. */
  private static readonly MISSED_HEARTBEATS_BEFORE_DEAD = 2
  private static readonly LIVENESS_CHECK_INTERVAL = 1_000
  /** Abort a sign-in probe that hangs on a dead network path. */
  private static readonly AUTH_TIMEOUT = 5_000
  /** Longest the app's resync may hold events after a reconnect. */
  private static readonly RESYNC_HOLD_MAX = 10_000
  /** A socket open this long that drops is retried without a wait. */
  private static readonly STABLE_SOCKET_AFTER = 5_000
  private static readonly WAKE_CHECK_TIMEOUT = 3_000
  /** After wake, ask the server over HTTP once the socket has been silent
   *  this long. */
  private static readonly SILENT_SOCKET_CHECK_AFTER = 500
  /** A socket silent this long while HTTP answers is dead. Long enough for
   *  one lost packet on a remote link, shorter than WAKE_CHECK_TIMEOUT. */
  private static readonly SILENT_SOCKET_AFTER = 1_500

  /** Call a backend command over WebSocket. */
  async invoke<T>(command: string, args?: Record<string, unknown>): Promise<T> {
    const id = generateId()
    const data = JSON.stringify({
      type: 'invoke',
      id,
      command,
      args: args || {},
    })

    const timeoutMs = WsTransport.LONG_RUNNING_COMMANDS.has(command)
      ? WsTransport.LONG_TIMEOUT
      : WsTransport.DEFAULT_TIMEOUT

    return new Promise<T>((resolve, reject) => {
      if (this._authError) {
        reject(new Error(this._authError))
        return
      }

      const timeout = setTimeout(() => {
        this.pending.delete(id)
        // Still unsent: the caller gave up, so it must not run later.
        this.queue = this.queue.filter(item => item.id !== id)
        reject(
          new Error(`Command '${command}' timed out after ${timeoutMs / 1000}s`)
        )
      }, timeoutMs)

      this.pending.set(id, {
        resolve: resolve as (data: unknown) => void,
        reject,
        timeout,
      })

      if (this.ws?.readyState === WebSocket.OPEN) {
        this.ws.send(data)
      } else {
        if (this.queue.length >= WsTransport.MAX_QUEUE_SIZE) {
          clearTimeout(timeout)
          this.pending.delete(id)
          reject(
            new Error(
              `Command queue is full (${WsTransport.MAX_QUEUE_SIZE}). Restarting connection...`
            )
          )
          this.restartConnectionAttempt()
          return
        }

        // Queue for when connection is established
        this.queue.push({ id, data })
        this.connect()
      }
    })
  }

  /** Request buffered terminal output after a full page refresh. */
  requestTerminalReplay(terminalId: string, lastSeq = 0): void {
    const currentLastSeq = this._lastSeqByTerminal.get(terminalId)
    const effectiveLastSeq =
      currentLastSeq == null ? lastSeq : Math.max(lastSeq, currentLastSeq)
    this._lastSeqByTerminal.set(terminalId, effectiveLastSeq)

    const payload = JSON.stringify({
      type: 'terminal_replay',
      terminal_id: terminalId,
      last_seq: effectiveLastSeq,
    })

    if (this.ws?.readyState === WebSocket.OPEN) {
      this.ws.send(payload)
      return
    }

    if (this._connectEnabled) {
      this.connect()
    }
  }

  /** Register an event listener. Returns an unlisten function. */
  listen<T>(
    event: string,
    handler: (event: { payload: T }) => void
  ): () => void {
    if (!this.listeners.has(event)) {
      this.listeners.set(event, new Set())
    }
    const typedHandler = handler as (event: { payload: unknown }) => void
    // eslint-disable-next-line @typescript-eslint/no-non-null-assertion
    this.listeners.get(event)!.add(typedHandler)

    // Drain buffered events that arrived before this listener was registered
    // (covers the gap between WS onopen and React effect listener setup)
    const buffered = this.eventBuffer.get(event)
    if (buffered && buffered.length > 0) {
      this.eventBuffer.delete(event)
      const now = Date.now()
      for (const { msg, bufferedAt } of buffered) {
        if (now - bufferedAt > WsTransport.EVENT_BUFFER_MAX_AGE) continue
        try {
          typedHandler({ payload: msg.payload })
        } catch (e) {
          console.error(`[WsTransport] Error draining buffered '${event}':`, e)
        }
      }
    }

    // Ensure connected once bootstrap explicitly enables it
    if (this._connectEnabled) {
      this.connect()
    }

    return () => {
      this.listeners.get(event)?.delete(typedHandler)
      if (this.listeners.get(event)?.size === 0) {
        this.listeners.delete(event)
      }
    }
  }

  private handleMessage(msg: WsMessage): void {
    if (msg.type === 'heartbeat') {
      // onmessage already refreshed _lastInbound. No listener dispatch.
      this.inboundTimeout =
        typeof msg.interval_ms === 'number' && msg.interval_ms > 0
          ? msg.interval_ms * WsTransport.MISSED_HEARTBEATS_BEFORE_DEAD
          : LEGACY_INBOUND_TIMEOUT
      if (this.isWebAccess && msg.boot_id) {
        if (this.serverBootId && this.serverBootId !== msg.boot_id) {
          this.requireReload('Server restarted')
        }
        this.serverBootId = msg.boot_id
      }
      return
    }

    if (msg.type === 'event' && this.heldEvents) {
      this.heldEvents.push(msg)
      return
    }

    if (msg.type === 'response' && msg.id) {
      const pending = this.pending.get(msg.id)
      if (pending) {
        clearTimeout(pending.timeout)
        this.pending.delete(msg.id)
        pending.resolve(msg.data)
      }
    } else if (msg.type === 'error' && msg.id) {
      const pending = this.pending.get(msg.id)
      if (pending) {
        clearTimeout(pending.timeout)
        this.pending.delete(msg.id)
        pending.reject(new Error(msg.error || 'Unknown error'))
      }
    } else if (msg.type === 'event' && msg.event) {
      // Track sequence numbers for bootstrap/live overlap deduplication.
      if (msg.seq != null && msg.payload) {
        const payload = msg.payload as Record<string, unknown>
        const sessionId = payload.session_id as string | undefined
        if (sessionId) {
          const lastSeen = this._lastSeqBySession.get(sessionId)
          if (lastSeen != null && msg.seq <= lastSeen) {
            return // Already processed — skip duplicate from replay
          }
          this._lastSeqBySession.set(sessionId, msg.seq)
          if (msg.event === 'chat:done' || msg.event === 'chat:cancelled') {
            this._lastSeqBySession.delete(sessionId)
          }
        }

        // Track terminal sequence numbers for explicit full-refresh replay.
        const terminalId = payload.terminal_id as string | undefined
        if (terminalId && msg.event.startsWith('terminal:')) {
          const lastSeen = this._lastSeqByTerminal.get(terminalId)
          if (lastSeen != null && msg.seq <= lastSeen) {
            return // Duplicate from replay — skip
          }
          this._lastSeqByTerminal.set(terminalId, msg.seq)
          if (msg.event === 'terminal:stopped') {
            this._lastSeqByTerminal.delete(terminalId)
          }
        }
      }

      const handlers = this.listeners.get(msg.event)
      if (handlers && handlers.size > 0) {
        for (const handler of handlers) {
          try {
            handler({ payload: msg.payload })
          } catch (e) {
            console.error(`[WsTransport] Error in '${msg.event}' handler:`, e)
          }
        }
      } else {
        // Buffer events that arrive before listeners are registered
        // (happens during the React render cycle gap after WS connects)
        const buffered = this.eventBuffer.get(msg.event) ?? []
        if (buffered.length < WsTransport.EVENT_BUFFER_MAX_SIZE) {
          buffered.push({ msg, bufferedAt: Date.now() })
          this.eventBuffer.set(msg.event, buffered)
        }
      }
    }
  }

  private scheduleConnectRetry(): void {
    if (this.connectRetryTimer) return
    if (this._hasConnectedOnce && !this.reconnectsInMemory) return
    // Don't retry if there's an auth error — user needs to fix the token.
    if (this._authError) return

    const delay = this.connectRetryDelay()
    this.connectRetryAttempt++

    this.connectRetryTimer = setTimeout(() => {
      this.connectRetryTimer = null
      this.connect()
    }, delay)
  }

  private connectRetryDelay(): number {
    const attempt = this.connectRetryAttempt
    if (this._hasConnectedOnce) {
      // A socket that was up for a while usually comes back at once: retry
      // now. One that drops right after it opens backs off, so a flapping
      // server gets no reconnect loop.
      const lived = Date.now() - this.openedAt
      if (attempt === 0 && lived >= WsTransport.STABLE_SOCKET_AFTER) return 0
      return Math.min(250 * 2 ** attempt, 5_000)
    }
    // A saved machine that never answered is checked every few seconds.
    if (this.config) return 5_000
    // The first connection may wait for the server to start.
    return attempt === 0 ? 100 : Math.min(500 * 2 ** (attempt - 1), 30_000)
  }

  private clearConnectWatchdog(): void {
    if (!this.connectWatchdog) return
    clearTimeout(this.connectWatchdog)
    this.connectWatchdog = null
  }

  private startLivenessTimer(): void {
    this.stopLivenessTimer()
    this.livenessTimer = setInterval(() => {
      if (this.ws?.readyState !== WebSocket.OPEN) return
      if (Date.now() - this._lastInbound > this.inboundTimeout) {
        console.warn(
          '[WsTransport] No inbound traffic, closing stale connection'
        )
        this.dropSocket()
      }
    }, WsTransport.LIVENESS_CHECK_INTERVAL)
  }

  private stopLivenessTimer(): void {
    if (!this.livenessTimer) return
    clearInterval(this.livenessTimer)
    this.livenessTimer = null
  }

  /** Re-check the connection when the page returns to the foreground or the
   *  network comes back. Fires on visibilitychange / online / pageshow. */
  private handleWake = (): void => {
    if (!this._connectEnabled) return
    // visibilitychange also fires on hide — only act when the page is visible.
    if (typeof document !== 'undefined' && document.hidden) return

    const state = this.ws?.readyState
    if (state === WebSocket.CONNECTING) return // connectWatchdog covers this

    if (state === WebSocket.OPEN) {
      // Socket claims to be open. After a suspend it may be a zombie, but a
      // recent socket may simply have queued frames. Replace one already past
      // the liveness timeout immediately so iOS resume adds no extra delay.
      if (Date.now() - this._lastInbound > this.inboundTimeout) {
        console.warn('[WsTransport] Stale socket after resume, reconnecting')
        this.dropSocket()
        return
      }
      // An iOS app socket can die in a short suspend too: ask the server now
      // instead of waiting out the liveness timeout.
      if (this.reconnectsInMemory) this.checkConnectionAfterWake()
      return
    }

    // Disconnected: retry now instead of waiting out the backoff.
    if (this._hasConnectedOnce && !this.reconnectsInMemory) return
    if (this.connectRetryTimer) {
      clearTimeout(this.connectRetryTimer)
      this.connectRetryTimer = null
    }
    this.connectRetryAttempt = 0
    // A reconnect's sign-in probe may hang on the old network path. Its abort
    // schedules the next attempt with the first, short delay. The first
    // connection keeps its probe: `pageshow` fires during every page load.
    if (this._hasConnectedOnce && this.authAbort) this.authAbort.abort()
    else this.connect()
  }

  /** A Wi-Fi to cellular switch kills the socket without a close event and
   *  often without an `online` event. `navigator.connection` reports it
   *  (Chromium only); bandwidth estimate changes keep the same type. */
  private handleNetworkChange = (): void => {
    const type = getNetworkInformation()?.type
    if (type === this.networkType) return
    this.networkType = type
    this.handleWake()
  }

  /** A mobile browser can report OPEN for a socket that died while suspended.
   *  Block stale UI until a request proves this connection can still reply. */
  private checkConnectionAfterWake(): void {
    if (this._checkingConnection) return
    const socket = this.ws
    if (!socket) return
    this.setCheckingConnection(true)
    void this.closeIfSocketSilent(socket)

    let timeout: ReturnType<typeof setTimeout> | undefined
    void Promise.race([
      this.invoke('get_server_platform'),
      new Promise<never>((_, reject) => {
        timeout = setTimeout(
          () => reject(new Error('Connection check timed out')),
          WsTransport.WAKE_CHECK_TIMEOUT
        )
      }),
    ])
      .then(() => {
        if (this.ws === socket && this._connected) {
          this.setCheckingConnection(false)
        }
      })
      .catch(() => {
        if (this.ws === socket) this.dropSocket()
      })
      .finally(() => {
        if (timeout) clearTimeout(timeout)
      })
  }

  /** Replace the socket before the wake check times out when the server
   *  answers HTTP but the socket delivers no frame: the socket died with the
   *  old network path. */
  private async closeIfSocketSilent(socket: WebSocket): Promise<void> {
    const framesBefore = this.inboundFrames
    const startedAt = Date.now()
    const isSilent = () =>
      this.ws === socket && this.inboundFrames === framesBefore
    const sleep = (ms: number) =>
      new Promise<void>(resolve => setTimeout(resolve, ms))

    await sleep(WsTransport.SILENT_SOCKET_CHECK_AFTER)
    if (!isSilent()) return
    try {
      const res = await this.fetchBackend(this.backendUrl('healthz'))
      if (!res.ok) return
    } catch {
      return // Server unreachable; the wake check timeout handles this.
    }
    const remaining = startedAt + WsTransport.SILENT_SOCKET_AFTER - Date.now()
    if (remaining > 0) await sleep(remaining)
    if (!isSilent()) return
    console.warn('[WsTransport] Socket silent while server answers, closing')
    this.dropSocket()
  }

  private restartConnectionAttempt(): void {
    this.clearConnectWatchdog()
    if (this.ws) {
      this.dropSocket()
      return
    }
    this.scheduleConnectRetry()
  }

  ingestBootstrapEvents(events: BootstrapEvent[]): void {
    this.dispatchInSeqOrder(events)
  }

  /** Replayed events can arrive after live events that are newer. */
  private dispatchInSeqOrder(events: WsMessage[]): void {
    const sorted = [...events].sort(
      (a, b) =>
        (a.seq ?? Number.MAX_SAFE_INTEGER) - (b.seq ?? Number.MAX_SAFE_INTEGER)
    )
    for (const event of sorted) {
      this.handleMessage(event)
    }
  }

  dispose(): void {
    this._connectEnabled = false
    this.clearConnectWatchdog()
    this.stopLivenessTimer()
    if (this.connectRetryTimer) clearTimeout(this.connectRetryTimer)
    this.connectRetryTimer = null
    if (typeof window !== 'undefined') {
      document.removeEventListener('visibilitychange', this.handleWake)
      window.removeEventListener('online', this.handleWake)
      window.removeEventListener('pageshow', this.handleWake)
      getNetworkInformation()?.removeEventListener(
        'change',
        this.handleNetworkChange
      )
    }
    this.authAbort?.abort()
    this.heldEvents = null
    this._recoveryHandlers.clear()
    const socket = this.ws
    this.ws = null
    if (socket) {
      socket.onclose = null
      socket.close()
    }
    for (const pending of this.pending.values()) {
      clearTimeout(pending.timeout)
      pending.reject(new Error('WebSocket transport disposed'))
    }
    this.pending.clear()
    this.queue = []
    this.listeners.clear()
    this.eventBuffer.clear()
    this._connected = false
    this._checkingConnection = false
    this._subscribers.clear()
  }

  private backendUrl(path: string): string {
    if (!this.config) return backendUrl(path)
    const base = `${this.config.baseUrl.replace(/\/+$/, '')}/`
    return new URL(path.replace(/^\/+/, ''), base).toString()
  }

  /** Sign-in probe that a wake or a timeout can abort. A phone resumes with
   *  requests that hang on the network path from before the suspend. */
  private fetchAuth(url: string): Promise<Response> {
    if (!this.isWebAccess && !this.config) return this.fetchBackend(url)
    const controller = new AbortController()
    this.authAbort = controller
    const timeout = setTimeout(
      () => controller.abort(),
      WsTransport.AUTH_TIMEOUT
    )
    return fetch(url, { signal: controller.signal }).finally(() => {
      clearTimeout(timeout)
      if (this.authAbort === controller) this.authAbort = null
    })
  }

  private fetchBackend(url: string): Promise<Response> {
    if (!this.config) return fetchBackend(url)
    const controller = new AbortController()
    const timeout = setTimeout(() => controller.abort(), 12_000)
    return fetch(url, { signal: controller.signal }).finally(() =>
      clearTimeout(timeout)
    )
  }
}

// Singleton instance
const wsTransport = new WsTransport()

/** Existing selected-server transport used by the native multi-server manager. */
export function getLegacyWsTransport(): WsTransport {
  return wsTransport
}

// ---------------------------------------------------------------------------
// React hooks for connection status (browser mode only)
// ---------------------------------------------------------------------------

const subscribe = (cb: () => void) => wsTransport.subscribe(cb)
const getSnapshot = () => wsTransport.getSnapshot()
const getCheckingConnectionSnapshot = () =>
  wsTransport.getCheckingConnectionSnapshot()
const getAuthErrorSnapshot = () => wsTransport.getAuthErrorSnapshot()
const getAuthReasonSnapshot = () => wsTransport.getAuthReasonSnapshot()

// E2E mock: always report connected, no auth errors
const isE2eMocked =
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  typeof window !== 'undefined' && !!(window as any).__JEAN_E2E_MOCK__
// eslint-disable-next-line @typescript-eslint/no-empty-function
const noopSubscribe = () => () => {}

/**
 * React hook that returns the current WebSocket connection status.
 * Only meaningful in browser mode (!isNativeApp()).
 */
export function useWsConnectionStatus(): boolean {
  return useSyncExternalStore(
    isE2eMocked ? noopSubscribe : subscribe,
    isE2eMocked ? () => true : getSnapshot
  )
}

export function useWsConnectionChecking(): boolean {
  return useSyncExternalStore(
    isE2eMocked ? noopSubscribe : subscribe,
    isE2eMocked ? () => false : getCheckingConnectionSnapshot
  )
}

/** Start browser WebSocket transport after preload/bootstrap is complete. */
export function connectTransport(): void {
  if (!usesWebSocketBackend() || isE2eMocked) return
  setWebAccessEnabled(true)
  wsTransport.enableConnect()
}

/** Follow an established browser WebSocket through a drop and its recovery. */
export function onWsRecovery(handlers: WsRecoveryHandlers): () => void {
  return wsTransport.onRecovery(handlers)
}

/**
 * Imperative connection check for non-React paths (e.g. xterm onData handler).
 * Native app / E2E mock: always true (no transport drop concept).
 * Web mode: reflects current WebSocket connected state.
 */
export function isTransportConnected(): boolean {
  if (!usesWebSocketBackend() || isE2eMocked) return true
  return wsTransport.connected
}

/** Web mode: true while a wake check tests if the socket still replies. */
export function isTransportChecking(): boolean {
  if (!usesWebSocketBackend() || isE2eMocked) return false
  return wsTransport.getCheckingConnectionSnapshot()
}

/** Feed replayed server events through the normal event pipeline before connect. */
export function ingestBootstrapEvents(events: BootstrapEvent[]): void {
  if (events.length === 0) return
  wsTransport.ingestBootstrapEvents(events)
}

/**
 * React hook that returns the current auth error message, or null if none.
 * Only meaningful in browser mode (!isNativeApp()).
 */
export function useWsAuthError(): string | null {
  return useSyncExternalStore(
    isE2eMocked ? noopSubscribe : subscribe,
    isE2eMocked ? () => null : getAuthErrorSnapshot
  )
}

/**
 * React hook that returns why authentication is pending, or null when the
 * session is authenticated. Lets the UI tell a first visit apart from a
 * refused token instead of reporting both as a connection failure.
 */
export function useWsAuthReason(): WsAuthReason | null {
  return useSyncExternalStore(
    isE2eMocked ? noopSubscribe : subscribe,
    isE2eMocked ? () => null : getAuthReasonSnapshot
  )
}

/**
 * Forget the access token stored in this browser and return to the sign-in
 * screen. Only affects this device — the server keeps running and other
 * browsers stay signed in.
 */
export async function signOutOfWebAccess(): Promise<void> {
  try {
    await fetch(backendUrl('api/logout'), { method: 'POST' })
  } catch {
    // Offline: the cookie stays until it expires, but this device still
    // returns to the sign-in screen below.
  }
  localStorage.removeItem(LEGACY_WEB_TOKEN_KEY)
  await clearPersistedQueryCache()
  // Reload on a bare origin. A bookmarked `?token=...` takes priority over
  // localStorage on boot, so keeping the current URL would sign us straight
  // back in and make the button look broken.
  window.location.replace(`${window.location.origin}/`)
}
