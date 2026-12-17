import {
  useCallback,
  useEffect,
  useEffectEvent,
  useLayoutEffect,
  useRef,
  useState,
} from 'react'
import type { RefObject } from 'react'
import type { MessageListHandle } from '../message-list-handle'
import type { ChatMessage } from '@/types/chat'
import { useIsMobile } from '@/hooks/use-mobile'
import {
  getDefaultVisibleCount,
  getSessionScrollState,
  saveSessionScrollState,
  updateSessionScrollState,
} from '../session-scroll-state'

interface UseScrollManagementOptions {
  /** Messages array for finding findings index */
  messages: ChatMessage[] | undefined
  /** Ref to virtualized list for scrolling to specific message index */
  virtualizedListRef: RefObject<MessageListHandle | null>
  /**
   * Session whose transcript is currently displayed (deferred session id).
   * Used as the key for per-session scroll restoration (issue #594).
   */
  activeSessionId: string | null | undefined
  /**
   * False while the message list is unmounted (session switch loading
   * placeholder, initial load). Prevents saving a zero scrollTop from the
   * short "Loading..." content over a real snapshot.
   */
  contentReady?: boolean
  /** Whether a message is currently being streamed — enables ResizeObserver auto-scroll */
  isSending?: boolean
}

interface UseScrollManagementReturn {
  /** Ref for ScrollArea viewport */
  scrollViewportRef: RefObject<HTMLDivElement | null>
  /** Whether user is at bottom of scroll */
  isAtBottom: boolean
  /** Whether findings are visible in viewport */
  areFindingsVisible: boolean
  /** Scroll to bottom with auto-scroll flag. Pass `true` for instant (no animation). */
  scrollToBottom: (instant?: boolean) => void
  /** Mark scroll state as "at bottom" without performing any physical scroll. */
  markAtBottom: () => void
  /** Scroll to findings element */
  scrollToFindings: () => void
  /** Handler for onScroll event */
  handleScroll: (e: React.UIEvent<HTMLDivElement>) => void
  /** Callback when scroll-to-bottom is handled */
  handleScrollToBottomHandled: () => void
  /** Begin a user-initiated keyboard scroll: cancels auto-scroll, blocks handleScroll updates */
  beginKeyboardScroll: () => void
  /** End a user-initiated keyboard scroll: unblocks handleScroll updates */
  endKeyboardScroll: () => void
  /** Stop following the tail before a programmatic scroll away from bottom */
  stopFollowingTail: () => void
}

const SCROLL_EPSILON_PX = 2
/**
 * iOS WebKit ignores a scrollTop write during momentum scrolling (WebKit bug
 * 187449), so the view would stay near the top and load page after page.
 * Hiding overflow for one frame stops the momentum and lets the write apply.
 */
function setScrollTopStoppingMomentum(viewport: HTMLElement, top: number) {
  if (viewport.style.overflowY !== 'hidden') {
    const previous = viewport.style.overflowY
    viewport.style.overflowY = 'hidden'
    requestAnimationFrame(() => {
      viewport.style.overflowY = previous
    })
  }
  viewport.scrollTop = top
}

/** Cap deferred non-tail restores so an unreachable scrollTop cannot latch forever. */
const MAX_PENDING_RESTORE_ATTEMPTS = 20
/** Re-check a still-pending restore when ResizeObserver goes quiet (history trim, etc.). */
const PENDING_RESTORE_RETRY_MS = 50
/**
 * After a run ends, WebKit can report a stale, clamped scroll position some
 * frames after the tail was pinned. Treat scroll-ups in this window as layout.
 */
const RUN_END_SETTLE_MS = 500

function hasScrollableOverflow(viewport: HTMLDivElement) {
  return viewport.scrollHeight - viewport.clientHeight > SCROLL_EPSILON_PX
}

function isViewportAtBottom(viewport: HTMLDivElement) {
  if (!hasScrollableOverflow(viewport)) {
    return true
  }

  return (
    viewport.scrollHeight - viewport.scrollTop - viewport.clientHeight <
    SCROLL_EPSILON_PX
  )
}

/**
 * True when an upward wheel will scroll a nested element (code block, tool
 * output) instead of the chat viewport. The browser only chains the scroll to
 * the viewport once the inner element reaches its top.
 */
function nestedScrollerConsumesWheelUp(
  target: EventTarget | null,
  viewport: HTMLDivElement
) {
  let el = target instanceof Element ? target : null
  while (el && el !== viewport) {
    if (el instanceof HTMLElement && el.scrollTop > 0) {
      const { overflowY } = getComputedStyle(el)
      if (
        (overflowY === 'auto' || overflowY === 'scroll') &&
        el.scrollHeight > el.clientHeight
      ) {
        return true
      }
    }
    el = el.parentElement
  }
  return false
}

function scrollToTail(viewport: HTMLDivElement) {
  viewport.scrollTop = viewport.scrollHeight
}

