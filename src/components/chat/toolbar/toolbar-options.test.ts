// Vite resolves this relative to the test file, not the cwd.
import rustLibSource from '../../../../jean-core/src/lib.rs?raw'
import { describe, expect, it } from 'vitest'
import { defaultPreferences } from '@/types/preferences'
import { resolveDefaultModelForBackend } from '@/lib/session-defaults'
import {
  DEVIN_MODEL_OPTIONS,
  KIRO_MODEL_OPTIONS,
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
  it('offers the namespaced kiro/auto default that TS and Rust both store', () => {
    // Tolerant of rustfmt reflows and of `.to_string()` / `.into()` /
    // `String::from(...)`. Line comments are stripped first because the
    // function's comment quotes "auto".
    const rustDefault = rustLibSource
      .replace(/\/\/.*$/gm, '')
      .match(
        /fn\s+default_kiro_model\s*\(\s*\)\s*->\s*String\s*\{[^}]*?"([^"]+)"/
      )?.[1]

    expect(rustDefault).toBe('kiro/auto')
    expect(defaultPreferences.selected_kiro_model).toBe(rustDefault)
    expect(resolveDefaultModelForBackend('kiro', undefined)).toBe(rustDefault)
    expect(KIRO_MODEL_OPTIONS.map(option => option.value)).toContain(
      rustDefault
    )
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
