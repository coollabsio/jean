import { expect, it, vi } from 'vitest'
import { installNativeBridge } from '@/test/native-bridge'

vi.mock('./environment', () => ({ isNativeApp: () => true }))

function stubCanvas(pngBase64: string) {
  vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue({
    drawImage: vi.fn(),
  } as unknown as CanvasRenderingContext2D)
  vi.spyOn(HTMLCanvasElement.prototype, 'toDataURL').mockReturnValue(
    `data:image/png;base64,${pngBase64}`
  )
}

it('copies remote pixels to the local native clipboard and releases the blob URL on failure', async () => {
  const bridge = installNativeBridge()
  bridge.onInvoke(command => {
    if (command === 'clipboard_write_image') throw 'clipboard denied'
  })
  const { copyImageToClipboard } = await import('./clipboard')
  vi.stubGlobal(
    'fetch',
    vi.fn().mockResolvedValue({
      ok: true,
      blob: async () => new Blob(['image']),
    })
  )
  vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:image')
  const revoke = vi
    .spyOn(URL, 'revokeObjectURL')
    .mockImplementation(() => undefined)
  vi.spyOn(window, 'Image').mockImplementation(function () {
    return {
      naturalWidth: 1,
      naturalHeight: 1,
      decode: async () => undefined,
    } as HTMLImageElement
  })
  stubCanvas('cmVtb3RlUGl4ZWxz')
  try {
    await expect(
      copyImageToClipboard('https://remote/api/files/image?token=test')
    ).rejects.toBe('clipboard denied')
    expect(bridge.call).toHaveBeenCalledWith(
      'Jean.Invoke',
      'clipboard_write_image',
      { pngBase64: 'cmVtb3RlUGl4ZWxz' }
    )
    expect(revoke).toHaveBeenCalledWith('blob:image')
  } finally {
    vi.restoreAllMocks()
    vi.unstubAllGlobals()
  }
})

it('copies a Markdown data URL without a CSP-blocked fetch', async () => {
  const bridge = installNativeBridge()
  const { copyImageToClipboard } = await import('./clipboard')
  const fetchMock = vi.fn().mockRejectedValue(new Error('CSP blocked fetch'))
  vi.stubGlobal('fetch', fetchMock)
  let decodedSrc = ''
  vi.spyOn(window, 'Image').mockImplementation(function () {
    return {
      src: '',
      naturalWidth: 1,
      naturalHeight: 1,
      async decode() {
        decodedSrc = this.src
      },
    } as HTMLImageElement
  })
  stubCanvas('Z3JlZW4=')
  try {
    const src = 'data:image/png;base64,remoteScreenshot'
    await copyImageToClipboard(src)
    expect(decodedSrc).toBe(src)
    expect(fetchMock).not.toHaveBeenCalled()
    expect(bridge.call).toHaveBeenCalledExactlyOnceWith(
      'Jean.Invoke',
      'clipboard_write_image',
      { pngBase64: 'Z3JlZW4=' }
    )
  } finally {
    vi.restoreAllMocks()
    vi.unstubAllGlobals()
  }
})

it('reads and writes text through the native clipboard commands', async () => {
  const bridge = installNativeBridge()
  bridge.onInvoke((command, args) =>
    command === 'read_clipboard_text' ? 'pasted' : args
  )
  const { copyToClipboard, readFromClipboard } = await import('./clipboard')

  await copyToClipboard('copied')
  expect(await readFromClipboard()).toBe('pasted')
  expect(bridge.call.mock.calls).toEqual([
    ['Jean.Invoke', 'write_clipboard_text', { text: 'copied' }],
    ['Jean.Invoke', 'read_clipboard_text', {}],
  ])
})
