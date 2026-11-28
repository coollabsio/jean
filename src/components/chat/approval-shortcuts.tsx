import { useEffect, useEffectEvent } from 'react'
import { Kbd } from '@/components/ui/kbd'
import { usePreferences } from '@/services/preferences'
import {
  DEFAULT_KEYBINDINGS,
  formatShortcutDisplay,
  type KeybindingAction,
} from '@/types/keybindings'

type ApprovalShortcutAction =
  | 'approve_plan'
  | 'approve_plan_yolo'
  | 'deny_permission'

/** Shortcut hint for an approval card button, using the user's keybinding. */
export function ApprovalShortcutKbd({
  action,
}: {
  action: ApprovalShortcutAction
}) {
  const { data: preferences } = usePreferences()
  const shortcut = formatShortcutDisplay(
    preferences?.keybindings?.[action satisfies KeybindingAction] ??
      DEFAULT_KEYBINDINGS[action]
  )
  if (!shortcut) return null
  return (
    <Kbd aria-hidden="true" modHint className="ml-1.5">
      {shortcut}
    </Kbd>
  )
}

/**
 * Wire the global approve / Full access / deny keybindings to an approval
 * card. Pass `undefined` for a handler the card does not offer.
 */
export function useApprovalShortcuts({
  enabled = true,
  onApprove,
  onApproveYolo,
  onDeny,
}: {
  enabled?: boolean
  onApprove?: () => void
  onApproveYolo?: () => void
  onDeny?: () => void
}) {
  const approve = useEffectEvent(() => onApprove?.())
  const approveYolo = useEffectEvent(() => onApproveYolo?.())
  const deny = useEffectEvent(() => onDeny?.())

  useEffect(() => {
    if (!enabled) return
    const listeners: [string, () => void][] = [
      ['answer-question', () => approve()],
      ['approve-plan-yolo', () => approveYolo()],
      ['deny-permission', () => deny()],
    ]
    for (const [name, handler] of listeners)
      window.addEventListener(name, handler)
    return () => {
      for (const [name, handler] of listeners)
        window.removeEventListener(name, handler)
    }
  }, [enabled])
}
