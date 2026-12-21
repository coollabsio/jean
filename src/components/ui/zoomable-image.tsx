import {
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type PointerEvent,
  type ReactNode,
} from 'react'
import { cn } from '@/lib/utils'

const MAX_SCALE = 5
const DOUBLE_TAP_SCALE = 2.5
const DOUBLE_TAP_MS = 300
/** Horizontal drag distance (px) at scale 1 that changes the slide. */
const SWIPE_THRESHOLD = 60

interface Point {
  x: number
  y: number
}

interface View {
  scale: number
  x: number
  y: number
}

interface Size {
  width: number
  height: number
}

const IDENTITY: View = { scale: 1, x: 0, y: 0 }

function distance(a: Point, b: Point): number {
  return Math.hypot(a.x - b.x, a.y - b.y)
}

function midpoint(a: Point, b: Point): Point {
  return { x: (a.x + b.x) / 2, y: (a.y + b.y) / 2 }
}

/**
 * Shown size of the content at scale 1. An image with `object-contain` can be
 * smaller than its box, so it is fitted from its natural size. `null` when
 * there is nothing laid out to measure.
 */
function contentSize(content: HTMLElement | null): Size | null {
  // Only measure the active slide when the gallery has neighbors mounted.
  const active =
    content?.querySelector(':scope > [aria-hidden="false"]') ?? content
  const target = active?.querySelector('img') ?? active?.firstElementChild
  if (!target || !(target instanceof HTMLElement)) return null
  const { offsetWidth: width, offsetHeight: height } = target
  if (width <= 0 || height <= 0) return null
  if (target instanceof HTMLImageElement && target.naturalWidth > 0) {
    const fit = Math.min(
      width / target.naturalWidth,
      height / target.naturalHeight
    )
    return {
      width: target.naturalWidth * fit,
      height: target.naturalHeight * fit,
    }
  }
  return { width, height }
}

/** Keep zoomed content covering the stage: it cannot be dragged out of it. */
export function clampView(view: View, stage: Size, content: Size): View {
  const limit = (stageSide: number, contentSide: number) =>
    Math.max(0, (contentSide * view.scale - stageSide) / 2)
  const maxX = limit(stage.width, content.width)
  const maxY = limit(stage.height, content.height)
  return {
    scale: view.scale,
    x: Math.min(maxX, Math.max(-maxX, view.x)),
    y: Math.min(maxY, Math.max(-maxY, view.y)),
  }
}

/**
 * Pinch-zoom, drag-pan, and double-tap/double-click zoom for its children.
 * The page viewport disables browser zoom, so images need their own.
 * With `onSwipe`, a horizontal drag at scale 1 moves the content with the
 * finger and calls `onSwipe(1)` (next) or `onSwipe(-1)` (previous) on release.
 * With `onTap`, a single tap (no second tap follows) calls it.
 * Zoomed content is clipped by this container and cannot be panned out of it.
 */
