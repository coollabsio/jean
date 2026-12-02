import { useEffect, useState } from 'react'
import { VisuallyHidden } from '@radix-ui/react-visually-hidden'
import {
  ChevronLeft,
  ChevronRight,
  Columns2,
  XIcon,
} from '@/components/icons/reicon'
import {
  DialogContent,
  DialogDescription,
  DialogTitle,
} from '@/components/ui/dialog'
import { cn } from '@/lib/utils'
import { useImageSrc } from './use-image-src'
import { ZoomableImage } from './zoomable-image'
import { usePreviewStore } from '@/store/preview-store'

/**
 * Image paths of a ```screenshots fenced block: one path or URL per line.
 * Tolerates list markers, backticks, and markdown image syntax.
 */
export function parseScreenshotPaths(source: string): string[] {
  return source
    .split('\n')
    .map(line =>
      line
        .trim()
        .replace(/^[-*]\s+/, '')
        .replace(/^!\[[^\]]*\]\((.*)\)$/, '$1')
        .replace(/^`(.*)`$/, '$1')
        .trim()
    )
    .filter(Boolean)
}

const SCREENSHOTS_BLOCK_RE =
  /^ {0,3}(`{3,}|~{3,})[ \t]*screenshots[ \t]*\n([\s\S]*?)^ {0,3}\1[ \t]*$\n?/gm

/**
 * Removes every ```screenshots block from markdown and returns their paths,
 * so a message can show all its screenshots in one gallery at the bottom.
 */
export function extractScreenshotBlocks(markdown: string): {
  text: string
  paths: string[]
} {
  const paths: string[] = []
  const text = markdown.replace(SCREENSHOTS_BLOCK_RE, (_, _fence, body) => {
    paths.push(...parseScreenshotPaths(body))
    return ''
  })
  return { text, paths }
}

function fileName(path: string): string {
  return path.split(/[/\\]/).pop() || path
}

function Screenshot({
  path,
  serverId,
  className,
}: {
  path: string
  serverId?: string
  className?: string
}) {
  const src = useImageSrc(path, serverId)
  return src ? (
    <img
      src={src}
      alt={fileName(path)}
      className={className}
      loading="lazy"
      decoding="async"
    />
  ) : (
    <div className={cn('animate-pulse', className)} />
  )
}

/** Overlay button on the open screenshot; on hover devices it shows on hover. */
const OVERLAY_BUTTON_CLASS =
  'absolute flex size-9 items-center justify-center rounded-full bg-black/60 text-white opacity-0 backdrop-blur-sm transition-opacity hover:bg-black/80 focus-visible:opacity-100 group-hover:opacity-100 [@media(hover:none)]:opacity-100'

/**
 * Preview dialog content: only the screenshot. Close, previous/next and the
 * counter sit on the image; arrow keys step through the screenshots.
 */
function ScreenshotGalleryContent({
  paths,
  serverId,
  initialIndex,
}: {
  paths: string[]
  serverId?: string
  initialIndex: number
}) {
  const [{ openIndex, direction }, setSlide] = useState({
    openIndex: initialIndex,
    direction: 0,
  })
  const hasMany = paths.length > 1
  // This component stays mounted after close (for the close animation and
  // until the next preview), so the arrow listener must follow `open`.
  const open = usePreviewStore(state => state.open)
  const step = (delta: 1 | -1) =>
    setSlide(({ openIndex: index }) => ({
      openIndex: (index + delta + paths.length) % paths.length,
      direction: delta,
    }))

  // Window capture phase: arrows work whatever has focus, and do not reach
  // the app keyboard navigation behind the dialog.
  useEffect(() => {
    if (!open || !hasMany) return
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key !== 'ArrowLeft' && event.key !== 'ArrowRight') return
      event.preventDefault()
      event.stopPropagation()
      setSlide(({ openIndex: index }) => {
        const delta = event.key === 'ArrowLeft' ? -1 : 1
        return {
          openIndex: (index + delta + paths.length) % paths.length,
          direction: delta,
        }
      })
    }
    window.addEventListener('keydown', handleKeyDown, true)
    return () => window.removeEventListener('keydown', handleKeyDown, true)
  }, [open, hasMany, paths.length])

  const close = () => usePreviewStore.getState().closePreview()

  return (
    <DialogContent
      showCloseButton={false}
      // z-[90]: above the mobile right panel sheet (z-[80]), like the file viewer
      overlayClassName="z-[90] bg-black/80"
      className="z-[90] !h-dvh !w-screen !max-w-none !max-h-none items-center justify-center !rounded-none border-0 bg-transparent p-0 shadow-none sm:p-8"
      onClick={event => {
        if (event.target === event.currentTarget) close()
      }}
    >
      <VisuallyHidden>
        <DialogTitle>Screenshots</DialogTitle>
        <DialogDescription>Screenshot gallery</DialogDescription>
      </VisuallyHidden>
      <div className="group relative max-h-full max-w-full">
        <ZoomableImage
          key={`${openIndex}-${paths[openIndex]}`}
          onSwipe={hasMany ? step : undefined}
          className={cn(
            'rounded-lg',
            direction !== 0 && 'animate-in fade-in-0 duration-200 ease-out',
            direction === 1 && 'slide-in-from-right',
            direction === -1 && 'slide-in-from-left'
          )}
        >
          <Screenshot
            path={paths[openIndex] ?? ''}
            serverId={serverId}
            className="max-h-[calc(100dvh-4rem)] min-h-40 max-w-[calc(100vw-2rem)] rounded-lg object-contain shadow-2xl sm:max-w-[calc(100vw-4rem)]"
          />
        </ZoomableImage>
        <button
          type="button"
          onClick={close}
          aria-label="Close"
          className={cn(OVERLAY_BUTTON_CLASS, 'top-3 right-3')}
        >
          <XIcon className="size-4" />
        </button>
        {hasMany && (
          <>
            <button
              type="button"
              onClick={() => step(-1)}
              aria-label="Previous screenshot"
              className={cn(
                OVERLAY_BUTTON_CLASS,
                'top-1/2 left-3 -translate-y-1/2'
              )}
            >
              <ChevronLeft className="size-5" />
            </button>
            <button
              type="button"
              onClick={() => step(1)}
              aria-label="Next screenshot"
              className={cn(
                OVERLAY_BUTTON_CLASS,
                'top-1/2 right-3 -translate-y-1/2'
              )}
            >
              <ChevronRight className="size-5" />
            </button>
            <span className="pointer-events-none absolute bottom-3 left-1/2 -translate-x-1/2 rounded-full bg-black/60 px-2.5 py-1 text-xs text-white tabular-nums opacity-0 backdrop-blur-sm transition-opacity group-hover:opacity-100 [@media(hover:none)]:opacity-100">
              {openIndex + 1} / {paths.length}
            </span>
          </>
        )}
      </div>
    </DialogContent>
  )
}

