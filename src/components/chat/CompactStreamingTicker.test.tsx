import { afterEach, describe, expect, it, vi } from 'vitest'
import { act, fireEvent, render, screen } from '@/test/test-utils'
import { CompactStreamingTicker } from './CompactStreamingTicker'
import { useChatStore } from '@/store/chat-store'
import type { Question, QuestionAnswer } from '@/types/chat'

describe('CompactStreamingTicker', () => {
  const noopQuestionAnswer = (
    _toolCallId: string,
    _answers: QuestionAnswer[],
    _questions: Question[]
  ) => undefined

  const baseProps = {
    sessionId: 'session-1',
    contentBlocks: [],
    toolCalls: [],
    streamingContent: '',
    onQuestionAnswer: noopQuestionAnswer,
    onQuestionSkip: vi.fn(),
    onFileClick: vi.fn(),
    isQuestionAnswered: vi.fn(() => false),
    getSubmittedAnswers: vi.fn(() => undefined),
    areQuestionsSkipped: vi.fn(() => false),
  }

  afterEach(() => useChatStore.setState({ monitorWaits: {} }))

  const reply = `All parts are done.\n\n${'Long detail. '.repeat(20)}\n\nThe end.`
  const monitorTurn = {
    contentBlocks: [
      { type: 'tool_use' as const, tool_call_id: 'mon-1' },
      { type: 'text' as const, text: reply },
    ],
    toolCalls: [
      { id: 'mon-1', name: 'Monitor', input: { description: 'CI run' } },
    ],
    streamingContent: reply,
  }

  it('shows the full reply below the activity while a monitor keeps the run open', () => {
    render(<CompactStreamingTicker {...baseProps} {...monitorTurn} />)
    expect(screen.queryByText('The end.')).toBeNull()

    act(() => useChatStore.getState().setMonitorWait('session-1', 'CI run'))
    expect(screen.getByText('The end.')).toBeVisible()
    expect(screen.getByRole('button', { name: /Monitor/ })).toBeVisible()

    // Opening the activity must not show the reply twice.
    fireEvent.click(screen.getByRole('button', { name: /Monitor/ }))
    expect(screen.getAllByText('The end.')).toHaveLength(1)

    // A new turn makes the ticker compact again.
    act(() => useChatStore.getState().setMonitorWait('session-1', ''))
    expect(screen.getByRole('button', { name: /All parts/ })).toBeVisible()
  })

  it('shows only the newest reply in full after a message during the wait', () => {
    useChatStore.setState({ monitorWaits: { 'session-1': 'CI run' } })
    render(
      <CompactStreamingTicker
        {...baseProps}
        {...monitorTurn}
        contentBlocks={[
          ...monitorTurn.contentBlocks,
          { type: 'user_input', text: 'What is the state?' },
          { type: 'text', text: 'Two of five are complete.' },
        ]}
      />
    )
    expect(screen.queryByText('The end.')).toBeNull()
    expect(screen.getByText('Two of five are complete.')).toBeVisible()
    expect(screen.queryByRole('button', { name: /Two of five/ })).toBeNull()
  })

  it('shows Jean MCP details from normalized wrapper arguments', () => {
    render(
      <CompactStreamingTicker
        {...baseProps}
        contentBlocks={[{ type: 'tool_use', tool_call_id: 'jean-1' }]}
        toolCalls={[
          {
            id: 'jean-1',
            name: 'use_tool',
            input: {
              tool_name: 'jean_create_worktree',
              tool_input: {
                customName: 'fix-streaming-ticker',
                baseBranch: 'main',
                model: 'gpt-5.6',
              },
            },
          },
        ]}
      />
    )

    expect(
      screen.getByRole('button', {
        name: /Jean: Create Worktree.*fix-streaming-ticker · main · gpt-5\.6/,
      })
    ).toBeVisible()
  })

  it('keeps plan-mode tool batches compact while rendering the Codex plan', () => {
    render(
      <CompactStreamingTicker
        {...baseProps}
        contentBlocks={[
          { type: 'tool_use', tool_call_id: 'bash-1' },
          { type: 'tool_use', tool_call_id: 'bash-2' },
          { type: 'text', text: 'Repo inspected.' },
          { type: 'tool_use', tool_call_id: 'bash-3' },
          { type: 'tool_use', tool_call_id: 'plan-1' },
        ]}
        toolCalls={[
          {
            id: 'bash-1',
            name: 'Bash',
            input: { command: 'rtk cat CLAUDE.md' },
            output: 'ok',
          },
          {
            id: 'bash-2',
            name: 'Bash',
            input: { command: 'rtk rg compact src' },
            output: 'ok',
          },
          {
            id: 'bash-3',
            name: 'Bash',
            input: { command: 'rtk sed -n 1,80p file' },
          },
          {
            id: 'plan-1',
            name: 'CodexPlan',
            input: {
              plan_preview: 'Plan:\n- Patch compact ticker\n- Add tests',
            },
          },
        ]}
      />
    )

    expect(screen.getByText('3 steps')).toBeVisible()
    expect(screen.getByText('Plan')).toBeVisible()
    expect(screen.getByText('Patch compact ticker')).toBeVisible()

    // Regression: CodexPlan used to force full StreamingMessage, exposing
    // multiple StackedGroup headers like "2 Bash" while the run was active.
    expect(screen.queryByText('2 Bash')).not.toBeInTheDocument()
    expect(screen.queryByText('3 Bash')).not.toBeInTheDocument()
  })

  it('splits compact activity around steered user prompts', () => {
    render(
      <CompactStreamingTicker
        {...baseProps}
        contentBlocks={[
          { type: 'tool_use', tool_call_id: 'bash-1' },
          { type: 'user_input', text: 'also update the docs' },
          { type: 'tool_use', tool_call_id: 'read-1' },
        ]}
        toolCalls={[
          {
            id: 'bash-1',
            name: 'Bash',
            input: { command: 'rtk git status' },
            output: 'ok',
          },
          {
            id: 'read-1',
            name: 'Read',
            input: { file_path: 'docs/developer/architecture-guide.md' },
          },
        ]}
      />
    )

    const beforeSteer = screen.getByRole('button', { name: /Bash/ })
    const steeredPrompt = screen.getByText('also update the docs')
    const afterSteer = screen.getByRole('button', { name: /Read/ })

    expect(
      beforeSteer.compareDocumentPosition(steeredPrompt) &
        Node.DOCUMENT_POSITION_FOLLOWING
    ).toBeTruthy()
    expect(
      steeredPrompt.compareDocumentPosition(afterSteer) &
        Node.DOCUMENT_POSITION_FOLLOWING
    ).toBeTruthy()

    expect(
      beforeSteer.querySelector('.working-waveform')
    ).not.toBeInTheDocument()
    expect(afterSteer.querySelector('.working-waveform')).toBeInTheDocument()
  })

  it('does not repeat fallback text inside activity after a steered prompt', () => {
    render(
      <CompactStreamingTicker
        {...baseProps}
        streamingContent="also after reloading it is good"
        contentBlocks={[
          { type: 'tool_use', tool_call_id: 'grep-1' },
          {
            type: 'user_input',
            text: 'also after reloading it is good',
          },
          { type: 'tool_use', tool_call_id: 'bash-1' },
        ]}
        toolCalls={[
          {
            id: 'grep-1',
            name: 'Grep',
            input: { pattern: 'streamingContent' },
            output: 'match',
          },
          {
            id: 'bash-1',
            name: 'Bash',
            input: { command: 'bun run test' },
          },
        ]}
      />
    )

    fireEvent.click(screen.getByRole('button', { name: /Bash/ }))

    expect(screen.getAllByText('also after reloading it is good')).toHaveLength(
      1
    )
  })

  it('summarizes fragmented PI text deltas as one meaningful line while streaming', () => {
    render(
      <CompactStreamingTicker
        {...baseProps}
        contentBlocks={[
          { type: 'tool_use', tool_call_id: 'write-1' },
          { type: 'text', text: 'Created `' },
          { type: 'text', text: 'tmp/test.txt' },
          { type: 'text', text: '`.' },
        ]}
        toolCalls={[
          {
            id: 'write-1',
            name: 'Write',
            input: { file_path: 'tmp/test.txt' },
            output: 'ok',
          },
        ]}
      />
    )

    expect(
      screen.getByRole('button', { name: /Created `tmp\/test\.txt`\./ })
    ).toBeVisible()
    expect(
      screen.queryByRole('button', { name: /^`\./ })
    ).not.toBeInTheDocument()
  })

  it('renders a blocking user-input question without requiring ticker expansion', () => {
    const { rerender } = render(<CompactStreamingTicker {...baseProps} />)

    rerender(
      <CompactStreamingTicker
        {...baseProps}
        contentBlocks={[{ type: 'tool_use', tool_call_id: 'codex-question-1' }]}
        toolCalls={[
          {
            id: 'codex-question-1',
            name: 'AskUserQuestion',
            input: {
              questions: [
                {
                  header: 'Agent model',
                  question: 'How should I continue?',
                  multiSelect: false,
                  options: [{ label: 'Wait' }, { label: 'Use Codex' }],
                },
              ],
            },
          },
        ]}
      />
    )

    expect(screen.getByText('How should I continue?')).toBeVisible()
    expect(screen.getAllByRole('button', { name: /Answer/ })).toHaveLength(1)
  })
})
