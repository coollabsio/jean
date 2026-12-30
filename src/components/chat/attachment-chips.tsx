import { FileIcon, FileText, FolderIcon } from '@/components/icons/reicon'
import { getExtension, getExtensionColor } from '@/lib/file-colors'
import { formatBytes } from '@/lib/format-bytes'
import { getFilename } from '@/lib/path-utils'
import { cn } from '@/lib/utils'
import { usePreferences } from '@/services/preferences'
import { openImageGallery, PathImage } from './ImageGallery'

// Chips shared by the composer (pending) and the chat (sent).

/** Chip of a note about an image in the chat; a click opens the gallery. */
export function ImageNoteChip({
  imagePath,
  label,
  note,
  sessionId,
  serverId,
  focusNote,
}: {
  imagePath: string
  label: string
  note: string
  sessionId: string
  serverId: string | undefined
  /** Put the cursor in the gallery's note box (pending notes only). */
  focusNote?: boolean
}) {
  return (
    <button
      type="button"
      onClick={() =>
        openImageGallery({
          sessionId,
          serverId,
          initialPath: imagePath,
          focusNote,
          // A pending note is already in the gallery's note box.
          sentNote: focusNote ? undefined : note,
        })
      }
      className="flex min-h-16 max-w-full items-center gap-2 rounded-md border border-border/50 bg-muted py-1.5 pr-3 pl-1.5 sm:max-w-md cursor-pointer transition-colors hover:border-foreground/20 focus:outline-none focus:ring-2 focus:ring-ring focus:ring-offset-2"
    >
      <PathImage
        path={imagePath}
        serverId={serverId}
        alt=""
        className="size-12 shrink-0 rounded object-cover"
      />
      <div className="flex min-w-0 flex-col items-start text-left">
        <span className="text-xs text-muted-foreground">Image · {label}</span>
        <span className="w-full text-xs font-medium break-words whitespace-pre-wrap">
          {note}
        </span>
      </div>
    </button>
  )
}

/** Chip of a text file; `size` is absent until it is known. */
export function TextFileChip({
  filename,
  size,
  onClick,
}: {
  filename: string
  size: number | undefined
  onClick: () => void
}) {
  return (
    <button
      type="button"
      onClick={onClick}
      className="flex items-center gap-2 h-16 px-3 rounded-md border border-border/50 bg-muted cursor-pointer hover:border-foreground/20 transition-colors focus:outline-none focus:ring-2 focus:ring-ring focus:ring-offset-2"
    >
      <FileText className="h-5 w-5 text-muted-foreground shrink-0" />
      <div className="flex flex-col items-start text-left min-w-0">
        <span className="text-xs font-medium truncate max-w-[120px]">
          {filename}
        </span>
        {size !== undefined && (
          <span className="text-xs text-muted-foreground">
            {formatBytes(size)}
          </span>
        )}
      </div>
    </button>
  )
}

/** Icon and name of a mentioned file or directory. */
export function FileChipContent({
  path,
  isDirectory = false,
}: {
  path: string
  isDirectory?: boolean
}) {
  const { data: preferences } = usePreferences()
  const showFullPath = preferences?.show_full_file_path ?? false
  const name = showFullPath ? path : getFilename(path)
  return (
    <>
      {isDirectory ? (
        <FolderIcon className="h-3.5 w-3.5 shrink-0 text-info" />
      ) : (
        <FileIcon
          className={cn(
            'h-3.5 w-3.5 shrink-0',
            getExtensionColor(getExtension(path))
          )}
        />
      )}
      <span className={cn('truncate', showFullPath ? 'max-w-64' : 'max-w-32')}>
        {isDirectory ? `${name}/` : name}
      </span>
    </>
  )
}
