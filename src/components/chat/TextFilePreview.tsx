import { useState, useCallback, useRef } from 'react'
import { X, FileText, Copy, Pencil, Check } from '@/components/icons/reicon'
import { invoke } from '@/lib/transport'
import { toast } from 'sonner'
import { copyToClipboard } from '@/lib/clipboard'
import type { PendingTextFile } from '@/types/chat'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogTitle,
  PREVIEW_DIALOG_BODY_CLASS,
  PREVIEW_DIALOG_CONTENT_CLASS,
  PREVIEW_DIALOG_FOOTER_BUTTON_CLASS,
  PREVIEW_DIALOG_FOOTER_CLASS,
  PREVIEW_DIALOG_FOOTER_PRIMARY_BUTTON_CLASS,
  PREVIEW_DIALOG_HEADER_CLASS,
} from '@/components/ui/dialog'
import {
  Tooltip,
  TooltipTrigger,
  TooltipContent,
} from '@/components/ui/tooltip'
import { ScrollArea } from '@/components/ui/scroll-area'
import { Markdown } from '@/components/ui/markdown'
import { MessageThreadContextMenu } from './message-thread-context-menu'
import { useChatStore } from '@/store/chat-store'
import { imageNoteText } from '@/lib/image-note-prompt'
import { parseServerResourceKey } from '@/lib/server-resource'
import { openImageGallery, PathImage } from './ImageGallery'

function isMarkdownFile(filename: string | undefined): boolean {
  if (!filename) return false
  return /\.(md|markdown)$/i.test(filename)
}

interface TextFilePreviewProps {
  /** Array of pending text files to display */
  textFiles: PendingTextFile[]
  /** Callback when user removes a text file */
  onRemove: (textFileId: string) => void
  /** Whether removal is disabled (e.g., while sending) */
  disabled?: boolean
  /** Session that owns the text files */
  sessionId: string
}