export function ZoomableImage({
  children,
  className,
  slideKey,
  onSwipe,
  onTap,
}: {
  children: ReactNode
  className?: string
  slideKey?: number
  onSwipe?: (direction: 1 | -1) => void
  onTap?: () => void
}) {
  const [view, setView] = useState<View>(IDENTITY)
  const [dragging, setDragging] = useState(false)
  const viewRef = useRef(view)
  const pointers = useRef(new Map<number, Point>())
  const gesture = useRef<{
    start: View
    origin: Point
    spread: number
  } | null>(null)
  const tap = useRef({ downAt: 0, moved: false, lastTapAt: -Infinity })
  const tapTimer = useRef<ReturnType<typeof setTimeout> | null>(null)
  const contentRef = useRef<HTMLDivElement>(null)

  useEffect(
    () => () => {
      if (tapTimer.current) clearTimeout(tapTimer.current)
    },
    []
  )

  const cancelTap = () => {
    if (tapTimer.current) clearTimeout(tapTimer.current)
    tapTimer.current = null
  }

  const apply = (next: View, stage?: HTMLElement) => {
    const content = stage ? contentSize(contentRef.current) : null
    const rect = stage?.getBoundingClientRect()
    const clamped =
      content && rect && next.scale > 1
        ? clampView(next, { width: rect.width, height: rect.height }, content)
        : next
    viewRef.current = clamped
    setView(clamped)
  }

  // A gallery keeps this stage mounted so adjacent images can slide together.
  useLayoutEffect(() => {
    cancelTap()
    tap.current.lastTapAt = -Infinity
    pointers.current.clear()
    gesture.current = null
    setDragging(false)
    viewRef.current = IDENTITY
    setView(IDENTITY)
  }, [slideKey])

  /** Pointer position relative to the container center. */
  const local = (event: PointerEvent<HTMLDivElement>): Point => {
    const rect = event.currentTarget.getBoundingClientRect()
    return {
      x: event.clientX - rect.left - rect.width / 2,
      y: event.clientY - rect.top - rect.height / 2,
    }
  }

  /** Restart the gesture from the current view and active pointers. */
  const beginGesture = () => {
    const [a, b] = [...pointers.current.values()]
    if (!a) {
      gesture.current = null
      return
    }
    gesture.current = {
      start: viewRef.current,
      origin: b ? midpoint(a, b) : a,
      spread: b ? distance(a, b) : 0,
    }
  }

  const handlePointerDown = (event: PointerEvent<HTMLDivElement>) => {
    // Touch pointers are already bound to their target. Capturing them here
    // would hide pointerup from the context menu's long-press timer.
    if (event.pointerType === 'mouse') {
      event.currentTarget.setPointerCapture?.(event.pointerId)
    }
    pointers.current.set(event.pointerId, local(event))
    cancelTap()
    if (pointers.current.size === 1) {
      tap.current.downAt = event.timeStamp
      tap.current.moved = false
      setDragging(true)
    } else {
      tap.current.moved = true
    }
    beginGesture()
  }

  const handlePointerMove = (event: PointerEvent<HTMLDivElement>) => {
    if (!pointers.current.has(event.pointerId) || !gesture.current) return
    pointers.current.set(event.pointerId, local(event))
    const { start, origin, spread } = gesture.current
    const [a, b] = [...pointers.current.values()]
    if (!a) return

    if (b && spread > 0) {
      const center = midpoint(a, b)
      const scale = Math.min(
        MAX_SCALE,
        Math.max(1, start.scale * (distance(a, b) / spread))
      )
      const ratio = scale / start.scale
      // Keep the content point under the fingers fixed while zooming.
      apply(
        {
          scale,
          x: center.x - (origin.x - start.x) * ratio,
          y: center.y - (origin.y - start.y) * ratio,
        },
        event.currentTarget
      )
      return
    }

    const dx = a.x - origin.x
    const dy = a.y - origin.y
    if (Math.hypot(dx, dy) > 8) tap.current.moved = true
    if (start.scale > 1) {
      apply({ ...start, x: start.x + dx, y: start.y + dy }, event.currentTarget)
    } else if (onSwipe) {
      apply({ scale: 1, x: dx, y: 0 })
    }
  }

  const handlePointerUp = (event: PointerEvent<HTMLDivElement>) => {
    if (!pointers.current.delete(event.pointerId)) return
    const { scale, x, y } = viewRef.current
    if (pointers.current.size === 0) {
      setDragging(false)
      const isTap =
        !tap.current.moved &&
        event.timeStamp - tap.current.downAt < DOUBLE_TAP_MS
      if (isTap && event.timeStamp - tap.current.lastTapAt < DOUBLE_TAP_MS) {
        tap.current.lastTapAt = -Infinity
        if (scale > 1) {
          apply(IDENTITY)
        } else {
          const point = local(event)
          apply(
            {
              scale: DOUBLE_TAP_SCALE,
              x: point.x - point.x * DOUBLE_TAP_SCALE,
              y: point.y - point.y * DOUBLE_TAP_SCALE,
            },
            event.currentTarget
          )
        }
      } else {
        tap.current.lastTapAt = isTap ? event.timeStamp : -Infinity
        if (isTap && onTap) {
          // Wait: a second tap within the window is a double tap instead.
          tapTimer.current = setTimeout(() => {
            tapTimer.current = null
            onTap()
          }, DOUBLE_TAP_MS)
        }
        if (scale <= 1 && onSwipe && Math.abs(x) >= SWIPE_THRESHOLD) {
          onSwipe(x < 0 ? 1 : -1)
        } else if (scale <= 1 && (x !== 0 || y !== 0)) {
          apply(IDENTITY)
        }
      }
    }
    beginGesture()
  }

  return (
    <div
      data-testid="zoomable-image"
      className={cn(
        'flex touch-none select-none items-center justify-center overflow-hidden',
        view.scale > 1 ? 'cursor-grab' : 'cursor-zoom-in',
        className
      )}
      onPointerDown={handlePointerDown}
      onPointerMove={handlePointerMove}
      onPointerUp={handlePointerUp}
      onPointerCancel={handlePointerUp}
      onDragStart={event => event.preventDefault()}
    >
      <div
        ref={contentRef}
        className={cn(
          'relative flex size-full items-center justify-center',
          !dragging && 'transition-transform duration-200 ease-out'
        )}
        style={{
          transform: `translate(${view.x}px, ${view.y}px) scale(${view.scale})`,
        }}
      >
        {children}
      </div>
    </div>
  )
}
