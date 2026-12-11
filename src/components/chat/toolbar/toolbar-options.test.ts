// Vite resolves this relative to the test file, not the cwd.
import goPreferencesSource from '../../../../internal/preferences/types_gen.go?raw'
import { describe, expect, it } from 'vitest'
import { defaultPreferences } from '@/types/preferences'
import { resolveDefaultModelForBackend } from '@/lib/session-defaults'
import {
  DEVIN_MODEL_OPTIONS,
  KIRO_MODEL_OPTIONS,
  COPILOT_MODEL_OPTIONS,
  COPILOT_EFFORT_LEVEL_OPTIONS,
  ANTIGRAVITY_EFFORT_LEVEL_OPTIONS,
  EFFORT_LEVEL_OPTIONS,
  MUSE_EFFORT_LEVEL_OPTIONS,
  PI_EFFORT_LEVEL_OPTIONS,
  THINKING_LEVEL_OPTIONS,
  withAdaptiveEffortOption,
} from './toolbar-options'

describe('ANTIGRAVITY_EFFORT_LEVEL_OPTIONS', () => {
  it('matches the agy --effort contract', () => {
    expect(
      ANTIGRAVITY_EFFORT_LEVEL_OPTIONS.map(option => option.value)
    ).toEqual(['adaptive', 'low', 'medium', 'high', 'xhigh', 'max'])
  })
})

describe('MUSE_EFFORT_LEVEL_OPTIONS', () => {
  it('matches the Muse reasoningEffort contract in CLI order', () => {
    expect(MUSE_EFFORT_LEVEL_OPTIONS.map(option => option.value)).toEqual([
      'none',
      'minimal',
      'low',
      'medium',
      'high',
      'xhigh',
      'max',
      'ultra',
    ])
  })
})

describe('PI_EFFORT_LEVEL_OPTIONS', () => {
  it('exposes every PI CLI thinking level in CLI order', () => {
    expect(PI_EFFORT_LEVEL_OPTIONS.map(option => option.value)).toEqual([
      'off',
      'minimal',
      'low',
      'medium',
      'high',
      'xhigh',
    ])
  })
})

describe('DEVIN_MODEL_OPTIONS', () => {
  it('exposes the Devin configured default model', () => {
    expect(DEVIN_MODEL_OPTIONS).toEqual([
      { value: 'devin/default', label: 'Configured default' },
    ])
  })
})

describe('KIRO_MODEL_OPTIONS', () => {
  it('offers the namespaced kiro/auto default that TS and Go both store', () => {
    const goDefaults = [
      ...goPreferencesSource.matchAll(/SelectedKiroModel:\s*"([^"]+)"/g),
    ].map(match => match[1])
    const goDefault = goDefaults[0]

    expect(goDefaults.length).toBeGreaterThan(0)
    expect(new Set(goDefaults)).toEqual(new Set(['kiro/auto']))
    expect(defaultPreferences.selected_kiro_model).toBe(goDefault)
    expect(resolveDefaultModelForBackend('kiro', undefined)).toBe(goDefault)
    expect(KIRO_MODEL_OPTIONS.map(option => option.value)).toContain(goDefault)
  })
})

describe('COPILOT_MODEL_OPTIONS', () => {
  it('offers the namespaced copilot/auto default that TS and Go both store', () => {
    const goDefaults = [
      ...goPreferencesSource.matchAll(/SelectedCopilotModel:\s*"([^"]+)"/g),
    ].map(match => match[1])
    const goDefault = goDefaults[0]

    expect(goDefaults.length).toBeGreaterThan(0)
    expect(new Set(goDefaults)).toEqual(new Set(['copilot/auto']))
    expect(defaultPreferences.selected_copilot_model).toBe(goDefault)
    expect(resolveDefaultModelForBackend('copilot', undefined)).toBe(goDefault)
    expect(COPILOT_MODEL_OPTIONS.map(option => option.value)).toContain(
      goDefault
    )
  })
})

describe('COPILOT_EFFORT_LEVEL_OPTIONS', () => {
  it('matches the Copilot CLI reasoning efforts', () => {
    expect(COPILOT_EFFORT_LEVEL_OPTIONS.map(option => option.value)).toEqual([
      'low',
      'medium',
      'high',
      'xhigh',
      'max',
    ])
  })
})

describe('Adaptive/Default thinking/effort option (Antigravity only)', () => {
  it('does not include Adaptive/Default in default non-Antigravity option lists', () => {
    expect(EFFORT_LEVEL_OPTIONS.map(option => option.value)).not.toContain(
      'adaptive'
    )
    expect(THINKING_LEVEL_OPTIONS.map(option => option.value)).not.toContain(
      'adaptive'
    )
  })

  it('prepends Adaptive/Default only for Antigravity models', () => {
    const base = [
      { value: 'medium', label: 'Medium', description: 'Balanced' },
      { value: 'high', label: 'High', description: 'Deep' },
    ]
    expect(
      withAdaptiveEffortOption(base, 'claude-opus-4-8').map(
        level => level.value
      )
    ).toEqual(['medium', 'high'])
    const antigravityLevels = withAdaptiveEffortOption(
      base,
      'commandcode/google/gemini-3.5-flash'
    )
    expect(antigravityLevels.map(level => level.value)).toEqual([
      'adaptive',
      'medium',
      'high',
    ])
    expect(antigravityLevels[0]?.label).toBe('Adaptive/Default')
  })

  it('does not duplicate Adaptive/Default when already present for Antigravity', () => {
    const levels = withAdaptiveEffortOption(
      [
        {
          value: 'adaptive',
          label: 'Adaptive/Default',
          description: 'Model default (no forced level)',
        },
        { value: 'high', label: 'High', description: 'Deep' },
      ],
      'opencode/google/gemini-3.5-flash'
    )
    expect(levels.map(level => level.value)).toEqual(['adaptive', 'high'])
  })
})
