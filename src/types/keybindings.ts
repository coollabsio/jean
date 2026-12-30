// Keybinding action identifiers - extensible for future shortcuts
import { isNativeApp } from '@/lib/environment'
import { isClientMacOS } from '@/lib/platform'
import { hasNativeBridge } from '@/lib/native-bridge'

export type KeybindingAction =
  | 'focus_chat_input'
  | 'toggle_left_sidebar'
  | 'toggle_file_browser'
  | 'open_preferences'
  | 'open_commit_modal'
  | 'open_git_diff'
  | 'open_github_view'
  | 'execute_run'
  | 'open_in_modal'
  | 'open_magic_modal'
  | 'new_session'
  | 'open_new_session_modal'
  | 'next_session'
  | 'previous_session'
  | 'next_recent_session'
  | 'previous_recent_session'
  | 'close_session_or_worktree'
  | 'new_worktree'
  | 'new_worktree_draft'
  | 'cycle_execution_mode'
  | 'approve_plan'
  | 'approve_plan_yolo'
  | 'deny_permission'
  | 'approve_plan_clear_context'
  | 'approve_plan_clear_context_build'
  | 'approve_plan_worktree_build'
  | 'approve_plan_worktree_yolo'
  | 'focus_canvas_search'
  | 'toggle_terminal'
  | 'toggle_browser'
  | 'open_scripts_menu'
  | 'toggle_session_label'
  | 'open_provider_dropdown'
  | 'open_model_dropdown'
  | 'open_thinking_dropdown'
  | 'open_unread_sessions'
  | 'cancel_prompt'
  | 'scroll_chat_up'
  | 'scroll_chat_down'
  | 'scroll_chat_up_medium'
  | 'scroll_chat_down_medium'
  | 'scroll_chat_up_small'
  | 'scroll_chat_down_small'
  | 'open_quick_menu'
  | 'open_command_palette'
  | 'search_chat'
  | 'toggle_zen_mode'
  | 'clear_session_context'

// Shortcut string format: "mod+key" where mod is cmd/ctrl
// Examples: "mod+l", "mod+shift+p", "mod+1"
export type ShortcutString = string

// Main keybindings record stored in preferences
export type KeybindingsMap = Record<string, ShortcutString>

// Display metadata for the settings UI
export interface KeybindingDefinition {
  action: KeybindingAction
  label: string
  description: string
  default_shortcut: ShortcutString
  category: 'navigation' | 'git' | 'chat'
  /** Hidden in web access: the action only works in the native app. */
  nativeOnly?: boolean
}

// Default keybindings configuration
export const DEFAULT_KEYBINDINGS: KeybindingsMap = {
  focus_chat_input: 'mod+l',
  toggle_left_sidebar: 'mod+b',
  toggle_file_browser: 'mod+shift+b',
  open_preferences: 'mod+comma',
  open_commit_modal: 'mod+shift+c',
  open_git_diff: 'mod+g',
  open_github_view: 'mod+shift+g',
  execute_run: 'mod+r',
  open_in_modal: 'mod+o',
  open_magic_modal: 'mod+m',
  new_session: 'mod+t',
  open_new_session_modal: 'mod+shift+t',
  next_session: 'mod+arrowright',
  previous_session: 'mod+arrowleft',
  next_recent_session: 'mod+shift+arrowdown',
  previous_recent_session: 'mod+shift+arrowup',
  close_session_or_worktree: 'mod+w',
  new_worktree: 'mod+n',
  new_worktree_draft: 'mod+shift+n',
  cycle_execution_mode: 'shift+tab',
  approve_plan: 'mod+enter',
  // Full access stays on Y, with the clear-context (shift) and worktree (alt)
  // variants. Bare mod+y is redo in text fields on Windows and Linux (#777).
  approve_plan_yolo: 'mod+shift+alt+y',
  deny_permission: 'mod+shift+backspace',
  approve_plan_clear_context: 'mod+shift+y',
  approve_plan_clear_context_build: 'mod+shift+enter',
  approve_plan_worktree_build: 'mod+alt+enter',
  approve_plan_worktree_yolo: 'mod+alt+y',
  focus_canvas_search: 'slash',
  toggle_terminal: 'mod+backquote',
  toggle_browser: 'mod+shift+backquote',
  open_scripts_menu: 'mod+shift+s',
  toggle_session_label: 'mod+s',
  open_provider_dropdown: 'mod+shift+p',
  open_model_dropdown: 'mod+shift+m',
  open_thinking_dropdown: 'mod+shift+e',
  open_unread_sessions: 'mod+shift+f',
  cancel_prompt: 'mod+alt+backspace',
  scroll_chat_up: 'mod+arrowup',
  scroll_chat_down: 'mod+arrowdown',
  scroll_chat_up_medium: 'mod+alt+arrowup',
  scroll_chat_down_medium: 'mod+alt+arrowdown',
  scroll_chat_up_small: 'arrowup',
  scroll_chat_down_small: 'arrowdown',
  open_quick_menu: 'mod+period',
  open_command_palette: 'mod+k',
  search_chat: 'mod+f',
  toggle_zen_mode: 'mod+shift+z',
  // Destructive (wipes the transcript in place), so unbound by default (#693).
  clear_session_context: '',
}

