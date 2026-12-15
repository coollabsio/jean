import { useEffect } from 'react'
import { startDesktopActivityReporting } from '@/lib/desktop-activity'
import { isJeanMobileShell } from '@/lib/mobile-shell'
import { startPushOpenHandler } from '@/lib/push-open'
import { startPushRegistration } from '@/lib/push-registration'

/**
 * Phone app: registers for push notifications with every online machine, and
 * opens the session of a tapped push. Desktop and web: tells the machines
 * when the user is here, so they hold back phone pushes.
 */
export function usePushRegistration(): void {
  useEffect(() => {
    if (!isJeanMobileShell()) return startDesktopActivityReporting()
    const stopRegistration = startPushRegistration()
    const stopOpenHandler = startPushOpenHandler()
    return () => {
      stopRegistration()
      stopOpenHandler()
    }
  }, [])
}
