import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'

describe('phone layout fixes shared with web access', () => {
  it('lets project filter chips scroll instead of clipping', () => {
    const source = readFileSync(
      'src/components/dashboard/ProjectCanvasView.tsx',
      'utf8'
    )
    expect(source).toContain(
      'flex w-full min-w-0 gap-1 overflow-x-auto px-4 touch-pan-x'
    )
    expect(source).toContain('min-w-0 flex-1 flex-col overflow-x-hidden')
  })

  it('keeps the settings sheet above the home indicator and scrollable', () => {
    const source = readFileSync(
      'src/components/preferences/PreferencesDialog.tsx',
      'utf8'
    )
    expect(source).toContain(
      'max-sm:!h-[calc(100dvh-env(safe-area-inset-top,0px)-env(safe-area-inset-bottom,0px))]'
    )
    expect(source).toContain('data-preferences-scroll')
    expect(source).toContain('overflow-y-auto overscroll-y-contain')
  })
})
