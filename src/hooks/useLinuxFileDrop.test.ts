import { renderHook, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { useLinuxFileDrop } from './useLinuxFileDrop'

const { writePathsToTerminal, processDroppedImage } = vi.hoisted(() => ({
  writePathsToTerminal: vi.fn(),
  processDroppedImage: vi.fn(),
}))

vi.mock('@/components/chat/hooks/useTerminalImageDrop', () => ({
  writePathsToTerminal,
}))
vi.mock('@/components/chat/hooks/useDragAndDropImages', () => ({
  processDroppedImage,
  processDroppedSvg: vi.fn(),
  processDroppedText: vi.fn(),
}))

type Listener = (payload: unknown) => void

/** Installs a fake MyGo runtime and returns a way to emit core events. */
function installMyGo() {
  const listeners = new Set<Listener>()
  ;(globalThis as { mygo?: unknown }).mygo = {
    call: vi.fn(),
    on: (name: string, listener: Listener) => {
      if (name === 'jean:event') listeners.add(listener)
      return () => listeners.delete(listener)
    },
  }
  return {
    listening: () => listeners.size > 0,
    emit: (event: string, payload: unknown) =>
      listeners.forEach(l => l({ event, payload })),
  }
}

describe('useLinuxFileDrop', () => {
  let terminal: HTMLElement
  let chat: HTMLElement

  beforeEach(() => {
    terminal = document.createElement('div')
    terminal.setAttribute('data-terminal-id', 'term-1')
    chat = document.createElement('div')
    chat.setAttribute('data-chat-session-id', 'session-1')
    document.body.append(terminal, chat)
    vi.stubGlobal('devicePixelRatio', 2)
  })

  afterEach(() => {
    delete (globalThis as { mygo?: unknown }).mygo
    document.body.replaceChildren()
    vi.unstubAllGlobals()
    vi.clearAllMocks()
  })

  it('finds the drop target at the payload point, in CSS pixels', async () => {
    const mygo = installMyGo()
    const elementFromPoint = vi.fn((x: number) => (x < 100 ? terminal : chat))
    document.elementFromPoint = elementFromPoint
    renderHook(() => useLinuxFileDrop())
    await waitFor(() => expect(mygo.listening()).toBe(true))

    mygo.emit('linux-file-drop', { paths: ['/tmp/a.txt'], x: 40, y: 30 })
    expect(elementFromPoint).toHaveBeenLastCalledWith(40, 30)
    expect(writePathsToTerminal).toHaveBeenCalledWith('term-1', ['/tmp/a.txt'])

    mygo.emit('linux-file-drop', { paths: ['/tmp/shot.png'], x: 150, y: 30 })
    expect(elementFromPoint).toHaveBeenLastCalledWith(150, 30)
    expect(processDroppedImage).toHaveBeenCalledWith(
      '/tmp/shot.png',
      'session-1'
    )
    expect(writePathsToTerminal).toHaveBeenCalledTimes(1)
  })

  // Without the MyGo runtime, subscribing would reject ("Native bridge
  // unavailable"), which Vitest fails as an unhandled rejection.
  it('does not subscribe in web access', async () => {
    const { unmount } = renderHook(() => useLinuxFileDrop())
    await new Promise(resolve => setTimeout(resolve, 10))
    unmount()
  })
})
