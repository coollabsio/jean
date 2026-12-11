import { describe, expect, it } from 'vitest'
import {
  DEFAULT_RELEASE_NOTES_PROMPT,
  getProviderAliasModelOptions,
  ANTIGRAVITY_DEFAULT_MAGIC_PROMPT_BACKENDS,
  ANTIGRAVITY_DEFAULT_MAGIC_PROMPT_MODELS,
  MUSE_DEFAULT_MAGIC_PROMPT_BACKENDS,
  MUSE_DEFAULT_MAGIC_PROMPT_MODELS,
  COMMANDCODE_DEFAULT_MAGIC_PROMPT_BACKENDS,
  COMMANDCODE_DEFAULT_MAGIC_PROMPT_MODELS,
  DEFAULT_INVESTIGATE_ADVISORY_PROMPT,
  DEFAULT_INVESTIGATE_ISSUE_PROMPT,
  DEFAULT_INVESTIGATE_LINEAR_ISSUE_PROMPT,
  DEFAULT_INVESTIGATE_PR_PROMPT,
  DEFAULT_INVESTIGATE_SECURITY_ALERT_PROMPT,
  DEFAULT_INVESTIGATE_SENTRY_ISSUE_PROMPT,
  DEFAULT_GLOBAL_SYSTEM_PROMPT,
  DEFAULT_INVESTIGATE_WORKFLOW_RUN_PROMPT,
  DEFAULT_PARALLEL_EXECUTION_PROMPT,
  defaultPreferences,
  GROK_DEFAULT_MAGIC_PROMPT_BACKENDS,
  GROK_DEFAULT_MAGIC_PROMPT_MODELS,
  GROK_DEFAULT_MAGIC_PROMPT_MODES,
  KIMI_DEFAULT_MAGIC_PROMPT_BACKENDS,
  DEVIN_DEFAULT_MAGIC_PROMPT_BACKENDS,
  DEVIN_DEFAULT_MAGIC_PROMPT_MODELS,
  PI_DEFAULT_MAGIC_PROMPT_BACKENDS,
  PI_DEFAULT_MAGIC_PROMPT_MODELS,
  resolveMagicPromptBackend,
  resolveMagicPromptProvider,
  fromProviderAliasModel,
  isKiroModel,
  isCopilotModel,
  toProviderAliasModel,
} from './preferences'

describe('default release notes prompt', () => {
  it('requires a v-prefixed version title without an app/version body heading', () => {
    expect(DEFAULT_RELEASE_NOTES_PROMPT).toContain(
      'prefix the release version with `v`'
    )
    expect(DEFAULT_RELEASE_NOTES_PROMPT).toContain('`v0.1.74`')
    expect(DEFAULT_RELEASE_NOTES_PROMPT).toContain(
      'Do not repeat the app name or release version at the top'
    )
  })
})

