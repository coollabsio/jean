import { afterEach, describe, expect, it, vi } from 'vitest'
import { installNativeBridge } from '@/test/native-bridge'
import {
  canOpenInEditor,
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

describe('environment detection', () => {
  afterEach(() => {
    delete (globalThis as { mygo?: unknown }).mygo
    setWsConnected(false)
    setWebAccessEnabled(false)
    setNativeOpenAllowed(false)
    setWebAccessServerName(null)
    selectConnection(LOCAL_CONNECTION_ID)
    vi.unstubAllGlobals()
  })

  it('opens no editor, terminal or file manager in the phone app', () => {
    installNativeBridge()
    vi.stubGlobal('navigator', { userAgent: 'Mozilla/5.0 JeanMobile/1.0' })

    expect(isLocalBackend()).toBe(true)
    expect(canOpenNativeApps()).toBe(false)
    expect(canOpenInEditor()).toBe(false)
    expect(canOpenInTerminal()).toBe(false)
    expect(canOpenInFinder()).toBe(false)
  })

  it('uses the configured Web Access server name', () => {
    setWebAccessServerName('Dev Server')

    expect(webAccessServerLabel()).toBe('Dev Server')
  })

  it('does not treat a native bridge without call as native', () => {
    ;(globalThis as { mygo?: unknown }).mygo = {}

    expect(isNativeApp()).toBe(false)
    expect(hasBackend()).toBe(false)
  })

  it('treats a native bridge with call as native', () => {
    installNativeBridge()

    expect(isNativeApp()).toBe(true)
    expect(isLocalBackend()).toBe(true)
    expect(hasBackend()).toBe(true)
  })

  it('treats a native shell on a remote connection as non-local backend', () => {
    installNativeBridge()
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
    installNativeBridge()

    expect(canOpenInFinder()).toBe(true)
    expect(canOpenInFinder('local')).toBe(true)
    expect(canOpenInFinder('remote-1')).toBe(false)
  })

  it('prefers host-native open over local ssh:// remap when remote allows it', () => {
    installNativeBridge()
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

  it('labels updates with the Jean instance they run on', () => {
    setWebAccessServerName('Dev Server')
    expect(updateTargetLabel()).toBe('Remote: Dev Server')

    installNativeBridge()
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
