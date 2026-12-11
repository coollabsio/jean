import { describe, expect, it } from 'vitest'
import {
  moveServerGroup,
  orderServerGroups,
  sortByServerGroup,
} from './canvas-server-groups'

describe('orderServerGroups', () => {
  it('uses the list order when nothing is saved', () => {
    expect(orderServerGroups(['local', 'b', 'a'])).toEqual(['local', 'b', 'a'])
  })

  it('puts saved ids first, drops absent ids, appends new ids', () => {
    expect(
      orderServerGroups(['local', 'b', 'c'], ['b', 'gone', 'local'])
    ).toEqual(['b', 'local', 'c'])
  })
})

describe('sortByServerGroup', () => {
  it('groups by server and keeps the order inside each group', () => {
    const rows = [
      { id: 1, server: 'local' },
      { id: 2, server: 'b' },
      { id: 3, server: 'local' },
      { id: 4, server: 'b' },
    ]
    const sorted = sortByServerGroup(rows, row => row.server, ['b', 'local'])
    expect(sorted.map(row => row.id)).toEqual([2, 4, 1, 3])
  })
})

describe('moveServerGroup', () => {
  it('moves a group above or below the target', () => {
    expect(moveServerGroup(['a', 'b', 'c'], 'c', 'a', 'top')).toEqual([
      'c',
      'a',
      'b',
    ])
    expect(moveServerGroup(['a', 'b', 'c'], 'a', 'c', 'bottom')).toEqual([
      'b',
      'c',
      'a',
    ])
  })

  it('keeps the order for a drop on itself', () => {
    expect(moveServerGroup(['a', 'b'], 'a', 'a', 'bottom')).toEqual(['a', 'b'])
  })
})
