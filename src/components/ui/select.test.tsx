import { useState } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { act, fireEvent, render, screen } from '@testing-library/react'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from './select'

vi.mock('@/lib/viewport', () => ({
  MOBILE_BREAKPOINT: 768,
  isMobileViewport: () => true,
}))

beforeEach(() => {
  Element.prototype.scrollIntoView = vi.fn()
  vi.stubGlobal(
    'ResizeObserver',
    class {
      observe = vi.fn()
      unobserve = vi.fn()
      disconnect = vi.fn()
    }
  )
})

function Harness({ onChange }: { onChange: (value: string) => void }) {
  const [open, setOpen] = useState(true)
  return (
    <Select
      open={open}
      onOpenChange={setOpen}
      value="low"
      onValueChange={onChange}
    >
      <SelectTrigger aria-label="Reasoning">
        <SelectValue />
      </SelectTrigger>
      <SelectContent>
        <SelectItem value="low">Low</SelectItem>
        <SelectItem value="high">High</SelectItem>
      </SelectContent>
    </Select>
  )
}

describe('mobile select bottom sheet', () => {
  it('opens as a sheet and selects the tapped option', () => {
    const onChange = vi.fn()
    render(<Harness onChange={onChange} />)
    expect(screen.getByRole('listbox')).toHaveAttribute('data-mobile-sheet')

    const option = screen.getByRole('option', { name: 'High' })
    fireEvent.pointerDown(option, { pointerType: 'touch' })
    fireEvent.click(option)
    expect(onChange).toHaveBeenCalledWith('high')
    expect(screen.queryByRole('listbox')).not.toBeInTheDocument()
  })

  it('a tap outside closes the sheet without clicking what is under it', async () => {
    const onBehindClick = vi.fn()
    render(
      <>
        <button onClick={onBehindClick}>behind</button>
        <Harness onChange={vi.fn()} />
      </>
    )
    // Radix attaches its outside-pointerdown listener after a tick
    await act(() => new Promise(r => setTimeout(r, 0)))
    const behind = screen.getByText('behind')
    fireEvent.pointerDown(behind)
    fireEvent.click(behind)
    expect(screen.queryByRole('listbox')).not.toBeInTheDocument()
    expect(onBehindClick).not.toHaveBeenCalled()
  })
})
