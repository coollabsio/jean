import { useState, useEffect, useCallback, useMemo, Suspense } from 'react'
import {
  FileText,
  ImageIcon,
  Video,
  Loader2,
  AlertCircle,
  Pencil,
  Eye,
  Save,
  ExternalLink,
  Copy,
} from '@/components/icons/reicon'
import { invokeForOptionalServer } from '@/lib/transport'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogTitle,
  PREVIEW_DIALOG_CONTENT_CLASS,
  PREVIEW_DIALOG_FOOTER_BUTTON_CLASS,
  PREVIEW_DIALOG_FOOTER_CLASS,
  PREVIEW_DIALOG_FOOTER_PRIMARY_BUTTON_CLASS,
} from '@/components/ui/dialog'
import { ScrollArea } from '@/components/ui/scroll-area'
import { ZoomableImage } from '@/components/ui/zoomable-image'
import { copyToClipboard } from '@/lib/clipboard'
import { Markdown } from '@/components/ui/markdown'
import { MessageThreadContextMenu } from './message-thread-context-menu'
import {
  MAX_RICH_RENDER_CHARS,
  useSyntaxHighlighting,
} from '@/hooks/useSyntaxHighlighting'
import { getLanguageFromPath } from '@/lib/language-detection'
import { getFilename } from '@/lib/path-utils'
import { useTheme } from '@/hooks/use-theme'
import { canOpenInEditor } from '@/lib/environment'
import { usePreferences } from '@/services/preferences'
import { cn } from '@/lib/utils'
import { lazyWithPreload, preloadWhenIdle } from '@/lib/lazy-preload'
import type { SyntaxTheme } from '@/types/preferences'
import { toast } from 'sonner'
import { FilePathCopyRow } from './FilePathCopyRow'

// Lazy load CodeEditor (Pierre File + edit mode) so the main bundle stays lean
const CodeEditor = lazyWithPreload(() => import('@/components/ui/code-editor'))

function isMarkdownFile(filename: string | null | undefined): boolean {
  if (!filename) return false
  return /\.(md|markdown)$/i.test(filename)
}

function isImageFile(filename: string | null | undefined): boolean {
  if (!filename) return false
  return /\.(png|jpe?g|gif|webp|svg|bmp|ico|avif)$/i.test(filename)
}

function isVideoFile(filename: string | null | undefined): boolean {
  if (!filename) return false
  return /\.(mp4|m4v|webm|mov|ogv)$/i.test(filename)
}

interface FileContentModalProps {
  /** File path to display, or null to close the modal */
  filePath: string | null
  /** Jean server that owns the file path; `undefined` means the active transport. */
  serverId: string | undefined
  /** Callback when modal is closed */
  onClose: () => void
}

/**
 * Syntax-highlighted code viewer component
 */
function SyntaxHighlightedCode({
  content,
  language,
  theme,
}: {
  content: string
  language: string
  theme: SyntaxTheme
}) {
  const { html, isLoading, error } = useSyntaxHighlighting(
    content,
    language,
    theme
  )

  if (isLoading) {
    return (
      <div className="flex items-center justify-center py-8 text-muted-foreground">
        <Loader2 className="h-5 w-5 animate-spin mr-2" />
        Highlighting...
      </div>
    )
  }

  if (error || !html) {
    // Fallback to plain text
    return (
      <pre className="text-xs font-mono whitespace-pre-wrap break-words [overflow-wrap:anywhere] p-3 bg-muted rounded-md select-text cursor-text">
        {content}
      </pre>
    )
  }

  return (
    <div
      className="text-xs [&_pre]:!bg-transparent [&_pre]:!p-0 [&_pre]:!m-0 [&_pre]:whitespace-pre-wrap [&_pre]:break-words [&_pre]:[overflow-wrap:anywhere] [&_code]:!bg-transparent [&_code]:whitespace-pre-wrap [&_code]:break-words p-3 bg-muted rounded-md overflow-x-hidden select-text cursor-text"
      dangerouslySetInnerHTML={{ __html: html }}
    />
  )
}

/**
 * Modal dialog for viewing and editing file content
 * Supports syntax highlighting and inline editing based on preferences
 */
interface FileBase64Content {
  data: string
  mimeType: string
}

