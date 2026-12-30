import { useEffect, useMemo, useRef, useState } from 'react'
import { VisuallyHidden } from '@radix-ui/react-visually-hidden'
import {
  Video,
  Check,
  ChevronLeft,
  ChevronRight,
  XIcon,
} from '@/components/icons/reicon'
import {
  DialogContent,
  DialogDescription,
  DialogTitle,
} from '@/components/ui/dialog'
import { Kbd, KbdGroup } from '@/components/ui/kbd'
import { parseMediaLink } from '@/lib/media-link'
import { isNativeApp } from '@/lib/environment'
import { isClientMacOS } from '@/lib/platform'
import { getCurrentWorktree } from '@/lib/local-file'
import { MediaPlayer } from '@/components/ui/media-player'
import { MediaDownload } from '@/components/ui/media-download'
import { useImageSrc } from '@/components/ui/use-image-src'
import { ZoomableImage } from '@/components/ui/zoomable-image'
import { useIsMobile } from '@/hooks/use-mobile'
import {
  findImageNoteChip,
  imageNoteText,
  setImageNoteInPrompt,
} from '@/lib/image-note-prompt'
import { queryClient } from '@/lib/query-client'
import { parseServerResourceKey } from '@/lib/server-resource'
import { cn } from '@/lib/utils'
import { chatQueryKeys } from '@/services/chat'
import { useChatStore } from '@/store/chat-store'
import { usePreviewStore } from '@/store/preview-store'
import type { PendingTextFile, Session } from '@/types/chat'
import { COMPOSER_SURFACE_CLASS } from './composer-surface'
import {
  collectSessionImages,
  sessionImageCaption,
  sessionImageNoteLabel,
} from './session-images'

/** One slide. Only images with a `noteLabel` take a note. */
interface GalleryItem {
  path: string
  caption?: string
  noteLabel?: string
  /** Text of a note that was already sent. */
  sentNote?: string
}

export function fileName(path: string): string {
  return path.split(/[/\\]/).pop() || path
}

/** An image by path, loaded from the server that owns it. */
export function PathImage({
  path,
  serverId,
  className,
  alt = fileName(path),
  loading = 'lazy',
}: {
  path: string
  serverId?: string
  className?: string
  alt?: string
  loading?: 'lazy' | 'eager'
}) {
  const media = parseMediaLink(path)
  // Remote videos load only after Play. Local thumbnails use the first frame.
  const src = useImageSrc(
    media?.kind === 'video' && media.web ? undefined : path,
    serverId
  )
  if (media?.kind === 'video')
    return (
      <span
        className={cn(
          className,
          'relative flex items-center justify-center bg-black text-white'
        )}
      >
        {src && (
          <video
            aria-hidden="true"
            muted
            playsInline
            preload="metadata"
            src={src + '#t=0.1'}
            className="pointer-events-none absolute inset-0 size-full object-cover"
          />
        )}
        <Video
          aria-label={alt}
          className="relative size-6 rounded bg-black/60 p-1"
        />
      </span>
    )
  return src ? (
    <img
      src={src}
      alt={alt}
      className={className}
      loading={loading}
      decoding="async"
    />
  ) : (
    <div className={cn('animate-pulse', className)} />
  )
}

/** Thumbnail that starts loading only once it scrolls into the strip. */
function LazyThumb({ path, serverId }: { path: string; serverId?: string }) {
  const ref = useRef<HTMLSpanElement>(null)
  const [visible, setVisible] = useState(
    () => typeof IntersectionObserver === 'undefined'
  )
  useEffect(() => {
    const element = ref.current
    if (visible || !element) return
    const observer = new IntersectionObserver(entries => {
      if (entries.some(entry => entry.isIntersecting)) setVisible(true)
    })
    observer.observe(element)
    return () => observer.disconnect()
  }, [visible])
  return (
    <span ref={ref} className="block size-full">
      {visible && (
        <PathImage
          path={path}
          serverId={serverId}
          alt=""
          className="size-full object-cover"
        />
      )}
    </span>
  )
}

