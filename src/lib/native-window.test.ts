import { describe, expect, it, vi } from 'vitest'
import { installNativeBridge } from '@/test/native-bridge'

/** Fresh modules so native-bridge subscribes to this test's runtime. */
async function load() {
  const bridge = installNativeBridge()
  vi.resetModules()
  const nativeWindow = await import('./native-window')
  return { bridge, nativeWindow }
}

const invoked = (bridge: ReturnType<typeof installNativeBridge>) =>
  bridge.call.mock.calls.map(([, command, args]) => [command, args])

describe('native window', () => {
  it('drives the title-bar controls through the MyGo runtime', async () => {
    const { bridge, nativeWindow } = await load()
    bridge.window.isMaximized.mockResolvedValue(true)

    await nativeWindow.minimizeWindow()
    await nativeWindow.toggleMaximizeWindow()
    await nativeWindow.setWindowFullScreen(true)

    expect(bridge.window.minimize).toHaveBeenCalledOnce()
    expect(bridge.window.toggleMaximize).toHaveBeenCalledOnce()
    expect(bridge.window.setFullScreen).toHaveBeenCalledWith(true)
    await expect(nativeWindow.isWindowMaximized()).resolves.toBe(true)
  })

  it('rejects outside the desktop window', async () => {
    vi.resetModules()
    const nativeWindow = await import('./native-window')
    await expect(async () => nativeWindow.minimizeWindow()).rejects.toThrow(
      'MyGo window runtime unavailable'
    )
  })

  it('sends zoom and destroy as window commands', async () => {
    const { bridge, nativeWindow } = await load()

    await nativeWindow.setWindowZoom(1.25)
    await nativeWindow.destroyWindow()

    expect(invoked(bridge)).toEqual([
      ['window_set_zoom', { factor: 1.25 }],
      ['window_destroy', {}],
    ])
  })

  it('reports maximize and display-scale changes from the Go window', async () => {
    const { bridge, nativeWindow } = await load()
    const maximized = vi.fn()
    const scale = vi.fn()
    const stopMaximized = await nativeWindow.onWindowMaximizedChanged(maximized)
    await nativeWindow.onDisplayScaleChanged(scale)

    bridge.emit('window:maximized-changed', { maximized: true })
    bridge.emit('window:scale-changed', { scaleFactor: 2 })
    stopMaximized()
    bridge.emit('window:maximized-changed', { maximized: false })

    expect(maximized.mock.calls).toEqual([[true]])
    expect(scale.mock.calls).toEqual([[2]])
  })

  it('reports focus from the window-active state', async () => {
    const { bridge, nativeWindow } = await load()
    const focused = vi.fn()
    const stop = await nativeWindow.onWindowFocusChanged(focused)

    bridge.emitRuntime('mygo:window-active', false)
    bridge.emitRuntime('mygo:window-active', true)
    stop()
    bridge.emitRuntime('mygo:window-active', false)

    expect(focused.mock.calls).toEqual([[false], [true]])
  })

  it('guards closing while a close handler is registered', async () => {
    const { bridge, nativeWindow } = await load()
    const requested = vi.fn()

    const stop = await nativeWindow.onWindowCloseRequested(requested)
    bridge.emit('window:close-requested', null)
    stop()
    bridge.emit('window:close-requested', null)

    expect(requested).toHaveBeenCalledOnce()
    expect(invoked(bridge)).toEqual([
      ['window_set_close_guard', { enabled: true }],
      ['window_set_close_guard', { enabled: false }],
    ])
  })

  it('does not listen when the guard cannot be armed', async () => {
    const { bridge, nativeWindow } = await load()
    bridge.call.mockRejectedValueOnce(new Error('Unknown command'))
    const requested = vi.fn()

    await expect(nativeWindow.onWindowCloseRequested(requested)).rejects.toBe(
      'Unknown command'
    )
    bridge.emit('window:close-requested', null)

    expect(requested).not.toHaveBeenCalled()
  })
})