// UI definitions for the settings pane
export const KEYBINDING_DEFINITIONS: KeybindingDefinition[] = [
  {
    action: 'focus_chat_input',
    label: 'Focus chat input',
    description: 'Move focus to the chat textarea',
    default_shortcut: 'mod+l',
    category: 'chat',
  },
  {
    action: 'toggle_left_sidebar',
    label: 'Toggle left sidebar',
    description: 'Show or hide the projects sidebar',
    default_shortcut: 'mod+b',
    category: 'navigation',
  },
  {
    action: 'toggle_file_browser',
    label: 'Toggle file browser',
    description: 'Show or hide the worktree file browser',
    default_shortcut: 'mod+shift+b',
    category: 'navigation',
  },
  {
    action: 'open_preferences',
    label: 'Open preferences',
    description: 'Open the preferences dialog',
    default_shortcut: 'mod+comma',
    category: 'navigation',
  },
  {
    action: 'open_commit_modal',
    label: 'Open commit modal',
    description: 'Open the git commit dialog',
    default_shortcut: 'mod+shift+c',
    category: 'git',
  },
  {
    action: 'open_git_diff',
    label: 'Open git diff',
    description: 'Open the git diff view for uncommitted changes',
    default_shortcut: 'mod+g',
    category: 'git',
  },
  {
    action: 'open_github_view',
    label: 'Issues & PRs',
    description: 'Open or close the issues and PRs of all projects',
    default_shortcut: 'mod+shift+g',
    category: 'git',
  },
  {
    action: 'execute_run',
    label: 'Execute run',
    description: 'Start or stop the run script in current workspace',
    default_shortcut: 'mod+r',
    category: 'navigation',
  },
  {
    action: 'open_in_modal',
    label: 'Open in...',
    description: 'Open current worktree in editor, terminal, or finder',
    default_shortcut: 'mod+o',
    category: 'navigation',
  },
  {
    action: 'open_magic_modal',
    label: 'Magic commands',
    description: 'Open magic git commands menu',
    default_shortcut: 'mod+m',
    category: 'git',
  },
  {
    action: 'new_session',
    label: 'New session',
    description: 'Open the configured default new session',
    default_shortcut: 'mod+t',
    category: 'chat',
  },
  {
    action: 'open_new_session_modal',
    label: 'New session picker',
    description: 'Choose what to open for a new session',
    default_shortcut: 'mod+shift+t',
    category: 'chat',
  },
  {
    action: 'next_session',
    label: 'Next session',
    description: 'Switch to the next chat session',
    default_shortcut: 'mod+arrowright',
    category: 'chat',
  },
  {
    action: 'previous_session',
    label: 'Previous session',
    description: 'Switch to the previous chat session',
    default_shortcut: 'mod+arrowleft',
    category: 'chat',
  },
  {
    action: 'next_recent_session',
    label: 'Next recent session',
    description: 'Open the next session in the Recent sidebar',
    default_shortcut: 'mod+shift+arrowdown',
    category: 'navigation',
  },
  {
    action: 'previous_recent_session',
    label: 'Previous recent session',
    description: 'Open the previous session in the Recent sidebar',
    default_shortcut: 'mod+shift+arrowup',
    category: 'navigation',
  },
  {
    action: 'close_session_or_worktree',
    label: 'Close session',
    description:
      'Close the current session, or the selected worktree when no session is open',
    default_shortcut: 'mod+w',
    category: 'chat',
  },
  {
    action: 'cycle_execution_mode',
    label: 'Toggle Plan mode',
    description:
      'Toggle Plan mode while the composer is focused. Does not change the permission used after approval.',
    default_shortcut: 'shift+tab',
    category: 'chat',
  },
  {
    action: 'approve_plan',
    label: 'Approve plan',
    description: 'Approve the current plan in planning mode',
    default_shortcut: 'mod+enter',
    category: 'chat',
  },
  {
    action: 'approve_plan_yolo',
    label: 'Approve plan (Full access)',
    description: 'Approve the current plan with Full access',
    default_shortcut: 'mod+shift+alt+y',
    category: 'chat',
  },
  {
    action: 'deny_permission',
    label: 'Deny tool permission',
    description: 'Deny the pending tool permission request',
    default_shortcut: 'mod+shift+backspace',
    category: 'chat',
  },
  {
    action: 'approve_plan_clear_context',
    label: 'Clear context with Full access',
    description:
      'Approve plan, clear context, and start a new session with Full access',
    default_shortcut: 'mod+shift+y',
    category: 'chat',
  },
  {
    action: 'approve_plan_clear_context_build',
    label: 'Clear context with selected permissions',
    description:
      'Approve plan, clear context, and start a new session with selected permissions',
    default_shortcut: 'mod+shift+enter',
    category: 'chat',
  },
  {
    action: 'approve_plan_worktree_build',
    label: 'Worktree approval',
    description:
      'Approve plan and execute in a new worktree (selected permissions)',
    default_shortcut: 'mod+alt+enter',
    category: 'chat',
  },
  {
    action: 'approve_plan_worktree_yolo',
    label: 'Worktree Full access',
    description: 'Approve plan and execute in a new worktree (Full access)',
    default_shortcut: 'mod+alt+y',
    category: 'chat',
  },
  {
    action: 'new_worktree',
    label: 'New worktree',
    description: 'Create a new worktree in the current project',
    default_shortcut: 'mod+n',
    category: 'navigation',
  },
  {
    action: 'new_worktree_draft',
    label: 'New worktree from a prompt',
    description: 'Write the first prompt, then start a new worktree with it',
    default_shortcut: 'mod+shift+n',
    category: 'navigation',
    nativeOnly: true,
  },
  {
    action: 'focus_canvas_search',
    label: 'Focus canvas search',
    description: 'Focus the search input on canvas views',
    default_shortcut: 'slash',
    category: 'navigation',
  },
  {
    action: 'toggle_terminal',
    label: 'Toggle terminal',
    description: 'Show or hide the terminal panel',
    default_shortcut: 'mod+backquote',
    category: 'chat',
  },
  {
    action: 'toggle_browser',
    label: 'Toggle browser',
    description:
      'Show or hide the embedded browser (side pane, bottom panel, or session drawer)',
    default_shortcut: 'mod+shift+backquote',
    category: 'navigation',
  },
  {
    action: 'open_scripts_menu',
    label: 'Run package script',
    description: 'Open a modal to run a package.json script',
    default_shortcut: 'mod+shift+s',
    category: 'navigation',
  },
  {
    action: 'toggle_zen_mode',
    label: 'Toggle zen mode',
    description:
      'Full-screen the active session: hide session tabs and top chrome',
    default_shortcut: 'mod+shift+z',
    category: 'navigation',
  },
  {
    action: 'clear_session_context',
    label: 'Clear session context',
    description: 'Clear the current chat history and start with fresh context',
    default_shortcut: '',
    category: 'chat',
  },
  {
    action: 'toggle_session_label',
    label: 'Toggle label',
    description: 'Mark/unmark session with "Needs testing" label',
    default_shortcut: 'mod+s',
    category: 'chat',
  },
  {
    action: 'open_provider_dropdown',
    label: 'Open provider dropdown',
    description: 'Open the provider selector dropdown',
    default_shortcut: 'mod+shift+p',
    category: 'chat',
  },
  {
    action: 'open_model_dropdown',
    label: 'Open model dropdown',
    description: 'Open the model selector dropdown',
    default_shortcut: 'mod+shift+m',
    category: 'chat',
  },
  {
    action: 'open_thinking_dropdown',
    label: 'Open thinking dropdown',
    description: 'Open the thinking/effort level dropdown',
    default_shortcut: 'mod+shift+e',
    category: 'chat',
  },
  {
    action: 'open_unread_sessions',
    label: 'Finished sessions',
    description: 'Open the finished/unread sessions popover',
    default_shortcut: 'mod+shift+f',
    category: 'navigation',
  },
  {
    action: 'cancel_prompt',
    label: 'Cancel prompt',
    description: 'Cancel the running Claude process for the current session',
    default_shortcut: 'mod+alt+backspace',
    category: 'chat',
  },
  {
    action: 'scroll_chat_up',
    label: 'Scroll chat up',
    description: 'Scroll the chat message list up by one page',
    default_shortcut: 'mod+arrowup',
    category: 'chat',
  },
  {
    action: 'scroll_chat_down',
    label: 'Scroll chat down',
    description: 'Scroll the chat message list down by one page',
    default_shortcut: 'mod+arrowdown',
    category: 'chat',
  },
  {
    action: 'scroll_chat_up_medium',
    label: 'Scroll chat up (medium)',
    description: 'Scroll the chat message list up by a medium increment',
    default_shortcut: 'mod+alt+arrowup',
    category: 'chat',
  },
  {
    action: 'scroll_chat_down_medium',
    label: 'Scroll chat down (medium)',
    description: 'Scroll the chat message list down by a medium increment',
    default_shortcut: 'mod+alt+arrowdown',
    category: 'chat',
  },
  {
    action: 'scroll_chat_up_small',
    label: 'Scroll chat up (small)',
    description: 'Scroll the chat message list up by a small increment',
    default_shortcut: 'arrowup',
    category: 'chat',
  },
  {
    action: 'scroll_chat_down_small',
    label: 'Scroll chat down (small)',
    description: 'Scroll the chat message list down by a small increment',
    default_shortcut: 'arrowdown',
    category: 'chat',
  },
  {
    action: 'open_quick_menu',
    label: 'Details',
    description: 'Toggle the details menu',
    default_shortcut: 'mod+period',
    category: 'navigation',
  },
  {
    action: 'open_command_palette',
    label: 'Command palette',
    description: 'Open or close the command palette',
    default_shortcut: 'mod+k',
    category: 'navigation',
  },
  {
    action: 'search_chat',
    label: 'Search chat',
    description: 'Open in-chat text search (find in messages)',
    default_shortcut: 'mod+f',
    category: 'chat',
  },
]

