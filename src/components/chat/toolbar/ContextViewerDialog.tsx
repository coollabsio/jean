import { useEffect } from 'react'
import {
  CircleDot,
  FolderOpen,
  GitPullRequest,
  MessagesSquare,
  Shield,
  ShieldAlert,
  Sentry,
} from '@/components/icons/reicon'
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  MOBILE_FULLSCREEN_SAFE_AREA_CLASS,
} from '@/components/ui/dialog'
import { ScrollArea } from '@/components/ui/scroll-area'
import { Markdown } from '@/components/ui/markdown'
import { MessageThreadContextMenu } from '../message-thread-context-menu'
import { LinearIcon } from '@/components/icons/LinearIcon'
import { PlaneIcon } from '@/components/icons/PlaneIcon'
import { useUIStore } from '@/store/ui-store'
import { useIsMobile } from '@/hooks/use-mobile'
import type { ViewingContext } from '@/components/chat/toolbar/types'

interface ContextViewerDialogProps {
  viewingContext: ViewingContext | null
  onClose: () => void
}

export function ContextViewerDialog({
  viewingContext,
  onClose,
}: ContextViewerDialogProps) {
  const isOpen = !!viewingContext
  const isMobile = useIsMobile()

  useEffect(() => {
    useUIStore.getState().setContextViewerOpen(isOpen)
    return () => useUIStore.getState().setContextViewerOpen(false)
  }, [isOpen])

  if (!viewingContext) return null

  const titlePrefix = (
    <>
      {viewingContext.number ? `#${viewingContext.number}: ` : ''}
      {viewingContext.ghsaId ? `${viewingContext.ghsaId}: ` : ''}
      {viewingContext.identifier &&
      !viewingContext.title.startsWith(viewingContext.identifier)
        ? `${viewingContext.identifier}: `
        : ''}
      {viewingContext.title}
    </>
  )

  return (
    <Dialog open={true} onOpenChange={onClose}>
      <DialogContent
        className={`!w-screen !h-dvh !max-w-screen !max-h-none !rounded-none sm:!w-[calc(100vw-8rem)] sm:!max-w-[calc(100vw-8rem)] sm:!h-[calc(100vh-8rem)] sm:!rounded-lg flex flex-col ${MOBILE_FULLSCREEN_SAFE_AREA_CLASS}`}
      >
        {isMobile ? (
          <DialogHeader className="text-left pr-10">
            <DialogTitle className="text-sm font-semibold leading-snug truncate">
              {titlePrefix}
            </DialogTitle>
          </DialogHeader>
        ) : (
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2">
              {viewingContext.type === 'issue' && (
                <CircleDot className="h-4 w-4 text-success" />
              )}
              {viewingContext.type === 'pr' && (
                <GitPullRequest className="h-4 w-4 text-success" />
              )}
              {viewingContext.type === 'discussion' && (
                <MessagesSquare className="h-4 w-4 text-success" />
              )}
              {viewingContext.type === 'saved' && (
                <FolderOpen className="h-4 w-4 text-info" />
              )}
              {viewingContext.type === 'security' && (
                <Shield className="h-4 w-4 text-warning" />
              )}
              {viewingContext.type === 'advisory' && (
                <ShieldAlert className="h-4 w-4 text-warning" />
              )}
              {viewingContext.type === 'linear' && (
                <LinearIcon className="h-4 w-4 text-merged" />
              )}
              {viewingContext.type === 'plane' && (
                <PlaneIcon className="h-4 w-4 text-info" />
              )}
              {viewingContext.type === 'sentry' && (
                <Sentry className="h-4 w-4 text-warning" />
              )}
              {titlePrefix}
            </DialogTitle>
          </DialogHeader>
        )}
        <ScrollArea className="flex-1 min-h-0">
          <MessageThreadContextMenu
            messageText={viewingContext.content}
            copyMessageLabel="Copy context"
          >
            <div>
              <Markdown
                compact={isMobile}
                className={isMobile ? 'p-4 text-sm' : 'p-4'}
              >
                {viewingContext.content}
              </Markdown>
            </div>
          </MessageThreadContextMenu>
        </ScrollArea>
      </DialogContent>
    </Dialog>
  )
}
