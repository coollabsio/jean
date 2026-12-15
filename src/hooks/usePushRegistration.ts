import { useEffect } from 'react'
import { isJeanMobileShell } from '@/lib/mobile-shell'
import { startPushOpenHandler } from '@/lib/push-open'
import { startPushRegistration } from '@/lib/push-registration'

/**
 * Registers the phone app for push notifications with every online machine,
 * and opens the session of a tapped push.
 */
export function usePushRegistration(): void {
  useEffect(() => {
    if (!isJeanMobileShell()) return
    const stopRegistration = startPushRegistration()
    const stopOpenHandler = startPushOpenHandler()
    return () => {
      stopRegistration()
      stopOpenHandler()
    }
  }, [])
}