function NoteBox({
  savedNote,
  autoFocus,
  blurOnSubmit,
  onSubmit,
}: {
  savedNote: string
  autoFocus: boolean
  blurOnSubmit: boolean
  onSubmit: (note: string) => void
}) {
  const [value, setValue] = useState(savedNote)
  const inputRef = useRef<HTMLInputElement>(null)
  const note = value.trim()
  const action =
    note && note === savedNote ? 'saved' : !note && savedNote ? 'remove' : 'add'

  return (
    <form
      className={cn(
        COMPOSER_SURFACE_CLASS,
        'mx-3 flex h-11 items-center gap-2 rounded-lg border px-3 text-foreground sm:mx-auto sm:w-full sm:max-w-2xl'
      )}
      onSubmit={event => {
        event.preventDefault()
        if (!note && !savedNote) return
        onSubmit(note)
        if (blurOnSubmit) inputRef.current?.blur()
      }}
    >
      <input
        ref={inputRef}
        value={value}
        onChange={event => setValue(event.target.value)}
        autoFocus={autoFocus}
        placeholder="Note about this image…"
        aria-label="Note about this image"
        enterKeyHint="done"
        className="min-w-0 flex-1 bg-transparent text-base outline-none placeholder:text-muted-foreground md:text-sm"
      />
      <button
        type="submit"
        disabled={action === 'saved' || (!note && !savedNote)}
        className="flex shrink-0 items-center gap-1.5 text-xs text-muted-foreground transition-colors enabled:hover:text-foreground"
      >
        {action === 'saved' ? (
          <>
            <Check className="size-3.5" />
            In message
          </>
        ) : (
          <>
            {action === 'remove' ? 'Remove from message' : 'Add to message'}
            <Kbd>↵</Kbd>
          </>
        )}
      </button>
    </form>
  )
}

const NAV_BUTTON_CLASS =
  'absolute top-1/2 z-10 flex size-10 -translate-y-1/2 items-center justify-center rounded-full bg-white/10 text-white transition-colors hover:bg-white/20'

function isEditingText(target: EventTarget | null): boolean {
  return (
    (target instanceof HTMLInputElement ||
      target instanceof HTMLTextAreaElement) &&
    target.value !== ''
  )
}

/**
 * Full-screen gallery: top bar, the image, its caption, a thumbnail strip,
 * and a note box for images that belong to the session.
 */
