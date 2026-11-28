import {
  getActiveConnectionId,
  getActiveRemoteConnection,
  getRemoteConnections,
  LOCAL_CONNECTION_ID,
} from './remote-connections'

/**
 * Environment detection utilities.
 *
 * - isNativeApp(): true only when running inside the Tauri desktop shell
 * - hasBackend(): true while Tauri IPC or the browser WebSocket is connected
 * - hasBackendTransport(): true when a backend transport is configured, even
 *   while the browser WebSocket is still opening
 *
 * Service queries should guard with hasBackendTransport(); mutations that
 * must run immediately should guard with hasBackend().
 * UI should use isNativeApp() for local shell features, isLocalBackend() for
 * "this machine's desktop shell", and canOpenNativeApps() for Finder/editor/
 * terminal open actions (local desktop, WSL headless, or --allow-native-open).
 */

/** Running inside the native Tauri desktop app with usable IPC.
 * Some mobile/web shells can expose a partial `__TAURI_INTERNALS__` object
 * without `invoke`; those must use the WebSocket transport instead.
 * The iOS shell sets `VITE_JEAN_MOBILE_REMOTE_ONLY` and is not a local core. */
export const isNativeApp = (): boolean =>
  hasTauriInvoke() && !isRemoteOnlyShell()

function hasTauriInvoke(): boolean {
  return (
    typeof window !== 'undefined' &&
    // eslint-disable-next-line @typescript-eslint/no-explicit-any
    typeof (window as any).__TAURI_INTERNALS__?.invoke === 'function'
  )
}

/** iOS (and any build with this flag) has no local Jean core.
 * Tests can also set `window.__JEAN_REMOTE_ONLY__`. */
export function isRemoteOnlyShell(): boolean {
  if (import.meta.env.VITE_JEAN_MOBILE_REMOTE_ONLY === 'true') return true
  return (
    typeof window !== 'undefined' &&
    (window as Window & { __JEAN_REMOTE_ONLY__?: boolean })
      .__JEAN_REMOTE_ONLY__ === true
  )
}

/** Whether backend operations target this desktop app's local Jean core. */
export const isLocalBackend = (): boolean =>
  isNativeApp() && getActiveRemoteConnection() === null

/** Label for the Jean server a web access session talks to, so people running
 * several servers can tell which one is asking for or holding a token. */
let _webAccessServerName: string | null = null

export const setWebAccessServerName = (name?: string | null): void => {
  _webAccessServerName = name?.trim() || null
}

export const webAccessServerLabel = (): string =>
  _webAccessServerName ?? window.location.host

/** Which Jean instance an update runs on, e.g. "Local" or "Remote: devbox".
 * Without `serverId`, the update targets the active backend. */
export const updateTargetLabel = (serverId?: string): string => {
  if (!isNativeApp()) return `Remote: ${webAccessServerLabel()}`
  const id = serverId ?? getActiveConnectionId()
  if (id === LOCAL_CONNECTION_ID) return 'Local'
  const remote = getRemoteConnections().find(connection => connection.id === id)
  return `Remote: ${remote?.name ?? id}`
}

/**
 * Whether the connected Jean backend can open host apps (editor/finder/terminal).
 * Set from `/api/init` (`nativeOpenAllowed`) for web/remote clients. Local
 * desktop shells always can.
 */
let _nativeOpenAllowed = false

export const setNativeOpenAllowed = (allowed: boolean): void => {
  _nativeOpenAllowed = allowed
}

export const isNativeOpenAllowed = (): boolean => _nativeOpenAllowed

/** Show Open in editor/finder/terminal when the backend host can launch them. */
export const canOpenNativeApps = (): boolean =>
  isLocalBackend() || _nativeOpenAllowed

/**
 * Native desktop shell connected to a remote Jean can open remote paths in the
 * local Zed CLI via `ssh://` when the remote cannot open apps itself
 * (see `prepareRemoteEditorOpenArgs` and transport invoke routing).
 */
export const canOpenRemoteEditorLocally = (): boolean =>
  isNativeApp() &&
  getActiveRemoteConnection() !== null &&
  !isNativeOpenAllowed()

/** Native desktop can open a local terminal that connects to the remote host. */
export const canOpenRemoteTerminalLocally = (): boolean =>
  canOpenRemoteEditorLocally()

/**
 * Show Open in Editor: full host-native open, or remote Jean + local Zed CLI.
 * Finder/terminal still use `canOpenNativeApps()`.
 */
export const canOpenInEditor = (): boolean =>
  canOpenNativeApps() || canOpenRemoteEditorLocally()

export const canOpenInTerminal = (): boolean =>
  canOpenNativeApps() || canOpenRemoteTerminalLocally()

/** A file manager can only browse paths owned by the local desktop backend. */
export const canOpenInFinder = (serverId?: string): boolean =>
  isLocalBackend() && (!serverId || serverId === 'local')

/** A backend is available (either Tauri IPC, WebSocket connection, or E2E mock). */
export const hasBackend = (): boolean => {
  if (isLocalBackend()) return true
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  if (typeof window !== 'undefined' && (window as any).__JEAN_E2E_MOCK__)
    return true
  // In browser mode, check if we have WS connection info
  // (set when the transport connects)
  return _wsConnected
}

// Internal flag set by WsTransport when connected
let _wsConnected = false
let _webAccessEnabled = false
export const setWsConnected = (connected: boolean): void => {
  _wsConnected = connected
}

export const setWebAccessEnabled = (enabled: boolean): void => {
  _webAccessEnabled = enabled
}

/** Whether queries can use a configured backend transport.
 * Unlike hasBackend(), this stays true while web access is connecting so query
 * functions wait/fail instead of returning authoritative empty data. */
export const hasBackendTransport = (): boolean =>
  isLocalBackend() ||
  getActiveRemoteConnection() !== null ||
  _webAccessEnabled ||
  (typeof window !== 'undefined' &&
    // eslint-disable-next-line @typescript-eslint/no-explicit-any
    !!(window as any).__JEAN_E2E_MOCK__)
