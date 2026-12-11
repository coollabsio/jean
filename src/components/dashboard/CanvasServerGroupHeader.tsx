import { ChevronDown, ChevronUp } from '@/components/icons/reicon'
import { ListGroupHeader } from '@/components/worktree/compact-list'

type Edge = 'top' | 'bottom'

/**
 * The header of one server group in the project canvas. The up and down
 * buttons move the group one place.
 */
export function CanvasServerGroupHeader({
  serverId,
  label,
  count,
  previousServerId,
  nextServerId,
  showMoveButtons,
  onMove,
}: {
  serverId: string
  label: string
  count: number
  /** The group above this one, or null for the first group. */
  previousServerId: string | null
  /** The group below this one, or null for the last group. */
  nextServerId: string | null
  showMoveButtons: boolean
  onMove: (activeId: string, targetId: string, edge: Edge) => void
}) {
  const moveButtonClass =
    'flex h-6 w-6 items-center justify-center rounded text-muted-foreground hover:bg-muted hover:text-foreground disabled:opacity-30'

  return (
    <div className="mt-1 first:mt-0">
      <ListGroupHeader
        label={label}
        count={count}
        trailing={
          showMoveButtons && (
            <>
              <button
                type="button"
                className={moveButtonClass}
                aria-label={`Move ${label} up`}
                disabled={!previousServerId}
                onClick={() =>
                  previousServerId && onMove(serverId, previousServerId, 'top')
                }
              >
                <ChevronUp aria-hidden="true" className="h-4 w-4" />
              </button>
              <button
                type="button"
                className={moveButtonClass}
                aria-label={`Move ${label} down`}
                disabled={!nextServerId}
                onClick={() =>
                  nextServerId && onMove(serverId, nextServerId, 'bottom')
                }
              >
                <ChevronDown aria-hidden="true" className="h-4 w-4" />
              </button>
            </>
          )
        }
      />
    </div>
  )
}
