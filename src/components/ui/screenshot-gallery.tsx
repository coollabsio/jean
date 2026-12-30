import { cn } from '@/lib/utils'
import {
  PathImage,
  fileName,
  openImageGallery,
} from '@/components/chat/ImageGallery'

/** Cards behind the front screenshot, fanned out like a deck. */
const BACK_CARD_CLASSES = [
  'rotate-[3deg] brightness-95 group-hover:rotate-[4deg]',
  'rotate-[6deg] brightness-90 group-hover:rotate-[8deg]',
]

/**
 * Room under the deck, by number of back cards. A card turned by `a` drops its
 * right corner by `sin(a)` of its width, so this is sin(hover angle) in %.
 */
const FAN_SPACE_CLASSES = ['', 'pt-[7%]', 'pt-[14%]']

/** Screenshots as a stacked deck; a click opens the full gallery. */
export function ScreenshotGallery({
  paths,
  serverId,
  sessionId,
}: {
  paths: string[]
  serverId?: string
  /** Opens the session's whole gallery at the front screenshot. */
  sessionId?: string
}) {
  const [front, ...rest] = paths
  if (!front) return null
  const backCards = rest.slice(0, BACK_CARD_CLASSES.length)

  return (
    <div className="my-4 flex flex-col items-start">
      <div className="mr-16 mb-4">
        <button
          type="button"
          onClick={() =>
            openImageGallery({ sessionId, serverId, paths, initialPath: front })
          }
          aria-label={
            paths.length > 1
              ? `Open ${paths.length} screenshots`
              : `Open ${fileName(front)}`
          }
          className="group relative block cursor-pointer rounded-2xl focus:outline-none focus-visible:ring-2 focus-visible:ring-ring"
        >
          {backCards
            .map((path, index) => (
              <div
                // react-doctor-disable-next-line react-doctor/no-array-index-as-key -- cards are a fixed slice of the message; paths may repeat
                key={`${index}-${path}`}
                className={cn(
                  'absolute inset-0 origin-bottom-left overflow-hidden rounded-2xl border border-border/60 bg-muted shadow-md transition-transform duration-200 ease-out',
                  BACK_CARD_CLASSES[index]
                )}
              >
                <PathImage
                  path={path}
                  serverId={serverId}
                  className="size-full object-cover object-left-top"
                />
              </div>
            ))
            .reverse()}
          <div className="relative overflow-hidden rounded-2xl border border-border/60 bg-muted shadow-lg transition-transform duration-200 ease-out group-hover:-translate-y-0.5">
            <PathImage
              path={front}
              serverId={serverId}
              className="block max-h-80 min-h-40 w-auto min-w-40 max-w-[min(28rem,70vw)] object-contain"
            />
          </div>
        </button>
        <div aria-hidden className={FAN_SPACE_CLASSES[backCards.length]} />
      </div>
    </div>
  )
}
