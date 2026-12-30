import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Search, X } from '@/components/icons/reicon'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { usePreferences, usePatchPreferences } from '@/services/preferences'
import { isNativeApp } from '@/lib/environment'
import { cn } from '@/lib/utils'
import { KeyRecorder } from '../KeyRecorder'
import { matchesKeybinding } from '../keybinding-filter'
import { SettingsSection } from '../SettingsSection'
import {
  KEYBINDING_DEFINITIONS,
  DEFAULT_KEYBINDINGS,
  type KeybindingAction,
  type KeybindingDefinition,
} from '@/types/keybindings'

const KEYBINDING_HIGHLIGHT_DURATION_MS = 1800

export function getKeybindingRowId(action: KeybindingAction): string {
  return `settings-keybinding-${action}`
}

const KeybindingRow: React.FC<{
  definition: KeybindingDefinition
  value: string
  onChange: (action: KeybindingAction, shortcut: string) => void
  checkConflict: (shortcut: string) => string | null
  disabled: boolean
  rowId?: string
  highlighted?: boolean
}> = ({
  definition,
  value,
  onChange,
  checkConflict,
  disabled,
  rowId,
  highlighted = false,
}) => (
  <div
    id={rowId}
    data-settings-target={definition.action}
    className={cn(
      'grid gap-x-3 gap-y-1 rounded-md px-2 py-1 transition-colors sm:grid-cols-[minmax(0,1fr)_auto] sm:items-center',
      highlighted ? 'bg-accent/60 ring-1 ring-inset ring-border' : ''
    )}
  >
    <div className="min-w-0 space-y-0.5">
      <div className="text-sm leading-5 text-foreground">
        <Label className="inline text-sm text-foreground">
          {definition.label}
        </Label>
        <span className="ml-1.5 inline-block rounded-sm bg-muted px-1 align-[1px] text-2xs font-medium uppercase leading-4 tracking-wide text-muted-foreground">
          {categoryTitles[definition.category] ?? definition.category}
        </span>
      </div>
      <p className="text-xs leading-4 text-muted-foreground">
        {definition.description}
      </p>
    </div>
    <KeyRecorder
      value={value}
      defaultValue={definition.default_shortcut}
      onChange={shortcut => onChange(definition.action, shortcut)}
      checkConflict={checkConflict}
      disabled={disabled}
    />
  </div>
)

const categoryTitles: Record<string, string> = {
  chat: 'Chat',
  navigation: 'Navigation',
  git: 'Git',
}

const categoryOrder = ['chat', 'navigation', 'git']

interface KeybindingsPaneProps {
  searchTargetAction?: KeybindingAction | null
}

export const KeybindingsPane: React.FC<KeybindingsPaneProps> = ({
  searchTargetAction = null,
}) => {
  const { data: preferences } = usePreferences()
  const patchPreferences = usePatchPreferences()
  const [highlightedAction, setHighlightedAction] =
    useState<KeybindingAction | null>(null)
  const [filter, setFilter] = useState('')
  const highlightTimeoutRef = useRef<NodeJS.Timeout | null>(null)

  const keybindings = preferences?.keybindings ?? DEFAULT_KEYBINDINGS

  const sortedBindings = useMemo(() => {
    const native = isNativeApp()
    return KEYBINDING_DEFINITIONS.filter(def => native || !def.nativeOnly).sort(
      (a, b) => {
        const categoryDelta =
          categoryOrder.indexOf(a.category) - categoryOrder.indexOf(b.category)
        if (categoryDelta !== 0) return categoryDelta
        return a.label.localeCompare(b.label)
      }
    )
  }, [])

  const visibleBindings = sortedBindings.filter(def =>
    matchesKeybinding(
      def,
      keybindings[def.action] ?? def.default_shortcut,
      filter
    )
  )

  // Find conflicts for a given action and shortcut
  const findConflict = useCallback(
    (action: string, shortcut: string): string | null => {
      if (!shortcut) return null

      for (const [otherAction, otherShortcut] of Object.entries(keybindings)) {
        if (otherAction !== action && otherShortcut === shortcut) {
          const def = KEYBINDING_DEFINITIONS.find(d => d.action === otherAction)
          return def ? `Already used by "${def.label}"` : 'Already in use'
        }
      }
      return null
    },
    [keybindings]
  )

  const handleChange = useCallback(
    (action: KeybindingAction, shortcut: string) => {
      if (!preferences) return

      // Check for conflicts before saving
      const conflict = findConflict(action, shortcut)
      if (conflict) {
        // Don't save if there's a conflict
        return
      }

      patchPreferences.mutate({
        keybindings: {
          ...keybindings,
          [action]: shortcut,
        },
      })
    },
    [preferences, keybindings, patchPreferences, findConflict]
  )

  useEffect(() => {
    return () => {
      if (highlightTimeoutRef.current) {
        clearTimeout(highlightTimeoutRef.current)
      }
    }
  }, [])

  // react-doctor-disable-next-line react-doctor/no-derived-state-effect -- scrolls to a search target and shows a highlight that a timer clears
  useEffect(() => {
    if (!searchTargetAction) return

    const targetId = getKeybindingRowId(searchTargetAction)
    const target = document.getElementById(targetId)
    target?.scrollIntoView({ behavior: 'smooth', block: 'center' })

    // react-doctor-disable-next-line react-doctor/no-derived-state -- transient highlight that a timer clears; not derivable from searchTargetAction alone
    setHighlightedAction(searchTargetAction)
    if (highlightTimeoutRef.current) {
      clearTimeout(highlightTimeoutRef.current)
    }
    highlightTimeoutRef.current = setTimeout(() => {
      setHighlightedAction(current =>
        current === searchTargetAction ? null : current
      )
      highlightTimeoutRef.current = null
    }, KEYBINDING_HIGHLIGHT_DURATION_MS)
  }, [searchTargetAction])

  return (
    <div className="space-y-6">
      <div className="relative">
        <Search className="pointer-events-none absolute left-3 top-1/2 size-3.5 -translate-y-1/2 text-muted-foreground" />
        <Input
          value={filter}
          onChange={e => setFilter(e.target.value)}
          placeholder="Search by action or keys..."
          aria-label="Search keybindings"
          className="px-9"
        />
        {filter && (
          <button
            type="button"
            aria-label="Clear search"
            onClick={() => setFilter('')}
            className="absolute right-2 top-1/2 -translate-y-1/2 rounded p-1 text-muted-foreground hover:text-foreground"
          >
            <X className="size-3.5" />
          </button>
        )}
      </div>
      <SettingsSection title="Keybindings">
        <div id="pref-keybindings-section-keybindings" className="-mx-2 grid">
          {visibleBindings.map(def => (
            <KeybindingRow
              key={def.action}
              definition={def}
              value={keybindings[def.action] ?? def.default_shortcut}
              onChange={handleChange}
              checkConflict={(shortcut: string) =>
                findConflict(def.action, shortcut)
              }
              disabled={patchPreferences.isPending}
              rowId={getKeybindingRowId(def.action)}
              highlighted={highlightedAction === def.action}
            />
          ))}
          {visibleBindings.length === 0 && (
            <p className="px-2 py-1 text-sm text-muted-foreground">
              No keybindings found.
            </p>
          )}
        </div>
      </SettingsSection>
    </div>
  )
}
