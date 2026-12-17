import { fireEvent, render, screen } from '@/test/test-utils'
import { describe, expect, it, vi } from 'vitest'
import type { ToolCall } from '@/types/chat'
import { ToolOutputSessionContext, ToolOutputText } from './ToolOutputText'

const invoke = vi.hoisted(() => vi.fn())
vi.mock('@/lib/transport', () => ({ invoke }))

const preview: ToolCall = {
  id: 't1',
  name: 'Bash',
  input: {},
  output: 'head … tail',
  full_output_length: 40_000,
}

describe('ToolOutputText', () => {
  it('loads the full output of a preview from its session', async () => {
    invoke.mockResolvedValueOnce('the full output\n')
    render(
      <ToolOutputSessionContext.Provider value="srv:s1">
        <ToolOutputText toolCall={preview} output="head … tail" />
      </ToolOutputSessionContext.Provider>
    )

    fireEvent.click(screen.getByText('Show full output (40 KB)'))

    expect(await screen.findByText('the full output')).toBeTruthy()
    expect(invoke).toHaveBeenCalledWith('get_tool_call_output', {
      sessionId: 'srv:s1',
      toolCallId: 't1',
    })
    expect(screen.queryByText(/Show full output/)).toBeNull()
  })

  it('offers no button for a complete output', () => {
    render(
      <ToolOutputSessionContext.Provider value="s1">
        <ToolOutputText
          toolCall={{ ...preview, full_output_length: undefined }}
          output="all"
        />
      </ToolOutputSessionContext.Provider>
    )
    expect(screen.queryByText(/Show full output/)).toBeNull()
  })
})
