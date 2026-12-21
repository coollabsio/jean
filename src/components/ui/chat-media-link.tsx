import { useRef, type ReactNode } from 'react'
import { MediaDownload } from './media-download'
import { MusicNote, Maximize2 } from '@/components/icons/reicon'
import type { parseMediaLink } from '@/lib/media-link'
import { openImageGallery } from '@/components/chat/ImageGallery'
import {
  getCurrentWorktree,
  openLocalFile,
  resolveWorktreeFilePath,
} from '@/lib/local-file'
import { getFilename } from '@/lib/path-utils'
import { parseServerResourceKey } from '@/lib/server-resource'
import { useChatStore } from '@/store/chat-store'
import { MediaPlayer } from './media-player'

export function ChatMediaLink({
  media,
  sessionId,
  label,
  children,
}: {
  media: NonNullable<ReturnType<typeof parseMediaLink>>
  sessionId: string | null
  label: string
  children: ReactNode
}) {
  const card = useRef<HTMLSpanElement>(null)
  const { kind, web, path, href } = media
  const worktreeId = useChatStore(state =>
    sessionId ? state.sessionWorktreeMap[sessionId] : undefined
  )
  const root = useChatStore(state =>
    worktreeId ? state.worktreePaths[worktreeId] : undefined
  )
  const active = getCurrentWorktree()
  const owner =
    parseServerResourceKey(sessionId ?? '')?.serverId ??
    parseServerResourceKey(worktreeId ?? active.id ?? '')?.serverId
  const base =
    root ?? (!worktreeId || worktreeId === active.id ? active.path : null)
  const source = web ? href : resolveWorktreeFilePath(path, base)
  if (!source) return children
  const filename = getFilename(path)
  const title = label && label !== href && label !== path ? label : filename
  return (
    <span
      ref={card}
      data-chat-media=""
      className="my-2 flex w-full max-w-[22rem] flex-col overflow-hidden rounded-xl border border-border bg-background text-foreground"
    >
      <span className="flex min-w-0 items-center gap-2 py-1 pl-3 pr-1.5">
        {kind === 'video' ? (
          <button
            type="button"
            className="flex min-h-10 min-w-0 flex-1 items-center gap-2 text-sm font-medium hover:underline"
            aria-label={`Open ${filename} in gallery`}
            onClick={() => {
              const player = card.current?.querySelector('video')
              if (player && !player.paused) player.pause()
              openImageGallery({
                sessionId: sessionId ?? undefined,
                serverId: owner,
                initialPath: source,
              })
            }}
          >
            <Maximize2 className="size-4 shrink-0 text-muted-foreground" />
            <span className="truncate">{title}</span>
          </button>
        ) : (
          <>
            <MusicNote className="size-4 shrink-0 text-muted-foreground" />
            <a
              className="min-w-0 flex-1 truncate text-sm font-medium hover:underline"
              href={href}
              title={web ? filename : source}
              target="_blank"
              rel="noopener noreferrer"
              data-file-path={web ? undefined : source}
              onClick={
                web
                  ? undefined
                  : e => {
                      e.preventDefault()
                      openLocalFile(source)
                    }
              }
            >
              {title}
            </a>
          </>
        )}
        <MediaDownload source={source} serverId={owner} web={web} />
      </span>
      <MediaPlayer
        key={JSON.stringify([owner, source])}
        source={source}
        serverId={owner}
        kind={kind}
        web={web}
        compact
      />
    </span>
  )
}
