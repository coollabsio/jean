import { afterEach, describe, expect, it, vi } from 'vitest'
import {
  canOpenInEditor,
  isRemoteOnlyShell,
  canOpenInFinder,
  canOpenInTerminal,
  canOpenNativeApps,
  canOpenRemoteEditorLocally,
  hasBackend,
  hasBackendTransport,
  isLocalBackend,
  isNativeApp,
  setNativeOpenAllowed,
  setWebAccessServerName,
  setWebAccessEnabled,
  setWsConnected,
  updateTargetLabel,
  webAccessServerLabel,
} from './environment'
import {
  addRemoteConnection,
  LOCAL_CONNECTION_ID,
  selectConnection,
} from './remote-connections'

const clearInternals = () => {
  delete (window as Window & { __TAURI_INTERNALS__?: unknown })
    .__TAURI_INTERNALS__
}

describe('environment detection', () => {
  afterEach(() => {
    clearInternals()
    setWsConnected(false)
    setWebAccessEnabled(false)
    setNativeOpenAllowed(false)
    setWebAccessServerName(null)
    selectConnection(LOCAL_CONNECTION_ID)
    delete (window as Window & { __JEAN_REMOTE_ONLY__?: boolean })
      .__JEAN_REMOTE_ONLY__
  })

  it('uses the configured Web Access server name', () => {
    setWebAccessServerName('Dev Server')

    expect(webAccessServerLabel()).toBe('Dev Server')
  })

  it('does not treat partial Tauri internals as native', () => {
    Object.defineProperty(window, '__TAURI_INTERNALS__', {
      configurable: true,
      value: {},
    })

    expect(isNativeApp()).toBe(false)
    expect(hasBackend()).toBe(false)
  })

  it('treats Tauri internals with invoke as native', () => {
    Object.defineProperty(window, '__TAURI_INTERNALS__', {
      configurable: true,
      value: { invoke: vi.fn() },
    })

    expect(isNativeApp()).toBe(true)
    expect(isLocalBackend()).toBe(true)
    expect(hasBackend()).toBe(true)
  })

  it('treats a native shell on a remote connection as non-local backend', () => {
    Object.defineProperty(window, '__TAURI_INTERNALS__', {
      configurable: true,
      value: { invoke: vi.fn() },
    })
    const remote = addRemoteConnection({
      name: 'Remote host',
      url: 'https://remote.example.com',
      token: 'test-token',
    })
    selectConnection(remote.id)

    expect(isNativeApp()).toBe(true)
    expect(isLocalBackend()).toBe(false)
    expect(hasBackendTransport()).toBe(true)
    expect(canOpenNativeApps()).toBe(false)
    expect(canOpenRemoteEditorLocally()).toBe(true)
    expect(canOpenInEditor()).toBe(true)
    expect(canOpenInTerminal()).toBe(true)
    expect(canOpenInFinder()).toBe(false)
  })

  it('allows host-native open when the server reports nativeOpenAllowed', () => {
    setNativeOpenAllowed(true)
    expect(canOpenNativeApps()).toBe(true)
    expect(canOpenInEditor()).toBe(true)
  })

  it('does not open remote-owned paths in the local file manager', () => {
    Object.defineProperty(window, '__TAURI_INTERNALS__', {
      configurable: true,
      value: { invoke: vi.fn() },
    })

    expect(canOpenInFinder()).toBe(true)
    expect(canOpenInFinder('local')).toBe(true)
    expect(canOpenInFinder('remote-1')).toBe(false)
  })

  it('prefers host-native open over local ssh:// remap when remote allows it', () => {
    Object.defineProperty(window, '__TAURI_INTERNALS__', {
      configurable: true,
      value: { invoke: vi.fn() },
    })
    const remote = addRemoteConnection({
      name: 'WSL Jean',
      url: 'http://127.0.0.1:3456',
      token: 'test-token',
    })
    selectConnection(remote.id)
    setNativeOpenAllowed(true)

    expect(isLocalBackend()).toBe(false)
    expect(canOpenNativeApps()).toBe(true)
    // ssh:// local remap is disabled when the backend can open apps itself
    expect(canOpenRemoteEditorLocally()).toBe(false)
    expect(canOpenInEditor()).toBe(true)
  })

  it('treats WebSocket connection as browser backend', () => {
    setWsConnected(true)

    expect(isNativeApp()).toBe(false)
    expect(isLocalBackend()).toBe(false)
    expect(hasBackend()).toBe(true)
  })

  it('keeps the web transport queryable while its socket connects', () => {
    setWebAccessEnabled(true)
    setWsConnected(false)

    expect(hasBackend()).toBe(false)
    expect(hasBackendTransport()).toBe(true)
  })

  it('treats the iOS shell as remote-only even when Tauri invoke exists', () => {
    Object.defineProperty(window, '__TAURI_INTERNALS__', {
      configurable: true,
      value: { invoke: vi.fn() },
    })
    ;(
      window as Window & { __JEAN_REMOTE_ONLY__?: boolean }
    ).__JEAN_REMOTE_ONLY__ = true

    expect(isRemoteOnlyShell()).toBe(true)
    expect(isNativeApp()).toBe(false)
    expect(isLocalBackend()).toBe(false)
    expect(hasBackend()).toBe(false)
  })

  it('labels updates with the Jean instance they run on', () => {
    setWebAccessServerName('Dev Server')
    expect(updateTargetLabel()).toBe('Remote: Dev Server')

    Object.defineProperty(window, '__TAURI_INTERNALS__', {
      configurable: true,
      value: { invoke: vi.fn() },
    })
    const remote = addRemoteConnection({
      name: 'devbox',
      url: 'https://devbox.example.com',
      token: 'test-token',
    })
    expect(updateTargetLabel()).toBe('Local')
    expect(updateTargetLabel(remote.id)).toBe('Remote: devbox')

    selectConnection(remote.id)
    expect(updateTargetLabel()).toBe('Remote: devbox')
    expect(updateTargetLabel(LOCAL_CONNECTION_ID)).toBe('Local')
  })
})
