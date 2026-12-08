import { describe, expect, it, vi } from 'vitest'
import { installNativeBridge } from '@/test/native-bridge'

describe('native bridge listeners', () => {
  it('keeps a second registration of the same handler after the first unlisten', async () => {
    const bridge = installNativeBridge()
    vi.resetModules()
    const { nativeListen } = await import('./native-bridge')
    const handler = vi.fn()
    const first = await nativeListen('chat:chunk', handler)
    await nativeListen('chat:chunk', handler)
    first()
    bridge.emit('chat:chunk', 1)
    expect(handler).toHaveBeenCalledTimes(1)
    expect(handler).toHaveBeenCalledWith({ event: 'chat:chunk', payload: 1 })
  })

  it('rejects with the Go error string', async () => {
    const bridge = installNativeBridge()
    bridge.call.mockRejectedValueOnce(new Error('Unknown command: nope'))
    const { nativeInvoke } = await import('./native-bridge')
    await expect(nativeInvoke('nope')).rejects.toBe('Unknown command: nope')
  })
})