// Helper to convert shortcut string to display format
export function formatShortcutDisplay(
  shortcut: ShortcutString | undefined | null
): string {
  if (!shortcut) return ''

  // On macOS web, Cmd shortcuts are intercepted by the browser.
  // Ctrl+key already works (both map to "mod"). Use a text label because the
  // Control glyph is not available in all browser fonts.
  const isWeb = !hasNativeBridge()
  const useMacCtrl = isClientMacOS && isWeb

  return shortcut
    .split('+')
    .map(part => {
      switch (part) {
        case 'mod':
          return useMacCtrl ? 'Ctrl' : isClientMacOS ? '⌘' : 'Ctrl'
        case 'shift':
          return isClientMacOS ? '⇧' : 'Shift'
        case 'alt':
          return isClientMacOS ? '⌥' : 'Alt'
        case 'comma':
          return ','
        case 'period':
          return '.'
        case 'arrowup':
          return '↑'
        case 'arrowdown':
          return '↓'
        case 'arrowleft':
          return '←'
        case 'arrowright':
          return '→'
        case 'slash':
          return '/'
        case 'backspace':
          return isClientMacOS ? '⌫' : 'Backspace'
        case 'enter':
          return isClientMacOS ? '↩' : 'Enter'
        case 'tab':
          return 'Tab'
        case 'escape':
          return 'Esc'
        case 'backquote':
          return '`'
        default:
          return part.toUpperCase()
      }
    })
    .join(' + ')
}

