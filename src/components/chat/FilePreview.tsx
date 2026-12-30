import { Children, useCallback, type ReactNode } from 'react'
import { DismissButton } from '@/components/ui/dismiss-button'
import type { PendingFile } from '@/types/chat'
import {
  Tooltip,
  TooltipTrigger,
  TooltipContent,
} from '@/components/ui/tooltip'
import { FILE_CHIP_CLASS } from './attachment-chip-styles'
import { FileChipContent } from './attachment-chips'

interface FilePreviewProps {
  /** Array of pending files to display */
  files: PendingFile[]
  /** Callback when user removes a file */
  onRemove: (fileId: string) => void
  /** Whether removal is disabled (e.g., while sending) */
  disabled?: boolean
  /** Skill badges, on the same line after the files */
  children?: ReactNode
}

/**
 * Displays pills for pending file attachments before sending
 * Renders above the chat input area
 */
export function FilePreview({
  files,
  onRemove,
  disabled,
  children,
}: FilePreviewProps) {
  const handleRemove = useCallback(
    (e: React.MouseEvent, file: PendingFile) => {
      e.stopPropagation()
      if (disabled) return
      onRemove(file.id)
    },
    [disabled, onRemove]
  )

  if (files.length === 0 && Children.count(children) === 0) return null

  // Directories first, as in the sent message.
  const sortedFiles = [
    ...files.filter(file => file.isDirectory),
    ...files.filter(file => !file.isDirectory),
  ]

  return (
    <div className="flex flex-wrap gap-2 px-4 py-2 md:px-6">
      {sortedFiles.map(file => (
        <Tooltip key={file.id}>
          <TooltipTrigger asChild>
            <div className={FILE_CHIP_CLASS}>
              <FileChipContent
                path={file.relativePath}
                isDirectory={file.isDirectory}
              />
              {!disabled && (
                <DismissButton
                  tooltip={
                    file.isDirectory ? 'Remove directory' : 'Remove file'
                  }
                  onClick={e => handleRemove(e, file)}
                  className="ml-1"
                />
              )}
            </div>
          </TooltipTrigger>
          <TooltipContent>
            {file.sourceProjectName
              ? `${file.sourceProjectName}: ${file.relativePath}`
              : file.relativePath}
          </TooltipContent>
        </Tooltip>
      ))}
      {children}
    </div>
  )
}
