import type { ReactNode } from 'react'
import { toast } from 'sonner'
import { Download, MusicNote, Video } from '@/components/icons/reicon'
import { getFileCategory } from '@/lib/link-icon'
import {
  downloadLocalFile,
  getCurrentWorktree,
  openLocalFile,
  resolveWorktreeFilePath,
} from '@/lib/local-file'
import { getFilename } from '@/lib/path-utils'
import { parseServerResourceKey } from '@/lib/server-resource'
import { useChatStore } from '@/store/chat-store'
import { MediaPlayer } from './media-player'

function decodePath(path: string) {
  try {
    return decodeURIComponent(path)
  } catch {
    return path
  }
}

export function parseMediaLink(href: string) {
  const web = /^(https?:)?\/\//i.test(href)
  if (!web && /^[a-z][a-z\d+.-]*:/i.test(href) && !/^[a-z]:[\\/]/i.test(href))
    return null
  let path = href.split(/[?#]/, 1)[0] ?? ''
  if (web) {
    try {
      const url = new URL(href.startsWith('//') ? 'https:' + href : href)
      if (url.username || url.password) return null
      path = url.pathname
      href = url.href
    } catch {
      return null
    }
  }
  path = decodePath(path)
  const kind = getFileCategory(path)
  if (kind !== 'video' && kind !== 'audio') return null
  return { kind, web, path, href } as const
}

const downloadClass =
  'inline-flex shrink-0 items-center gap-1.5 rounded px-2 py-1.5 text-xs font-medium text-muted-foreground hover:bg-accent hover:text-foreground'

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
  const Icon = kind === 'video' ? Video : MusicNote
  const download = (
    <>
      <Download className="size-3.5" />
      Download
    </>
  )
  return (
    <span className="my-2 flex w-full max-w-[22rem] flex-col overflow-hidden rounded-xl border border-border bg-background text-foreground">
      <span className="flex min-w-0 items-center gap-2 py-1 pl-3 pr-1.5">
        <Icon className="size-4 shrink-0 text-muted-foreground" />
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
        {web ? (
          <a
            className={downloadClass}
            href={href}
            download={filename}
            target="_blank"
            rel="noopener noreferrer"
            aria-label={`Download ${filename}`}
          >
            {download}
          </a>
        ) : (
          <button
            type="button"
            className={downloadClass}
            aria-label={`Download ${filename}`}
            onClick={() =>
              void downloadLocalFile(source, owner).catch(error =>
                toast.error(`Download failed: ${error}`)
              )
            }
          >
            {download}
          </button>
        )}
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
