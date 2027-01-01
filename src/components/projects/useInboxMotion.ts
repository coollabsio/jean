import { useLayoutEffect, useRef } from 'react'

export function useInboxMotion(order: string) {
  const scroller = useRef<HTMLDivElement>(null)
  const positions = useRef(new Map<HTMLElement, number>())

  useLayoutEffect(() => {
    const root = scroller.current
    if (
      !root ||
      window.matchMedia('(prefers-reduced-motion: reduce)').matches
    ) {
      positions.current.clear()
      return
    }

    // Measure in scroll content coordinates so scrolling never counts as a move.
    const origin = root.getBoundingClientRect().top - root.scrollTop
    const previous = positions.current
    const next = new Map<HTMLElement, number>()
    for (const item of root.querySelectorAll<HTMLElement>(
      '[data-inbox-item]'
    )) {
      next.set(item, item.getBoundingClientRect().top - origin)
    }
    positions.current = next
    if (!previous.size) return

    const animations: Animation[] = []
    for (const [item, top] of next) {
      const before = previous.get(item)
      if (before === top) continue
      // React remounts rows that change sections. Reveal them after the gap
      // opens instead of moving them across unrelated sessions.
      const frames =
        before === undefined
          ? [{ opacity: 0 }, { opacity: 0, offset: 0.4 }, { opacity: 1 }]
          : [
              { transform: `translateY(${before - top}px)` },
              { transform: 'none' },
            ]
      animations.push(
        item.animate(frames, { duration: 180, easing: 'ease-out' })
      )
    }
    return () => {
      for (const animation of animations) animation.cancel()
    }
  }, [order])

  return scroller
}