export function FileContentModal({
  filePath,
  serverId,
  onClose,
}: FileContentModalProps) {
  // This modal is always mounted: fetch the editor before the first file opens.
  useEffect(() => preloadWhenIdle([CodeEditor.preload]), [])
  const [content, setContent] = useState<string | null>(null)
  const [editedContent, setEditedContent] = useState<string | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [isLoading, setIsLoading] = useState(false)
  const [isSaving, setIsSaving] = useState(false)
  const [isEditing, setIsEditing] = useState(false)
  const [imageError, setImageError] = useState(false)
  const [imageLoaded, setImageLoaded] = useState(false)
  /** data: URL for images/videos loaded via backend (works for /tmp and remote) */
  const [imageSrc, setImageSrc] = useState<string | null>(null)

  const { theme } = useTheme()
  const { data: preferences } = usePreferences()

  // Resolve 'system' theme to actual dark/light
  const resolvedTheme = useMemo((): 'dark' | 'light' => {
    if (theme === 'system') {
      return window.matchMedia('(prefers-color-scheme: dark)').matches
        ? 'dark'
        : 'light'
    }
    return theme
  }, [theme])

  // Get syntax theme based on current theme mode
  const syntaxTheme: SyntaxTheme =
    resolvedTheme === 'dark'
      ? (preferences?.syntax_theme_dark ?? 'vitesse-black')
      : (preferences?.syntax_theme_light ?? 'github-light')

  // Always use Jean's Pierre inline editor for in-app file viewing — same on
  // desktop and mobile. External editors stay available via "Open in Editor".
  /** Bumps when content should remount the Pierre edit session (load / discard). */
  const [editorEpoch, setEditorEpoch] = useState(0)

  const loadFileContent = useCallback(
    async (path: string, signal: { cancelled: boolean }) => {
      setIsLoading(true)
      setError(null)
      setContent(null)
      setEditedContent(null)
      setIsEditing(false)
      setEditorEpoch(e => e + 1)

      try {
        const fileContent = await invokeForOptionalServer<string>(
          serverId,
          'read_file_content',
          { path }
        )
        if (signal.cancelled) return
        setContent(fileContent)
        setEditedContent(fileContent)
      } catch (err) {
        if (signal.cancelled) return
        setError(err instanceof Error ? err.message : String(err))
      } finally {
        // react-doctor-disable-next-line react-doctor/no-loading-flag-reset-outside-finally -- reset is in finally; cancelled guard hands flag ownership to the newer load
        if (!signal.cancelled) setIsLoading(false)
      }
    },
    [serverId]
  )

  // Load images and videos through the backend so remote/web and paths outside project
  // roots (e.g. /tmp screenshots) work — convertProjectFileSrc only serves
  // known project/worktree directories.
  const loadImageContent = useCallback(
    async (path: string, signal: { cancelled: boolean }) => {
      setIsLoading(true)
      setError(null)
      setImageError(false)
      setImageLoaded(false)
      setImageSrc(null)

      try {
        const result = await invokeForOptionalServer<FileBase64Content>(
          serverId,
          'read_file_base64',
          { path }
        )
        if (signal.cancelled) return
        setImageSrc(`data:${result.mimeType};base64,${result.data}`)
      } catch (err) {
        if (signal.cancelled) return
        setError(err instanceof Error ? err.message : String(err))
        setImageError(true)
      } finally {
        // react-doctor-disable-next-line react-doctor/no-loading-flag-reset-outside-finally -- reset is in finally; cancelled guard hands flag ownership to the newer load
        if (!signal.cancelled) setIsLoading(false)
      }
    },
    [serverId]
  )

  useEffect(() => {
    const signal = { cancelled: false }
    setImageError(false)
    setImageLoaded(false)
    setImageSrc(null)
    if (!filePath) {
      setContent(null)
      setEditedContent(null)
      setError(null)
      setIsLoading(false)
      setIsEditing(false)
      return () => {
        signal.cancelled = true
      }
    }
    if (isImageFile(filePath) || isVideoFile(filePath)) {
      setContent(null)
      setEditedContent(null)
      setIsEditing(false)
      void loadImageContent(filePath, signal)
    } else {
      void loadFileContent(filePath, signal)
    }
    return () => {
      signal.cancelled = true
    }
  }, [filePath, loadFileContent, loadImageContent])

  const filename = filePath ? getFilename(filePath) : filePath

  const isVideo = isVideoFile(filename)
  const isMedia = isImageFile(filename) || isVideo
  const isMarkdown = isMarkdownFile(filename)
  const language = filePath ? getLanguageFromPath(filePath) : 'text'

  // Check if content has been modified
  const hasChanges = isEditing && editedContent !== content

  // Handle save — stay in edit mode so the user can keep working
  const handleSave = useCallback(async () => {
    if (!filePath || editedContent === null) return

    setIsSaving(true)
    try {
      const args = { path: filePath, content: editedContent }
      await invokeForOptionalServer(serverId, 'write_file_content', args)
      setContent(editedContent)
      toast.success('File saved')
    } catch (err) {
      const message = err instanceof Error ? err.message : String(err)
      toast.error(`Failed to save: ${message}`)
    } finally {
      setIsSaving(false)
    }
  }, [filePath, editedContent, serverId])

  // Handle open in external editor
  const handleOpenExternal = useCallback(async () => {
    if (!filePath) return

    try {
      await invokeForOptionalServer(serverId, 'open_file_in_default_app', {
        path: filePath,
        editor: preferences?.editor,
      })
    } catch (err) {
      const message = err instanceof Error ? err.message : String(err)
      toast.error(`Failed to open: ${message}`)
    }
  }, [filePath, preferences?.editor, serverId])

  // Toggle edit mode
  const handleToggleEdit = useCallback(() => {
    if (isEditing && hasChanges) {
      // Discard changes and remount Pierre editor with original content
      setEditedContent(content)
      setEditorEpoch(e => e + 1)
    }
    setIsEditing(!isEditing)
  }, [isEditing, hasChanges, content])

  // Only the explicit X / DialogClose or ESC should dismiss — not outside
  // click or a parent sheet closing underneath on mobile.
  const handleOpenChange = useCallback(
    (open: boolean) => {
      if (!open) {
        if (hasChanges) {
          // Could add confirmation dialog here
          // For now, just discard and close
        }
        onClose()
      }
    },
    [hasChanges, onClose]
  )

  const handleCopy = useCallback(() => {
    const text = isEditing ? editedContent : content
    if (text === null) return
    copyToClipboard(text)
    toast.success('Copied to clipboard')
  }, [isEditing, editedContent, content])

  // Text files get a footer action bar; media and error states do not.
  const showActions = !isMedia && !isLoading && !error && content !== null
  const bodyClass = cn(
    'min-h-0 flex-1 px-4 pt-3 sm:flex-none sm:mt-2 sm:px-0 sm:pt-0 sm:pb-0',
    showActions
      ? 'pb-3 sm:h-[calc(85vh-10rem)]'
      : 'pb-[calc(env(safe-area-inset-bottom)+1rem)] sm:h-[calc(85vh-6rem)]'
  )

  return (
    <Dialog open={!!filePath} onOpenChange={handleOpenChange}>
      <DialogContent
        onInteractOutside={e => e.preventDefault()}
        // Focus the dialog itself, not the first button: focusing the
        // copy-path button opens its tooltip, which swallows the first ESC.
        onOpenAutoFocus={e => {
          e.preventDefault()
          ;(e.currentTarget as HTMLElement | null)?.focus()
        }}
        // Keep unsaved edits: ESC only closes when there is nothing to lose
        onEscapeKeyDown={e => {
          if (hasChanges) e.preventDefault()
        }}
        // Sit above mobile sheets (z-80) so the viewer is interactive
        overlayClassName="z-[90]"
        className={cn(
          PREVIEW_DIALOG_CONTENT_CLASS,
          'sm:!top-[7.5vh] sm:!translate-y-0 z-[90]'
        )}
      >
        <div className="flex shrink-0 min-w-0 flex-col gap-1 border-b px-4 pt-[calc(env(safe-area-inset-top)+0.75rem)] pb-3 pr-14 sm:border-b-0 sm:p-0 sm:pr-10">
          <DialogTitle className="flex min-w-0 items-center gap-2 text-sm font-medium">
            {isVideo ? (
              <Video className="h-4 w-4 shrink-0" />
            ) : isMedia ? (
              <ImageIcon className="h-4 w-4 shrink-0" />
            ) : (
              <FileText className="h-4 w-4 shrink-0" />
            )}
            <span className="truncate">{filename}</span>
          </DialogTitle>
          {filePath && (
            <FilePathCopyRow
              filePath={filePath}
              pathClassName="break-all [overflow-wrap:anywhere]"
            />
          )}
        </div>
        <DialogDescription className="sr-only">
          View or edit the contents of {filename ?? 'the selected file'}.
        </DialogDescription>

        {/* Loading / error while content is not ready yet */}
        {isLoading && (
          <div className="flex items-center justify-center py-8 text-muted-foreground">
            <Loader2 className="h-5 w-5 animate-spin mr-2" />
            Loading file...
          </div>
        )}
        {error && (
          <div className="mx-4 mt-3 sm:mx-0 flex items-center gap-2 py-4 px-3 bg-destructive/10 text-destructive rounded-md">
            <AlertCircle className="h-4 w-4 shrink-0" />
            <span className="text-sm break-words">{error}</span>
          </div>
        )}

        {/* Pierre File editor (default — same on desktop and mobile) */}
        {!isLoading && !error && isEditing && content !== null ? (
          <div className={cn(bodyClass, 'min-w-0')}>
            <Suspense
              fallback={
                <div className="flex items-center justify-center py-8 text-muted-foreground">
                  <Loader2 className="h-5 w-5 animate-spin mr-2" />
                  Loading editor...
                </div>
              }
            >
              <CodeEditor
                key={`${filePath}:${editorEpoch}`}
                value={editedContent ?? content}
                fileName={filename ?? undefined}
                language={language}
                onChange={setEditedContent}
                className="h-full min-w-0"
              />
            </Suspense>
          </div>
        ) : !isLoading && !error ? (
          <ScrollArea className={bodyClass}>
            {isMedia ? (
              <div
                className={cn(
                  'flex flex-col items-center justify-center gap-3',
                  isVideo ? 'min-h-[12rem] p-4' : 'h-full'
                )}
              >
                {!imageLoaded && !imageError && imageSrc && (
                  <div className="flex items-center gap-2 text-sm text-muted-foreground">
                    <Loader2 className="h-5 w-5 animate-spin" />
                    {isVideo ? 'Loading video…' : 'Loading image…'}
                  </div>
                )}
                {imageError ? (
                  <div className="flex items-center gap-2 py-4 px-3 bg-destructive/10 text-destructive rounded-md max-w-full">
                    <AlertCircle className="h-4 w-4 shrink-0" />
                    <span className="text-sm break-words">
                      {error ??
                        (isVideo
                          ? 'This video format cannot be played here'
                          : 'Failed to load image')}
                    </span>
                  </div>
                ) : imageSrc && isVideo ? (
                  <video
                    src={imageSrc}
                    controls
                    playsInline
                    className={cn(
                      'max-w-full max-h-[calc(85vh-8rem)] rounded-md',
                      !imageLoaded && 'hidden'
                    )}
                    onLoadedData={() => setImageLoaded(true)}
                    onError={() => {
                      setImageError(true)
                      setImageLoaded(false)
                    }}
                  />
                ) : imageSrc ? (
                  <ZoomableImage
                    key={filePath}
                    className={cn('size-full', !imageLoaded && 'hidden')}
                  >
                    <img
                      src={imageSrc}
                      alt={filename ?? 'Image'}
                      className="max-h-full max-w-full rounded-md object-contain"
                      onLoad={() => setImageLoaded(true)}
                      onError={() => {
                        setImageError(true)
                        setImageLoaded(false)
                      }}
                    />
                  </ZoomableImage>
                ) : null}
              </div>
            ) : content !== null ? (
              isMarkdown && content.length <= MAX_RICH_RENDER_CHARS ? (
                <div className="p-3 select-text cursor-text break-words [overflow-wrap:anywhere]">
                  <MessageThreadContextMenu
                    messageText={content}
                    copyMessageLabel="Copy file"
                  >
                    <div>
                      <Markdown className="text-sm">{content}</Markdown>
                    </div>
                  </MessageThreadContextMenu>
                </div>
              ) : (
                <SyntaxHighlightedCode
                  content={content}
                  language={language}
                  theme={syntaxTheme}
                />
              )
            ) : null}
          </ScrollArea>
        ) : null}

        {showActions && (
          <div className={PREVIEW_DIALOG_FOOTER_CLASS}>
            {isEditing ? (
              <>
                <button
                  type="button"
                  className={PREVIEW_DIALOG_FOOTER_BUTTON_CLASS}
                  onClick={handleToggleEdit}
                  disabled={isSaving}
                >
                  <Eye className="h-3.5 w-3.5" />
                  View
                </button>
                <button
                  type="button"
                  className={PREVIEW_DIALOG_FOOTER_PRIMARY_BUTTON_CLASS}
                  onClick={handleSave}
                  disabled={!hasChanges || isSaving}
                >
                  {isSaving ? (
                    <Loader2 className="h-3.5 w-3.5 animate-spin" />
                  ) : (
                    <Save className="h-3.5 w-3.5" />
                  )}
                  Save
                </button>
              </>
            ) : (
              <>
                <button
                  type="button"
                  className={PREVIEW_DIALOG_FOOTER_BUTTON_CLASS}
                  onClick={handleCopy}
                >
                  <Copy className="h-3.5 w-3.5" />
                  Copy
                </button>
                <button
                  type="button"
                  className={PREVIEW_DIALOG_FOOTER_BUTTON_CLASS}
                  onClick={handleToggleEdit}
                >
                  <Pencil className="h-3.5 w-3.5" />
                  Edit
                </button>
              </>
            )}
            {canOpenInEditor() && (
              <button
                type="button"
                className={PREVIEW_DIALOG_FOOTER_BUTTON_CLASS}
                onClick={handleOpenExternal}
              >
                <ExternalLink className="h-3.5 w-3.5" />
                Open in Editor
              </button>
            )}
          </div>
        )}
      </DialogContent>
    </Dialog>
  )
}
