import { describe, expect, it } from 'vitest'
import { applyEffectiveMagic, type EffectiveMagic } from './magic'
import {
  DEFAULT_MAGIC_PROMPT_BACKENDS,
  DEFAULT_MAGIC_PROMPT_EFFORTS,
  DEFAULT_MAGIC_PROMPT_MODELS,
  DEFAULT_MAGIC_PROMPT_MODES,
  DEFAULT_MAGIC_PROMPT_PROVIDERS,
  DEFAULT_MAGIC_PROMPTS,
  defaultPreferences,
} from '@/types/preferences'

const magic: EffectiveMagic = {
  magic_prompts: { ...DEFAULT_MAGIC_PROMPTS, pr_content: 'project PR prompt' },
  magic_prompt_models: {
    ...DEFAULT_MAGIC_PROMPT_MODELS,
    pr_content_model: 'opus',
  },
  magic_prompt_providers: DEFAULT_MAGIC_PROMPT_PROVIDERS,
  magic_prompt_backends: {
    ...DEFAULT_MAGIC_PROMPT_BACKENDS,
    pr_content_backend: 'codex',
  },
  magic_prompt_efforts: DEFAULT_MAGIC_PROMPT_EFFORTS,
  magic_prompt_modes: DEFAULT_MAGIC_PROMPT_MODES,
  magic_code_review_configs: [{ backend: 'codex', model: 'gpt-5.5' }],
  custom_magic_commands: [],
  sources: { prompts: { pr_content: 'project' } },
}

describe('applyEffectiveMagic', () => {
  it('returns the same preferences when there are no merged settings', () => {
    expect(applyEffectiveMagic(defaultPreferences, null)).toBe(
      defaultPreferences
    )
    expect(applyEffectiveMagic(undefined, magic)).toBeUndefined()
  })

  it('replaces the magic fields and keeps every other preference', () => {
    const prefs = { ...defaultPreferences, default_backend: 'claude' as const }
    const merged = applyEffectiveMagic(prefs, magic)

    expect(merged.magic_prompts.pr_content).toBe('project PR prompt')
    expect(merged.magic_prompt_models.pr_content_model).toBe('opus')
    expect(merged.magic_prompt_backends.pr_content_backend).toBe('codex')
    expect(merged.magic_code_review_configs).toEqual([
      { backend: 'codex', model: 'gpt-5.5' },
    ])
    expect(merged.default_backend).toBe('claude')
    expect(merged.keybindings).toBe(prefs.keybindings)
    expect(merged).not.toHaveProperty('sources')
    expect(prefs.magic_prompts.pr_content).not.toBe('project PR prompt')
  })
})
