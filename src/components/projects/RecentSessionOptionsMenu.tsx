import { useQueryClient } from '@tanstack/react-query'
import { toast } from 'sonner'
import {
  Copy,
  Moon,
  MoreHorizontal,
  Pencil,
  Square,
  Sun,
  Tag,
  Thumbtack,
  X,
} from '@/components/icons/reicon'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { copyToClipboard } from '@/lib/clipboard'
import { parseServerResourceKey } from '@/lib/server-resource'
import { cancelChatMessage } from '@/services/chat'
import { setRecentSessionPinned } from '@/services/recent-session-pins'
import { useChatStore } from '@/store/chat-store'
import { useProjectsStore } from '@/store/projects-store'
import type { RecentWorktreeItem } from '@/types/projects'

interface RecentSessionOptionsMenuProps {
  row: RecentWorktreeItem
  isPinned: boolean
  isWorking: boolean
  isSnoozedByHand: boolean
  triggerClassName: string
  onRename: () => void
  onLabel: () => void
  onClose: () => void
}

/** The ⋯ menu of an Inbox session row. */
export function RecentSessionOptionsMenu({
  triggerClassName,
  ...props
}: RecentSessionOptionsMenuProps) {
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <button
          type="button"
          data-row-menu=""
          aria-label="Session options"
          className={triggerClassName}
          onClick={event => event.stopPropagation()}
        >
          <MoreHorizontal className="size-3.5" />
        </button>
      </DropdownMenuTrigger>
      {/* React bubbles portal events to the row, which would open it */}
      <DropdownMenuContent
        align="end"
        className="w-44"
        onClick={event => event.stopPropagation()}
      >
        <RecentSessionMenuItems {...props} />
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

// Mounted only while the menu is open, so closed rows run no store hooks.
function RecentSessionMenuItems({
  row,
  isPinned,
  isWorking,
  isSnoozedByHand,
  onRename,
  onLabel,
  onClose,
}: Omit<RecentSessionOptionsMenuProps, 'triggerClassName'>) {
  const queryClient = useQueryClient()
  const sessionId = row.session.id
  const hasLabel = useChatStore(state => !!state.sessionLabels[sessionId])
  const setSnoozed = useProjectsStore(state => state.setRecentSessionSnoozed)

  return (
    <>
      <DropdownMenuItem
        onSelect={() =>
          void setRecentSessionPinned(queryClient, sessionId, !isPinned)
        }
      >
        <Thumbtack weight={isPinned ? 'Filled' : 'Outline'} />
        {isPinned ? 'Unpin' : 'Pin to top'}
      </DropdownMenuItem>
      {isSnoozedByHand ? (
        <DropdownMenuItem onSelect={() => setSnoozed(sessionId, false)}>
          <Sun />
          Unsnooze
        </DropdownMenuItem>
      ) : (
        // A pinned row stays on top, and a working row wakes at once.
        !isPinned &&
        !isWorking && (
          <DropdownMenuItem onSelect={() => setSnoozed(sessionId, true)}>
            <Moon />
            Snooze
          </DropdownMenuItem>
        )
      )}
      <DropdownMenuItem onSelect={onRename}>
        <Pencil />
        Rename
      </DropdownMenuItem>
      <DropdownMenuItem onSelect={onLabel}>
        <Tag />
        {hasLabel ? 'Remove label' : 'Add label'}
      </DropdownMenuItem>
      <DropdownMenuItem
        onSelect={() => {
          // Copy the ID that the owning server and its CLI know.
          const id = parseServerResourceKey(sessionId)?.resourceId ?? sessionId
          void copyToClipboard(id)
            .then(() => toast.success('Session ID copied'))
            .catch(() => toast.error('Failed to copy session ID'))
        }}
      >
        <Copy />
        Copy session ID
      </DropdownMenuItem>
      {isWorking && (
        <DropdownMenuItem
          onSelect={() =>
            void cancelChatMessage(sessionId, row.worktree.id).then(
              cancelled => {
                if (!cancelled) toast.error('No running task to cancel')
              }
            )
          }
        >
          <Square />
          Cancel run
        </DropdownMenuItem>
      )}
      <DropdownMenuSeparator />
      <DropdownMenuItem variant="destructive" onSelect={onClose}>
        <X />
        Close session
      </DropdownMenuItem>
    </>
  )
}