function ImageGalleryContent({
  items,
  serverId,
  sessionId,
  initialIndex,
  focusNote,
}: {
  items: GalleryItem[]
  serverId?: string
  sessionId?: string
  initialIndex: number
  focusNote: boolean
}) {
  // Keep slide keys continuous across the last/first boundary, even with
  // two images where both neighbors refer to the same file.
  const [position, setPosition] = useState(initialIndex)
  const wrap = (value: number) =>
    ((value % items.length) + items.length) % items.length
  const index = wrap(position)
  const [chromeVisible, setChromeVisible] = useState(true)
  const isMobile = useIsMobile()
  const hasMany = items.length > 1
  const item = items[index] ?? items[0]
  // This component stays mounted after close (for the close animation and
  // until the next preview), so the arrow listener must follow `open`.
  const open = usePreviewStore(state => state.open)
  const textFiles = useChatStore(state =>
    sessionId ? state.pendingTextFiles[sessionId] : undefined
  )
  const notes = useMemo(() => {
    const byPath = new Map<string, string>()
    for (const tf of textFiles ?? []) {
      if (tf.imageNote) {
        byPath.set(tf.imageNote.imagePath, imageNoteText(tf.content))
      }
    }
    return byPath
  }, [textFiles])
  const activeThumbRef = useRef<HTMLButtonElement>(null)

  const step = (delta: 1 | -1) => setPosition(current => current + delta)

  // Window capture phase: arrows work whatever has focus, and do not reach
  // the app keyboard navigation behind the dialog. Typed note text keeps
  // its arrows for the caret.
  useEffect(() => {
    if (!open || !hasMany) return
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key !== 'ArrowLeft' && event.key !== 'ArrowRight') return
      if (
        event.target instanceof HTMLVideoElement ||
        isEditingText(event.target)
      )
        return
      event.preventDefault()
      event.stopPropagation()
      const delta = event.key === 'ArrowLeft' ? -1 : 1
      setPosition(current => current + delta)
    }
    window.addEventListener('keydown', handleKeyDown, true)
    return () => window.removeEventListener('keydown', handleKeyDown, true)
  }, [open, hasMany])

  useEffect(() => {
    activeThumbRef.current?.scrollIntoView?.({
      block: 'nearest',
      inline: 'center',
      behavior: 'smooth',
    })
  }, [index])

  if (!item) return null
  const close = () => usePreviewStore.getState().closePreview()
  const media = parseMediaLink(item.path)
  const video = media?.kind === 'video'
  const source = media?.web ? media.href : item.path
  const web = /^(?:https?:\/\/|\/\/|\/api\/|blob:|data:image\/|asset:)/i.test(
    source
  )
  const canNote = !video && Boolean(sessionId && item.noteLabel !== undefined)
  const chromeClass = cn(!video && !chromeVisible && 'hidden')

  return (
    <DialogContent
      showCloseButton={false}
      // z-[90]: above the mobile right panel sheet (z-[80]), like the file viewer.
      // dark: the gallery is always black, so the note box uses dark colors.
      overlayClassName="z-[90] bg-black"
      className="dark z-[90] !h-dvh !w-screen !max-w-none !max-h-none gap-0 overflow-hidden !rounded-none border-0 bg-transparent p-0 text-white shadow-none"
    >
      <VisuallyHidden>
        <DialogTitle>Images and videos</DialogTitle>
        <DialogDescription>Media gallery</DialogDescription>
      </VisuallyHidden>

      <div
        className={cn(
          'relative flex h-12 shrink-0 items-center px-2 pt-[env(safe-area-inset-top)] box-content',
          // Keep Close clear of the native traffic lights.
          isNativeApp() &&
            isClientMacOS &&
            'pl-[calc(var(--mac-titlebar-action-left-inset,68px)+0.5rem)]',
          chromeClass
        )}
      >
        <button
          type="button"
          onClick={close}
          aria-label="Close"
          className="flex h-10 items-center gap-2 rounded-full px-2.5 text-white transition-colors hover:bg-white/10"
        >
          <XIcon className="size-5" />
          {!isMobile && <Kbd>Esc</Kbd>}
        </button>
        {hasMany && (
          <span className="pointer-events-none absolute left-1/2 -translate-x-1/2 text-sm text-white/80 tabular-nums">
            {index + 1} / {items.length}
          </span>
        )}
        <div className="ml-auto flex items-center gap-2">
          {hasMany && !isMobile && !video && (
            <KbdGroup>
              <Kbd>←</Kbd>
              <Kbd>→</Kbd>
            </KbdGroup>
          )}
          <MediaDownload
            source={source}
            serverId={serverId}
            web={web}
            overlay
          />
        </div>
      </div>

      <div
        className={cn(
          'relative flex min-h-0 flex-1',
          !isMobile && 'px-16 py-2'
        )}
      >
        {video ? (
          <div className="flex min-w-0 flex-1 items-center justify-center">
            {open && (
              <MediaPlayer
                key={source}
                source={source}
                serverId={serverId}
                kind="video"
                web={media.web}
              />
            )}
          </div>
        ) : (
          <ZoomableImage
            slideKey={position}
            onSwipe={hasMany ? step : undefined}
            onTap={isMobile ? () => setChromeVisible(v => !v) : undefined}
            className="size-full"
          >
            {(hasMany ? [-1, 0, 1] : [0]).map(offset => {
              const slide = position + offset
              const image = items[wrap(slide)]
              if (!image) return null
              return (
                <div
                  key={slide}
                  aria-hidden={offset !== 0}
                  className="absolute inset-0 flex items-center justify-center bg-black transition-transform duration-200 ease-out aria-[hidden=false]:z-10"
                  style={{ transform: `translateX(${offset * 100}%)` }}
                >
                  <PathImage
                    path={image.path}
                    serverId={serverId}
                    loading="eager"
                    className={
                      isMobile
                        ? 'size-full object-contain'
                        : 'max-h-full max-w-full rounded-md object-contain'
                    }
                  />
                </div>
              )
            })}
          </ZoomableImage>
        )}
        {hasMany && !isMobile && (
          <>
            <button
              type="button"
              onClick={() => step(-1)}
              aria-label="Previous image"
              className={cn(NAV_BUTTON_CLASS, 'left-3')}
            >
              <ChevronLeft className="size-5" />
            </button>
            <button
              type="button"
              onClick={() => step(1)}
              aria-label="Next image"
              className={cn(NAV_BUTTON_CLASS, 'right-3')}
            >
              <ChevronRight className="size-5" />
            </button>
          </>
        )}
      </div>

      <div
        className={cn(
          'flex shrink-0 flex-col gap-1 pt-2 pb-[max(0.75rem,env(safe-area-inset-bottom))]',
          chromeClass
        )}
      >
        {video && (
          <p className="truncate px-4 text-center text-sm">
            {fileName(media.path)}
          </p>
        )}
        {item.sentNote && (
          <p className="mx-auto max-h-32 max-w-2xl overflow-y-auto px-4 text-center text-sm break-words whitespace-pre-wrap select-text">
            {item.sentNote}
          </p>
        )}
        {item.caption && (
          <p className="truncate px-4 text-center text-xs text-white/70">
            {item.caption}
          </p>
        )}
        {hasMany && (
          <div className="overflow-x-auto [scrollbar-width:none]">
            <div className="mx-auto flex w-fit gap-1.5 px-4 py-1.5">
              {items.map((thumb, thumbIndex) => (
                <button
                  key={thumb.path}
                  ref={thumbIndex === index ? activeThumbRef : undefined}
                  type="button"
                  onClick={() => setPosition(position + thumbIndex - index)}
                  aria-label={`Show ${parseMediaLink(thumb.path)?.kind === 'video' ? 'video' : 'image'} ${thumbIndex + 1}`}
                  aria-current={thumbIndex === index}
                  className={cn(
                    'relative size-12 shrink-0 overflow-hidden rounded-md bg-white/5 transition-opacity',
                    thumbIndex === index
                      ? 'opacity-100 ring-2 ring-white'
                      : 'opacity-50 hover:opacity-80'
                  )}
                >
                  <LazyThumb path={thumb.path} serverId={serverId} />
                  {notes.has(thumb.path) && (
                    <span
                      aria-label="Has a note"
                      className="absolute top-1 right-1 size-2 rounded-full bg-primary ring-1 ring-black"
                    />
                  )}
                </button>
              ))}
            </div>
          </div>
        )}
        {canNote && sessionId && (
          <NoteBox
            key={item.path}
            savedNote={notes.get(item.path) ?? ''}
            autoFocus={focusNote && index === initialIndex}
            blurOnSubmit={isMobile}
            onSubmit={note =>
              void setImageNoteInPrompt(
                sessionId,
                item.path,
                item.noteLabel ?? '',
                note
              )
            }
          />
        )}
      </div>
    </DialogContent>
  )
}