export function useScrollManagement({
  messages,
  virtualizedListRef,
  activeSessionId,
  contentReady = true,
  isSending,
}: UseScrollManagementOptions): UseScrollManagementReturn {
  const isMobile = useIsMobile()
  const scrollViewportRef = useRef<HTMLDivElement>(null)

  // State for tracking if user is at the bottom of scroll area
  const [isAtBottom, setIsAtBottom] = useState(true)
  // Ref to track scroll position without re-renders (for auto-scroll logic)
  const isAtBottomRef = useRef(true)
  // Ref to track if we're currently auto-scrolling (to avoid race conditions)
  const isAutoScrollingRef = useRef(false)
  // Explicit "follow live tail" state. This is intentionally separate from
  // isAtBottom because some auto-scroll modes (for example desktop plan
  // pinning) can leave the viewport away from the physical bottom while the
  // user still wants the stream to be followed. Once the user scrolls away,
  // streaming must not fight them until they intentionally return to bottom.
  const isFollowingTailRef = useRef(true)
  // State for tracking if findings are visible in viewport
  const [areFindingsVisible, setAreFindingsVisible] = useState(true)
  // Ref for scroll timeout cleanup
  const scrollTimeoutRef = useRef<ReturnType<typeof setTimeout> | null>(null)
  // Cooldown: when user scrolls up, block handleScroll from re-setting isAtBottom for a short period
  const userScrollUpUntilRef = useRef(0)
  const lastScrollTopRef = useRef(0)
  // scrollHeight at the last scroll event. A scrollTop drop that comes with a
  // height change is layout (clamp on shrink, reflow), not the user.
  const lastScrollHeightRef = useRef(0)
  // Until this time, a scroll away from the tail that the user did not start
  // re-pins the tail (see RUN_END_SETTLE_MS).
  const runEndSettleUntilRef = useRef(0)
  const touchStartYRef = useRef<number | null>(null)
  // True while a pointer is down on the viewport (scrollbar drag, text
  // selection). Only then can a scroll-up without wheel, touch, or key events
  // come from the user.
  const isPointerDownRef = useRef(false)
  // Last known good scroll snapshot for the displayed session. Updated on every
  // real scroll; used when leaving a session so Loading placeholders cannot
  // overwrite a real position with scrollTop=0.
  const lastKnownScrollRef = useRef({
    sessionId: activeSessionId ?? '',
    scrollTop: 0,
    isFollowingTail: true,
  })
  const prevSessionIdRef = useRef<string | null | undefined>(activeSessionId)
  // When true, the next content-ready layout pass should apply a saved
  // non-tail scrollTop instead of pinning to the bottom.
  const pendingRestoreRef = useRef(false)
  // Bounds deferred restores so an unreachable scrollTop cannot latch forever
  // and permanently disable tail-following (PR #605 review).
  const pendingRestoreAttemptsRef = useRef(0)
  const pendingRestoreRetryTimerRef = useRef<ReturnType<
    typeof setTimeout
  > | null>(null)
  // Viewport geometry from the last scroll event or resize callback. A commit
  // that prepends older history reads it to keep the visible messages in place.
  const lastLayoutRef = useRef({ scrollTop: 0, scrollHeight: 0 })
  const recordLayout = useCallback((viewport: HTMLDivElement) => {
    lastLayoutRef.current = {
      scrollTop: viewport.scrollTop,
      scrollHeight: viewport.scrollHeight,
    }
  }, [])

  const clearPendingRestoreRetry = useCallback(() => {
    if (pendingRestoreRetryTimerRef.current != null) {
      clearTimeout(pendingRestoreRetryTimerRef.current)
      pendingRestoreRetryTimerRef.current = null
    }
  }, [])

  const persistCurrentSessionScroll = useCallback(
    (sessionId: string | null | undefined) => {
      if (!sessionId) return
      const known = lastKnownScrollRef.current
      // Prefer the ref that was continuously updated while this session was
      // displayed; fall back to whatever is already cached.
      if (known.sessionId === sessionId) {
        saveSessionScrollState(sessionId, {
          scrollTop: known.scrollTop,
          isFollowingTail: known.isFollowingTail,
          visibleCount:
            getSessionScrollState(sessionId)?.visibleCount ??
            getDefaultVisibleCount(),
        })
      }
    },
    []
  )

  const rememberScroll = useCallback(
    (scrollTop: number, isFollowingTail: boolean) => {
      const sessionId = activeSessionId
      // Skip while the list is unmounted (Loading placeholder) so we don't
      // overwrite a real snapshot with a collapsed scrollTop.
      if (!sessionId || !contentReady) return
      lastKnownScrollRef.current = {
        sessionId,
        scrollTop,
        isFollowingTail,
      }
      updateSessionScrollState(sessionId, { scrollTop, isFollowingTail })
    },
    [activeSessionId, contentReady]
  )

  // Derive the floating Bottom action from the real viewport edge.
  const syncIsAtBottom = useCallback((viewport: HTMLDivElement) => {
    const atBottom = isViewportAtBottom(viewport)
    isAtBottomRef.current = atBottom
    setIsAtBottom(prev => (prev === atBottom ? prev : atBottom))
  }, [])

  const stopFollowingTail = useCallback(() => {
    if (scrollTimeoutRef.current) {
      clearTimeout(scrollTimeoutRef.current)
      scrollTimeoutRef.current = null
    }
    isAutoScrollingRef.current = false
    isFollowingTailRef.current = false
    userScrollUpUntilRef.current = Date.now() + 1000
    const viewport = scrollViewportRef.current
    // Do not assume the viewport moved: an upward wheel can be swallowed
    // (overscroll, nested scroller) and fire no scroll event to correct a
    // forced "away" state. handleScroll updates this once it really moves.
    if (viewport) {
      syncIsAtBottom(viewport)
    } else {
      isAtBottomRef.current = false
      setIsAtBottom(false)
    }
    rememberScroll(
      viewport?.scrollTop ?? lastKnownScrollRef.current.scrollTop,
      false
    )
  }, [rememberScroll, syncIsAtBottom])

  // Cleanup scroll timeout on unmount
  useEffect(() => {
    return () => {
      if (scrollTimeoutRef.current) {
        clearTimeout(scrollTimeoutRef.current)
      }
    }
  }, [])

  // [Tier 1] IntersectionObserver for findings visibility.
  // Replaces per-scroll getBoundingClientRect() calls with an observer that
  // only fires on visibility boundary crossings.
  useEffect(() => {
    const viewport = scrollViewportRef.current
    if (!viewport) return

    let currentTarget: Element | null = null
    let disposed = false

    const intersectionObs = new IntersectionObserver(
      entries => {
        if (disposed) return
        for (const entry of entries) {
          setAreFindingsVisible(entry.isIntersecting)
        }
      },
      { root: viewport, threshold: 0 }
    )

    const mutationObs = new MutationObserver(() => {
      if (disposed) return
      const el = viewport.querySelector('[data-review-findings="unfixed"]')
      if (el === currentTarget) return
      if (currentTarget) intersectionObs.unobserve(currentTarget)
      currentTarget = el
      if (el) {
        intersectionObs.observe(el)
      } else {
        // No findings element → treat as visible (hides "scroll to findings" button)
        setAreFindingsVisible(true)
      }
    })

    // Initial check + re-check when DOM changes (findings may appear/disappear)
    mutationObs.observe(viewport, {
      childList: true,
      subtree: true,
      attributes: true,
      attributeFilter: ['data-review-findings'],
    })
    // Seed current findings target (MutationObserver does not fire for existing DOM)
    const initialEl = viewport.querySelector('[data-review-findings="unfixed"]')
    if (initialEl) {
      currentTarget = initialEl
      intersectionObs.observe(initialEl)
    } else {
      setAreFindingsVisible(true)
    }

    return () => {
      disposed = true
      intersectionObs.disconnect()
      mutationObs.disconnect()
      currentTarget = null
    }
  }, [])

  // Detect user scrolling up during auto-scroll and break the lock
  useEffect(() => {
    const viewport = scrollViewportRef.current
    if (!viewport) return

    const handleWheel = (e: WheelEvent) => {
      // Horizontal swipes (code blocks, tables) carry small vertical jitter,
      // and a nested scroller can consume an upward wheel. Neither moves the
      // viewport, so they must not mark the chat as scrolled away; real
      // viewport scrolls are still detected by handleScroll.
      if (Math.abs(e.deltaX) > Math.abs(e.deltaY)) return
      if (e.deltaY < 0 && nestedScrollerConsumesWheelUp(e.target, viewport)) {
        return
      }

      if (e.deltaY < 0) {
        // User scrolling up — cancel auto-scroll and block re-activation for 1s
        if (scrollTimeoutRef.current) {
          clearTimeout(scrollTimeoutRef.current)
          scrollTimeoutRef.current = null
        }
        isAutoScrollingRef.current = false

        // Trackpads can emit upward wheel events even when the chat content
        // does not overflow. In that case no real scroll-away happened, so keep
        // the viewport logically pinned to the bottom and avoid showing the
        // floating "Bottom" button.
        if (!hasScrollableOverflow(viewport)) {
          userScrollUpUntilRef.current = 0
          isFollowingTailRef.current = true
          isAtBottomRef.current = true
          setIsAtBottom(prev => (prev ? prev : true))
          return
        }

        stopFollowingTail()
      } else if (e.deltaY > 0) {
        // User scrolling down — clear cooldown so bottom detection works
        userScrollUpUntilRef.current = 0
        if (isViewportAtBottom(viewport)) {
          isFollowingTailRef.current = true
        }
      }
    }

    viewport.addEventListener('wheel', handleWheel, { passive: true })
    return () => viewport.removeEventListener('wheel', handleWheel)
  }, [stopFollowingTail])

  // Touch scrolling does not emit wheel events. Disable follow mode when the
  // gesture moves content upward (finger moves down), and resume only when the
  // actual scroll position reaches bottom.
  useEffect(() => {
    const viewport = scrollViewportRef.current
    if (!viewport) return

    const handleTouchStart = (e: TouchEvent) => {
      touchStartYRef.current = e.touches[0]?.clientY ?? null
    }

    const handleTouchMove = (e: TouchEvent) => {
      if (!hasScrollableOverflow(viewport)) return
      const startY = touchStartYRef.current
      const currentY = e.touches[0]?.clientY
      if (startY == null || currentY == null) return

      // Finger moving down scrolls the content upward / toward older messages.
      if (currentY - startY > 4) {
        stopFollowingTail()
      }
    }

    const handleTouchEnd = () => {
      touchStartYRef.current = null
      if (isViewportAtBottom(viewport)) {
        userScrollUpUntilRef.current = 0
        isFollowingTailRef.current = true
      }
    }

    viewport.addEventListener('touchstart', handleTouchStart, { passive: true })
    viewport.addEventListener('touchmove', handleTouchMove, { passive: true })
    viewport.addEventListener('touchend', handleTouchEnd, { passive: true })
    viewport.addEventListener('touchcancel', handleTouchEnd, { passive: true })
    return () => {
      viewport.removeEventListener('touchstart', handleTouchStart)
      viewport.removeEventListener('touchmove', handleTouchMove)
      viewport.removeEventListener('touchend', handleTouchEnd)
      viewport.removeEventListener('touchcancel', handleTouchEnd)
    }
  }, [stopFollowingTail])

  // Scrollbar drags and keyboard scrolls of the focused viewport emit no wheel
  // or touch events. Track the pointer so handleScroll can tell a drag from a
  // layout scroll, and stop following the tail on upward scroll keys.
  useEffect(() => {
    const viewport = scrollViewportRef.current
    if (!viewport) return

    const handlePointerDown = () => {
      isPointerDownRef.current = true
    }
    const handlePointerUp = () => {
      isPointerDownRef.current = false
    }
    const handleKeyDown = (e: KeyboardEvent) => {
      const target = e.target
      if (
        target instanceof HTMLElement &&
        target.closest('input, textarea, select, [contenteditable="true"]')
      ) {
        return
      }
      const scrollsUp =
        e.key === 'ArrowUp' ||
        e.key === 'PageUp' ||
        e.key === 'Home' ||
        (e.key === ' ' && e.shiftKey)
      if (scrollsUp && hasScrollableOverflow(viewport)) stopFollowingTail()
    }

    viewport.addEventListener('pointerdown', handlePointerDown)
    viewport.addEventListener('keydown', handleKeyDown)
    window.addEventListener('pointerup', handlePointerUp)
    window.addEventListener('pointercancel', handlePointerUp)
    return () => {
      viewport.removeEventListener('pointerdown', handlePointerDown)
      viewport.removeEventListener('keydown', handleKeyDown)
      window.removeEventListener('pointerup', handlePointerUp)
      window.removeEventListener('pointercancel', handlePointerUp)
    }
  }, [stopFollowingTail])

  // Apply a saved scroll snapshot (or default to bottom) for the given session.
  // Defined before size-sync / session effects so those closures can capture it
  // directly (no render-time ref smuggling — issue #594 review).
  const applySessionScrollState = useCallback(
    (sessionId: string | null | undefined) => {
      const viewport = scrollViewportRef.current
      if (!viewport) return

      const saved = sessionId ? getSessionScrollState(sessionId) : undefined

      if (!saved || saved.isFollowingTail) {
        isFollowingTailRef.current = true
        isAtBottomRef.current = true
        userScrollUpUntilRef.current = 0
        setIsAtBottom(true)
        scrollToTail(viewport)
        lastScrollTopRef.current = viewport.scrollTop
        lastScrollHeightRef.current = viewport.scrollHeight
        if (sessionId) {
          lastKnownScrollRef.current = {
            sessionId,
            scrollTop: viewport.scrollTop,
            isFollowingTail: true,
          }
        }
        pendingRestoreRef.current = false
        pendingRestoreAttemptsRef.current = 0
        clearPendingRestoreRetry()
        return
      }

      // Non-tail restore: pin flags first so streaming auto-scroll does not
      // fight the restored position while content settles.
      isFollowingTailRef.current = false
      isAtBottomRef.current = false
      userScrollUpUntilRef.current = Date.now() + 1000
      setIsAtBottom(false)

      const maxScroll = Math.max(
        0,
        viewport.scrollHeight - viewport.clientHeight
      )
      const targetTop = Math.min(Math.max(0, saved.scrollTop), maxScroll)
      viewport.scrollTop = targetTop
      lastScrollTopRef.current = targetTop
      lastScrollHeightRef.current = viewport.scrollHeight
      lastKnownScrollRef.current = {
        sessionId: sessionId ?? '',
        scrollTop: targetTop,
        isFollowingTail: false,
      }

      // If content is still short (message list not fully mounted / virtualized
      // window not expanded yet), keep pending so ResizeObserver can re-apply
      // the target after the saved history window mounts. A session switch can
      // temporarily render the previous session's smaller visibleCount, so no
      // overflow here does not prove the saved session was following its tail.
      if (!hasScrollableOverflow(viewport)) {
        pendingRestoreRef.current = true
      } else if (
        saved.scrollTop > 0 &&
        maxScroll < saved.scrollTop - SCROLL_EPSILON_PX
      ) {
        pendingRestoreRef.current = true
      } else {
        pendingRestoreRef.current = false
        pendingRestoreAttemptsRef.current = 0
        clearPendingRestoreRetry()
        // Content may have grown such that the saved offset is now at bottom.
        if (isViewportAtBottom(viewport)) {
          isFollowingTailRef.current = true
          isAtBottomRef.current = true
          userScrollUpUntilRef.current = 0
          setIsAtBottom(true)
          lastKnownScrollRef.current = {
            sessionId: sessionId ?? '',
            scrollTop: viewport.scrollTop,
            isFollowingTail: true,
          }
          updateSessionScrollState(sessionId ?? '', {
            scrollTop: viewport.scrollTop,
            isFollowingTail: true,
          })
        }
      }
    },
    [clearPendingRestoreRetry]
  )

  // Keep scroll state honest when content/viewport size changes. If the chat no
  // longer overflows (short message list, window got taller, content collapsed),
  // it is necessarily at the bottom. This clears stale "scrolled away" state
  // without changing behavior for genuinely scrollable chats.
  // Also re-applies a pending non-tail restore once the message list grows tall
  // enough (e.g. the message list expands its visible window).
  //
  // Pending restores are bounded: if a saved scrollTop never becomes reachable
  // (history cleared, run trimmed, messages compacted), retry only up to
  // MAX_PENDING_RESTORE_ATTEMPTS, then clear the latch so tail-following and
  // the no-overflow self-heal below can run again.
  //
  // useEffectEvent reads the latest activeSessionId / contentReady /
  // applySessionScrollState without re-subscribing the ResizeObserver, and
  // without render-time ref writes (react-hooks/refs).
  // Named function expression so the pending-restore retry can re-enter without
  // reading the const binding before it is initialized (react-hooks/immutability).
  const onViewportSizeChange = useEffectEvent(function onViewportSizeChange() {
    const viewport = scrollViewportRef.current
    if (!viewport) return

    const rePinToTail = () => {
      userScrollUpUntilRef.current = 0
      isFollowingTailRef.current = true
      isAtBottomRef.current = true
      setIsAtBottom(prev => (prev ? prev : true))
    }

    if (pendingRestoreRef.current && contentReady && activeSessionId) {
      if (pendingRestoreAttemptsRef.current < MAX_PENDING_RESTORE_ATTEMPTS) {
        pendingRestoreAttemptsRef.current += 1
        applySessionScrollState(activeSessionId)
        if (pendingRestoreRef.current) {
          // Still waiting for content to grow tall enough. RO re-enters on real
          // growth; also schedule a bounded retry so a stalled, unreachable
          // snapshot cannot latch when no further size events arrive.
          clearPendingRestoreRetry()
          pendingRestoreRetryTimerRef.current = setTimeout(() => {
            pendingRestoreRetryTimerRef.current = null
            onViewportSizeChange()
          }, PENDING_RESTORE_RETRY_MS)
          return
        }
        clearPendingRestoreRetry()
        pendingRestoreAttemptsRef.current = 0
        return
      }
      // Give up on an unreachable snapshot and let the checks below re-pin.
      clearPendingRestoreRetry()
      pendingRestoreRef.current = false
      pendingRestoreAttemptsRef.current = 0
      // Clamped restores often leave the viewport at the end of shorter content;
      // treat that as following the tail again so streaming auto-scroll and the
      // floating Bottom button recover.
      if (!hasScrollableOverflow(viewport) || isViewportAtBottom(viewport)) {
        rePinToTail()
      }
      return
    }
    if (!hasScrollableOverflow(viewport)) {
      rePinToTail()
      return
    }

    // A smooth scroll is in flight; its scrollend handler syncs the state.
    if (isAutoScrollingRef.current) return

    // Content can grow (late markdown/image reflow, taller composer padding)
    // without a scroll event. Keep a tail-following chat pinned instead of
    // leaving it a few pixels above the edge. While sending, the streaming
    // observer owns scrolling (desktop plan pinning).
    if (
      !isSending &&
      isFollowingTailRef.current &&
      Date.now() >= userScrollUpUntilRef.current &&
      !isViewportAtBottom(viewport)
    ) {
      scrollToTail(viewport)
    }

    // Keep the floating Bottom action in sync with the real viewport edge so
    // it remains available on short desktop windows.
    syncIsAtBottom(viewport)
  })

  useEffect(() => {
    const viewport = scrollViewportRef.current
    if (!viewport) return

    const rafId = requestAnimationFrame(() => {
      onViewportSizeChange()
    })

    // Pin inside the observer callback (after layout, before paint). A pin
    // deferred to rAF paints the old position first, so a collapsible's
    // expand animation wiggles the chat on every frame.
    const observer = new ResizeObserver(() => {
      cancelAnimationFrame(rafId)
      onViewportSizeChange()
      recordLayout(viewport)
    })
    observer.observe(viewport)
    if (viewport.firstElementChild) {
      observer.observe(viewport.firstElementChild)
    }

    return () => {
      cancelAnimationFrame(rafId)
      clearPendingRestoreRetry()
      observer.disconnect()
    }
    // onViewportSizeChange is an Effect Event — intentionally omitted from deps
    // (identity changes every render; React docs require not listing it).
  }, [clearPendingRestoreRetry, recordLayout])

  // [Tier 2 + 5] Auto-scroll during streaming using ResizeObserver.
  // Pins inside the observer callback (after layout, before paint) so a frame
  // never paints at the old position. RO already fires at most once per frame.
  // Plan elements use direct scrollTop instead of scrollIntoView on desktop.
  // On mobile, always follow the live tail: pinning a plan to the top reads as
  // a jump away from the streaming response.
  useEffect(() => {
    if (!isSending) return

    const viewport = scrollViewportRef.current
    if (!viewport || !viewport.firstElementChild) return

    const observer = new ResizeObserver(() => {
      // Respect cooldown after user scrolled up
      if (Date.now() < userScrollUpUntilRef.current) return
      // Don't scroll if user has intentionally scrolled away from the stream
      if (!isFollowingTailRef.current) return

      // [Tier 5] If a plan is visible on desktop, pin it to the top using
      // direct scrollTop. Mobile should keep following the streaming tail.
      const planEl = viewport.querySelector(
        '[data-plan-display]'
      ) as HTMLElement | null
      if (!isMobile && planEl) {
        // Accumulate offsetTop up the offsetParent chain to the viewport
        let offset = 0
        let el: HTMLElement | null = planEl
        while (el && el !== viewport) {
          offset += el.offsetTop
          el = el.offsetParent as HTMLElement | null
        }
        viewport.scrollTop = offset
      } else {
        scrollToTail(viewport)
      }
    })

    // observe() delivers an initial callback, which pins the tail when
    // streaming starts. Observe the viewport too: it changes height during a
    // run (mobile browser bars, keyboard), and the size-sync observer does not
    // pin while sending, so the chat would stay off the bottom.
    observer.observe(viewport.firstElementChild)
    observer.observe(viewport)
    return () => observer.disconnect()
  }, [isSending, isMobile])

  // [Tier 4] Pin to actual bottom when streaming ends, to catch late layout
  // shifts from streaming → final content reflow (double-rAF ≈ 33ms).
  // Streaming start needs no handler: the streaming ResizeObserver above pins
  // the tail on its initial callback. A smooth scroll here raced those pins,
  // flickered, and stopped short of the moving bottom.
  const wasSendingRef = useRef(false)
  useEffect(() => {
    // Streaming just ended — pin to actual bottom
    if (wasSendingRef.current && !isSending && isFollowingTailRef.current) {
      runEndSettleUntilRef.current = Date.now() + RUN_END_SETTLE_MS
      let cancelled = false
      requestAnimationFrame(() => {
        requestAnimationFrame(() => {
          if (cancelled) return
          const viewport = scrollViewportRef.current
          if (viewport && isFollowingTailRef.current) {
            const { scrollTop, scrollHeight, clientHeight } = viewport
            if (scrollHeight - scrollTop - clientHeight > 1) {
              scrollToTail(viewport)
            }
          }
        })
      })
      wasSendingRef.current = !!isSending
      return () => {
        cancelled = true
      }
    }
    wasSendingRef.current = !!isSending
  }, [isSending])

  // Persist the previous session and prepare restore when the displayed session
  // changes (covers both tab switches and worktree switches).
  useLayoutEffect(() => {
    const prevSessionId = prevSessionIdRef.current
    if (prevSessionId && prevSessionId !== activeSessionId) {
      persistCurrentSessionScroll(prevSessionId)
    }
    prevSessionIdRef.current = activeSessionId

    // Fresh session ⇒ fresh restore budget (do not carry exhausted attempts).
    clearPendingRestoreRetry()
    pendingRestoreAttemptsRef.current = 0

    if (!activeSessionId) return

    const saved = getSessionScrollState(activeSessionId)
    pendingRestoreRef.current = Boolean(saved && !saved.isFollowingTail)

    // Only apply immediately when the message list is mounted. Otherwise wait
    // for the contentReady + messages layout effect below. contentReady is read
    // from this render's props (session-change trigger), not a mutable ref.
    if (contentReady) {
      applySessionScrollState(activeSessionId)
    } else if (!saved || saved.isFollowingTail) {
      // Default: treat as following tail so FloatingButtons / auto-scroll stay
      // correct once content mounts.
      isFollowingTailRef.current = true
      isAtBottomRef.current = true
      setIsAtBottom(true)
    } else {
      isFollowingTailRef.current = false
      isAtBottomRef.current = false
      setIsAtBottom(false)
    }
  }, [
    activeSessionId,
    contentReady,
    applySessionScrollState,
    persistCurrentSessionScroll,
    clearPendingRestoreRetry,
  ])

  // Restore (or scroll to bottom) when content becomes ready / messages arrive.
  // Covers: first open of a session, async session load, and return from the
  // session-switch Loading placeholder.
  const prevMessageLengthRef = useRef(messages?.length ?? 0)
  const prevContentReadyRef = useRef(contentReady)
  useLayoutEffect(() => {
    const currentLength = messages?.length ?? 0
    const prevLength = prevMessageLengthRef.current
    prevMessageLengthRef.current = currentLength

    const becameReady = contentReady && !prevContentReadyRef.current
    prevContentReadyRef.current = contentReady

    if (!contentReady || !activeSessionId) return

    const messagesJustLoaded = prevLength === 0 && currentLength > 0
    if (becameReady || messagesJustLoaded || pendingRestoreRef.current) {
      applySessionScrollState(activeSessionId)
    }
  }, [contentReady, messages?.length, activeSessionId, applySessionScrollState])

  // A cold session open renders only the latest run, then prepends older
  // history in the background. Without a correction the viewport keeps its
  // scrollTop while content grows above it, so a user who already scrolled
  // up jumps toward the oldest messages. Keep the distance from the bottom.
  // The target is absolute, so it is also correct when the browser's own
  // scroll anchoring already moved the viewport.
  const prevFirstMessageIdRef = useRef(messages?.[0]?.id)
  useLayoutEffect(() => {
    const prevFirstId = prevFirstMessageIdRef.current
    const firstId = messages?.[0]?.id
    prevFirstMessageIdRef.current = firstId
    if (!prevFirstId || !firstId || prevFirstId === firstId) return
    if (!messages?.some(message => message.id === prevFirstId)) return

    const viewport = scrollViewportRef.current
    if (!viewport) return
    const { scrollTop, scrollHeight } = lastLayoutRef.current
    const grownBy = viewport.scrollHeight - scrollHeight
    if (grownBy <= 0) return
    setScrollTopStoppingMomentum(viewport, scrollTop + grownBy)
    recordLayout(viewport)
    lastScrollTopRef.current = viewport.scrollTop
    lastScrollHeightRef.current = viewport.scrollHeight
  }, [messages, recordLayout])

  // [Tier 1] Handle scroll events — findings visibility removed (handled by IntersectionObserver)
  const handleScroll = useCallback(
    (e: React.UIEvent<HTMLDivElement>) => {
      recordLayout(e.target as HTMLDivElement)
      // Skip updating isAtBottom during auto-scroll to avoid race conditions
      // This prevents the smooth scroll animation from incorrectly marking us as "not at bottom"
      if (isAutoScrollingRef.current) {
        return
      }

      // Session-switch Loading placeholder (or other unmounted list): do not
      // overwrite a real per-session snapshot with a collapsed scrollTop.
      if (!contentReady) {
        return
      }

      const target = e.target as HTMLDivElement

      // During a run, and briefly after it ends, WebKit clamps scrollTop while
      // the content is briefly shorter (tool calls collapse, the streaming
      // reply is swapped for the saved one), then fires a late scroll event
      // to that stale position after the stream was pinned. No resize follows
      // while a tool runs, so nothing else moves the view back. Re-pin here.
      // Wheel, touch, and keyboard input stop following the stream first, and
      // a pointer down means a scrollbar drag, so the user can still scroll
      // away.
      const now = Date.now()
      // A desktop plan pinned to the top is not the tail; leave it to the
      // streaming observer.
      if (
        (isSending || now < runEndSettleUntilRef.current) &&
        !isPointerDownRef.current &&
        now >= userScrollUpUntilRef.current &&
        isFollowingTailRef.current &&
        !isViewportAtBottom(target) &&
        !(isSending && !isMobile && target.querySelector('[data-plan-display]'))
      ) {
        scrollToTail(target)
        lastScrollTopRef.current = target.scrollTop
        lastScrollHeightRef.current = target.scrollHeight
        syncIsAtBottom(target)
        rememberScroll(target.scrollTop, true)
        return
      }

      const previousScrollTop = lastScrollTopRef.current
      const contentHeightChanged =
        target.scrollHeight !== lastScrollHeightRef.current
      lastScrollTopRef.current = target.scrollTop
      lastScrollHeightRef.current = target.scrollHeight

      // Wheel, touch, and keyboard report user scroll-up directly. This check
      // only catches scrollbar drags, which need a pointer down and do not
      // resize the content. Any other scroll-up is layout: the browser clamps
      // scrollTop when content shrinks, and WebKit can report a stale position
      // after the tail was pinned. Neither may stop following the tail, or the
      // stream stops scrolling.
      if (
        isPointerDownRef.current &&
        !contentHeightChanged &&
        hasScrollableOverflow(target) &&
        target.scrollTop < previousScrollTop - SCROLL_EPSILON_PX
      ) {
        isFollowingTailRef.current = false
        userScrollUpUntilRef.current = Date.now() + 1000
      }

      const atBottom = isViewportAtBottom(target)

      if (atBottom) {
        userScrollUpUntilRef.current = 0
        isFollowingTailRef.current = true
      }

      // During cooldown after user scrolled up, only allow transitions to NOT-at-bottom
      if (Date.now() < userScrollUpUntilRef.current && atBottom) {
        rememberScroll(target.scrollTop, false)
        return
      }

      isAtBottomRef.current = atBottom
      // PERFORMANCE: Functional setState skips re-render when value hasn't changed
      setIsAtBottom(prev => (prev === atBottom ? prev : atBottom))
      rememberScroll(target.scrollTop, isFollowingTailRef.current)
    },
    [
      contentReady,
      isMobile,
      isSending,
      recordLayout,
      rememberScroll,
      syncIsAtBottom,
    ]
  )

  // Handle scroll-to-bottom completion from the message list
  const handleScrollToBottomHandled = useCallback(() => {
    isFollowingTailRef.current = true
    userScrollUpUntilRef.current = 0
    isAtBottomRef.current = true
    setIsAtBottom(true)
    pendingRestoreRef.current = false
    const viewport = scrollViewportRef.current
    rememberScroll(
      viewport?.scrollTop ?? lastKnownScrollRef.current.scrollTop,
      true
    )
  }, [rememberScroll])

  // [Tier 4] Scroll to bottom helper — uses scrollend event instead of 350ms timeout.
  // Findings visibility check removed (handled by IntersectionObserver).
  // Pass instant=true for user-initiated actions (answering questions, approving plans)
  // where DOM changes immediately and smooth scroll would target stale scrollHeight.
  // Default smooth is for auto-scroll during streaming.
  const scrollToBottom = useCallback(
    (instant?: boolean) => {
      const viewport = scrollViewportRef.current
      if (!viewport) return

      // Clear existing timeout to prevent memory leaks
      if (scrollTimeoutRef.current) {
        clearTimeout(scrollTimeoutRef.current)
        scrollTimeoutRef.current = null
      }

      isAtBottomRef.current = true
      isFollowingTailRef.current = true
      userScrollUpUntilRef.current = 0
      setIsAtBottom(true)
      pendingRestoreRef.current = false

      if (instant) {
        // Instant scroll — no animation, no correction needed
        isAutoScrollingRef.current = false
        scrollToTail(viewport)
        rememberScroll(viewport.scrollTop, true)
        return
      }

      // Skip if a smooth scroll is already in flight — it will reach bottom.
      // This prevents cascading animations when the auto-scroll effect fires
      // rapidly (e.g. on every streaming content block).
      if (isAutoScrollingRef.current) return

      isAutoScrollingRef.current = true

      viewport.scrollTo({
        top: viewport.scrollHeight,
        behavior: 'smooth',
      })

      // Use scrollend event to detect when smooth scroll finishes.
      // Fallback to 400ms timeout for environments without scrollend support.
      const onScrollEnd = () => {
        isAutoScrollingRef.current = false
        cleanup()

        // Correct scroll position if smooth scroll ended at wrong spot
        // (DOM changes during animation can cause stale scrollHeight targeting)
        const { scrollTop, scrollHeight, clientHeight } = viewport
        if (scrollHeight - scrollTop - clientHeight > 2) {
          scrollToTail(viewport)
        }
        // handleScroll was blocked during the animation; resizes in that
        // window may have marked the chat as away from bottom.
        syncIsAtBottom(viewport)
        rememberScroll(viewport.scrollTop, true)
      }

      const cleanup = () => {
        viewport.removeEventListener('scrollend', onScrollEnd)
        if (scrollTimeoutRef.current) {
          clearTimeout(scrollTimeoutRef.current)
          scrollTimeoutRef.current = null
        }
      }

      viewport.addEventListener('scrollend', onScrollEnd, { once: true })
      // Fallback timeout in case scrollend doesn't fire
      scrollTimeoutRef.current = setTimeout(onScrollEnd, 400)
    },
    [rememberScroll, syncIsAtBottom]
  )

  // Mark scroll state as "at bottom" without performing any physical scroll.
  // Used when sending a message so the message list's gentle scrollIntoView
  // handles the actual scrolling.
  const markAtBottom = useCallback(() => {
    isFollowingTailRef.current = true
    userScrollUpUntilRef.current = 0
    isAtBottomRef.current = true
    setIsAtBottom(true)
    pendingRestoreRef.current = false
    const viewport = scrollViewportRef.current
    rememberScroll(
      viewport?.scrollTop ?? lastKnownScrollRef.current.scrollTop,
      true
    )
  }, [rememberScroll])

  // Every prompt the user adds appends a user message: composer, Magic menu
  // commands, approvals, queue drain. Follow the tail for all of them, not
  // only for composer sends that call markAtBottom first. Child layout effects
  // run before this one, so pin the viewport here directly.
  const prevLastMessageIdRef = useRef(messages?.at(-1)?.id)
  useLayoutEffect(() => {
    const prevLastId = prevLastMessageIdRef.current
    const last = messages?.at(-1)
    prevLastMessageIdRef.current = last?.id
    if (!last || last.role !== 'user' || last.id === prevLastId) return
    // Only a real append (previous tail still present), not a session switch
    // or an optimistic message id swap.
    if (!prevLastId || !messages?.some(m => m.id === prevLastId)) return
    const viewport = scrollViewportRef.current
    if (viewport) scrollToTail(viewport)
    markAtBottom()
  }, [messages, markAtBottom])

  // Begin a user-initiated keyboard scroll.
  // Cancels any pending auto-scroll timeout AND keeps isAutoScrollingRef=true
  // so that handleScroll is blocked during the animation (prevents it from
  // re-setting isAtBottom=true on early frames when still near bottom).
  const beginKeyboardScroll = useCallback(() => {
    if (scrollTimeoutRef.current) {
      clearTimeout(scrollTimeoutRef.current)
      scrollTimeoutRef.current = null
    }
    isAutoScrollingRef.current = true
    isFollowingTailRef.current = false
    isAtBottomRef.current = false
    setIsAtBottom(false)
  }, [])

  // End a user-initiated keyboard scroll.
  // Unblocks handleScroll and syncs isAtBottom with actual scroll position.
  const endKeyboardScroll = useCallback(() => {
    isAutoScrollingRef.current = false
    const viewport = scrollViewportRef.current
    if (viewport) {
      const atBottom = isViewportAtBottom(viewport)
      if (atBottom) {
        userScrollUpUntilRef.current = 0
        isFollowingTailRef.current = true
      } else {
        isFollowingTailRef.current = false
      }
      isAtBottomRef.current = atBottom
      setIsAtBottom(prev => (prev === atBottom ? prev : atBottom))
      rememberScroll(viewport.scrollTop, isFollowingTailRef.current)
    }
  }, [rememberScroll])

  // Scroll to findings helper
  // First scroll to the message containing findings using virtualizer, then to the element.
  const scrollToFindings = useCallback(() => {
    stopFollowingTail()
    // First try to find the element directly (if already rendered)
    const findingsEl = scrollViewportRef.current?.querySelector(
      '[data-review-findings="unfixed"]'
    )
    if (findingsEl) {
      findingsEl.scrollIntoView({ behavior: 'smooth', block: 'start' })
      return
    }

    // If element not found, find which message has findings and scroll to it.
    const msgs = messages ?? []
    const msgWithFindings = msgs.findIndex(
      msg => msg.role === 'assistant' && msg.content?.includes('<finding')
    )
    if (msgWithFindings >= 0 && virtualizedListRef.current) {
      virtualizedListRef.current.scrollToIndex(msgWithFindings, {
        align: 'start',
      })

      if (scrollTimeoutRef.current) {
        clearTimeout(scrollTimeoutRef.current)
      }
      scrollTimeoutRef.current = setTimeout(() => {
        const el = scrollViewportRef.current?.querySelector(
          '[data-review-findings="unfixed"]'
        )
        if (el) {
          el.scrollIntoView({ behavior: 'smooth', block: 'start' })
        }
      }, 100)
    }
  }, [messages, virtualizedListRef, stopFollowingTail])

  return {
    scrollViewportRef,
    isAtBottom,
    areFindingsVisible,
    scrollToBottom,
    markAtBottom,
    handleScrollToBottomHandled,
    beginKeyboardScroll,
    endKeyboardScroll,
    scrollToFindings,
    handleScroll,
    stopFollowingTail,
  }
}
