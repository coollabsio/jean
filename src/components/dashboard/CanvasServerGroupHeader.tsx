import { useEffect, useRef, useState } from 'react'
import {
  draggable,
  dropTargetForElements,
} from '@atlaskit/pragmatic-drag-and-drop/element/adapter'
import { combine } from '@atlaskit/pragmatic-drag-and-drop/combine'
import {
  attachClosestEdge,
  extractClosestEdge,
  type Edge,
} from '@atlaskit/pragmatic-drag-and-drop-hitbox/closest-edge'
import { GripVertical } from '@/components/icons/reicon'
import { DropIndicator } from '@/components/drag-and-drop/DropIndicator'
import { ListGroupHeader } from '@/components/worktree/compact-list'
import { announceDrag } from '@/lib/drag-and-drop/live-region'
import { cn } from '@/lib/utils'

const DRAG_TYPE = 'canvas-server-group'

interface ServerGroupDragData {
  type: typeof DRAG_TYPE
  projectId: string
  serverId: string
}

function isServerGroupDragData(
  data: Record<string | symbol, unknown>
): data is Record<string | symbol, unknown> & ServerGroupDragData {
  return (
    data.type === DRAG_TYPE &&
    typeof data.projectId === 'string' &&
    typeof data.serverId === 'string'
  )
}

/**
 * The header of one server group in the project canvas. Drag it onto
 * another server header to change the group order.
 */
export function CanvasServerGroupHeader({
  projectId,
  serverId,
  label,
  count,
  draggableEnabled,
  onMove,
}: {
  projectId: string
  serverId: string
  label: string
  count: number
  draggableEnabled: boolean
  onMove: (activeId: string, targetId: string, edge: Edge | null) => void
}) {
  const elementRef = useRef<HTMLDivElement | null>(null)
  const [closestEdge, setClosestEdge] = useState<Edge | null>(null)
  const [isDragging, setIsDragging] = useState(false)
  const onMoveRef = useRef(onMove)
  useEffect(() => {
    onMoveRef.current = onMove
  }, [onMove])

  useEffect(() => {
    const element = elementRef.current
    if (!element || !draggableEnabled) return
    const data: ServerGroupDragData = { type: DRAG_TYPE, projectId, serverId }
    return combine(
      draggable({
        element,
        getInitialData: () => ({ ...data }),
        onDragStart: () => setIsDragging(true),
        onDrop: () => setIsDragging(false),
      }),
      dropTargetForElements({
        element,
        canDrop: ({ source }) =>
          isServerGroupDragData(source.data) &&
          source.data.projectId === projectId &&
          source.data.serverId !== serverId,
        getData: ({ input, element }) =>
          attachClosestEdge(
            { ...data },
            { input, element, allowedEdges: ['top', 'bottom'] }
          ),
        onDrag: ({ self }) => setClosestEdge(extractClosestEdge(self.data)),
        onDragLeave: () => setClosestEdge(null),
        onDrop: ({ source, self }) => {
          setClosestEdge(null)
          if (!isServerGroupDragData(source.data)) return
          onMoveRef.current(
            source.data.serverId,
            serverId,
            extractClosestEdge(self.data)
          )
          announceDrag('Server group reordered')
        },
      })
    )
  }, [draggableEnabled, projectId, serverId])

  return (
    <div
      ref={elementRef}
      className={cn(
        'relative mt-1 first:mt-0',
        draggableEnabled && 'cursor-grab active:cursor-grabbing',
        isDragging && 'opacity-40'
      )}
    >
      <DropIndicator edge={closestEdge} insetClassName="left-0 right-0" />
      {draggableEnabled && (
        <GripVertical
          aria-hidden="true"
          className="absolute -left-4 top-1.5 h-4 w-4 text-muted-foreground/45 opacity-0 transition-opacity group-hover/canvas-list:opacity-100"
        />
      )}
      <ListGroupHeader label={label} count={count} />
    </div>
  )
}