describe('magic prompt preference resolvers', () => {
  it('defines an audit-only final review prompt with tabular output', () => {
    expect(defaultPreferences.magic_prompt_modes.code_review_fix_mode).toBe(
      'plan'
    )
  })

  it('enables web access sounds by default for backwards compatibility', () => {
    expect(defaultPreferences.web_access_sounds_enabled).toBe(true)
  })

  it('enables finished session animation by default', () => {
    expect(defaultPreferences.finished_session_animation_enabled).toBe(true)
  })

  it('defaults font weight to normal', () => {
    expect(defaultPreferences.font_weight).toBe('normal')
  })

  it('uses Jean-managed Command Code CLI by default', () => {
    expect(defaultPreferences.commandcode_cli_source).toBe('jean')
  })

  it('uses Jean-managed Grok CLI by default', () => {
    expect(defaultPreferences.grok_cli_source).toBe('jean')
  })

  it('uses Jean-managed Kimi Code CLI by default', () => {
    expect(defaultPreferences.kimi_cli_source).toBe('jean')
  })

  it('uses the official PATH Devin CLI by default', () => {
    expect(defaultPreferences.devin_cli_source).toBe('jean')
  })

  it('uses Jean-managed Antigravity CLI by default', () => {
    expect(defaultPreferences.antigravity_cli_source).toBe('jean')
  })

  it('uses Jean-managed Muse CLI by default', () => {
    expect(defaultPreferences.muse_cli_source).toBe('jean')
  })

  it('provides magic prompt defaults for Pi', () => {
    expect(PI_DEFAULT_MAGIC_PROMPT_BACKENDS.investigate_issue_backend).toBe(
      'pi'
    )
    expect(PI_DEFAULT_MAGIC_PROMPT_MODELS.investigate_issue_model).toBe(
      'pi/sonnet'
    )
  })

  it('provides magic prompt defaults for Command Code', () => {
    expect(
      COMMANDCODE_DEFAULT_MAGIC_PROMPT_BACKENDS.investigate_issue_backend
    ).toBe('commandcode')
    expect(
      COMMANDCODE_DEFAULT_MAGIC_PROMPT_MODELS.investigate_issue_model
    ).toBe('commandcode/default')
  })

  it('provides magic prompt defaults for Grok', () => {
    expect(GROK_DEFAULT_MAGIC_PROMPT_BACKENDS.investigate_issue_backend).toBe(
      'grok'
    )
    expect(GROK_DEFAULT_MAGIC_PROMPT_MODELS.investigate_issue_model).toBe(
      'grok/grok-4.6'
    )
    expect(GROK_DEFAULT_MAGIC_PROMPT_MODES.investigate_issue_mode).toBe('yolo')
    expect(GROK_DEFAULT_MAGIC_PROMPT_MODES.investigate_pr_mode).toBe('yolo')
    expect(GROK_DEFAULT_MAGIC_PROMPT_MODES.investigate_workflow_run_mode).toBe(
      'yolo'
    )
    expect(
      GROK_DEFAULT_MAGIC_PROMPT_MODES.investigate_security_alert_mode
    ).toBe('yolo')
    expect(GROK_DEFAULT_MAGIC_PROMPT_MODES.investigate_advisory_mode).toBe(
      'yolo'
    )
    expect(GROK_DEFAULT_MAGIC_PROMPT_MODES.investigate_linear_issue_mode).toBe(
      'yolo'
    )
    expect(GROK_DEFAULT_MAGIC_PROMPT_MODES.investigate_sentry_issue_mode).toBe(
      'yolo'
    )
    // Non-investigation chat modes keep shared defaults
    expect(GROK_DEFAULT_MAGIC_PROMPT_MODES.review_comments_mode).toBe('plan')
    expect(defaultPreferences.selected_grok_model).toBe('grok/grok-4.6')
    expect(defaultPreferences.default_grok_reasoning_effort).toBe('high')
  })

  it('defaults Claude to Opus 5.5 and Codex/OpenCode to GPT 6.1 Sol', () => {
    expect(defaultPreferences.selected_model).toBe('claude-opus-5-5')
    expect(defaultPreferences.selected_codex_model).toBe('gpt-6.3-astra')
    expect(defaultPreferences.selected_opencode_model).toBe(
      'opencode/gpt-6.1-sol'
    )
    expect(defaultPreferences.default_codex_model_verbosity).toBe('medium')
  })

  it('provides magic prompt defaults for Kimi Code', () => {
    expect(KIMI_DEFAULT_MAGIC_PROMPT_BACKENDS.investigate_issue_backend).toBe(
      'kimi'
    )
  })

  it('provides magic prompt defaults for Devin', () => {
    expect(DEVIN_DEFAULT_MAGIC_PROMPT_BACKENDS.investigate_issue_backend).toBe(
      'devin'
    )
    expect(DEVIN_DEFAULT_MAGIC_PROMPT_MODELS.investigate_issue_model).toBe(
      'devin/default'
    )
    expect(defaultPreferences.selected_devin_model).toBe('devin/default')
  })

  it('provides magic prompt defaults for Antigravity', () => {
    expect(
      ANTIGRAVITY_DEFAULT_MAGIC_PROMPT_BACKENDS.investigate_issue_backend
    ).toBe('antigravity')
    expect(
      ANTIGRAVITY_DEFAULT_MAGIC_PROMPT_MODELS.investigate_issue_model
    ).toBe('antigravity/auto')
    expect(defaultPreferences.selected_antigravity_model).toBe(
      'antigravity/auto'
    )
  })

  it('provides magic prompt defaults for Muse', () => {
    expect(MUSE_DEFAULT_MAGIC_PROMPT_BACKENDS.investigate_issue_backend).toBe(
      'muse'
    )
    expect(MUSE_DEFAULT_MAGIC_PROMPT_MODELS.investigate_issue_model).toBe(
      'muse/default'
    )
    expect(defaultPreferences.selected_muse_model).toBe('muse/default')
  })

  it('provides dedicated defaults for Sentry investigations', () => {
    expect(
      defaultPreferences.magic_prompt_models.investigate_sentry_issue_model
    ).toBe('claude-opus-5-5')
    expect(
      defaultPreferences.magic_prompt_modes.investigate_sentry_issue_mode
    ).toBe('plan')
    expect(DEFAULT_INVESTIGATE_SENTRY_ISSUE_PROMPT).toContain('{sentryRefs}')
    expect(DEFAULT_INVESTIGATE_SENTRY_ISSUE_PROMPT).toContain('{sentryContext}')
  })

  it('keeps investigation default prompts free of weak yolo conditionals', () => {
    // YOLO fix-after-investigate is applied programmatically when mode is yolo
    // (see applyYoloInvestigationFixDirective) — do not embed unreliable
    // "if you are in yolo mode" wording in the default templates.
    const yoloConditional = 'If you are in yolo mode'
    expect(DEFAULT_INVESTIGATE_ISSUE_PROMPT).not.toContain(yoloConditional)
    expect(DEFAULT_INVESTIGATE_PR_PROMPT).not.toContain(yoloConditional)
    expect(DEFAULT_INVESTIGATE_WORKFLOW_RUN_PROMPT).not.toContain(
      yoloConditional
    )
    expect(DEFAULT_INVESTIGATE_SECURITY_ALERT_PROMPT).not.toContain(
      yoloConditional
    )
    expect(DEFAULT_INVESTIGATE_ADVISORY_PROMPT).not.toContain(yoloConditional)
    expect(DEFAULT_INVESTIGATE_LINEAR_ISSUE_PROMPT).not.toContain(
      yoloConditional
    )
    expect(DEFAULT_INVESTIGATE_SENTRY_ISSUE_PROMPT).not.toContain(
      yoloConditional
    )
  })

  it.each([
    ['issue', DEFAULT_INVESTIGATE_ISSUE_PROMPT],
    ['pull request', DEFAULT_INVESTIGATE_PR_PROMPT],
    ['security advisory', DEFAULT_INVESTIGATE_ADVISORY_PROMPT],
  ])('validates the %s before deeper investigation', (_name, prompt) => {
    const normalized = prompt.toLowerCase()

    expect(normalized).toContain('1. validate')
    expect(normalized).toContain('still valid')
    expect(normalized).toContain('whether it makes sense to work on it now')
    expect(normalized).toContain('if not, stop and explain why')
  })

  it('keeps fixing and pushing workflow failures until the pushed commit is green', () => {
    const prompt = DEFAULT_INVESTIGATE_WORKFLOW_RUN_PROMPT.toLowerCase()

    expect(prompt).toContain('commit and push')
    expect(prompt).toContain('newly pushed commit')
    expect(prompt).toContain('periodically')
    expect(prompt).toContain('until the latest pushed commit is green')
  })

  it('shows filenames in mention badges and enables chat spellcheck by default', () => {
    expect(defaultPreferences.show_full_file_path).toBe(false)
    expect(defaultPreferences.spellcheck_enabled).toBe(true)
  })

  it('always-on parallel prompting falls back to the default prompt', () => {
    expect(defaultPreferences).not.toHaveProperty(
      'parallel_execution_prompt_enabled'
    )
    expect(defaultPreferences).not.toHaveProperty('codex_multi_agent_enabled')
    expect(defaultPreferences).not.toHaveProperty('codex_max_agent_threads')
    expect(defaultPreferences.magic_prompts.parallel_execution).toBeNull()
    expect(DEFAULT_PARALLEL_EXECUTION_PROMPT).toContain(
      '### Subagent Strategy to keep main context window clean'
    )
    expect(DEFAULT_PARALLEL_EXECUTION_PROMPT).toContain(
      'throw more compute at it via subagents'
    )
    expect(DEFAULT_GLOBAL_SYSTEM_PROMPT).not.toContain('Subagent Strategy')
    expect(DEFAULT_GLOBAL_SYSTEM_PROMPT).toContain(
      '### 3. Self-Improvement Loop'
    )
    expect(DEFAULT_GLOBAL_SYSTEM_PROMPT).toContain(
      '### 6. Autonomous Bug Fixing'
    )
    expect(DEFAULT_GLOBAL_SYSTEM_PROMPT).not.toContain(
      '### 7. Autonomous Bug Fixing'
    )
  })

  it('prefers explicit backend overrides', () => {
    expect(
      resolveMagicPromptBackend(
        { investigate_issue_backend: 'codex' } as never,
        'investigate_issue_backend',
        'claude'
      )
    ).toBe('codex')
  })

  it('falls back to the provided default backend when unset', () => {
    expect(
      resolveMagicPromptBackend(undefined, 'investigate_issue_backend', 'codex')
    ).toBe('codex')
  })

  it('preserves explicit anthropic provider selection', () => {
    expect(
      resolveMagicPromptProvider(
        { investigate_issue_provider: null } as never,
        'investigate_issue_provider',
        'OpenRouter'
      )
    ).toBeNull()
  })
})

