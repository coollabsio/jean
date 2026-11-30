import { FileText } from '@/components/icons/reicon'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogTitle,
  PREVIEW_DIALOG_CONTENT_CLASS,
} from '@/components/ui/dialog'
import { cn } from '@/lib/utils'
import { ScrollArea } from '@/components/ui/scroll-area'
import { getFilename } from '@/lib/path-utils'
import { InlineFileDiff } from './InlineFileDiff'
import { FilePathCopyRow } from './FilePathCopyRow'

export interface FileEdit {
  oldString: string
  newString: string
}

interface FileEditsDiffModalProps {
  filePath: string | null
  edits: FileEdit[]
  onClose: () => void
}

/**
 * Modal showing the diff(s) produced by Edit tool calls in a single assistant turn.
 * Stacks one InlineFileDiff per Edit so multiple edits to the same file remain
 * individually inspectable (combining old/new strings would mis-render when edits
 * don't compose linearly).
 */
export function FileEditsDiffModal({
  filePath,
  edits,
  onClose,
}: FileEditsDiffModalProps) {
  const filename = filePath ? getFilename(filePath) : null

  return (
    <Dialog open={!!filePath} onOpenChange={open => !open && onClose()}>
      <DialogContent
        className={cn(PREVIEW_DIALOG_CONTENT_CLASS, 'backdrop-blur-sm')}
      >
        <div className="flex shrink-0 min-w-0 flex-col gap-1 border-b px-4 pt-[calc(env(safe-area-inset-top)+0.75rem)] pb-3 pr-14 sm:border-b-0 sm:p-0 sm:pr-8">
          <DialogTitle>
            <div className="flex items-center gap-2">
              <FileText className="h-4 w-4 shrink-0" />
              <span className="truncate">{filename}</span>
              {edits.length > 1 && (
                <span className="text-xs text-muted-foreground font-normal">
                  {edits.length} edits
                </span>
              )}
            </div>
          </DialogTitle>
          {filePath && (
            <FilePathCopyRow filePath={filePath} pathClassName="truncate" />
          )}
        </div>
        <DialogDescription className="sr-only">
          Diff of edits applied to {filename ?? 'the selected file'}.
        </DialogDescription>

        <ScrollArea className="min-h-0 flex-1 sm:flex-none sm:h-auto sm:max-h-[calc(85vh-6rem)] px-4 pt-3 pb-[calc(env(safe-area-inset-bottom)+1rem)] sm:mt-2 sm:px-0 sm:pt-0 sm:pb-0">
          {edits.length === 0 || !filePath ? (
            <div className="rounded border border-border/30 px-3 py-4 text-xs text-muted-foreground/70 italic text-center">
              No diff available
            </div>
          ) : (
            <div className="space-y-3">
              {edits.map((edit, idx) => (
                <div
                  key={`${edit.oldString.length}:${edit.newString.length}:${edit.oldString.slice(0, 96)}→${edit.newString.slice(0, 96)}`}
                >
                  {edits.length > 1 && (
                    <div className="text-[0.625rem] uppercase tracking-wide text-muted-foreground mb-1">
                      Edit {idx + 1}
                    </div>
                  )}
                  <InlineFileDiff
                    filePath={filePath}
                    oldString={edit.oldString}
                    newString={edit.newString}
                    maxHeightClass="max-h-none"
                  />
                </div>
              ))}
            </div>
          )}
        </ScrollArea>
      </DialogContent>
    </Dialog>
  )
}
