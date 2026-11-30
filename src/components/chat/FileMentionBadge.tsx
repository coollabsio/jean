import { useState, useCallback } from 'react'
import { Copy, FileIcon, FolderIcon, Loader2 } from '@/components/icons/reicon'
import { invokeForOptionalServer } from '@/lib/transport'
import {
  Dialog,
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
import { Markdown } from '@/components/ui/markdown'
import { MessageThreadContextMenu } from './message-thread-context-menu'
import { cn } from '@/lib/utils'
import { copyToClipboard } from '@/lib/clipboard'
import { toast } from 'sonner'
import { getExtension, getExtensionColor } from '@/lib/file-colors'
import { getFilename } from '@/lib/path-utils'
import { usePreferences } from '@/services/preferences'
import {
  Tooltip,
  TooltipTrigger,
  TooltipContent,
} from '@/components/ui/tooltip'

/** Check if file is markdown based on extension */
function isMarkdownFile(filename: string): boolean {
  return /\.(md|markdown)$/i.test(filename)
}

interface FileMentionBadgeProps {
  /** Relative path to the file or directory (from @ mention) */
  path: string
  /** Worktree path to resolve absolute path */
  worktreePath: string
  /** Optional root path to resolve linked-project relative paths */
  sourceRootPath?: string
  /** Optional linked/current project label for tooltip */
  sourceProjectName?: string
  /** Whether this is a directory mention */
  isDirectory?: boolean
  /** Remote Jean server that owns the file; omitted for the active transport */
  serverId?: string
}

function isAbsolutePath(path: string): boolean {
  return path.startsWith('/') || /^[A-Za-z]:[\\/]/.test(path)
}

function joinPath(root: string, relativePath: string): string {
  if (!root) return relativePath
  return `${root.replace(/[\\/]+$/, '')}/${relativePath.replace(/^[\\/]+/, '')}`
}

/**
 * Displays a file mention as a clickable badge that opens a preview dialog
 * Used in chat messages to show @mentioned files
 */
export function FileMentionBadge({
  path,
  worktreePath,
  sourceRootPath,
  sourceProjectName,
  isDirectory = false,
  serverId,
}: FileMentionBadgeProps) {
  const [isOpen, setIsOpen] = useState(false)
  const [content, setContent] = useState<string | null>(null)
  const [isLoading, setIsLoading] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const { data: preferences } = usePreferences()
  const showFullPath = preferences?.show_full_file_path ?? false

  const filename = getFilename(path)
  const displayName = showFullPath ? path : filename
  const extension = getExtension(path)

  const handleOpen = useCallback(async () => {
    // Directories don't have a preview dialog
    if (isDirectory) return

    setIsOpen(true)

    // Load content on-demand if not already loaded
    if (content === null && !isLoading) {
      setIsLoading(true)
      setError(null)
      try {
        // Resolve absolute path from explicit source root, worktree, or already-absolute marker path
        const absolutePath = isAbsolutePath(path)
          ? path
          : joinPath(sourceRootPath ?? worktreePath, path)
        const fileContent = await invokeForOptionalServer<string>(
          serverId,
          'read_file_content',
          { path: absolutePath }
        )
        setContent(fileContent)
      } catch (e) {
        setError(e instanceof Error ? e.message : String(e))
      } finally {
        setIsLoading(false)
      }
    }
  }, [
    content,
    isLoading,
    isDirectory,
    path,
    serverId,
    sourceRootPath,
    worktreePath,
  ])

  return (
    <>
      <Tooltip>
        <TooltipTrigger asChild>
          <button
            type="button"
            onClick={handleOpen}
            className={cn(
              'flex items-center gap-1.5 h-7 px-2.5 rounded-md border border-border/50 bg-muted/50 transition-colors focus:outline-none focus:ring-2 focus:ring-ring focus:ring-offset-2',
              isDirectory
                ? 'cursor-default'
                : 'cursor-pointer hover:border-foreground/20'
            )}
          >
            {isDirectory ? (
              <FolderIcon className="h-3.5 w-3.5 shrink-0 text-info" />
            ) : (
              <FileIcon
                className={cn(
                  'h-3.5 w-3.5 shrink-0',
                  getExtensionColor(extension)
                )}
              />
            )}
            <span
              className={cn(
                'text-xs font-medium truncate',
                showFullPath ? 'max-w-[240px]' : 'max-w-[120px]'
              )}
            >
              {isDirectory ? `${displayName}/` : displayName}
            </span>
          </button>
        </TooltipTrigger>
        <TooltipContent>
          {sourceProjectName ? `${sourceProjectName}: ${path}` : path}
        </TooltipContent>
      </Tooltip>

      <Dialog open={isOpen} onOpenChange={setIsOpen}>
        <DialogContent className={PREVIEW_DIALOG_CONTENT_CLASS}>
          <DialogTitle className={PREVIEW_DIALOG_HEADER_CLASS}>
            {isDirectory ? (
              <FolderIcon className="h-4 w-4 shrink-0 text-info" />
            ) : (
              <FileIcon
                className={cn('h-4 w-4 shrink-0', getExtensionColor(extension))}
              />
            )}
            <span className="truncate">{path}</span>
          </DialogTitle>
          <DialogDescription className="sr-only">
            Preview of file {path}.
          </DialogDescription>
          <ScrollArea
            className={cn(
              PREVIEW_DIALOG_BODY_CLASS,
              !content &&
                'pb-[calc(env(safe-area-inset-bottom)+0.75rem)] sm:h-[calc(85vh-6rem)]'
            )}
          >
            {isLoading ? (
              <div className="flex items-center justify-center py-8">
                <Loader2 className="h-6 w-6 animate-spin text-muted-foreground" />
              </div>
            ) : error ? (
              <div className="text-sm text-destructive p-3">
                Failed to load file: {error}
              </div>
            ) : isMarkdownFile(filename) ? (
              <div className="p-3">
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
              <pre className="text-xs font-mono whitespace-pre-wrap break-words p-3 bg-muted rounded-md">
                {content}
              </pre>
            )}
          </ScrollArea>
          {content && (
            <div className={PREVIEW_DIALOG_FOOTER_CLASS}>
              <button
                type="button"
                onClick={() => {
                  copyToClipboard(content)
                  toast.success('Copied to clipboard')
                }}
                className={PREVIEW_DIALOG_FOOTER_BUTTON_CLASS}
              >
                <Copy className="h-3.5 w-3.5" />
                Copy
              </button>
            </div>
          )}
        </DialogContent>
      </Dialog>
    </>
  )
}
