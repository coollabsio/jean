import {
  formatShortcutDisplay,
  type KeybindingDefinition,
} from '@/types/keybindings'

/** Words a user can type for a key that shows as a symbol or short label. */
const KEY_NAMES: Record<string, string[]> = {
  '⌘': ['cmd', 'command'],
  Ctrl: ['control'],
  '⇧': ['shift'],
  '⌥': ['option', 'alt'],
  '⌫': ['backspace', 'delete'],
  '↩': ['enter', 'return'],
  Enter: ['return'],
  Esc: ['escape'],
  '↑': ['up', 'arrow'],
  '↓': ['down', 'arrow'],
  '←': ['left', 'arrow'],
  '→': ['right', 'arrow'],
  ',': ['comma'],
  '.': ['period'],
  '/': ['slash'],
  '`': ['backquote', 'backtick'],
}

/**
 * True when every word of the query is in the action's text, or every word
 * names a key of its current shortcut ("cmd shift k", "cmd+k").
 */
export function matchesKeybinding(
  definition: KeybindingDefinition,
  shortcut: string,
  query: string
): boolean {
  const terms = query
    .toLowerCase()
    .split(/[\s+]+/)
    .filter(Boolean)
  const text =
    `${definition.label} ${definition.description} ${definition.category}`.toLowerCase()
  if (terms.every(term => text.includes(term))) return true

  const names = formatShortcutDisplay(shortcut)
    .split(' + ')
    .flatMap(key => [key.toLowerCase(), ...(KEY_NAMES[key] ?? [])])
  // One letter must be the key itself: "cmd s" must not match every ⌘⇧ shortcut.
  return terms.every(term =>
    names.some(name =>
      term.length === 1 ? name === term : name.startsWith(term)
    )
  )
}
