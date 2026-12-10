/** @vitest-environment jsdom */
import { act, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

async function loadFresh() {
  vi.resetModules()
  document.body.innerHTML = ''
  const loader = await import('@/lib/app-loader')
  const { JeanLoadingScreen } = await import('./JeanLoadingScreen')
  return { ...loader, JeanLoadingScreen }
}

const logo = () => document.getElementById('jean-loader') as HTMLElement

describe('JeanLoadingScreen', () => {
  afterEach(() => vi.useRealTimers())

  it('holds the logo screen during startup, then shows its own text screen', async () => {
    vi.useFakeTimers()
    const { JeanLoadingScreen, releaseBootLoader } = await loadFresh()

    // Startup: the logo screen, no text.
    const startup = render(<JeanLoadingScreen />)
    releaseBootLoader()
    expect(logo().hidden).toBe(false)
    expect(screen.queryByText('Loading Jean...')).toBeNull()
    startup.unmount()
    act(() => vi.advanceTimersByTime(200))
    expect(logo().hidden).toBe(true)

    // Switching projects later: the text screen, the logo stays hidden.
    render(<JeanLoadingScreen />)
    expect(screen.getByRole('status')).toHaveTextContent('Loading Jean...')
    expect(logo().hidden).toBe(true)
  })

  it('shows the logo screen after startup when asked (reconnecting)', async () => {
    vi.useFakeTimers()
    const { JeanLoadingScreen, releaseBootLoader } = await loadFresh()
    releaseBootLoader()
    act(() => vi.advanceTimersByTime(200))
    expect(logo().hidden).toBe(true)

    const overlay = render(<JeanLoadingScreen logo onTop />)
    expect(logo().hidden).toBe(false)
    expect(logo().classList.contains('jean-loader-on-top')).toBe(true)
    expect(screen.queryByText('Loading Jean...')).toBeNull()
    overlay.unmount()
    act(() => vi.advanceTimersByTime(200))
    expect(logo().hidden).toBe(true)
  })
})
