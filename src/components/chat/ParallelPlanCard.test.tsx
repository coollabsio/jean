import { beforeEach, describe, expect, it, vi } from 'vitest'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { chatQueryKeys } from '@/services/chat'
import { toast } from 'sonner'
import { fireEvent, render, screen, waitFor } from '@/test/test-utils'
import { defaultPreferences, type AppPreferences } from '@/types/preferences'
import type { InlineQuestion } from './inline-question-utils'
import { ParallelPlanCard } from './ParallelPlanCard'
import type { PlanTask } from './parallel-plan-utils'

const state = vi.hoisted(() => ({
  preferences: null as unknown,
  invoke: vi.fn(),
}))

vi.mock('@/lib/transport', async importOriginal => ({
  ...(await importOriginal<object>()),
  invoke: state.invoke,
}))
vi.mock('sonner', () => ({ toast: { error: vi.fn() } }))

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

const task = (text: string, patch: Partial<PlanTask> = {}): PlanTask => ({
  text,
  picked: true,
  own: false,
  ...patch,
})

function renderCard(
  questions?: InlineQuestion[],
  tasks = [task('F1: fix a'), task('F2: fix b')]
) {
  const onSend = vi.fn()
  render(
    <QueryClientProvider client={queryClient}>
      <ParallelPlanCard
        tasks={tasks}
        questions={questions}
        sessionId="s"
        disabled={false}
        onSend={onSend}
      />
    </QueryClientProvider>
  )
  return onSend
}

