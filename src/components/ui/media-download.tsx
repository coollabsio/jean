import { Download } from '@/components/icons/reicon'
import { toast } from 'sonner'
import { downloadLocalFile } from '@/lib/local-file'
import { getFilename } from '@/lib/path-utils'

const downloadClass =
  'inline-flex shrink-0 items-center gap-1.5 rounded px-2 min-h-10 text-xs font-medium text-muted-foreground hover:bg-accent hover:text-foreground'

export function MediaDownload({
  source,
  serverId,
  web,
}: {
  source: string
  serverId?: string
  web: boolean
}) {
  const filename = !web
    ? getFilename(source)
    : /^(data:|blob:)/i.test(source)
      ? 'image'
      : getFilename(source.split(/[?#]/, 1)[0] ?? '') || 'download'
  const download = (
    <>
      <Download className="size-3.5" />
      Download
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
