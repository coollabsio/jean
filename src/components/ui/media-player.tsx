import { useState } from 'react'
import { Play } from '@/components/icons/reicon'
import { mediaPreviewSrc } from '@/lib/media-preview'
import { getFilename } from '@/lib/path-utils'
import { convertProjectFileSrc } from '@/lib/transport'

interface MediaPlayerProps {
  source: string
  serverId?: string
  kind: 'audio' | 'video'
  web?: boolean
  compact?: boolean
}

/** Key by source and owner to discard playback and fallback state on change. */
export function MediaPlayer({
  source,
  serverId,
  kind,
  web = false,
  compact = false,
}: MediaPlayerProps) {
  const [fallback, setFallback] = useState<string>()
  const [failed, setFailed] = useState(false)
  const [activated, setActivated] = useState(false)
  const Player = kind
  const stream = web ? source : convertProjectFileSrc(serverId, source)

  async function handleError() {
    if (web || fallback) {
      setFailed(true)
      return
    }
    try {
      setFallback(await mediaPreviewSrc(serverId, source))
    } catch {
      setFailed(true)
    }
  }

  if (!web && stream === source && !fallback) {
    return <span role="alert">Cannot connect to the file’s server.</span>
  }
  if (failed) {
    return (
      <span role="alert" className="p-3 text-sm text-destructive">
        Cannot play this {kind}. Check that the file is accessible and your
        device supports its format.
      </span>
    )
  }

  // Never contact a website just because a chat message was rendered.
  if (web && !activated) {
    return (
      <button
        type="button"
        onClick={() => setActivated(true)}
        className={`flex items-center justify-center gap-2 text-sm font-medium cursor-pointer ${kind === 'video' ? 'aspect-video bg-black text-white' : 'h-12 bg-muted hover:bg-accent'}`}
      >
        <Play className="size-4" /> Play {kind}
      </button>
    )
  }
  return (
    <Player
      aria-label={getFilename(web ? new URL(source).pathname : source)}
      src={fallback ?? stream}
      controls
      playsInline
      autoPlay={activated}
      preload="metadata"
      className={
        kind === 'video'
          ? compact
            ? 'w-full aspect-video bg-black object-contain'
            : 'w-full max-h-full sm:max-h-[65vh] rounded-md bg-black'
          : 'w-full min-w-0'
      }
      onError={handleError}
    />
  )
}
