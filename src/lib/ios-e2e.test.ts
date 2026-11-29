import { describe, expect, it } from 'vitest'
import { jeanE2EEnabled, jeanE2EViewFromSeed } from './ios-e2e'

describe('iOS simulator tour gate', () => {
  it('ignores a view unless the build flag is on', () => {
    const seed = { e2eView: 'settings' }
    expect(jeanE2EEnabled(undefined)).toBe(false)
    expect(jeanE2EEnabled('')).toBe(false)
    expect(jeanE2EEnabled('true')).toBe(true)
    expect(jeanE2EViewFromSeed(seed, false)).toBeNull()
    expect(jeanE2EViewFromSeed(seed, true)).toBe('settings')
    expect(jeanE2EViewFromSeed({ e2eView: 'settings-scrolled' }, true)).toBe(
      'settings-scrolled'
    )
    expect(jeanE2EViewFromSeed({ e2eView: 'not-a-view' }, true)).toBeNull()
    expect(jeanE2EViewFromSeed({ connections: [] }, true)).toBeNull()
  })
})