/** Format bytes to human readable string */
function formatBytes(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`
}

/** Chip of a note about an image in the chat; a click opens the gallery. */
function ImageNoteChip({
  textFile,
  imageNote,
  sessionId,
}: {
  textFile: PendingTextFile
  imageNote: NonNullable<PendingTextFile['imageNote']>
  sessionId: string
}) {
  const serverId = parseServerResourceKey(sessionId)?.serverId
  return (
    <button
      type="button"
      onClick={() =>
        openImageGallery({
          sessionId,
          serverId,
          initialPath: imageNote.imagePath,
          focusNote: true,
        })
      }
      className="flex h-16 max-w-60 items-center gap-2 rounded-md border border-border/50 bg-muted pr-3 pl-1.5 cursor-pointer transition-colors hover:border-foreground/20 focus:outline-none focus:ring-2 focus:ring-ring focus:ring-offset-2"
    >
      <PathImage
        path={imageNote.imagePath}
        serverId={serverId}
        alt=""
        className="size-12 shrink-0 rounded object-cover"
      />
      <div className="flex min-w-0 flex-col items-start text-left">
        <span className="text-xs text-muted-foreground">
          Image · {imageNote.label}
        </span>
        <span className="w-full truncate text-xs font-medium">
          {imageNoteText(textFile.content)}
        </span>
      </div>
    </button>
  )
}

/**
 * Displays previews of pending text file attachments before sending
 * Renders above the chat input area alongside image previews
 */
export function TextFilePreview({
  textFiles,
  onRemove,
  disabled,
  sessionId,
}: TextFilePreviewProps) {
  const [openFileId, setOpenFileId] = useState<string | null>(null)
  const [isEditing, setIsEditing] = useState(false)
  const [editContent, setEditContent] = useState('')
  const [isSaving, setIsSaving] = useState(false)
  const textareaRef = useRef<HTMLTextAreaElement>(null)

  const handleRemove = useCallback(
    async (e: React.MouseEvent, textFile: PendingTextFile) => {
      // Prevent the click from bubbling to the preview dialog
      e.stopPropagation()

      if (disabled) return

      // Delete the file from disk
      try {
        await invoke('delete_pasted_text', {
          path: textFile.path,
          sessionId,
        })
      } catch (error) {
        console.error('Failed to delete text file:', error)
        // Still remove from UI even if delete fails
      }

      // Remove from store
      onRemove(textFile.id)
    },
    [disabled, onRemove, sessionId]
  )

  const handleCopy = useCallback((content: string) => {
    copyToClipboard(content)
    toast.success('Copied to clipboard')
  }, [])

  const handleStartEdit = useCallback((content: string) => {
    setEditContent(content)
    setIsEditing(true)
    // Focus textarea after render
    requestAnimationFrame(() => {
      textareaRef.current?.focus()
    })
  }, [])

  const handleCancelEdit = useCallback(() => {
    setIsEditing(false)
    setEditContent('')
  }, [])

  const handleSaveEdit = useCallback(
    async (textFile: PendingTextFile) => {
      if (!sessionId || isSaving) return

      setIsSaving(true)
      try {
        const newSize = await invoke<number>('update_pasted_text', {
          path: textFile.path,
          content: editContent,
          sessionId,
        })

        const { updatePendingTextFile } = useChatStore.getState()
        updatePendingTextFile(sessionId, textFile.id, editContent, newSize)

        setIsEditing(false)
        setEditContent('')
        toast.success('Text file updated')
      } catch (error) {
        console.error('Failed to update text file:', error)
        toast.error('Failed to update text file', {
          description: String(error),
        })
      } finally {
        setIsSaving(false)
      }
    },
    [sessionId, editContent, isSaving]
  )

  const handleDialogClose = useCallback(() => {
    setOpenFileId(null)
    setIsEditing(false)
    setEditContent('')
  }, [])

  const openFile = textFiles.find(tf => tf.id === openFileId)

  if (textFiles.length === 0) return null

  return (
    <>
      <div className="flex flex-wrap gap-2 px-4 py-2 md:px-6">
        {textFiles.map(textFile => (
          <div key={textFile.id} className="relative group">
            {textFile.imageNote ? (
              <ImageNoteChip
                textFile={textFile}
                imageNote={textFile.imageNote}
                sessionId={sessionId}
              />
            ) : (
              <button
                type="button"
                onClick={() => setOpenFileId(textFile.id)}
                className="flex items-center gap-2 h-16 px-3 rounded-md border border-border/50 bg-muted cursor-pointer hover:border-foreground/20 transition-colors focus:outline-none focus:ring-2 focus:ring-ring focus:ring-offset-2"
              >
                <FileText className="h-5 w-5 text-muted-foreground shrink-0" />
                <div className="flex flex-col items-start text-left min-w-0">
                  <span className="text-xs font-medium truncate max-w-[120px]">
                    {textFile.filename}
                  </span>
                  <span className="text-xs text-muted-foreground">
                    {formatBytes(textFile.size)}
                  </span>
                </div>
              </button>
            )}
            {!disabled && (
              <Tooltip>
                <TooltipTrigger asChild>
                  <button
                    type="button"
                    aria-label={`Remove ${textFile.filename}`}
                    onClick={e => handleRemove(e, textFile)}
                    className="absolute -top-1.5 -right-1.5 p-0.5 bg-destructive text-destructive-foreground rounded-full opacity-100 transition-opacity shadow-sm hover:bg-destructive/90 z-10"
                  >
                    <X className="h-3 w-3" />
                  </button>
                </TooltipTrigger>
                <TooltipContent>Remove text file</TooltipContent>
              </Tooltip>
            )}
          </div>
        ))}
      </div>

      {/* Preview dialog */}
      <Dialog
        open={!!openFileId}
        onOpenChange={open => !open && handleDialogClose()}
      >
        <DialogContent className={PREVIEW_DIALOG_CONTENT_CLASS}>
          <DialogTitle className={PREVIEW_DIALOG_HEADER_CLASS}>
            <FileText className="h-4 w-4 shrink-0" />
            <span className="truncate">{openFile?.filename}</span>
            <span className="shrink-0 text-muted-foreground font-normal">
              ({openFile ? formatBytes(openFile.size) : ''})
            </span>
          </DialogTitle>
          <DialogDescription className="sr-only">
            Preview of pending text file content before sending.
          </DialogDescription>
          <ScrollArea className={PREVIEW_DIALOG_BODY_CLASS}>
            {isEditing ? (
              <textarea
                ref={textareaRef}
                value={editContent}
                onChange={e => setEditContent(e.target.value)}
                aria-label={
                  openFile?.filename ? `Edit ${openFile.filename}` : 'Edit file'
                }
                className="w-full h-full min-h-[calc(85vh-10rem)] text-base font-mono whitespace-pre-wrap break-words p-3 bg-muted rounded-md border-none outline-none resize-none md:text-xs"
              />
            ) : isMarkdownFile(openFile?.filename) ? (
              <div className="p-3 select-text cursor-text">
                <MessageThreadContextMenu
                  messageText={openFile?.content ?? ''}
                  copyMessageLabel="Copy file"
                >
                  <div>
                    <Markdown className="text-sm">
                      {openFile?.content ?? ''}
                    </Markdown>
                  </div>
                </MessageThreadContextMenu>
              </div>
            ) : (
              <pre className="text-xs font-mono whitespace-pre-wrap break-words p-3 bg-muted rounded-md select-text cursor-text">
                {openFile?.content}
              </pre>
            )}
          </ScrollArea>
          <div className={PREVIEW_DIALOG_FOOTER_CLASS}>
            {isEditing ? (
              <>
                <Tooltip>
                  <TooltipTrigger asChild>
                    <span className="inline-flex">
                      <button
                        type="button"
                        onClick={handleCancelEdit}
                        disabled={isSaving}
                        className={PREVIEW_DIALOG_FOOTER_BUTTON_CLASS}
                      >
                        Cancel
                      </button>
                    </span>
                  </TooltipTrigger>
                  <TooltipContent className="max-sm:hidden">
                    Cancel editing
                  </TooltipContent>
                </Tooltip>
                <Tooltip>
                  <TooltipTrigger asChild>
                    <span className="inline-flex">
                      <button
                        type="button"
                        onClick={() => openFile && handleSaveEdit(openFile)}
                        disabled={isSaving}
                        className={PREVIEW_DIALOG_FOOTER_PRIMARY_BUTTON_CLASS}
                      >
                        <Check className="h-3.5 w-3.5" />
                        Save
                      </button>
                    </span>
                  </TooltipTrigger>
                  <TooltipContent className="max-sm:hidden">
                    Save changes
                  </TooltipContent>
                </Tooltip>
              </>
            ) : (
              <>
                <Tooltip>
                  <TooltipTrigger asChild>
                    <button
                      type="button"
                      onClick={() =>
                        openFile?.content && handleCopy(openFile.content)
                      }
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
                {!disabled && sessionId && (
                  <Tooltip>
                    <TooltipTrigger asChild>
                      <button
                        type="button"
                        onClick={() =>
                          openFile?.content !== undefined &&
                          handleStartEdit(openFile.content)
                        }
                        className={PREVIEW_DIALOG_FOOTER_BUTTON_CLASS}
                      >
                        <Pencil className="h-3.5 w-3.5" />
                        Edit
                      </button>
                    </TooltipTrigger>
                    <TooltipContent className="max-sm:hidden">
                      Edit content
                    </TooltipContent>
                  </Tooltip>
                )}
              </>
            )}
          </div>
        </DialogContent>
      </Dialog>
    </>
  )
}
