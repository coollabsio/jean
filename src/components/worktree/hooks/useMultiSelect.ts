import {
  useCallback,
  useEffect,
  useMemo,
  useState,
  type KeyboardEvent,
} from 'react'

/**
 * Multi-select state for New Session list tabs.
 * Selection keys that drop out of the visible list are pruned automatically.
 */
export function useMultiSelect<T, K extends string | number>(
  items: T[],
  getKey: (item: T) => K,
  /** Highlighted row; Shift+Space toggles its checkbox */
  activeIndex?: number,
  /** Items that "Select all" checks (default: every item) */
  selectAllItems: T[] = items
) {
  const [checkedKeys, setCheckedKeys] = useState<Set<K>>(() => new Set())

  const visibleKeys = useMemo(
    () => items.map(item => getKey(item)),
    // eslint-disable-next-line react-hooks/exhaustive-deps -- getKey is expected to be stable (property access)
    [items]
  )

  useEffect(() => {
    const visible = new Set(visibleKeys)
    setCheckedKeys(prev => {
      let changed = false
      const next = new Set<K>()
      for (const key of prev) {
        if (visible.has(key)) next.add(key)
        else changed = true
      }
      return changed ? next : prev
    })
  }, [visibleKeys])

  const checkedCount = checkedKeys.size
  const showBulkBar = checkedCount >= 1

  const selectAllKeys = useMemo(
    () => selectAllItems.map(item => getKey(item)),
    // eslint-disable-next-line react-hooks/exhaustive-deps -- getKey is expected to be stable
    [selectAllItems]
  )
  const allVisibleChecked =
    selectAllKeys.length > 0 && selectAllKeys.every(key => checkedKeys.has(key))
  const someVisibleChecked =
    visibleKeys.some(key => checkedKeys.has(key)) && !allVisibleChecked

  const toggle = useCallback((key: K, checked: boolean) => {
    setCheckedKeys(prev => {
      const next = new Set(prev)
      if (checked) next.add(key)
      else next.delete(key)
      return next
    })
  }, [])

  const toggleAllVisible = useCallback(
    (checked: boolean) => {
      setCheckedKeys(prev => {
        const next = new Set(prev)
        if (checked) {
          for (const key of selectAllKeys) next.add(key)
        } else {
          for (const key of visibleKeys) next.delete(key)
        }
        return next
      })
    },
    [selectAllKeys, visibleKeys]
  )

  // Shift+Space toggles the highlighted row, also from the search field
  // where plain Space types (same as the # context popover).
  const onKeyDown = useCallback(
    (e: KeyboardEvent) => {
      if (e.key !== ' ' || !e.shiftKey) return
      if (e.metaKey || e.ctrlKey || e.altKey || e.nativeEvent.isComposing)
        return
      const item = activeIndex === undefined ? undefined : items[activeIndex]
      if (item === undefined) return
      e.preventDefault()
      const key = getKey(item)
      setCheckedKeys(prev => {
        const next = new Set(prev)
        if (next.has(key)) next.delete(key)
        else next.add(key)
        return next
      })
    },
    // eslint-disable-next-line react-hooks/exhaustive-deps -- getKey is expected to be stable
    [items, activeIndex]
  )

  const clear = useCallback(() => {
    setCheckedKeys(new Set())
  }, [])

  const isChecked = useCallback((key: K) => checkedKeys.has(key), [checkedKeys])

  const selectedItems = useMemo(
    () => items.filter(item => checkedKeys.has(getKey(item))),
    // eslint-disable-next-line react-hooks/exhaustive-deps -- getKey is expected to be stable
    [items, checkedKeys]
  )

  return {
    checkedCount,
    showBulkBar,
    allVisibleChecked,
    someVisibleChecked,
    toggle,
    toggleAllVisible,
    clear,
    isChecked,
    selectedItems,
    onKeyDown,
  }
}
