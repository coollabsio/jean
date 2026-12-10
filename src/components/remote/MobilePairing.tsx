import { useEffect, useState } from 'react'
import { toast } from 'sonner'
import { invoke, listenLocal } from '@/lib/transport'
import { logger } from '@/lib/logger'
import { parsePairingLink, type PairingLink } from '@/lib/pairing-link'
import { RemoteConnectionsDialog } from './RemoteConnectionsDialog'

/** Window event that scans a pairing QR code with the phone camera. */
export const SCAN_PAIR_CODE_EVENT = 'scan-mobile-pair-code'

/**
 * Opens the Machines dialog filled in when the phone app gets a pairing link
 * from a deep link (mobile/pairing.go) or a scanned QR code. The app keeps the
 * deep link until the page takes it, so a link that starts the app is not lost.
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
    const scanCode = async () => {
      try {
        const raw = await invoke<string>('scan_mobile_pair_code')
        if (!raw || disposed) return
        const parsed = parsePairingLink(raw)
        if (parsed) setLink(parsed)
        else toast.error('This QR code is not a Jean pairing code.')
      } catch (error) {
        toast.error(error instanceof Error ? error.message : String(error))
      }
    }
    const onScan = () => void scanCode()
    void takeLink()
    const unlisten = listenLocal('mobile:pair-link', () => void takeLink())
    window.addEventListener(SCAN_PAIR_CODE_EVENT, onScan)
    return () => {
      disposed = true
      void unlisten.then(fn => fn())
      window.removeEventListener(SCAN_PAIR_CODE_EVENT, onScan)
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
