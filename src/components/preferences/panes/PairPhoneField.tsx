import { useMemo, useState } from 'react'
import { encode } from 'uqr'
import { Copy, Eye, EyeOff } from '@/components/icons/reicon'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { copyToClipboard } from '@/lib/clipboard'
import { buildPairingLink } from '@/lib/pairing-link'
import { toast } from 'sonner'
import { InlineField } from '../InlineField'

/** Empty modules around the code, which scanners need. */
const QUIET_ZONE = 4

function QrCode({ text }: { text: string }) {
  const path = useMemo(() => {
    const { data } = encode(text, { ecc: 'M' })
    let d = ''
    data.forEach((row, y) =>
      row.forEach((dark, x) => {
        if (dark) d += `M${x + QUIET_ZONE} ${y + QUIET_ZONE}h1v1h-1z`
      })
    )
    return { d, size: data.length + QUIET_ZONE * 2 }
  }, [text])
  return (
    <svg
      role="img"
      aria-label="Pairing QR code"
      viewBox={`0 0 ${path.size} ${path.size}`}
      className="size-52 rounded-md bg-white"
      shapeRendering="crispEdges"
    >
      <path d={path.d} fill="#000" />
    </svg>
  )
}

interface PairPhoneFieldProps {
  /** The address Jean listens on, as a first guess of what the phone uses. */
  defaultUrl: string
  token: string
  /** Machine name the phone app shows for this server. */
  name?: string
}

/**
 * A QR code the Jean phone app scans to add this server (mobile/). It holds
 * the access token, so it stays hidden until asked for.
 */
export function PairPhoneField({
  defaultUrl,
  token,
  name = '',
}: PairPhoneFieldProps) {
  const [url, setUrl] = useState(defaultUrl)
  const [shown, setShown] = useState(false)
  const link = buildPairingLink(url, token, name)

  const handleCopy = async () => {
    if (!link) return
    try {
      await copyToClipboard(link)
      toast.success('Pairing link copied')
    } catch (error) {
      toast.error(`Failed to copy: ${error}`)
    }
  }

  return (
    <InlineField
      label="Pair a phone"
      description="Scan with the Jean phone app or the iPhone camera. The code holds the access token: show it only to your own devices."
      layout="stacked"
    >
      <div className="flex flex-col gap-3">
        <div className="flex items-center gap-2">
          <Input
            type="url"
            aria-label="Address the phone uses"
            className="flex-1 font-mono text-base md:text-xs"
            value={url}
            onChange={event => setUrl(event.target.value)}
            placeholder="https://devbox.tailnet.ts.net"
          />
          <Button
            variant="outline"
            size="sm"
            onClick={() => setShown(value => !value)}
          >
            {shown ? (
              <EyeOff className="size-3.5" />
            ) : (
              <Eye className="size-3.5" />
            )}
            {shown ? 'Hide QR code' : 'Show QR code'}
          </Button>
        </div>
        <p className="text-xs text-muted-foreground">
          Use the address the phone reaches, for example a LAN, Tailscale or{' '}
          <code className="text-foreground">tailscale serve</code> address.
        </p>
        {shown &&
          (link ? (
            <div className="flex items-end gap-3">
              <QrCode text={link} />
              <Button variant="ghost" size="sm" onClick={handleCopy}>
                <Copy className="size-3.5" />
                Copy link
              </Button>
            </div>
          ) : (
            <p role="alert" className="text-xs text-destructive">
              Enter an address that starts with http:// or https://.
            </p>
          ))}
      </div>
    </InlineField>
  )
}
