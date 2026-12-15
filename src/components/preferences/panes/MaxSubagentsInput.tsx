import { useEffect, useState } from 'react'
import { Input } from '@/components/ui/input'

/** Go stores the max-subagents preferences as uint32. */
const UINT32_MAX = 4_294_967_295

/**
 * Number field for a backend's max-subagents preference. Commits on blur or
 * Enter. A value that is not a whole number from 1 to `max` reverts. When
 * `onReset` is set, an empty field resets to the CLI default (shown as the
 * placeholder); otherwise an empty field reverts too.
 */
export function MaxSubagentsInput({
  value,
  max = UINT32_MAX,
  placeholder,
  ariaLabel,
  onCommit,
  onReset,
}: {
  value: number | null
  max?: number
  placeholder?: string
  ariaLabel: string
  onCommit: (value: number) => void
  onReset?: () => void
}) {
  const saved = value == null ? '' : String(value)
  const [draft, setDraft] = useState(saved)
  useEffect(() => setDraft(saved), [saved])

  const commit = () => {
    const text = draft.trim()
    if (text === '' && onReset) {
      if (value != null) onReset()
      return
    }
    const next = Number(text)
    if (text !== '' && Number.isInteger(next) && next >= 1 && next <= max) {
      if (next !== value) onCommit(next)
    } else {
      setDraft(saved)
    }
  }

  return (
    <Input
      type="number"
      min={1}
      max={max}
      step={1}
      aria-label={ariaLabel}
      placeholder={placeholder}
      className="w-full sm:w-28"
      value={draft}
      onChange={e => setDraft(e.target.value)}
      onBlur={commit}
      onKeyDown={e => {
        if (e.key === 'Enter') e.currentTarget.blur()
      }}
    />
  )
}
