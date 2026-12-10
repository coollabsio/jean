import { afterEach, describe, expect, it, vi } from 'vitest'
import {
  measureKeyboardInset,
  primeKeyboardForChatInput,
  takeChatInputFocusRequest,
  trackKeyboardInset,
} from './mobile-keyboard'

describe('measureKeyboardInset', () => {
  it('returns the keyboard height and ignores small differences', () => {
    expect(measureKeyboardInset(844, 508)).toBe(336)
    expect(measureKeyboardInset(844, 830)).toBe(0)
    expect(measureKeyboardInset(844, 844)).toBe(0)
  })
})

describe('trackKeyboardInset', () => {
  it('sets the inset and keyboard-open flag, and clears them on cleanup', () => {
    const vv = Object.assign(new EventTarget(), { height: 500, offsetTop: 0 })
    vi.stubGlobal('visualViewport', vv)
    vi.spyOn(window, 'innerHeight', 'get').mockReturnValue(800)
    const root = document.documentElement

    const stop = trackKeyboardInset()
    expect(root.style.getPropertyValue('--keyboard-inset')).toBe('300px')
    expect(root.hasAttribute('data-keyboard-open')).toBe(true)

    vv.height = 800
    vv.dispatchEvent(new Event('resize'))
    expect(root.style.getPropertyValue('--keyboard-inset')).toBe('0px')
    expect(root.hasAttribute('data-keyboard-open')).toBe(false)

    stop()
    expect(root.style.getPropertyValue('--keyboard-inset')).toBe('')
    vi.unstubAllGlobals()
    vi.restoreAllMocks()
  })
})

describe('primeKeyboardForChatInput', () => {
  afterEach(() => {
    takeChatInputFocusRequest()
    ;(document.activeElement as HTMLElement | null)?.blur()
  })

  it('focuses a hidden input and asks the next chat input to focus once', () => {
    primeKeyboardForChatInput()
    const proxy = document.activeElement as HTMLElement
    expect(proxy.tagName).toBe('TEXTAREA')
    expect(takeChatInputFocusRequest()).toBe(true)
    expect(takeChatInputFocusRequest()).toBe(false)

    // Focus moving to the real input removes the hidden one.
    const input = document.createElement('textarea')
    document.body.appendChild(input)
    input.focus()
    expect(proxy.isConnected).toBe(false)
    input.remove()
  })
})
