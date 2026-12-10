/** @vitest-environment jsdom */
import { describe, it, expect, vi } from 'vitest'
import { render } from '@testing-library/react'
import { useSwipeDown } from './useSwipeDown'

function TouchProbe({
  onSwipeDown,
  paddingTop = 0,
}: {
  onSwipeDown: () => void
  paddingTop?: number
}) {
  const { containerRef } = useSwipeDown({ onSwipeDown })
  return (
    <div ref={containerRef} data-testid="swipe-target" style={{ paddingTop }} />
  )
}

function fireTouch(
  el: Element,
  type: 'touchstart' | 'touchmove' | 'touchend',
  clientY: number
) {
  const touch = { clientX: 100, clientY, identifier: 0, target: el } as unknown as Touch
  el.dispatchEvent(
    new TouchEvent(type, {
      bubbles: true,
      cancelable: true,
      touches: type === 'touchend' ? [] : [touch],
      changedTouches: [touch],
    })
  )
}

function swipe(el: Element, fromY: number) {
  fireTouch(el, 'touchstart', fromY)
  fireTouch(el, 'touchmove', fromY + 100)
  fireTouch(el, 'touchend', fromY + 100)
}

describe('useSwipeDown', () => {
  it('fires on a swipe from the top edge', () => {
    const onSwipeDown = vi.fn()
    const { getByTestId } = render(<TouchProbe onSwipeDown={onSwipeDown} />)
    swipe(getByTestId('swipe-target'), 10)
    expect(onSwipeDown).toHaveBeenCalledOnce()
  })

  it('ignores a swipe that starts below the edge', () => {
    const onSwipeDown = vi.fn()
    const { getByTestId } = render(<TouchProbe onSwipeDown={onSwipeDown} />)
    swipe(getByTestId('swipe-target'), 200)
    expect(onSwipeDown).not.toHaveBeenCalled()
  })

  it('moves the edge below the iOS safe area', () => {
    const onSwipeDown = vi.fn()
    const { getByTestId } = render(
      <TouchProbe onSwipeDown={onSwipeDown} paddingTop={59} />
    )
    // Below the status bar, where iOS lets the touch reach the page.
    swipe(getByTestId('swipe-target'), 70)
    expect(onSwipeDown).toHaveBeenCalledOnce()
  })
})
