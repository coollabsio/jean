import { useEffect, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { FileText, Loader2, Copy } from '@/components/icons/reicon'
import { invokeForOptionalServer } from '@/lib/transport'
import { toast } from 'sonner'
import { copyToClipboard } from '@/lib/clipboard'
import {
  DialogContent,
  DialogDescription,
  DialogTitle,
  PREVIEW_DIALOG_BODY_CLASS,
  PREVIEW_DIALOG_CONTENT_CLASS,
  PREVIEW_DIALOG_FOOTER_BUTTON_CLASS,
  PREVIEW_DIALOG_FOOTER_CLASS,
  PREVIEW_DIALOG_HEADER_CLASS,
} from '@/components/ui/dialog'
import { ScrollArea } from '@/components/ui/scroll-area'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { Markdown } from '@/components/ui/markdown'
import { MessageThreadContextMenu } from './message-thread-context-menu'
import { ImageNoteChip, TextFileChip } from './attachment-chips'
import type { ReadTextResponse } from '@/types/chat'
import { getFilename } from '@/lib/path-utils'
import { formatBytes } from '@/lib/format-bytes'
import { parseImageNote } from '@/lib/image-note-prompt'
import { usePreviewStore } from '@/store/preview-store'

/** Check if file is markdown based on extension */
function isMarkdownFile(filename: string): boolean {
  return /\.(md|markdown)$/i.test(filename)
}

interface TextFileLightboxProps {
  /** Full path to the text file */
  path: string
  /** Optional file size in bytes */
  size?: number
  /** Owning remote server for persisted attachment paths. */
  serverId?: string
}

/** Preview dialog content; loads the file when it opens. */
function TextFileLightboxContent({
  path,
  size,
  serverId,
}: TextFileLightboxProps) {
  const [content, setContent] = useState<string | null>(null)
  const [error, setError] = useState<string | null>(null)
  const isLoading = content === null && error === null
  const filename = getFilename(path)

  useEffect(() => {
    let cancelled = false
    invokeForOptionalServer<ReadTextResponse>(serverId, 'read_pasted_text', {
      path,
    })
      .then(response => {
        if (!cancelled) setContent(response.content)
      })
      .catch((e: unknown) => {
        if (!cancelled) setError(e instanceof Error ? e.message : String(e))
      })
    return () => {
      cancelled = true
    }
  }, [path, serverId])

  const handleCopy = () => {
    if (content) {
      copyToClipboard(content)
      toast.success('Copied to clipboard')
    }
  }

  return (
    <DialogContent className={PREVIEW_DIALOG_CONTENT_CLASS}>
      <DialogTitle className={PREVIEW_DIALOG_HEADER_CLASS}>
        <FileText className="h-4 w-4 shrink-0" />
        <span className="truncate">{filename}</span>
        {size !== undefined && (
          <span className="shrink-0 text-muted-foreground font-normal">
            ({formatBytes(size)})
          </span>
        )}
      </DialogTitle>
      <DialogDescription className="sr-only">
        Preview of text file content for {filename}.
      </DialogDescription>
      <ScrollArea className={PREVIEW_DIALOG_BODY_CLASS}>
        {isLoading ? (
          <div className="flex items-center justify-center py-8">
            <Loader2 className="h-6 w-6 animate-spin text-muted-foreground" />
          </div>
        ) : error ? (
          <div className="text-sm text-destructive p-3">
            Failed to load file: {error}
          </div>
        ) : isMarkdownFile(filename) ? (
          <div className="p-3 select-text cursor-text">
            <MessageThreadContextMenu
              messageText={content ?? ''}
              copyMessageLabel="Copy file"
            >
              <div>
                <Markdown className="text-sm">{content ?? ''}</Markdown>
              </div>
            </MessageThreadContextMenu>
          </div>
        ) : (
          <pre className="text-xs font-mono whitespace-pre-wrap break-words p-3 bg-muted rounded-md select-text cursor-text">
            {content}
          </pre>
        )}
      </ScrollArea>
      {content && (
        <div className={PREVIEW_DIALOG_FOOTER_CLASS}>
          <Tooltip>
            <TooltipTrigger asChild>
              <button
                type="button"
                onClick={handleCopy}
                className={PREVIEW_DIALOG_FOOTER_BUTTON_CLASS}
              >
                <Copy className="h-3.5 w-3.5" />
                Copy
              </button>
            </TooltipTrigger>
            <TooltipContent className="max-sm:hidden">
              Copy to clipboard
            </TooltipContent>
          </Tooltip>
        </div>
      )}
    </DialogContent>
  )
}

/**
 * A sent text file, with the same chip as in the composer. A note about an
 * image shows as an image note and opens the gallery; other files open a
 * preview dialog.
 */
export function TextFileLightbox({
  path,
  sessionId,
  serverId,
}: TextFileLightboxProps & { sessionId: string }) {
  const filename = getFilename(path)
  // The message holds only the path: size and note come from the file.
  const { data } = useQuery({
    queryKey: ['pasted-text', serverId ?? null, path],
    queryFn: () =>
      invokeForOptionalServer<ReadTextResponse>(serverId, 'read_pasted_text', {
        path,
      }),
    // A deleted file stays missing.
    retry: false,
  })
  const imageNote = data && parseImageNote(filename, data.content)

  if (imageNote) {
    return (
      <ImageNoteChip {...imageNote} sessionId={sessionId} serverId={serverId} />
    )
  }
  return (
    <TextFileChip
      filename={filename}
      size={data?.size}
      onClick={() =>
        usePreviewStore
          .getState()
          .openPreview(
            <TextFileLightboxContent
              path={path}
              size={data?.size}
              serverId={serverId}
            />
          )
      }
    />
  )
}
