import { describe, expect, it } from 'vitest'
import { resolveSettingsTarget } from './settings-target'

describe('resolveSettingsTarget', () => {
  it('keeps a saved remote that still exists', () => {
    expect(resolveSettingsTarget('a', ['a', 'b'], true)).toBe('a')
    expect(resolveSettingsTarget('b', ['a', 'b'], false)).toBe('b')
  })

  it('falls back to local on the desktop', () => {
    expect(resolveSettingsTarget('gone', ['a'], true)).toBe('local')
    expect(resolveSettingsTarget(null, ['a'], true)).toBe('local')
  })

  it('never targets the phone core when remotes exist', () => {
    expect(resolveSettingsTarget('local', ['a', 'b'], false)).toBe('a')
    expect(resolveSettingsTarget(null, ['a'], false)).toBe('a')
    expect(resolveSettingsTarget('gone', [], false)).toBe('local')
  })
})
