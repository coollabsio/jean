import { useQuery } from '@tanstack/react-query'
import { AlertCircle, ExternalLink, Loader2 } from '@/components/icons/reicon'
import { OrbitIcon } from '@/components/icons/OrbitIcon'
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
import { Markdown } from '@/components/ui/markdown'
import { ScrollArea } from '@/components/ui/scroll-area'
import { openExternal } from '@/lib/platform'
import { getOrbitTask, orbitQueryKeys } from '@/services/orbit'
import type { OrbitTask } from '@/types/orbit'

interface OrbitTaskPreviewDialogProps {
  projectId: string
  /** Task from the list; shown until the detail with comments loads */
  task: OrbitTask
  onOpenChange: (open: boolean) => void
}

/** Read-only preview of an Orbit task with its description and comments. */
export function OrbitTaskPreviewDialog({
  projectId,
  task: listTask,
  onOpenChange,
}: OrbitTaskPreviewDialogProps) {
  const {
    data: detail,
    isLoading,
    error,
  } = useQuery({
    queryKey: orbitQueryKeys.task(projectId, listTask.id),
    queryFn: () => getOrbitTask(projectId, listTask.id),
    staleTime: 1000 * 60,
    retry: 0,
  })
  const task = detail ?? listTask

  return (
    <Dialog open onOpenChange={onOpenChange}>
      <DialogContent className={PREVIEW_DIALOG_CONTENT_CLASS}>
        <DialogTitle className={PREVIEW_DIALOG_HEADER_CLASS}>
          <OrbitIcon className="h-4 w-4 shrink-0" />
          <span className="shrink-0 font-mono text-muted-foreground">
            {task.identifier}
          </span>
          <span className="truncate">{task.title}</span>
        </DialogTitle>
        <DialogDescription className="sr-only">
          Preview of Orbit task {task.identifier}
        </DialogDescription>
        <ScrollArea className={PREVIEW_DIALOG_BODY_CLASS}>
          <div className="space-y-4 select-text">
            <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
              <span className="inline-flex items-center gap-1.5">
                <span
                  className="size-2 rounded-full"
                  style={{ backgroundColor: task.state.color || undefined }}
                />
                {task.state.name}
              </span>
              {task.priorityLabel && <span>· {task.priorityLabel}</span>}
              {task.assignee && (
                <span>· {task.assignee.displayName || task.assignee.name}</span>
              )}
            </div>

            {task.description?.trim() ? (
              <Markdown compact className="text-sm">
                {task.description}
              </Markdown>
            ) : (
              <p className="text-sm italic text-muted-foreground">
                No description provided.
              </p>
            )}

            {isLoading && (
              <div className="flex items-center gap-2 text-xs text-muted-foreground">
                <Loader2 className="h-3.5 w-3.5 animate-spin" />
                Loading comments...
              </div>
            )}
            {error != null && (
              <div className="flex items-center gap-2 text-xs text-destructive">
                <AlertCircle className="h-3.5 w-3.5" />
                {error instanceof Error ? error.message : String(error)}
              </div>
            )}
            {detail && detail.comments.length > 0 && (
              <div className="space-y-3">
                <h3 className="text-xs font-medium text-muted-foreground">
                  Comments ({detail.comments.length})
                </h3>
                {detail.comments.map((comment, index) => (
                  <div
                    key={`${comment.createdAt}-${index}`}
                    className="rounded-md border border-border/60 p-3"
                  >
                    <div className="mb-1 text-xs text-muted-foreground">
                      {comment.user?.displayName ||
                        comment.user?.name ||
                        'Unknown'}{' '}
                      · {new Date(comment.createdAt).toLocaleString()}
                    </div>
                    <Markdown compact className="text-sm">
                      {comment.body}
                    </Markdown>
                  </div>
                ))}
              </div>
            )}
          </div>
        </ScrollArea>
        {task.url && (
          <div className={PREVIEW_DIALOG_FOOTER_CLASS}>
            <button
              type="button"
              className={PREVIEW_DIALOG_FOOTER_BUTTON_CLASS}
              onClick={() => void openExternal(task.url)}
            >
              <ExternalLink className="h-3.5 w-3.5" />
              Open in Orbit
            </button>
          </div>
        )}
      </DialogContent>
    </Dialog>
  )
}