describe('toProviderAliasModel', () => {
  it('maps full Claude ids to their provider alias', () => {
    expect(toProviderAliasModel('claude-opus-5-5')).toBe('opus')
    expect(toProviderAliasModel('claude-sonnet-4-6[1m]')).toBe('sonnet')
    expect(toProviderAliasModel('claude-haiku-4-5-20251001')).toBe('haiku')
  })

  it('keeps aliases and ids that have no alias', () => {
    expect(toProviderAliasModel('opus')).toBe('opus')
    expect(toProviderAliasModel('claude-fable-5-2')).toBe('claude-fable-5-2')
    expect(toProviderAliasModel('glm-4.7')).toBe('glm-4.7')
  })
})

describe('fromProviderAliasModel', () => {
  it('maps a provider alias to the newest first-party id of its family', () => {
    expect(fromProviderAliasModel('opus')).toBe('claude-opus-5-5')
    expect(fromProviderAliasModel('sonnet')).toBe('claude-sonnet-5-5')
  })

  it('keeps aliases in the model list, full ids, and other models', () => {
    expect(fromProviderAliasModel('haiku')).toBe('haiku')
    expect(fromProviderAliasModel('claude-opus-4-8')).toBe('claude-opus-4-8')
    expect(fromProviderAliasModel('glm-4.7')).toBe('glm-4.7')
  })
})

