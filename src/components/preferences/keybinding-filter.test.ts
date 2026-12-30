import { beforeEach, describe, expect, it, vi } from 'vitest'
import { installNativeBridge } from '@/test/native-bridge'
import type { KeybindingDefinition } from '@/types/keybindings'

const definition: KeybindingDefinition = {
  action: 'new_session',
  label: 'New session',
  description: 'Open the configured default new session',
  default_shortcut: 'mod+t',
  category: 'chat',
}

async function loadMatcher(platform: string) {
  vi.stubGlobal('navigator', { platform, userAgent: platform })
  const { matchesKeybinding } = await import('./keybinding-filter')
  return (shortcut: string, query: string) =>
    matchesKeybinding(definition, shortcut, query)
}

describe('matchesKeybinding', () => {
  beforeEach(() => {
    vi.resetModules()
    vi.unstubAllGlobals()
    installNativeBridge()
  })

  it('matches words of the action text in any order', async () => {
    const matches = await loadMatcher('MacIntel')
    expect(matches('mod+t', 'SESSION new')).toBe(true)
    expect(matches('mod+t', 'chat')).toBe(true)
    expect(matches('mod+t', 'new worktree')).toBe(false)
    expect(matches('mod+t', '  ')).toBe(true)
  })

  it('matches the current shortcut by key names on macOS', async () => {
    const matches = await loadMatcher('MacIntel')
    expect(matches('mod+shift+k', 'cmd+shift+k')).toBe(true)
    expect(matches('mod+shift+k', '⌘ k')).toBe(true)
    expect(matches('mod+alt+backspace', 'option delete')).toBe(true)
    expect(matches('mod+shift+k', 'ctrl k')).toBe(false)
    expect(matches('', 'cmd')).toBe(false)
  })

  it('matches Ctrl outside macOS', async () => {
    const matches = await loadMatcher('Win32')
    expect(matches('mod+k', 'ctrl k')).toBe(true)
    expect(matches('mod+k', 'cmd k')).toBe(false)
  })

  it('matches one letter only to the key itself', async () => {
    const matches = await loadMatcher('MacIntel')
    expect(matches('mod+shift+k', 'cmd s')).toBe(false)
    expect(matches('mod+s', 'cmd s')).toBe(true)
  })
})