/** Show images full screen; arrow keys step through them. */
export function openImageGallery(paths: string[], serverId?: string) {
  usePreviewStore
    .getState()
    .openPreview(
      <ScreenshotGalleryContent
        paths={paths}
        serverId={serverId}
        initialIndex={0}
      />
    )
}

/** Cards behind the front screenshot, fanned out like a deck. */
const BACK_CARD_CLASSES = [
  'rotate-[4deg] brightness-95 group-hover:rotate-[7deg]',
  'rotate-[8deg] brightness-90 group-hover:rotate-[13deg]',
]

/** Screenshots as a stacked deck; a click opens the full gallery. */
export function ScreenshotGallery({
  paths,
  serverId,
}: {
  paths: string[]
  serverId?: string
}) {
  const [front, ...rest] = paths
  if (!front) return null
  const backCards = rest.slice(0, BACK_CARD_CLASSES.length)

  return (
    <div className="my-4 flex flex-col items-start gap-3">
      <button
        type="button"
        onClick={() => openImageGallery(paths, serverId)}
        aria-label={
          paths.length > 1
            ? `Open ${paths.length} screenshots`
            : `Open ${fileName(front)}`
        }
        className="group relative mr-16 mb-4 cursor-pointer rounded-2xl focus:outline-none focus-visible:ring-2 focus-visible:ring-ring"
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
              <Screenshot
                path={path}
                serverId={serverId}
                className="size-full object-cover object-left-top"
              />
            </div>
          ))
          .reverse()}
        <div className="relative overflow-hidden rounded-2xl border border-border/60 bg-muted shadow-lg transition-transform duration-200 ease-out group-hover:-translate-y-0.5">
          <Screenshot
            path={front}
            serverId={serverId}
            className="block max-h-80 min-h-40 w-auto min-w-40 max-w-[min(28rem,70vw)] object-contain"
          />
        </div>
      </button>
      <span className="flex items-center gap-1.5 text-sm text-muted-foreground">
        <Columns2 className="size-4" />
        {paths.length} {paths.length === 1 ? 'image' : 'images'}
      </span>
    </div>
  )
}
