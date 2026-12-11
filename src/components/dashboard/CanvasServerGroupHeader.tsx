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
import { ChevronDown, ChevronUp, GripVertical } from '@/components/icons/reicon'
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

// The desktop webview does not always fire Pragmatic drop-target events.
// Like the worktree rows, the headers also follow the drag with document
// events. Only one header drag runs at a time.
let activeDrag: ServerGroupDragData | null = null

function edgeAt(element: HTMLElement, clientY: number): Edge {
  const rect = element.getBoundingClientRect()
  return clientY < rect.top + rect.height / 2 ? 'top' : 'bottom'
}

/**
 * The header of one server group in the project canvas. Drag the grip onto
 * another server header to change the group order. On mobile, the up and
 * down buttons move the group.
 */
export function CanvasServerGroupHeader({
  projectId,
  serverId,
  label,
  count,
  draggableEnabled,
  previousServerId,
  nextServerId,
  showMoveButtons,
  onMove,
}: {
  projectId: string
  serverId: string
  label: string
  count: number
  draggableEnabled: boolean
  /** The group above this one, or null for the first group. */
  previousServerId: string | null
  /** The group below this one, or null for the last group. */
  nextServerId: string | null
  showMoveButtons: boolean
  onMove: (activeId: string, targetId: string, edge: Edge | null) => void
}) {
  const elementRef = useRef<HTMLDivElement | null>(null)
  const dragHandleRef = useRef<HTMLButtonElement | null>(null)
  const [closestEdge, setClosestEdge] = useState<Edge | null>(null)
  const [isDragging, setIsDragging] = useState(false)
  const onMoveRef = useRef(onMove)
  useEffect(() => {
    onMoveRef.current = onMove
  }, [onMove])

  useEffect(() => {
    const element = elementRef.current
    const dragHandle = dragHandleRef.current
    if (!element || !dragHandle || !draggableEnabled) return
    const data: ServerGroupDragData = { type: DRAG_TYPE, projectId, serverId }

    const isValidSource = (
      source: ServerGroupDragData | null
    ): source is ServerGroupDragData =>
      source !== null &&
      source.projectId === projectId &&
      source.serverId !== serverId
    const drop = (edge: Edge | null) => {
      const source = activeDrag
      activeDrag = null
      setClosestEdge(null)
      if (!isValidSource(source)) return
      onMoveRef.current(source.serverId, serverId, edge)
      announceDrag('Server group reordered')
    }
    const isUnderPointer = (event: DragEvent) =>
      element.contains(document.elementFromPoint(event.clientX, event.clientY))

    const handleDocumentDragOver = (event: DragEvent) => {
      if (!isValidSource(activeDrag) || !isUnderPointer(event)) {
        setClosestEdge(null)
        return
      }
      event.preventDefault()
      setClosestEdge(edgeAt(element, event.clientY))
    }
    const handleDocumentDrop = (event: DragEvent) => {
      if (!isValidSource(activeDrag) || !isUnderPointer(event)) return
      event.preventDefault()
      drop(edgeAt(element, event.clientY))
    }
    const handleDocumentDragEnd = () => {
      activeDrag = null
      setClosestEdge(null)
      setIsDragging(false)
    }
    document.addEventListener('dragover', handleDocumentDragOver, true)
    document.addEventListener('drop', handleDocumentDrop, true)
    document.addEventListener('dragend', handleDocumentDragEnd, true)

    return combine(
      () => {
        document.removeEventListener('dragover', handleDocumentDragOver, true)
        document.removeEventListener('drop', handleDocumentDrop, true)
        document.removeEventListener('dragend', handleDocumentDragEnd, true)
      },
      draggable({
        element,
        dragHandle,
        getInitialData: () => ({ ...data }),
        onDragStart: () => {
          activeDrag = data
          setIsDragging(true)
        },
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
        onDrop: ({ self }) => drop(extractClosestEdge(self.data)),
      })
    )
  }, [draggableEnabled, projectId, serverId])

  const moveButtonClass =
    'flex h-6 w-6 items-center justify-center rounded text-muted-foreground hover:bg-muted hover:text-foreground disabled:opacity-30'

  return (
    <div
      ref={elementRef}
      className={cn('relative mt-1 first:mt-0', isDragging && 'opacity-40')}
    >
      <DropIndicator edge={closestEdge} insetClassName="left-0 right-0" />
      <ListGroupHeader
        label={label}
        count={count}
        leading={
          draggableEnabled && (
            <button
              ref={dragHandleRef}
              type="button"
              className="-ml-1 flex h-5 w-4 cursor-grab items-center justify-center rounded text-muted-foreground/60 hover:text-foreground active:cursor-grabbing"
              aria-label={`Reorder ${label}`}
            >
              <GripVertical aria-hidden="true" className="h-4 w-4" />
            </button>
          )
        }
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
