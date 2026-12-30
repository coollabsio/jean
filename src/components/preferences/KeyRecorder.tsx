import React, { useState, useEffect, useCallback, useRef } from 'react'
import { Button } from '@/components/ui/button'
import { RotateCcw } from '@/components/icons/reicon'
import {
  Tooltip,
  TooltipTrigger,
  TooltipContent,
} from '@/components/ui/tooltip'
import { cn } from '@/lib/utils'
import {
  formatShortcutDisplay,
  eventToShortcutString,
  type ShortcutString,
} from '@/types/keybindings'
import { isClientMacOS } from '@/lib/platform'
import { hasNativeBridge } from '@/lib/native-bridge'

// Labels of the currently held modifiers
function getModifierLabels(modifiers: {
  meta: boolean
  ctrl: boolean
  shift: boolean
  alt: boolean
}): string[] {
  const isWeb = !hasNativeBridge()
  const useMacCtrl = isClientMacOS && isWeb

  const parts: string[] = []
  if (modifiers.meta || modifiers.ctrl)
    parts.push(useMacCtrl ? 'Ctrl' : isClientMacOS ? '⌘' : 'Ctrl')
  if (modifiers.shift) parts.push(isClientMacOS ? '⇧' : 'Shift')
  if (modifiers.alt) parts.push(isClientMacOS ? '⌥' : 'Alt')

  return parts
}

// A span, not <Kbd>: App.css hides <kbd> in web access and on mobile, but this
// is the setting value and must always show.
function KeyCap({
  children,
  conflict,
}: {
  children: React.ReactNode
  conflict: boolean
}) {
  return (
    <span
      className={cn(
        'inline-flex h-5 min-w-5 items-center justify-center rounded border border-border bg-muted px-1 font-sans text-xs font-medium leading-none text-foreground',
        conflict && 'border-destructive/50 bg-destructive/10 text-destructive'
      )}
    >
      {children}
    </span>
  )
}

interface KeyRecorderProps {
  value: ShortcutString
  defaultValue: ShortcutString
  onChange: (shortcut: ShortcutString) => void
  checkConflict: (shortcut: string) => string | null
  disabled?: boolean
}

