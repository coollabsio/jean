export interface ListGroup<K extends string = string> {
  key: K
  label: string
  /** Index of the group's first item in the reordered list. */
  start: number
  count: number
}

/**
 * Stable partition of `items` into the groups listed in `order`. Returns the
 * reordered items (what keyboard navigation indexes) plus one entry per
 * non-empty group. Keys missing from `order` go last, labelled by the key.
 */
export function groupByOrder<T, K extends string>(
  items: readonly T[],
  keyOf: (item: T) => K,
  order: readonly { key: K; label: string }[]
): { items: T[]; groups: ListGroup<K>[] } {
  const buckets = new Map<K, T[]>()
  for (const item of items) {
    const key = keyOf(item)
    const bucket = buckets.get(key)
    if (bucket) bucket.push(item)
    else buckets.set(key, [item])
  }

  const labels = new Map(order.map(group => [group.key, group.label]))
  const keys = [
    ...order.map(group => group.key).filter(key => buckets.has(key)),
    ...[...buckets.keys()].filter(key => !labels.has(key)),
  ]

  const sorted: T[] = []
  const groups: ListGroup<K>[] = []
  for (const key of keys) {
    const bucket = buckets.get(key) ?? []
    groups.push({
      key,
      label: labels.get(key) ?? key,
      start: sorted.length,
      count: bucket.length,
    })
    sorted.push(...bucket)
  }
  return { items: sorted, groups }
}
