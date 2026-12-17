import { useEffect } from 'react'
import { toast } from 'sonner'
import { hasLocalMachine } from '@/lib/mobile-shell'
import { needsTokenRegeneration } from '@/lib/web-access-token'
import { usePreferences } from '@/services/preferences'
import { useUIStore } from '@/store/ui-store'

const TOAST_ID = 'web-access-token-exposed'

/**
 * Asks once per launch to regenerate the Web Access token that earlier Jean
 * versions wrote into CLI config files. The phone app does not show it: it
 * has no local machine and cannot regenerate the token.
 */
export function useWebAccessTokenNotice() {
  const { data: preferences } = usePreferences()
  const show = hasLocalMachine() && needsTokenRegeneration(preferences)

  useEffect(() => {
    if (!show) {
      toast.dismiss(TOAST_ID)
      return
    }
    toast.warning('Regenerate your Web Access token', {
      id: TOAST_ID,
      description:
        'Earlier Jean versions wrote it into the config files of your coding agents.',
      duration: Infinity,
      action: {
        label: 'Open Web Access',
        onClick: () => useUIStore.getState().openPreferencesPane('web-access'),
      },
    })
  }, [show])
}
