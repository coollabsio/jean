import type { Edge } from '@atlaskit/pragmatic-drag-and-drop-hitbox/closest-edge'

export type { WorktreeGroupMode } from '@/types/projects'

/**
 * The server ids in group order: ids from the saved order first, then the
 * ids it does not name, in the order they first appear in the list.
 */
export function orderServerGroups(
  listedServerIds: readonly string[],
  savedOrder: readonly string[] = []
): string[] {
  const listed = new Set(listedServerIds)
  const ordered = savedOrder.filter(id => listed.has(id))
  for (const id of listedServerIds) {
    if (!ordered.includes(id)) ordered.push(id)
  }
  return ordered
}

/** Stable sort by server group; keeps the incoming order inside each group. */
export function sortByServerGroup<T>(
  items: readonly T[],
  getServerId: (item: T) => string,
  groupOrder: readonly string[]
): T[] {
  const rank = (item: T) => {
    const index = groupOrder.indexOf(getServerId(item))
    return index === -1 ? groupOrder.length : index
  }
  return items
    .map((item, index) => ({ item, index, rank: rank(item) }))
    .sort((a, b) => a.rank - b.rank || a.index - b.index)
    .map(entry => entry.item)
}

/** The group order after a group is dropped on an edge of another group. */
export function moveServerGroup(
  groupOrder: readonly string[],
  activeId: string,
  targetId: string,
  edge: Edge | null
): string[] {
  if (activeId === targetId || !groupOrder.includes(targetId)) {
    return [...groupOrder]
  }
  const next = groupOrder.filter(id => id !== activeId)
  const targetIndex = next.indexOf(targetId)
  next.splice(edge === 'bottom' ? targetIndex + 1 : targetIndex, 0, activeId)
  return next
}