const start = () => screen.getByRole('button', { name: 'Start 2 tasks' })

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
    fireEvent.click(screen.getByRole('button', { name: 'Sub-agent options' }))
    fireEvent.click(
      screen.getByRole('button', { name: 'picker claude-sonnet-5-6' })
    )
    fireEvent.keyDown(document.activeElement ?? document.body, {
      key: 'Escape',
    })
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

  it('keeps a task of this session out of the sub-sessions', () => {
    const onSend = renderCard(undefined, [
      task('F1: fix a'),
      task('M1: merge', { own: true }),
      task('T1: slow test', { own: true, picked: false }),
    ])
    fireEvent.click(screen.getByRole('button', { name: 'Start 2 tasks' }))
    const message = onSend.mock.calls[0]?.[0]
    expect(message).toMatch(/Run these parts in parallel:\n\n1\. F1: fix a\n\n/)
    expect(message).toMatch(
      /yourself in this session[^\n]*\n\n1\. M1: merge\n\n/
    )
    expect(message).toMatch(/Do not do these tasks now:\n\n- T1$/)
  })

  it('runs all tasks in this session, also without a usable sub-agent', () => {
    state.preferences = preferences({
      magic_prompt_backends: {
        ...defaultPreferences.magic_prompt_backends,
        parallel_execution_backend: 'devin',
      },
    })
    const onSend = renderCard()
    fireEvent.keyDown(
      screen.getByRole('button', { name: 'More ways to start' }),
      { key: 'Enter' }
    )
    fireEvent.click(
      screen.getByRole('menuitem', { name: 'Run in this session' })
    )
    const message = onSend.mock.calls[0]?.[0]
    expect(message).toContain('1. F1: fix a\n2. F2: fix b')
    expect(message).not.toContain('delegate_task')
  })

  it('starts only the picked parts', () => {
    const onSend = renderCard()
    fireEvent.click(screen.getByRole('button', { name: /^F1/ }))
    fireEvent.click(screen.getByRole('button', { name: 'Start 1 task' }))
    const message = onSend.mock.calls[0]?.[0]
    expect(message).toContain('1. F2: fix b')
    expect(message).toContain('Do not do these tasks now:\n\n- F1')
  })

  it('collapses the tasks and still starts the picked ones', () => {
    const onSend = renderCard()
    fireEvent.click(screen.getByRole('button', { name: /^F1/ }))
    const toggle = screen.getByRole('button', { name: /^In parallel/ })
    fireEvent.click(toggle)
    expect(screen.queryByRole('button', { name: /^F2/ })).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Start 1 task' }))
    expect(onSend.mock.calls[0]?.[0]).toContain('1. F2: fix b')
    fireEvent.click(toggle)
    expect(screen.getByRole('button', { name: /^F2/ })).toBeVisible()
  })

  describe('when each part names its files', () => {
    const parts = [
      task('F1: fix a. Files: a.go'),
      task('F2: fix b. Files: b.go'),
    ]

    it('starts the sub-sessions without a message to the session', async () => {
      state.invoke.mockResolvedValue({ started: 2 })
      const onSend = renderCard(undefined, parts)
      fireEvent.click(start())
      expect(start()).toBeDisabled()
      await waitFor(() => expect(start()).toBeEnabled())
      expect(state.invoke).toHaveBeenCalledWith(
        'start_parallel_tasks',
        expect.objectContaining({
          sessionId: 's',
          executionMode: expect.any(String),
          targets: [
            expect.objectContaining({ name: 'F1', files: ['a.go'] }),
            expect.objectContaining({ name: 'F2', files: ['b.go'] }),
          ],
        })
      )
      expect(onSend).not.toHaveBeenCalled()
    })

    it('starts them the same way with a task of this session', async () => {
      state.invoke.mockReset().mockResolvedValue({ started: 2 })
      const onSend = renderCard(undefined, [
        ...parts,
        task('M1: merge', { own: true }),
      ])
      fireEvent.click(screen.getByRole('button', { name: 'Start 3 tasks' }))
      await waitFor(() => expect(onSend).toHaveBeenCalledTimes(1))
      expect(state.invoke.mock.calls[0]?.[1].targets).toEqual([
        expect.objectContaining({ name: 'F1' }),
        expect.objectContaining({ name: 'F2' }),
      ])
      const message = onSend.mock.calls[0]?.[0]
      expect(message).toContain('1. M1: merge')
      expect(message).not.toContain('delegate_task')
    })

    it.each([
      ['parts share a file', () => Promise.resolve({ started: 0 })],
      [
        'the server is older',
        () => Promise.reject('Unknown command: start_parallel_tasks'),
      ],
    ])('asks the session to start them when %s', async (_, reply) => {
      state.invoke.mockImplementation(reply)
      const onSend = renderCard(undefined, parts)
      fireEvent.click(start())
      await waitFor(() =>
        expect(onSend).toHaveBeenCalledWith(
          expect.stringContaining('delegate_task')
        )
      )
    })

    it('shows an error and starts nothing else', async () => {
      state.invoke.mockRejectedValue('no space')
      const onSend = renderCard(undefined, [
        ...parts.slice(1),
        task('M1: merge', { own: true }),
      ])
      fireEvent.click(start())
      await waitFor(() => expect(toast.error).toHaveBeenCalled())
      expect(onSend).not.toHaveBeenCalled()
      expect(start()).toBeEnabled()
    })
  })

  describe('with a question', () => {
    const question = { question: 'Mode?', options: ['Hash', 'Full'] }
    const pick = (name: RegExp) =>
      fireEvent.click(screen.getByRole('button', { name }))

    it('sends the answer and starts the parts in one message', () => {
      const onSend = renderCard([{ ...question, multiple: false }])
      pick(/Full/)
      expect(onSend).not.toHaveBeenCalled()
      pick(/^Start 2 tasks$/)
      expect(onSend).toHaveBeenCalledTimes(1)
      expect(onSend.mock.calls[0]?.[0]).toMatch(
        /^2\. Full\n[\s\S]*Run these parts in parallel:\n\n1\. F1: fix a/
      )
    })

    it('selects no answer for the user and sends the full option text', () => {
      const onSend = renderCard([
        {
          question: 'Mode? Full is slow.',
          options: ['Hash (Recommended)', 'Full'],
          multiple: false,
        },
      ])
      const hash = screen.getByRole('button', { name: /Hash/ })
      expect(hash).toHaveAttribute('aria-pressed', 'false')
      fireEvent.click(hash)
      pick(/^Start 2 tasks$/)
      expect(onSend.mock.calls[0]?.[0]).toMatch(/^1\. Hash \(Recommended\)\n/)
    })

    it('says when the questions have no answer', () => {
      const onSend = renderCard([{ ...question, multiple: true }])
      pick(/^Start 2 tasks$/)
      expect(onSend.mock.calls[0]?.[0]).toContain(
        'I did not answer the questions.'
      )
    })

    it('starts no task when all are cleared', () => {
      const onSend = renderCard([{ ...question, multiple: true }])
      pick(/^Clear all/)
      const send = screen.getByRole('button', { name: 'Send answer' })
      expect(send).toBeDisabled()
      pick(/Hash/)
      fireEvent.click(send)
      expect(onSend).toHaveBeenCalledWith(
        '1. Hash\n\nDo not do these tasks now, unless my answer asks for them:\n\n- F1\n- F2'
      )
    })

    it('still asks while the preferences load', () => {
      state.preferences = null
      const onSend = renderCard([{ ...question, multiple: false }])
      pick(/Hash/)
      expect(onSend).toHaveBeenCalledWith('1. Hash')
    })
  })
})