describe('getProviderAliasModelOptions', () => {
  const settings = (env: Record<string, string>) => JSON.stringify({ env })

  it('uses first-party short names for Claude model ids', () => {
    expect(
      getProviderAliasModelOptions(
        settings({
          ANTHROPIC_DEFAULT_OPUS_MODEL: 'claude-opus-5-5',
          ANTHROPIC_DEFAULT_SONNET_MODEL: 'claude-sonnet-4-6[1m]',
          ANTHROPIC_DEFAULT_HAIKU_MODEL: 'claude-haiku-4-5-20251001',
        })
      )
    ).toEqual([
      { value: 'opus', label: 'Opus 5.5' },
      { value: 'sonnet', label: 'Sonnet 4.6 (1M)' },
      { value: 'haiku', label: 'Haiku 4.5' },
    ])
  })

  it('keeps the raw id for non-Claude models and falls back to ANTHROPIC_MODEL', () => {
    expect(
      getProviderAliasModelOptions(
        settings({
          ANTHROPIC_MODEL: 'glm-4.7',
          ANTHROPIC_DEFAULT_OPUS_MODEL: 'anthropic/claude-opus-4.8',
        })
      ).map(o => o.label)
    ).toEqual([
      'Opus (anthropic/claude-opus-4.8)',
      'Sonnet (glm-4.7)',
      'Haiku (glm-4.7)',
    ])
  })

  it('returns bare alias labels for missing or invalid settings', () => {
    expect(getProviderAliasModelOptions('not json').map(o => o.label)).toEqual([
      'Opus',
      'Sonnet',
      'Haiku',
    ])
  })
})

describe('isKiroModel', () => {
  it('matches only kiro/ namespaced ids', () => {
    expect(isKiroModel('kiro/auto')).toBe(true)
    expect(isKiroModel('kiro/claude-sonnet-4.6')).toBe(true)
    expect(isKiroModel('auto')).toBe(false)
    expect(isKiroModel('opencode/auto')).toBe(false)
    expect(isKiroModel('cursor/auto')).toBe(false)
  })
})

describe('isCopilotModel', () => {
  it('matches only copilot/ namespaced ids', () => {
    expect(isCopilotModel('copilot/auto')).toBe(true)
    expect(isCopilotModel('copilot/gpt-5.3-codex')).toBe(true)
    expect(isCopilotModel('auto')).toBe(false)
    expect(isCopilotModel('kiro/auto')).toBe(false)
    expect(isCopilotModel('opencode/auto')).toBe(false)
  })
})