/**
 * Primary modifier for "mod" shortcuts.
 * - macOS native app: Command (metaKey) — Control must pass through to terminals
 *   (e.g. Ctrl+T) instead of opening a new session (issue #615)
 * - macOS web: Control (browser intercepts Cmd)
 * - Windows/Linux: Control
 */
export function isModKeyEvent(
  e: Pick<KeyboardEvent, 'metaKey' | 'ctrlKey'>
): boolean {
  return isClientMacOS && isNativeApp() ? e.metaKey : e.ctrlKey
}

// Helper to parse keyboard event into shortcut string
export function eventToShortcutString(e: KeyboardEvent): ShortcutString | null {
  // Ignore modifier-only presses
  if (['Meta', 'Control', 'Alt', 'Shift'].includes(e.key)) {
    return null
  }

  // On macOS native, Control chords are not app "mod" shortcuts. Returning null
  // lets them reach focused terminals (Ctrl+T, Ctrl+R, …) instead of matching
  // mod+t / mod+r / etc. Issue #615.
  if (isClientMacOS && isNativeApp() && e.ctrlKey && !e.metaKey) {
    return null
  }

  const parts: string[] = []
  if (isModKeyEvent(e)) parts.push('mod')
  if (e.shiftKey) parts.push('shift')
  if (e.altKey) parts.push('alt')

  // Prefer physical key codes when possible so Option/Alt modified letters
  // on macOS (e.g. Alt+M -> µ, Alt+E -> Dead) still map to alt+m / alt+e.
  const keyFromCode = keyboardCodeToShortcutKey(e.code)
  if (keyFromCode) {
    parts.push(keyFromCode)
    return parts.join('+')
  }

  // Normalize key names
  let key = e.key.toLowerCase()
  if (key === ',') key = 'comma'
  if (key === '.') key = 'period'
  if (key === '/') key = 'slash'
  if (key === '\\') key = 'backslash'
  if (key === '[') key = 'bracketleft'
  if (key === ']') key = 'bracketright'
  if (key === ';') key = 'semicolon'
  if (key === "'") key = 'quote'
  if (key === '`') key = 'backquote'
  if (key === '-') key = 'minus'
  if (key === '=') key = 'equal'
  if (key === 'delete') key = 'backspace'

  parts.push(key)

  return parts.join('+')
}

