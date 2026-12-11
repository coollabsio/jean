import { describe, expect, it } from 'vitest'
import { resolveReasoningControl } from './reasoning-control'

const base = {
  model: 'claude-opus-5-5',
  modelReasoning: undefined,
  effortLevel: 'high',
  thinkingLevel: 'think',
}

describe('resolveReasoningControl', () => {
  it('lists effort levels for adaptive-thinking models', () => {
    const control = resolveReasoningControl({
      ...base,
      backend: 'claude',
      useAdaptiveThinking: true,
    })
    expect(control.kind).toBe('effort')
    expect(control.kind !== 'hidden' && control.value).toBe('high')
  })

  it('lists thinking levels for other Claude models', () => {
    const control = resolveReasoningControl({ ...base, backend: 'claude' })
    expect(control.kind).toBe('thinking')
    expect(control.label).toBe('Think')
  })

  it('shows no label when thinking is off', () => {
    const control = resolveReasoningControl({
      ...base,
      backend: 'claude',
      thinkingLevel: 'off',
    })
    expect(control.label).toBeNull()
  })

  it('maps Claude-only efforts to the nearest Codex effort', () => {
    const control = resolveReasoningControl({
      ...base,
      backend: 'codex',
      effortLevel: 'ultracode',
    })
    expect(control.kind !== 'hidden' && control.value).toBe('xhigh')
  })

  it('lists the Copilot effort levels and maps ultracode to max', () => {
    const control = resolveReasoningControl({
      ...base,
      backend: 'copilot',
      model: 'copilot/auto',
      effortLevel: 'ultracode',
    })
    expect(control.kind).toBe('effort')
    if (control.kind === 'hidden') throw new Error('expected effort control')
    expect(control.options.map(option => option.value)).toEqual([
      'low',
      'medium',
      'high',
      'xhigh',
      'max',
    ])
    expect(control.value).toBe('max')
  })

  it('hides the panel when the model or backend has no reasoning control', () => {
    expect(
      resolveReasoningControl({
        ...base,
        backend: 'claude',
        modelReasoning: null,
      }).kind
    ).toBe('hidden')
    expect(
      resolveReasoningControl({ ...base, backend: 'commandcode' }).kind
    ).toBe('hidden')
    expect(
      resolveReasoningControl({
        ...base,
        backend: 'claude',
        hideThinkingLevel: true,
      }).kind
    ).toBe('hidden')
  })
})
