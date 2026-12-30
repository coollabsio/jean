import { beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen } from '@/test/test-utils'
import { defaultPreferences } from '@/types/preferences'
import type { AgentChoice } from '@/components/chat/AgentPicker'
import { ParallelReviewSettings } from './ParallelReviewSettings'

const mutate = vi.hoisted(() => vi.fn())

vi.mock('@/services/preferences', () => ({
  usePreferences: () => ({
    data: { ...defaultPreferences, parallel_review_mode: 'sub_sessions' },
  }),
  usePatchPreferences: () => ({ mutate }),
}))
vi.mock('@/hooks/useInstalledBackends', () => ({
  useInstalledBackends: () => ({ installedBackends: ['claude', 'codex'] }),
}))
vi.mock('@/services/opencode-variants', () => ({
  useReasoningCatalog: () => null,
}))
vi.mock('@/components/chat/AgentPicker', () => ({
  AgentPicker: ({
    choice,
    onChange,
  }: {
    choice: AgentChoice
    onChange: (next: AgentChoice) => void
  }) => (
    <>
      <button
        onClick={() => onChange({ backend: 'codex', model: 'gpt-6.3-astra' })}
      >
        other model
      </button>
      <button onClick={() => onChange({ ...choice, level: 'high' })}>
        session model
      </button>
    </>
  ),
}))

describe('ParallelReviewSettings', () => {
  beforeEach(() => mutate.mockClear())

  it('saves the backend together with the model', () => {
    render(<ParallelReviewSettings />)
    fireEvent.click(screen.getByText('other model'))
    expect(mutate).toHaveBeenCalledWith({
      parallel_review_backend: 'codex',
      parallel_review_model: 'gpt-6.3-astra',
      parallel_review_effort_level: null,
    })
  })

  it('saves nothing of its own for the model of the session', () => {
    render(<ParallelReviewSettings />)
    fireEvent.click(screen.getByText('session model'))
    expect(mutate).toHaveBeenCalledWith({
      parallel_review_backend: null,
      parallel_review_model: null,
      parallel_review_effort_level: null,
    })
  })
})
