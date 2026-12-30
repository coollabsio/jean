import { beforeEach, describe, expect, it, vi } from 'vitest'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { chatQueryKeys } from '@/services/chat'
import { fireEvent, render, screen } from '@/test/test-utils'
import { defaultPreferences, type AppPreferences } from '@/types/preferences'
import type { InlineQuestion } from './inline-question-utils'
import { ParallelPlanCard } from './ParallelPlanCard'

const state = vi.hoisted(() => ({ preferences: null as unknown }))

vi.mock('@/services/magic', () => ({
  useMagicPreferences: () => state.preferences,
}))
vi.mock('@/hooks/useInstalledBackends', () => ({
  useInstalledBackends: () => ({ installedBackends: ['claude', 'codex'] }),
}))
vi.mock('@/services/opencode-variants', () => ({
  useReasoningCatalog: () => null,
}))
vi.mock('./toolbar/DesktopBackendModelPicker', () => ({
  DesktopBackendModelPicker: ({
    selectedModel,
    onBackendModelChange,
  }: {
    selectedModel: string
    onBackendModelChange: (backend: string, model: string) => void
  }) => (
    <button onClick={() => onBackendModelChange('codex', 'gpt-6.3-astra')}>
      picker {selectedModel}
    </button>
  ),
}))

function preferences(patch: Partial<AppPreferences> = {}): AppPreferences {
  return {
    ...defaultPreferences,
    magic_prompt_models: {
      ...defaultPreferences.magic_prompt_models,
      parallel_execution_model: 'claude-sonnet-5-6',
    },
    magic_prompt_efforts: {
      ...defaultPreferences.magic_prompt_efforts,
      parallel_execution_effort: 'low',
    },
    ...patch,
  }
}

const queryClient = new QueryClient()

function renderCard(questions?: InlineQuestion[]) {
  const onSend = vi.fn()
  render(
    <QueryClientProvider client={queryClient}>
      <ParallelPlanCard
        parts={['F1: fix a', 'F2: fix b']}
        questions={questions}
        sessionId="s"
        disabled={false}
        onSend={onSend}
      />
    </QueryClientProvider>
  )
  return onSend
}

const start = () => screen.getByRole('button', { name: 'Start 2 sub-agents' })

describe('ParallelPlanCard', () => {
  beforeEach(() => {
    state.preferences = preferences()
  })

  it('starts with the default model and effort from the settings', () => {
    const onSend = renderCard()
    fireEvent.click(start())
    expect(onSend).toHaveBeenCalledWith(
      expect.stringContaining(
        'model `claude-sonnet-5-6` and effortLevel `low` for every target'
      )
    )
  })

  it('uses another model for this start only', () => {
    const onSend = renderCard()
    fireEvent.click(
      screen.getByRole('button', { name: 'picker claude-sonnet-5-6' })
    )
    fireEvent.click(start())
    expect(onSend).toHaveBeenCalledWith(
      expect.stringContaining('model `gpt-6.3-astra`')
    )
  })

  it('gives one part its own model', () => {
    const onSend = renderCard()
    const [, second] = screen.getAllByRole('button', { name: 'picker default' })
    if (second) fireEvent.click(second)
    fireEvent.click(start())
    const message = onSend.mock.calls[0]?.[0]
    expect(message).toContain('part 1: model `claude-sonnet-5-6`')
    expect(message).toContain('part 2: model `gpt-6.3-astra`')
  })

  it('lets the parent review by default', () => {
    const onSend = renderCard()
    fireEvent.click(start())
    expect(onSend.mock.calls[0]?.[0]).toContain('review the changes together')
  })

  it('reviews in sub-sessions on the model of the session', () => {
    state.preferences = preferences({ parallel_review_mode: 'sub_sessions' })
    queryClient.setQueryData(chatQueryKeys.session('s'), {
      id: 's',
      backend: 'claude',
      selected_model: 'claude-fable-5-2',
      selected_effort_level: 'high',
    })
    const onSend = renderCard()
    fireEvent.click(start())
    const message = onSend.mock.calls[0]?.[0]
    expect(message).toContain('model `claude-sonnet-5-6` and effortLevel `low`')
    expect(message).toContain('model `claude-fable-5-2` and effortLevel `high`')
  })

  it('reviews on another backend from the settings', () => {
    state.preferences = preferences({
      parallel_review_mode: 'sub_sessions',
      parallel_review_backend: 'codex',
      parallel_review_model: 'gpt-6.3-astra',
    })
    const onSend = renderCard()
    fireEvent.click(start())
    const message = onSend.mock.calls[0]?.[0]
    expect(message).toContain('model `claude-sonnet-5-6`')
    expect(message).toContain('model `gpt-6.3-astra`')
  })

  it('does not start on a backend that delegate_task does not accept', () => {
    state.preferences = preferences({
      magic_prompt_backends: {
        ...defaultPreferences.magic_prompt_backends,
        parallel_execution_backend: 'devin',
      },
    })
    renderCard()
    expect(start()).toBeDisabled()
  })

  it('starts only the picked parts', () => {
    const onSend = renderCard()
    fireEvent.click(screen.getByRole('button', { name: /^F1/ }))
    fireEvent.click(screen.getByRole('button', { name: 'Start 1 sub-agent' }))
    const message = onSend.mock.calls[0]?.[0]
    expect(message).toContain('1. F2: fix b')
    expect(message).not.toContain('F1')
  })

  describe('with a question', () => {
    const question = { question: 'Mode?', options: ['Hash', 'Full'] }
    const pick = (name: RegExp) =>
      fireEvent.click(screen.getByRole('button', { name }))

    it('sends the answer and starts the parts in one message', () => {
      const onSend = renderCard([{ ...question, multiple: false }])
      pick(/Full/)
      expect(onSend).not.toHaveBeenCalled()
      pick(/^Send and start 2 sub-agents$/)
      expect(onSend).toHaveBeenCalledTimes(1)
      expect(onSend.mock.calls[0]?.[0]).toMatch(
        /^2\. Full\n[\s\S]*Run these parts in parallel:\n\n1\. F1: fix a/
      )
    })

    it('sends only the answer when all parts are cleared', () => {
      const onSend = renderCard([{ ...question, multiple: true }])
      pick(/^Run in parallel$/)
      const send = screen.getByRole('button', { name: 'Send answer' })
      expect(send).toBeDisabled()
      pick(/Hash/)
      fireEvent.click(send)
      expect(onSend).toHaveBeenCalledWith('1. Hash')
    })

    it('still asks while the preferences load', () => {
      state.preferences = null
      const onSend = renderCard([{ ...question, multiple: false }])
      pick(/Hash/)
      expect(onSend).toHaveBeenCalledWith('1. Hash')
    })
  })
})
