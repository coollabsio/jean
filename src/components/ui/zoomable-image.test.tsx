import { describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen } from '@testing-library/react'
import { ZoomableImage } from './zoomable-image'

// Container is 200x200 at the origin, so its center is (100, 100).
function setup(onSwipe?: (direction: 1 | -1) => void, onTap?: () => void) {
  render(
    <ZoomableImage onSwipe={onSwipe} onTap={onTap}>
      <img src="shot.png" alt="shot" />
    </ZoomableImage>
  )
  const container = screen.getByTestId('zoomable-image')
  container.getBoundingClientRect = () =>
    ({ left: 0, top: 0, width: 200, height: 200 }) as DOMRect
  const content = container.firstElementChild as HTMLElement
  return { container, transform: () => content.style.transform }
}

function pointer(
  type: 'pointerDown' | 'pointerMove' | 'pointerUp',
  el: HTMLElement,
  pointerId: number,
  clientX: number,
  clientY: number,
  timeStamp = 0
) {
  const event = new Event(type.toLowerCase(), {
    bubbles: true,
  })
  Object.assign(event, { pointerId, clientX, clientY, pointerType: 'touch' })
  Object.defineProperty(event, 'timeStamp', { value: timeStamp })
  fireEvent(el, event)
}

describe('ZoomableImage', () => {
  it('zooms around the pinch center and resets when pinched back out', () => {
    const { container, transform } = setup()

    pointer('pointerDown', container, 1, 90, 100)
    pointer('pointerDown', container, 2, 110, 100)
    pointer('pointerMove', container, 1, 80, 100)
    pointer('pointerMove', container, 2, 120, 100)
    expect(transform()).toBe('translate(0px, 0px) scale(2)')

    pointer('pointerMove', container, 1, 95, 100)
    pointer('pointerMove', container, 2, 105, 100)
    pointer('pointerUp', container, 1, 95, 100)
    pointer('pointerUp', container, 2, 105, 100)
    expect(transform()).toBe('translate(0px, 0px) scale(1)')
  })

  it('pans with one finger only while zoomed', () => {
    const { container, transform } = setup()

    pointer('pointerDown', container, 1, 100, 100)
    pointer('pointerMove', container, 1, 150, 100)
    pointer('pointerUp', container, 1, 150, 100)
    expect(transform()).toBe('translate(0px, 0px) scale(1)')

    pointer('pointerDown', container, 1, 90, 100)
    pointer('pointerDown', container, 2, 110, 100)
    pointer('pointerMove', container, 2, 130, 100)
    pointer('pointerUp', container, 2, 130, 100)
    // The content point under the fingers follows their midpoint (0 → 10px).
    expect(transform()).toBe('translate(10px, 0px) scale(2)')

    pointer('pointerMove', container, 1, 100, 120)
    pointer('pointerUp', container, 1, 100, 120)
    expect(transform()).toBe('translate(20px, 20px) scale(2)')
  })

  it('toggles zoom on double tap', () => {
    const { container, transform } = setup()

    pointer('pointerDown', container, 1, 150, 100, 0)
    pointer('pointerUp', container, 1, 150, 100, 50)
    pointer('pointerDown', container, 1, 150, 100, 150)
    pointer('pointerUp', container, 1, 150, 100, 200)
    // Tap point (50px right of center) stays fixed: 50 - 50 * 2.5 = -75.
    expect(transform()).toBe('translate(-75px, 0px) scale(2.5)')

    pointer('pointerDown', container, 1, 150, 100, 1000)
    pointer('pointerUp', container, 1, 150, 100, 1050)
    pointer('pointerDown', container, 1, 150, 100, 1150)
    pointer('pointerUp', container, 1, 150, 100, 1200)
    expect(transform()).toBe('translate(0px, 0px) scale(1)')
  })

  it('follows a horizontal drag and swipes to the next or previous slide', () => {
    const onSwipe = vi.fn()
    const { container, transform } = setup(onSwipe)

    pointer('pointerDown', container, 1, 150, 100)
    pointer('pointerMove', container, 1, 60, 120)
    expect(transform()).toBe('translate(-90px, 0px) scale(1)')
    pointer('pointerUp', container, 1, 60, 120)
    expect(onSwipe).toHaveBeenLastCalledWith(1)

    pointer('pointerDown', container, 1, 50, 100, 1000)
    pointer('pointerMove', container, 1, 150, 100, 1100)
    pointer('pointerUp', container, 1, 150, 100, 1100)
    expect(onSwipe).toHaveBeenLastCalledWith(-1)
  })

  it('snaps back on a short drag without swiping', () => {
    const onSwipe = vi.fn()
    const { container, transform } = setup(onSwipe)

    pointer('pointerDown', container, 1, 100, 100)
    pointer('pointerMove', container, 1, 70, 100)
    pointer('pointerUp', container, 1, 70, 100)
    expect(onSwipe).not.toHaveBeenCalled()
    expect(transform()).toBe('translate(0px, 0px) scale(1)')
  })

  it('keeps zoomed content inside the stage while panning', () => {
    const { container, transform } = setup()
    // The shown image is 200x100 in the 200x200 stage.
    const img = screen.getByAltText('shot')
    Object.defineProperty(img, 'offsetWidth', { value: 200 })
    Object.defineProperty(img, 'offsetHeight', { value: 100 })

    pointer('pointerDown', container, 1, 150, 100, 0)
    pointer('pointerUp', container, 1, 150, 100, 50)
    pointer('pointerDown', container, 1, 150, 100, 150)
    pointer('pointerUp', container, 1, 150, 100, 200)
    expect(transform()).toBe('translate(-75px, 0px) scale(2.5)')

    // At 2.5x the image is 500x250: it can move 150px sideways, 25px up/down.
    pointer('pointerDown', container, 1, 100, 100, 1000)
    pointer('pointerMove', container, 1, -400, 300, 1100)
    pointer('pointerUp', container, 1, -400, 300, 1100)
    expect(transform()).toBe('translate(-150px, 25px) scale(2.5)')
  })

  it('reports a single tap, but not a double tap', () => {
    vi.useFakeTimers()
    const onTap = vi.fn()
    const { container } = setup(undefined, onTap)

    pointer('pointerDown', container, 1, 100, 100, 0)
    pointer('pointerUp', container, 1, 100, 100, 50)
    vi.advanceTimersByTime(300)
    expect(onTap).toHaveBeenCalledTimes(1)

    pointer('pointerDown', container, 1, 100, 100, 1000)
    pointer('pointerUp', container, 1, 100, 100, 1050)
    pointer('pointerDown', container, 1, 100, 100, 1150)
    pointer('pointerUp', container, 1, 100, 100, 1200)
    vi.advanceTimersByTime(300)
    expect(onTap).toHaveBeenCalledTimes(1)
    vi.useRealTimers()
  })
})
