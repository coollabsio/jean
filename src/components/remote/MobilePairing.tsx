import { useEffect, useState } from 'react'
import { invoke, listenLocal } from '@/lib/transport'
import { logger } from '@/lib/logger'
import { parsePairingLink, type PairingLink } from '@/lib/pairing-link'
import { RemoteConnectionsDialog } from './RemoteConnectionsDialog'

/**
 * Opens the Machines dialog filled in when the phone app gets a pairing link
 * from a deep link (mobile/pairing.go). The app keeps the link until the page
 * takes it, so a link that starts the app is not lost.
 */
export function MobilePairing() {
  const [link, setLink] = useState<PairingLink | null>(null)

  useEffect(() => {
    let disposed = false
    const takeLink = async () => {
      try {
        const raw = await invoke<string>('take_mobile_pair_link')
        const parsed = raw ? parsePairingLink(raw) : null
        if (parsed && !disposed) setLink(parsed)
      } catch (error) {
        logger.warn('Failed to take the pairing link', { error })
      }
    }
    void takeLink()
    const unlisten = listenLocal('mobile:pair-link', () => void takeLink())
    return () => {
      disposed = true
      void unlisten.then(fn => fn())
    }
  }, [])

  return (
    <RemoteConnectionsDialog
      open={link !== null}
      onOpenChange={open => {
        if (!open) setLink(null)
      }}
      pairing={link}
      showTrigger={false}
    />
  )
}
