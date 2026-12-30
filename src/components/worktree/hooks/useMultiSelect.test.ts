import type { KeyboardEvent } from 'react'
import { act, renderHook } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { useMultiSelect } from './useMultiSelect'

const items = [{ id: 'a' }, { id: 'b' }]
const getKey = (item: { id: string }) => item.id

function keyEvent(key: string, shiftKey: boolean) {
  const preventDefault = vi.fn()
  const event = {
    key,
    shiftKey,
    metaKey: false,
    ctrlKey: false,
    altKey: false,
    nativeEvent: { isComposing: false },
    preventDefault,
  } as unknown as KeyboardEvent
  return { event, preventDefault }
}

describe('useMultiSelect Shift+Space', () => {
  it('toggles the highlighted row on and off', () => {
    const { result } = renderHook(() => useMultiSelect(items, getKey, 1))

    const first = keyEvent(' ', true)
    act(() => result.current.onKeyDown(first.event))
    expect(first.preventDefault).toHaveBeenCalled()
    expect(result.current.selectedItems).toEqual([{ id: 'b' }])

    act(() => result.current.onKeyDown(keyEvent(' ', true).event))
    expect(result.current.selectedItems).toEqual([])
  })

  it('leaves plain Space alone so it can type in the search field', () => {
    const { result } = renderHook(() => useMultiSelect(items, getKey, 0))
    const plain = keyEvent(' ', false)
    act(() => result.current.onKeyDown(plain.event))
    expect(plain.preventDefault).not.toHaveBeenCalled()
    expect(result.current.checkedCount).toBe(0)
  })
})

it('selects only the given items with "Select all" and clears every item', () => {
  const only = items.slice(0, 1)
  const { result } = renderHook(() => useMultiSelect(items, getKey, 0, only))

  act(() => result.current.toggleAllVisible(true))
  expect(result.current.selectedItems).toEqual(only)
  expect(result.current.allVisibleChecked).toBe(true)

  act(() => result.current.toggle('b', true))
  act(() => result.current.toggleAllVisible(false))
  expect(result.current.selectedItems).toEqual([])
})