export const KeyRecorder: React.FC<KeyRecorderProps> = ({
  value,
  defaultValue,
  onChange,
  checkConflict,
  disabled,
}) => {
  const [isRecording, setIsRecording] = useState(false)
  const [heldModifiers, setHeldModifiers] = useState({
    meta: false,
    ctrl: false,
    shift: false,
    alt: false,
  })
  // Track pending shortcut that has a conflict (shown but not saved)
  const [pendingConflict, setPendingConflict] = useState<{
    shortcut: string
    message: string
  } | null>(null)
  const buttonRef = useRef<HTMLButtonElement>(null)

  const handleKeyDown = useCallback(
    (e: KeyboardEvent) => {
      if (!isRecording) return

      e.preventDefault()
      e.stopPropagation()

      // Update held modifiers for display
      setHeldModifiers({
        meta: e.metaKey,
        ctrl: e.ctrlKey,
        shift: e.shiftKey,
        alt: e.altKey,
      })

      // ESC to cancel recording
      if (e.key === 'Escape') {
        setIsRecording(false)
        setHeldModifiers({ meta: false, ctrl: false, shift: false, alt: false })
        setPendingConflict(null)
        return
      }

      // Backspace to clear
      if (e.key === 'Backspace' && !e.metaKey && !e.ctrlKey) {
        onChange('')
        setIsRecording(false)
        setHeldModifiers({ meta: false, ctrl: false, shift: false, alt: false })
        setPendingConflict(null)
        return
      }

      const shortcut = eventToShortcutString(e)
      if (shortcut) {
        // Check for conflict before accepting
        const conflict = checkConflict(shortcut)
        if (conflict) {
          // Show the conflict but don't save
          setPendingConflict({ shortcut, message: conflict })
          setIsRecording(false)
          setHeldModifiers({
            meta: false,
            ctrl: false,
            shift: false,
            alt: false,
          })
        } else {
          // No conflict, save it
          onChange(shortcut)
          setIsRecording(false)
          setHeldModifiers({
            meta: false,
            ctrl: false,
            shift: false,
            alt: false,
          })
          setPendingConflict(null)
        }
      }
    },
    [isRecording, onChange, checkConflict]
  )

  const handleKeyUp = useCallback(
    (e: KeyboardEvent) => {
      if (!isRecording) return

      // Update held modifiers when keys are released
      setHeldModifiers({
        meta: e.metaKey,
        ctrl: e.ctrlKey,
        shift: e.shiftKey,
        alt: e.altKey,
      })
    },
    [isRecording]
  )

  useEffect(() => {
    if (isRecording) {
      document.addEventListener('keydown', handleKeyDown, true)
      document.addEventListener('keyup', handleKeyUp, true)
      return () => {
        document.removeEventListener('keydown', handleKeyDown, true)
        document.removeEventListener('keyup', handleKeyUp, true)
      }
    }
  }, [isRecording, handleKeyDown, handleKeyUp])

  // Click outside to cancel recording
  useEffect(() => {
    if (!isRecording) return

    const handleClickOutside = (e: MouseEvent) => {
      if (buttonRef.current && !buttonRef.current.contains(e.target as Node)) {
        setIsRecording(false)
        setHeldModifiers({ meta: false, ctrl: false, shift: false, alt: false })
      }
    }

    document.addEventListener('mousedown', handleClickOutside)
    return () => document.removeEventListener('mousedown', handleClickOutside)
  }, [isRecording])

  const handleClick = () => {
    if (!disabled) {
      setIsRecording(true)
      setHeldModifiers({ meta: false, ctrl: false, shift: false, alt: false })
      setPendingConflict(null)
    }
  }

  const handleReset = (e: React.MouseEvent) => {
    e.stopPropagation()
    onChange(defaultValue)
    setPendingConflict(null)
  }

  const isModified = value !== defaultValue

  // Check for existing conflict on current value
  const existingConflict = checkConflict(value)

  // Show pending conflict shortcut if there is one, otherwise show current value
  const keys = isRecording
    ? getModifierLabels(heldModifiers)
    : formatShortcutDisplay(pendingConflict?.shortcut ?? value)
        .split(' + ')
        .filter(Boolean)

  // Show pending conflict message, or existing conflict message
  const conflictMessage = pendingConflict?.message ?? existingConflict
  const hasConflict = !!conflictMessage

  return (
    <div className="flex flex-col items-end gap-0.5">
      <div className="flex items-center gap-1">
        <button
          type="button"
          ref={buttonRef}
          onClick={handleClick}
          disabled={disabled}
          className={cn(
            'flex h-7 min-w-7 items-center justify-end gap-1 whitespace-nowrap rounded-md px-1 text-xs text-muted-foreground transition-colors',
            'hover:bg-accent focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring',
            isRecording && 'bg-accent ring-2 ring-primary',
            disabled && 'opacity-50 cursor-not-allowed'
          )}
        >
          {keys.map(key => (
            <KeyCap key={key} conflict={hasConflict && !isRecording}>
              {key}
            </KeyCap>
          ))}
          {isRecording && (
            <span className="px-1">{keys.length ? '…' : 'Press keys…'}</span>
          )}
          {!isRecording && keys.length === 0 && (
            <span className="px-1">Not set</span>
          )}
        </button>

        {/* Fixed slot so shortcut buttons stay aligned with or without reset */}
        <div className="flex size-5 shrink-0 items-center justify-center">
          {(isModified || pendingConflict) && !isRecording && (
            <Tooltip>
              <TooltipTrigger asChild>
                <Button
                  variant="ghost"
                  size="icon"
                  className="size-5"
                  onClick={handleReset}
                  disabled={disabled}
                >
                  <RotateCcw className="h-3 w-3" />
                </Button>
              </TooltipTrigger>
              <TooltipContent>Reset to default</TooltipContent>
            </Tooltip>
          )}
        </div>
      </div>

      {hasConflict && !isRecording && (
        <span className="max-w-40 text-right text-xs text-destructive">
          {conflictMessage}
        </span>
      )}
    </div>
  )
}