export interface OpenImageGalleryOptions {
  /** With a session, the gallery holds every image of its loaded messages. */
  sessionId?: string
  /** Server that owns the files; derived from `sessionId` when absent. */
  serverId?: string
  /** Images to show when the session does not hold `initialPath`. */
  paths?: string[]
  /** The image to open at. */
  initialPath: string
  /** Put the cursor in the note box (opened from a note chip). */
  focusNote?: boolean
  /** Sent note to show with the initial image (opened from a sent note). */
  sentNote?: string
}

function galleryItems(
  { sessionId, paths, initialPath }: OpenImageGalleryOptions,
  textFiles: PendingTextFile[] | undefined
): GalleryItem[] {
  const messages = sessionId
    ? (queryClient.getQueryData<Session | null>(
        chatQueryKeys.session(sessionId)
      )?.messages ?? [])
    : []
  const state = useChatStore.getState()
  const worktree = sessionId && state.sessionWorktreeMap[sessionId]
  const active = getCurrentWorktree()
  const root = worktree
    ? (state.worktreePaths[worktree] ??
      (worktree === active.id ? active.path : null))
    : active.path
  const items: GalleryItem[] = collectSessionImages(messages, root).map(
    image => ({
      path: image.path,
      caption: sessionImageCaption(image),
      noteLabel: sessionImageNoteLabel(image),
    })
  )
  if (items.some(item => item.path === initialPath)) return items

  // Not in the loaded messages (still streaming, or a pending image): add the
  // caller's own images. A note chip still names its image.
  const known = new Set(items.map(item => item.path))
  for (const path of [...(paths ?? []), initialPath]) {
    if (known.has(path)) continue
    known.add(path)
    items.push({
      path,
      noteLabel: findImageNoteChip(textFiles, path)?.imageNote?.label,
    })
  }
  return items
}

/** Show images full screen, starting at `initialPath`. */
export function openImageGallery(options: OpenImageGalleryOptions) {
  const { sessionId, initialPath, focusNote = false } = options
  const serverId =
    options.serverId ??
    (sessionId ? parseServerResourceKey(sessionId)?.serverId : undefined)
  const textFiles = sessionId
    ? useChatStore.getState().pendingTextFiles[sessionId]
    : undefined
  const items = galleryItems(options, textFiles).map(item =>
    item.path === initialPath ? { ...item, sentNote: options.sentNote } : item
  )
  const initialIndex = Math.max(
    0,
    items.findIndex(item => item.path === initialPath)
  )
  usePreviewStore
    .getState()
    .openPreview(
      <ImageGalleryContent
        items={items}
        serverId={serverId}
        sessionId={sessionId}
        initialIndex={initialIndex}
        focusNote={focusNote}
      />
    )
}
