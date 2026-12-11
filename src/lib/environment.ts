import {
  getActiveConnectionId,
  getActiveRemoteConnection,
  getRemoteConnections,
  LOCAL_CONNECTION_ID,
} from './remote-connections'
import { hasNativeBridge } from './native-bridge'
import { hasLocalMachine, isJeanMobileShell } from './mobile-shell'

/**
 * Environment detection utilities.
 *
 * - isNativeApp(): true only when running inside the MyGo desktop shell
 * - hasBackend(): true while the native bridge or the browser WebSocket is connected
 * - hasBackendTransport(): true when a backend transport is configured, even
 *   while the browser WebSocket is still opening
 *
 * Service queries should guard with hasBackendTransport(); mutations that
 * must run immediately should guard with hasBackend().
 * UI should use isNativeApp() for local shell features, isLocalBackend() for
 * "this machine's desktop shell", and canOpenNativeApps() for Finder/editor/
 * terminal open actions (local desktop, WSL headless, or --allow-native-open).
 */

/** Running inside the native MyGo desktop app with a usable bridge. */
export const isNativeApp = (): boolean => hasNativeBridge()

/**
 * The desktop app's window: title bar and window buttons, menus, zoom, quit
 * guard, desktop CSS. The phone app (mobile/) runs the native frontend too,
 * but fills a phone's screen and has none of these.
 */
export const isDesktopWindow = (): boolean =>
  isNativeApp() && !isJeanMobileShell()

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
  (isLocalBackend() && hasLocalMachine()) || _nativeOpenAllowed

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

/**
 * The Browser tab needs the desktop shell's native web view. Jean's phone app
 * and web access have none, and server projects cannot use it.
 */
export const canShowBrowserPane = (isServerProject = false): boolean =>
  isNativeApp() && hasLocalMachine() && !isServerProject

/** A file manager can only browse paths owned by the local desktop backend. */
export const canOpenInFinder = (serverId?: string): boolean =>
  isLocalBackend() && hasLocalMachine() && (!serverId || serverId === 'local')

/** A backend is available (native bridge, WebSocket connection, or E2E mock). */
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
