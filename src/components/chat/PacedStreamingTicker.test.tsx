import type { ComponentProps } from 'react'
import { act, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import {
  PacedStreamingTicker,
  STREAM_IDLE_RELEASE_MS,
} from './PacedStreamingTicker'

vi.mock('./CompactStreamingTicker', () => ({
  CompactStreamingTicker: (props: { streamingContent: string }) => (
    <div data-testid="shown">{props.streamingContent}</div>
  ),
}))

const ui = (text: string) => {
  const props = {
    sessionId: 's1',
    contentBlocks: [{ type: 'text', text }],
    toolCalls: [],
    streamingContent: text,
  } as unknown as ComponentProps<typeof PacedStreamingTicker>
  return <PacedStreamingTicker {...props} />
}

describe('PacedStreamingTicker', () => {
  afterEach(() => vi.useRealTimers())

  it('shows unfinished text only when the stream is idle', () => {
    vi.useFakeTimers()
    const { rerender } = render(ui('Hel'))
    expect(screen.queryByTestId('shown')).toBeNull()

    rerender(ui('Hello.\n\nWor'))
    expect(screen.getByTestId('shown').textContent).toBe('Hello.\n\n')

    act(() => vi.advanceTimersByTime(STREAM_IDLE_RELEASE_MS))
    expect(screen.getByTestId('shown').textContent).toBe('Hello.\n\nWor')

    // Released text stays when more text comes.
    rerender(ui('Hello.\n\nWorld'))
    expect(screen.getByTestId('shown').textContent).toBe('Hello.\n\nWor')
  })
})
