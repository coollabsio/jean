/** @vitest-environment jsdom */
import { afterEach, describe, expect, it, vi } from 'vitest'

async function loadFresh() {
  vi.resetModules()
  document.body.innerHTML = ''
  return import('./app-loader')
}

const loader = () => document.getElementById('jean-loader') as HTMLElement

describe('app loader', () => {
  afterEach(() => vi.useRealTimers())

  it('stays visible across back-to-back loading states', async () => {
    vi.useFakeTimers()
    const { holdAppLoader, releaseBootLoader } = await loadFresh()

    const releasePreload = holdAppLoader()
    releaseBootLoader()
    releasePreload()
    vi.advanceTimersByTime(100)
    const releaseRestore = holdAppLoader()
    vi.advanceTimersByTime(500)
    expect(loader().hidden).toBe(false)

    releaseRestore()
    vi.advanceTimersByTime(199)
    expect(loader().hidden).toBe(false)
    vi.advanceTimersByTime(1)
    expect(loader().hidden).toBe(true)
  })

  it('hides after the boot hold when nothing loads', async () => {
    vi.useFakeTimers()
    const { releaseBootLoader } = await loadFresh()

    releaseBootLoader()
    releaseBootLoader()
    vi.advanceTimersByTime(200)
    expect(loader().hidden).toBe(true)
  })

  it('goes above modals only while an on-top holder is open', async () => {
    const { holdAppLoader, releaseBootLoader } = await loadFresh()
    releaseBootLoader()

    const release = holdAppLoader(true)
    expect(loader().classList.contains('jean-loader-on-top')).toBe(true)
    release()
    release()
    expect(loader().classList.contains('jean-loader-on-top')).toBe(false)
  })

  it('ends startup once the logo screen first hides', async () => {
    vi.useFakeTimers()
    const { holdAppLoader, isAppStarting, releaseBootLoader } =
      await loadFresh()

    const release = holdAppLoader()
    releaseBootLoader()
    release()
    expect(isAppStarting()).toBe(true)
    vi.advanceTimersByTime(200)
    expect(isAppStarting()).toBe(false)
  })
})
