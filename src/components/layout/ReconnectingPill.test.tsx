import { act, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import {
  RECONNECTING_PILL_DELAY_MS,
  ReconnectingPill,
} from './ReconnectingPill'

describe('ReconnectingPill', () => {
  beforeEach(() => vi.useFakeTimers())
  afterEach(() => vi.useRealTimers())

  it('shows nothing for a fast reconnect', () => {
    const { unmount } = render(<ReconnectingPill name="Box" />)
    act(() => vi.advanceTimersByTime(RECONNECTING_PILL_DELAY_MS - 1))
    expect(screen.queryByTestId('reconnecting-pill')).toBeNull()
    unmount()
    act(() => vi.advanceTimersByTime(RECONNECTING_PILL_DELAY_MS))
    expect(screen.queryByTestId('reconnecting-pill')).toBeNull()
  })

  it('shows the server and retries on tap after the delay', () => {
    const onRetry = vi.fn()
    render(<ReconnectingPill name="Box" onRetry={onRetry} />)
    act(() => vi.advanceTimersByTime(RECONNECTING_PILL_DELAY_MS))
    const pill = screen.getByTestId('reconnecting-pill')
    expect(pill.textContent).toContain('Reconnecting to Box…')
    fireEvent.click(pill)
    expect(onRetry).toHaveBeenCalledOnce()
  })
})
