import { beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen } from '@/test/test-utils'
import { defaultPreferences, type AppPreferences } from '@/types/preferences'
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

function renderCard() {
  const onSend = vi.fn()
  render(
    <ParallelPlanCard
      parts={['F1: fix a', 'F2: fix b']}
      sessionId="s"
      disabled={false}
      onSend={onSend}
    />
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
    fireEvent.click(screen.getByRole('button', { name: /picker/ }))
    fireEvent.click(start())
    expect(onSend).toHaveBeenCalledWith(
      expect.stringContaining('model `gpt-6.3-astra`')
    )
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
})