function keyboardCodeToShortcutKey(code: string): string | null {
  if (code.startsWith('Key') && code.length === 4) {
    return code.slice(3).toLowerCase()
  }
  if (code.startsWith('Digit') && code.length === 6) {
    return code.slice(5)
  }

  switch (code) {
    case 'Comma':
      return 'comma'
    case 'Period':
      return 'period'
    case 'Slash':
      return 'slash'
    case 'Backslash':
      return 'backslash'
    case 'BracketLeft':
      return 'bracketleft'
    case 'BracketRight':
      return 'bracketright'
    case 'Semicolon':
      return 'semicolon'
    case 'Quote':
      return 'quote'
    case 'Backquote':
      return 'backquote'
    case 'Minus':
      return 'minus'
    case 'Equal':
      return 'equal'
    case 'ArrowUp':
      return 'arrowup'
    case 'ArrowDown':
      return 'arrowdown'
    case 'ArrowLeft':
      return 'arrowleft'
    case 'ArrowRight':
      return 'arrowright'
    case 'Enter':
      return 'enter'
    case 'Tab':
      return 'tab'
    case 'Escape':
      return 'escape'
    case 'Backspace':
      return 'backspace'
    case 'Delete':
      // Treat forward delete as backspace so mod+alt+delete also matches
      // cancel shortcuts across keyboard layouts/devices.
      return 'backspace'
    case 'Space':
      return 'space'
    default:
      return null
  }
}

// Helper to check if an event matches a shortcut string
export function eventMatchesShortcut(
  e: KeyboardEvent,
  shortcut: ShortcutString
): boolean {
  const eventShortcut = eventToShortcutString(e)
  return eventShortcut === shortcut
}
