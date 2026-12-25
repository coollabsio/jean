import { Download } from '@/components/icons/reicon'
import { toast } from 'sonner'
import { downloadLocalFile } from '@/lib/local-file'
import { getFilename } from '@/lib/path-utils'
import { cn } from '@/lib/utils'

export function MediaDownload({
  source,
  serverId,
  web,
  overlay = false,
}: {
  source: string
  serverId?: string
  web: boolean
  /** White, icon-only button for the black full-screen viewer. */
  overlay?: boolean
}) {
  const downloadClass = cn(
    'inline-flex min-h-10 shrink-0 items-center rounded',
    overlay
      ? 'min-w-10 justify-center rounded-full text-white transition-colors hover:bg-white/10'
      : 'gap-1.5 px-2 text-xs font-medium text-muted-foreground hover:bg-accent hover:text-foreground'
  )
  const filename = !web
    ? getFilename(source)
    : /^(data:|blob:)/i.test(source)
      ? 'image'
      : getFilename(source.split(/[?#]/, 1)[0] ?? '') || 'download'
  const download = (
    <>
      <Download className={overlay ? 'size-5' : 'size-3.5'} />
      {!overlay && 'Download'}
    </>
  )
  return web ? (
    <a
      className={downloadClass}
      href={source}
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
        void downloadLocalFile(source, serverId).catch(error =>
          toast.error(`Download failed: ${error}`)
        )
      }
    >
      {download}
    </button>
  )
}
