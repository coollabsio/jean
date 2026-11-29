import { describe, expect, it } from 'vitest'
import { groupByOrder } from './group-by-order'

type State = 'open' | 'draft' | 'merged'
const ORDER = [
  { key: 'open', label: 'Open' },
  { key: 'draft', label: 'Draft' },
  { key: 'merged', label: 'Merged' },
] as const

const items: { id: number; state: State }[] = [
  { id: 1, state: 'merged' },
  { id: 2, state: 'open' },
  { id: 3, state: 'merged' },
  { id: 4, state: 'open' },
]

describe('groupByOrder', () => {
  it('partitions by the given order, keeps input order inside a group, and skips empty groups', () => {
    const result = groupByOrder(items, item => item.state, ORDER)

    expect(result.items.map(item => item.id)).toEqual([2, 4, 1, 3])
    expect(result.groups).toEqual([
      { key: 'open', label: 'Open', start: 0, count: 2 },
      { key: 'merged', label: 'Merged', start: 2, count: 2 },
    ])
  })

  it('puts keys missing from the order last, labelled by the key', () => {
    const result = groupByOrder(
      ['a', 'x', 'b', 'y', 'x'],
      value => (value === 'a' || value === 'b' ? 'known' : value),
      [{ key: 'known', label: 'Known' }]
    )

    expect(result.items).toEqual(['a', 'b', 'x', 'x', 'y'])
    expect(result.groups).toEqual([
      { key: 'known', label: 'Known', start: 0, count: 2 },
      { key: 'x', label: 'x', start: 2, count: 2 },
      { key: 'y', label: 'y', start: 4, count: 1 },
    ])
  })

  it('returns nothing for an empty list', () => {
    expect(groupByOrder([], () => 'open', ORDER)).toEqual({
      items: [],
      groups: [],
    })
  })
})
