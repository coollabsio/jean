import { describe, expect, it, vi } from 'vitest'
import userEvent from '@testing-library/user-event'
import { render, screen } from '@/test/test-utils'
import { MaxSubagentsInput } from './MaxSubagentsInput'

function setup(max?: number) {
  const onCommit = vi.fn()
  render(
    <MaxSubagentsInput
      ariaLabel="Max"
      value={3}
      max={max}
      onCommit={onCommit}
    />
  )
  return { input: screen.getByLabelText('Max'), onCommit }
}

describe('MaxSubagentsInput', () => {
  it('commits a whole number on Enter, with no upper limit by default', async () => {
    const { input, onCommit } = setup()
    await userEvent.clear(input)
    await userEvent.type(input, '128{Enter}')
    expect(onCommit).toHaveBeenCalledWith(128)
  })

  it('reverts values out of range, fractions, and empty input without onReset', async () => {
    const { input, onCommit } = setup(256)
    for (const text of ['0', '257', '2.5']) {
      await userEvent.clear(input)
      await userEvent.type(input, `${text}{Enter}`)
      expect(input).toHaveValue(3)
    }
    await userEvent.clear(input)
    await userEvent.tab()
    expect(input).toHaveValue(3)
    expect(onCommit).not.toHaveBeenCalled()
  })

  it('resets to the CLI default when cleared and onReset is set', async () => {
    const onReset = vi.fn()
    const onCommit = vi.fn()
    render(
      <MaxSubagentsInput
        ariaLabel="Max"
        value={40}
        placeholder="20 (default)"
        onCommit={onCommit}
        onReset={onReset}
      />
    )
    const input = screen.getByLabelText('Max')
    await userEvent.clear(input)
    await userEvent.tab()
    expect(onReset).toHaveBeenCalledOnce()
    expect(onCommit).not.toHaveBeenCalled()
  })

  it('does not reset when the value is already the default', async () => {
    const onReset = vi.fn()
    render(
      <MaxSubagentsInput
        ariaLabel="Max"
        value={null}
        onCommit={vi.fn()}
        onReset={onReset}
      />
    )
    await userEvent.click(screen.getByLabelText('Max'))
    await userEvent.tab()
    expect(onReset).not.toHaveBeenCalled()
  })
})
