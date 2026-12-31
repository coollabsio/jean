import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { render, screen, within } from '@/test/test-utils'
import { defaultPreferences } from '@/types/preferences'
import { MagicPromptsPane } from './MagicPromptsPane'
import type { EffectiveMagic } from '@/services/magic'
import type * as MagicModule from '@/services/magic'
import type * as TransportModule from '@/lib/transport'

const mutateMock = vi.fn()
let installedBackendsMock = ['claude', 'codex']
let codexCatalogOptionsMock = [{ value: 'gpt-6-astra', label: 'GPT 6 Astra' }]
let preferencesMock = { ...defaultPreferences }
let availableGrokModelsMock:
  | { id: string; label: string; isDefault: boolean }[]
  | undefined
let availableAntigravityModelsMock:
  | { id: string; label: string; isDefault?: boolean }[]
  | undefined
let availableMuseModelsMock: { id: string; label: string }[] | undefined

vi.mock('@/services/preferences', () => ({
  usePreferences: () => ({
    data: {
      ...preferencesMock,
      magic_prompt_modes: {
        investigate_issue_mode: 'plan',
        investigate_pr_mode: 'plan',
        investigate_workflow_run_mode: 'plan',
        investigate_security_alert_mode: 'plan',
        investigate_advisory_mode: 'plan',
        investigate_linear_issue_mode: 'plan',
        investigate_sentry_issue_mode: 'plan',
        code_review_fix_mode: 'plan',
        review_comments_mode: 'plan',
        resolve_conflicts_mode: 'yolo',
      },
    },
  }),
  usePatchPreferences: () => ({ mutate: mutateMock }),
}))

const invokeForServerMock = vi.fn()
let effectiveMagicMock: EffectiveMagic | undefined

vi.mock('@/lib/transport', async importOriginal => ({
  ...(await importOriginal<typeof TransportModule>()),
  invokeForServer: (...args: unknown[]) => invokeForServerMock(...args),
}))

vi.mock('@/services/magic', async importOriginal => ({
  ...(await importOriginal<typeof MagicModule>()),
  useEffectiveMagic: () => ({ data: effectiveMagicMock, isLoading: false }),
}))

function makeEffectiveMagic(
  sources: EffectiveMagic['sources'] = {}
): EffectiveMagic {
  return {
    magic_prompts: defaultPreferences.magic_prompts,
    magic_prompt_models: defaultPreferences.magic_prompt_models,
    magic_prompt_providers: defaultPreferences.magic_prompt_providers,
    magic_prompt_backends: defaultPreferences.magic_prompt_backends,
    magic_prompt_efforts: defaultPreferences.magic_prompt_efforts,
    magic_prompt_modes: {
      ...defaultPreferences.magic_prompt_modes,
      investigate_issue_mode: 'plan',
    },
    magic_code_review_configs: [],
    custom_magic_commands: [],
    sources,
  }
}

vi.mock('@/hooks/useInstalledBackends', () => ({
  useInstalledBackends: () => ({ installedBackends: installedBackendsMock }),
}))

vi.mock('@/services/opencode-cli', () => ({
  useRefreshOpencodeModels: () => ({ mutateAsync: vi.fn(), isPending: false }),
  useAvailableOpencodeModels: () => ({ data: undefined }),
}))

vi.mock('@/services/cursor-cli', () => ({
  useAvailableCursorModels: () => ({ data: undefined }),
}))

vi.mock('@/services/commandcode-cli', () => ({
  useAvailableCommandCodeModels: () => ({ data: undefined }),
}))

vi.mock('@/services/pi-cli', () => ({
  useAvailablePiModels: () => ({ data: undefined }),
}))

vi.mock('@/services/grok-cli', () => ({
  useAvailableGrokModels: () => ({ data: availableGrokModelsMock }),
}))

vi.mock('@/services/antigravity-cli', () => ({
  useAvailableAntigravityModels: () => ({
    data: availableAntigravityModelsMock,
  }),
}))

vi.mock('@/services/muse-cli', () => ({
  MUSE_FALLBACK_MODELS: [
    { id: 'muse/default', label: 'Default', isDefault: true },
    { id: 'muse/muse-spark-1.2', label: 'Muse Spark 1.2' },
  ],
  useAvailableMuseModels: () => ({ data: availableMuseModelsMock }),
}))

vi.mock('@/services/model-catalog', () => ({
  getCatalogDefaultModelOptions: () => codexCatalogOptionsMock,
  getCatalogModelOptions: (_catalog: unknown, backend: string) =>
    backend === 'claude'
      ? [
          { value: 'claude-fable-5-1', label: 'Claude Fable 5.1' },
          { value: 'claude-fable-5', label: 'Claude Fable 5' },
          { value: 'claude-opus-5', label: 'Claude Opus 5' },
          { value: 'claude-sonnet-5', label: 'Claude Sonnet 5' },
        ]
      : backend === 'codex'
        ? codexCatalogOptionsMock
        : [],
  getCatalogModelReasoning: (
    _catalog: unknown,
    backend: string,
    model: string
  ) => {
    const claudeCatalogModel = [
      'claude-opus-5-5',
      'claude-fable-5-1',
      'claude-fable-5',
      'claude-opus-5',
      'claude-sonnet-5',
    ].includes(model)
    if (backend === 'codex' || (backend === 'claude' && claudeCatalogModel)) {
      return {
        type: 'effort',
        default: backend === 'codex' ? 'low' : 'high',
        levels: [
          { value: 'low', label: 'Low', description: 'Light' },
          { value: 'high', label: 'High', description: 'Deep' },
        ],
      }
    }
    return undefined
  },
  getCatalogModelFastInfo: (
    _catalog: unknown,
    _backend: string,
    model: string
  ) =>
    model.endsWith('-fast')
      ? {
          supportsFast: true,
          isFast: true,
          baseModel: model.slice(0, -5),
          fastModel: model,
        }
      : model === 'gpt-6-astra'
        ? {
            supportsFast: true,
            isFast: false,
            baseModel: model,
            fastModel: `${model}-fast`,
          }
        : { supportsFast: false, isFast: false, baseModel: model },
  useModelCatalog: () => ({ data: undefined }),
  useRefreshModelCatalog: () => ({ mutateAsync: vi.fn(), isPending: false }),
}))

class ResizeObserverMock {
  observe() {
    return undefined
  }
  unobserve() {
    return undefined
  }
  disconnect() {
    return undefined
  }
}

beforeEach(() => {
  mutateMock.mockReset()
  invokeForServerMock.mockReset()
  invokeForServerMock.mockResolvedValue({})
  effectiveMagicMock = undefined
  installedBackendsMock = ['claude', 'codex']
  codexCatalogOptionsMock = [{ value: 'gpt-6-astra', label: 'GPT 6 Astra' }]
  preferencesMock = { ...defaultPreferences }
  availableGrokModelsMock = undefined
  availableAntigravityModelsMock = undefined
  availableMuseModelsMock = undefined
  globalThis.ResizeObserver = ResizeObserverMock as never
  HTMLElement.prototype.scrollIntoView = vi.fn()
  HTMLElement.prototype.hasPointerCapture = vi.fn()
  HTMLElement.prototype.releasePointerCapture = vi.fn()
})

describe('MagicPromptsPane', () => {
  it('lets chat-style magic prompts choose plan or yolo as their default mode', async () => {
    const user = userEvent.setup()
    render(<MagicPromptsPane />)

    await user.click(screen.getByRole('combobox', { name: 'Default mode' }))
    await user.click(screen.getByRole('option', { name: 'Full access' }))

    expect(mutateMock).toHaveBeenCalledWith(
      expect.objectContaining({
        magic_prompt_modes: expect.objectContaining({
          investigate_issue_mode: 'yolo',
        }),
      })
    )
  })

  it('uses a compact prompt picker on mobile instead of relying only on the sidebar', () => {
    render(<MagicPromptsPane />)

    expect(
      screen.getByRole('combobox', { name: 'Magic prompt' })
    ).toBeInTheDocument()
    expect(screen.getByTestId('magic-prompts-sidebar')).toHaveClass('hidden')
    expect(screen.getByTestId('magic-prompts-sidebar')).toHaveClass('md:block')
  })

  it('does not include release post as an editable magic prompt', () => {
    render(<MagicPromptsPane />)

    expect(screen.queryByText('Release Post')).toBeNull()
  })

  it('provides a dedicated Sentry investigation prompt', async () => {
    const user = userEvent.setup()
    render(<MagicPromptsPane />)

    await user.click(
      screen.getByRole('button', { name: 'Investigate Sentry Issue' })
    )

    expect(screen.getByText('{sentryRefs}')).toBeInTheDocument()
    expect(screen.getByText('{sentryContext}')).toBeInTheDocument()
  })

  it('uses the catalog Claude models for magic prompt model choices', async () => {
    const user = userEvent.setup()
    render(<MagicPromptsPane />)

    await user.click(screen.getByRole('combobox', { name: 'Model' }))

    expect(screen.getByText('Fable 5')).toBeInTheDocument()
  })

  it('lets a magic prompt select GPT 6 Astra from the Codex catalog', async () => {
    preferencesMock = {
      ...defaultPreferences,
      magic_prompt_backends: {
        ...defaultPreferences.magic_prompt_backends,
        investigate_issue_backend: 'codex',
      },
    }
    const user = userEvent.setup()
    render(<MagicPromptsPane />)

    await user.click(screen.getByRole('combobox', { name: 'Model' }))
    await user.click(screen.getByRole('option', { name: /GPT 6 Astra/ }))

    expect(mutateMock).toHaveBeenCalledWith(
      expect.objectContaining({
        magic_prompt_models: expect.objectContaining({
          investigate_issue_model: 'gpt-6-astra',
        }),
      })
    )
  })

  it('lets magic prompts choose Pi, Command Code, and Grok backends', async () => {
    installedBackendsMock = ['claude', 'pi', 'commandcode', 'grok']
    const user = userEvent.setup()
    render(<MagicPromptsPane />)

    await user.click(screen.getByRole('combobox', { name: 'Backend' }))

    expect(screen.getByRole('option', { name: 'PI' })).toBeInTheDocument()
    expect(
      screen.getByRole('option', { name: 'Command Code' })
    ).toBeInTheDocument()
    expect(screen.getByRole('option', { name: 'Grok' })).toBeInTheDocument()
  })

  it('lets magic prompts choose the Antigravity backend when installed', async () => {
    installedBackendsMock = ['claude', 'antigravity']
    const user = userEvent.setup()
    render(<MagicPromptsPane />)

    await user.click(screen.getByRole('combobox', { name: 'Backend' }))

    expect(
      screen.getByRole('option', { name: /Antigravity/ })
    ).toBeInTheDocument()
  })

  it('hides the Antigravity backend option when not installed', async () => {
    installedBackendsMock = ['claude', 'codex']
    codexCatalogOptionsMock = [{ value: 'gpt-6-astra', label: 'GPT 6 Astra' }]
    const user = userEvent.setup()
    render(<MagicPromptsPane />)

    await user.click(screen.getByRole('combobox', { name: 'Backend' }))

    expect(screen.queryByRole('option', { name: /Antigravity/ })).toBeNull()
    expect(screen.queryByRole('option', { name: 'Muse' })).toBeNull()
  })

  it('switches a magic prompt to Muse with its default model and effort', async () => {
    installedBackendsMock = ['claude', 'muse']
    const user = userEvent.setup()
    render(<MagicPromptsPane />)

    await user.click(screen.getByRole('combobox', { name: 'Backend' }))
    await user.click(screen.getByRole('option', { name: 'Muse' }))

    expect(mutateMock).toHaveBeenCalledWith(
      expect.objectContaining({
        magic_prompt_backends: expect.objectContaining({
          investigate_issue_backend: 'muse',
        }),
        magic_prompt_models: expect.objectContaining({
          investigate_issue_model: 'muse/default',
        }),
        magic_prompt_efforts: expect.objectContaining({
          investigate_issue_effort: 'high',
        }),
      })
    )
  })

  it('lists Codex second in the magic prompt backend menu', async () => {
    installedBackendsMock = [
      'claude',
      'codex',
      'opencode',
      'cursor',
      'pi',
      'commandcode',
      'grok',
      'kimi',
    ]
    const user = userEvent.setup()
    render(<MagicPromptsPane />)

    await user.click(screen.getByRole('combobox', { name: 'Backend' }))

    const options = screen.getAllByRole('option')
    expect(options[0]).toHaveTextContent('Claude')
    expect(options[1]).toHaveTextContent('Codex')
  })

  it('shows the available Grok models when Grok is selected', async () => {
    installedBackendsMock = ['claude', 'grok']
    availableGrokModelsMock = [
      { id: 'grok-4.5', label: 'Grok 4.5', isDefault: true },
    ]
    preferencesMock = {
      ...defaultPreferences,
      magic_prompt_backends: {
        ...defaultPreferences.magic_prompt_backends,
        investigate_issue_backend: 'grok',
      },
      magic_prompt_models: {
        ...defaultPreferences.magic_prompt_models,
        investigate_issue_model: 'grok/grok-4.5',
      },
    }
    const user = userEvent.setup()
    render(<MagicPromptsPane />)

    await user.click(screen.getByRole('combobox', { name: 'Model' }))

    expect(
      screen.getByRole('option', { name: /Grok 4\.5/ })
    ).toBeInTheDocument()
    expect(screen.queryByText('No models found.')).toBeNull()
  })

  it('shows the available Antigravity models when Antigravity is selected', async () => {
    installedBackendsMock = ['claude', 'antigravity']
    availableAntigravityModelsMock = [
      { id: 'auto', label: 'Auto', isDefault: true },
      { id: 'gemini-3.1-pro-high', label: 'Gemini 3.1 Pro (High)' },
    ]
    preferencesMock = {
      ...defaultPreferences,
      magic_prompt_backends: {
        ...defaultPreferences.magic_prompt_backends,
        investigate_issue_backend: 'antigravity',
      },
      magic_prompt_models: {
        ...defaultPreferences.magic_prompt_models,
        investigate_issue_model: 'antigravity/auto',
      },
    }
    const user = userEvent.setup()
    render(<MagicPromptsPane />)

    await user.click(screen.getByRole('combobox', { name: 'Model' }))

    expect(
      screen.getByRole('option', { name: /Gemini 3\.1 Pro/ })
    ).toBeInTheDocument()
    expect(screen.queryByText('No models found.')).toBeNull()
  })

  it('lets a Muse magic prompt pick a CLI-reported model and Muse effort levels', async () => {
    installedBackendsMock = ['claude', 'muse']
    availableMuseModelsMock = [
      { id: 'muse/default', label: 'Default' },
      { id: 'muse/muse-pro-2', label: 'Muse Pro 2' },
    ]
    preferencesMock = {
      ...defaultPreferences,
      magic_prompt_backends: {
        ...defaultPreferences.magic_prompt_backends,
        investigate_issue_backend: 'muse',
      },
      magic_prompt_models: {
        ...defaultPreferences.magic_prompt_models,
        investigate_issue_model: 'muse/default',
      },
    }
    const user = userEvent.setup()
    render(<MagicPromptsPane />)

    await user.click(screen.getByRole('combobox', { name: 'Reasoning level' }))
    expect(
      screen.getAllByRole('option').map(option => option.textContent)
    ).toEqual([
      'None',
      'Minimal',
      'Low',
      'Medium',
      'High',
      'xHigh',
      'Max',
      'Ultra',
    ])
    await user.keyboard('{Escape}')

    await user.click(screen.getByRole('combobox', { name: 'Model' }))
    await user.click(screen.getByRole('option', { name: /Muse Pro 2/ }))

    expect(mutateMock).toHaveBeenCalledWith(
      expect.objectContaining({
        magic_prompt_models: expect.objectContaining({
          investigate_issue_model: 'muse/muse-pro-2',
        }),
      })
    )
  })

  it('keeps magic prompt control labels paired with dropdowns on mobile', () => {
    render(<MagicPromptsPane />)

    expect(screen.getByTestId('magic-prompt-config')).toHaveClass('flex-col')
    expect(screen.getByTestId('magic-prompt-backend-control')).toHaveClass(
      'grid-cols-[72px_minmax(0,1fr)]'
    )
    expect(screen.getByTestId('magic-prompt-model-control')).toHaveClass(
      'grid-cols-[72px_minmax(0,1fr)]'
    )
    expect(screen.getByTestId('magic-prompt-mode-control')).toHaveClass(
      'grid-cols-[72px_minmax(0,1fr)]'
    )
    expect(screen.getByTestId('magic-prompt-reasoning-control')).toHaveClass(
      'grid-cols-[72px_minmax(0,1fr)]'
    )
  })

  it('uses the selected model capability for an explicit reasoning level', async () => {
    const user = userEvent.setup()
    render(<MagicPromptsPane />)

    const reasoning = screen.getByRole('combobox', { name: 'Reasoning level' })
    expect(reasoning).toHaveTextContent('High')

    await user.click(reasoning)
    expect(screen.getByRole('option', { name: /Low/ })).toBeInTheDocument()
    expect(screen.queryByRole('option', { name: /Model default/ })).toBeNull()
    await user.click(screen.getByRole('option', { name: /Low/ }))

    expect(mutateMock).toHaveBeenCalledWith(
      expect.objectContaining({
        magic_prompt_efforts: expect.objectContaining({
          investigate_issue_effort: 'low',
        }),
      })
    )
  })

  it('shows only level names in every reasoning menu', async () => {
    const user = userEvent.setup()
    render(<MagicPromptsPane />)

    await user.click(screen.getByRole('combobox', { name: 'Reasoning level' }))
    expect(screen.getByRole('option', { name: 'Low' })).toBeInTheDocument()
    expect(screen.queryByText('Light')).toBeNull()
    await user.keyboard('{Escape}')

    await user.click(screen.getByRole('button', { name: 'Code Review' }))
    await user.click(
      screen.getByRole('combobox', { name: 'Review 1 reasoning' })
    )
    expect(screen.getByRole('option', { name: 'High' })).toBeInTheDocument()
    expect(screen.queryByText('Deep')).toBeNull()
  })

  it('resets reasoning to the new model default when the backend changes', async () => {
    const user = userEvent.setup()
    render(<MagicPromptsPane />)

    await user.click(screen.getByRole('combobox', { name: 'Backend' }))
    await user.click(screen.getByRole('option', { name: 'Codex' }))

    expect(mutateMock).toHaveBeenCalledWith(
      expect.objectContaining({
        magic_prompt_efforts: expect.objectContaining({
          investigate_issue_effort: 'low',
        }),
      })
    )
  })

  it('offers Claude effort levels for a custom provider model missing from the catalog', async () => {
    preferencesMock = {
      ...defaultPreferences,
      custom_cli_profiles: [
        {
          name: 'OpenRouter',
          settings_json: '{}',
          supports_thinking: false,
        },
      ],
      magic_prompt_providers: {
        ...defaultPreferences.magic_prompt_providers,
        investigate_issue_provider: 'OpenRouter',
      },
      magic_prompt_models: {
        ...defaultPreferences.magic_prompt_models,
        investigate_issue_model: 'opus',
      },
      magic_prompt_efforts: {
        ...defaultPreferences.magic_prompt_efforts,
        investigate_issue_effort: 'xhigh',
      },
    }
    const user = userEvent.setup()
    render(<MagicPromptsPane />)

    const reasoning = screen.getByRole('combobox', { name: 'Reasoning level' })
    expect(reasoning).toBeEnabled()
    expect(reasoning).toHaveTextContent('xHigh')
    expect(mutateMock).not.toHaveBeenCalled()

    await user.click(reasoning)
    expect(screen.getByRole('option', { name: 'Low' })).toBeInTheDocument()
    expect(screen.getByRole('option', { name: 'Max' })).toBeInTheDocument()
    expect(
      screen.getByRole('option', { name: 'Ultracode' })
    ).toBeInTheDocument()
    expect(screen.queryByRole('option', { name: 'Ultrathink' })).toBeNull()
    expect(screen.queryByRole('option', { name: 'Think' })).toBeNull()
  })

  it('shows the provider alias label for a first-party model under a custom provider', () => {
    preferencesMock = {
      ...defaultPreferences,
      custom_cli_profiles: [
        {
          name: 'Gateway',
          settings_json: JSON.stringify({
            env: { ANTHROPIC_DEFAULT_OPUS_MODEL: 'claude-opus-5-5' },
          }),
        },
      ],
      magic_prompt_providers: {
        ...defaultPreferences.magic_prompt_providers,
        investigate_issue_provider: 'Gateway',
      },
      magic_prompt_models: {
        ...defaultPreferences.magic_prompt_models,
        investigate_issue_model: 'claude-opus-5-5',
      },
    }

    render(<MagicPromptsPane />)

    const model = screen.getByRole('combobox', { name: 'Model' })
    expect(model).toHaveTextContent('Opus 5.5')
    expect(model).not.toHaveTextContent('claude-opus-5-5')
  })

  it('leaves a saved thinking value untouched when the picker offers effort', () => {
    preferencesMock = {
      ...defaultPreferences,
      custom_cli_profiles: [
        {
          name: 'OpenRouter',
          settings_json: '{}',
        },
      ],
      magic_prompt_providers: {
        ...defaultPreferences.magic_prompt_providers,
        investigate_issue_provider: 'OpenRouter',
      },
      magic_prompt_models: {
        ...defaultPreferences.magic_prompt_models,
        investigate_issue_model: 'opus',
      },
      magic_prompt_efforts: {
        ...defaultPreferences.magic_prompt_efforts,
        investigate_issue_effort: 'ultrathink',
      },
    }

    render(<MagicPromptsPane />)

    expect(
      screen.getByRole('combobox', { name: 'Reasoning level' })
    ).toHaveTextContent('High')
    expect(mutateMock).not.toHaveBeenCalled()
  })

  it('offers backend-native effort levels when discovered models lack catalog metadata', async () => {
    installedBackendsMock = ['claude', 'pi']
    const user = userEvent.setup()
    render(<MagicPromptsPane />)

    await user.click(screen.getByRole('combobox', { name: 'Backend' }))
    await user.click(screen.getByRole('option', { name: 'PI' }))

    expect(mutateMock).toHaveBeenCalledWith(
      expect.objectContaining({
        magic_prompt_efforts: expect.objectContaining({
          investigate_issue_effort: 'high',
        }),
      })
    )
  })

  it('includes newly discovered models and supports searching', async () => {
    codexCatalogOptionsMock = [{ value: 'future-model', label: 'Future model' }]
    installedBackendsMock = ['claude', 'codex', 'grok']
    availableGrokModelsMock = [
      { id: 'future-grok', label: 'Future Grok', isDefault: true },
    ]
    const user = userEvent.setup()
    render(<MagicPromptsPane />)
    await user.click(
      screen.getByRole('combobox', { name: 'Model for all prompts' })
    )
    await user.click(screen.getByRole('tab', { name: 'Codex' }))
    expect(screen.getByRole('option', { name: /Future model/ })).toBeVisible()
    await user.click(screen.getByRole('tab', { name: 'Grok' }))
    expect(screen.getByRole('option', { name: /Future Grok/ })).toBeVisible()
    await user.type(
      screen.getByPlaceholderText('Search Grok models...'),
      'Future Grok'
    )
    expect(screen.queryByRole('option', { name: 'Future model' })).toBeNull()
    await user.click(screen.getByRole('option', { name: /Future Grok/ }))
    await user.click(
      screen.getByRole('button', { name: 'Apply to all prompts' })
    )
    const patch = mutateMock.mock.calls[0]?.[0]
    expect(new Set(Object.values(patch.magic_prompt_models))).toEqual(
      new Set(['grok/future-grok'])
    )
    expect(new Set(Object.values(patch.magic_prompt_backends))).toEqual(
      new Set(['grok'])
    )
    expect(screen.queryByPlaceholderText('Search Grok models...')).toBeNull()
  })

  it.each([
    ['GPT 6 Astra', 'codex', 'gpt-6-astra', 'low'],
    ['Fable 5.1', 'claude', 'claude-fable-5-1', 'high'],
  ])(
    'applies %s to every magic prompt',
    async (label, backend, model, effort) => {
      const user = userEvent.setup()
      render(<MagicPromptsPane />)
      await user.click(
        screen.getByRole('combobox', { name: 'Model for all prompts' })
      )
      await user.click(
        screen.getByRole('tab', {
          name: backend === 'codex' ? 'Codex' : 'Claude',
        })
      )
      await user.click(screen.getByRole('option', { name: new RegExp(label) }))
      expect(mutateMock).not.toHaveBeenCalled()
      await user.click(
        screen.getByRole('button', { name: 'Apply to all prompts' })
      )

      expect(mutateMock).toHaveBeenCalledTimes(1)
      const patch = mutateMock.mock.calls[0]?.[0]
      expect(Object.keys(patch.magic_prompt_models)).toEqual(
        Object.keys(defaultPreferences.magic_prompt_models)
      )
      expect(new Set(Object.values(patch.magic_prompt_models))).toEqual(
        new Set([model])
      )
      expect(new Set(Object.values(patch.magic_prompt_backends))).toEqual(
        new Set([backend])
      )
      expect(patch.magic_prompt_efforts.investigate_issue_effort).toBe(effort)
      expect(patch.magic_code_review_configs).toEqual([
        { backend, model, reasoning_effort: effort, fix_mode: 'plan' },
      ])
      expect(patch.magic_prompt_providers).toEqual(
        defaultPreferences.magic_prompt_providers
      )
      expect(patch).not.toHaveProperty('magic_prompts')
      expect(new Set(Object.values(patch.magic_prompt_modes))).toEqual(
        new Set(['plan'])
      )
    }
  )

  it('applies a custom Claude provider to every magic prompt', async () => {
    preferencesMock = {
      ...defaultPreferences,
      custom_cli_profiles: [
        {
          name: 'Gateway',
          settings_json: '{}',
          supports_thinking: false,
        },
      ],
    }
    const user = userEvent.setup()
    render(<MagicPromptsPane />)
    await user.click(
      screen.getByRole('combobox', { name: 'Model for all prompts' })
    )
    await user.click(screen.getByRole('tab', { name: 'Claude' }))
    await user.click(
      screen.getByRole('combobox', { name: 'Investigation provider' })
    )
    await user.click(screen.getByRole('option', { name: 'Gateway' }))
    await user.click(
      screen.getByRole('button', { name: 'Apply to all prompts' })
    )

    const patch = mutateMock.mock.calls[0]?.[0]
    expect(new Set(Object.values(patch.magic_prompt_providers))).toEqual(
      new Set(['Gateway'])
    )
    expect(new Set(Object.values(patch.magic_prompt_backends))).toEqual(
      new Set(['claude'])
    )
    expect(new Set(Object.values(patch.magic_prompt_models))).toEqual(
      new Set(['sonnet'])
    )
  })

  it('applies the fast variant and yolo mode to every magic prompt', async () => {
    const user = userEvent.setup()
    render(<MagicPromptsPane />)
    await user.click(
      screen.getByRole('combobox', { name: 'Model for all prompts' })
    )
    await user.click(screen.getByRole('tab', { name: 'Codex' }))
    await user.click(
      screen.getByRole('switch', { name: 'Enable fast mode for GPT 6 Astra' })
    )
    await user.keyboard('{Escape}')
    expect(
      screen.queryByRole('switch', { name: 'Fast mode for all prompts' })
    ).toBeNull()
    await user.click(
      screen.getByRole('combobox', { name: 'Mode for all prompts' })
    )
    await user.click(screen.getByRole('option', { name: 'Full access' }))
    await user.click(
      screen.getByRole('button', { name: 'Apply to all prompts' })
    )

    const patch = mutateMock.mock.lastCall?.[0]
    expect(new Set(Object.values(patch.magic_prompt_models))).toEqual(
      new Set(['gpt-6-astra-fast'])
    )
    expect(Object.keys(patch.magic_prompt_modes).sort()).toEqual(
      Object.keys(defaultPreferences.magic_prompt_modes).sort()
    )
    expect(new Set(Object.values(patch.magic_prompt_modes))).toEqual(
      new Set(['yolo'])
    )
    expect(patch.magic_code_review_configs[0]).toEqual(
      expect.objectContaining({ model: 'gpt-6-astra-fast', fix_mode: 'yolo' })
    )
  })

  it.each([
    ['GPT 6 Astra', 'claude'],
    ['Fable 5.1', 'codex'],
  ])('hides %s when its backend is unavailable', async (label, installed) => {
    installedBackendsMock = [installed]
    const user = userEvent.setup()
    render(<MagicPromptsPane />)
    await user.click(
      screen.getByRole('combobox', { name: 'Model for all prompts' })
    )
    expect(screen.queryByRole('option', { name: label })).toBeNull()
    expect(
      screen.getByRole('button', { name: 'Apply to all prompts' })
    ).toBeDisabled()
  })

  it.each([
    ['opencode', 'medium'],
    ['cursor', null],
    ['pi', 'medium'],
    ['commandcode', null],
    ['grok', 'medium'],
    ['kimi', 'medium'],
    ['antigravity', 'medium'],
  ])(
    'applies an available %s model to all prompts',
    async (backend, effort) => {
      installedBackendsMock = [backend]
      const user = userEvent.setup()
      render(<MagicPromptsPane />)
      await user.click(
        screen.getByRole('combobox', { name: 'Model for all prompts' })
      )
      const [option] = screen.getAllByRole('option')
      if (!option) throw new Error('Expected an available model')
      await user.click(option)
      await user.click(
        screen.getByRole('button', { name: 'Apply to all prompts' })
      )
      const patch = mutateMock.mock.calls[0]?.[0]
      expect(new Set(Object.values(patch.magic_prompt_backends))).toEqual(
        new Set([backend])
      )
      const models = Object.values(patch.magic_prompt_models)
      expect(new Set(models).size).toBe(1)
      expect(models[0]).toEqual(
        expect.stringMatching(new RegExp('^' + backend + '/'))
      )
      expect(patch.magic_prompt_efforts.investigate_issue_effort).toBe(effort)
      expect(patch.magic_code_review_configs[0]).toEqual(
        expect.objectContaining({
          backend,
          model: models[0],
          reasoning_effort: effort,
        })
      )
    }
  )

  it('shows an empty state when no backend is installed', async () => {
    installedBackendsMock = []
    const user = userEvent.setup()
    render(<MagicPromptsPane />)
    await user.click(
      screen.getByRole('combobox', { name: 'Model for all prompts' })
    )
    expect(
      screen.getByRole('combobox', { name: 'Model for all prompts' })
    ).toBeDisabled()
    expect(screen.queryAllByRole('option')).toHaveLength(0)
    expect(mutateMock).not.toHaveBeenCalled()
  })

  it('adds a second unique backend and model to code review', async () => {
    const user = userEvent.setup()
    render(<MagicPromptsPane />)

    await user.click(screen.getByText('Code Review'))
    await user.click(screen.getByRole('button', { name: 'Add review' }))

    expect(mutateMock).toHaveBeenCalledWith(
      expect.objectContaining({
        magic_code_review_configs: [
          expect.objectContaining({ backend: 'claude' }),
          expect.objectContaining({ backend: 'codex' }),
        ],
      })
    )
  })

  it('configures reasoning separately for each code review model', async () => {
    preferencesMock = {
      ...defaultPreferences,
      magic_code_review_configs: [
        {
          backend: 'codex',
          model: 'gpt-5.6-sol',
          reasoning_effort: 'low',
          fix_mode: 'plan',
        },
        {
          backend: 'claude',
          model: 'claude-fable-5',
          reasoning_effort: 'high',
          fix_mode: 'yolo',
        },
      ],
    }
    const user = userEvent.setup()
    render(<MagicPromptsPane />)

    await user.click(screen.getByRole('button', { name: 'Code Review' }))

    expect(
      screen.getByRole('combobox', { name: 'Review 1 reasoning' })
    ).toHaveTextContent('Low')
    expect(
      screen.getByRole('combobox', { name: 'Review 2 reasoning' })
    ).toHaveTextContent('High')

    await user.click(
      screen.getByRole('combobox', { name: 'Review 2 reasoning' })
    )
    await user.click(screen.getByRole('option', { name: /Low/ }))

    expect(mutateMock).toHaveBeenCalledWith(
      expect.objectContaining({
        magic_code_review_configs: [
          expect.objectContaining({ reasoning_effort: 'low' }),
          expect.objectContaining({ reasoning_effort: 'low' }),
        ],
      })
    )
  })

  it('configures plan/yolo mode separately for each code review model', async () => {
    preferencesMock = {
      ...defaultPreferences,
      magic_code_review_configs: [
        {
          backend: 'codex',
          model: 'gpt-5.6-sol',
          fix_mode: 'plan',
        },
        {
          backend: 'claude',
          model: 'claude-fable-5',
          fix_mode: 'plan',
        },
      ],
    }
    const user = userEvent.setup()
    render(<MagicPromptsPane />)

    await user.click(screen.getByRole('button', { name: 'Code Review' }))

    expect(
      screen.getByRole('combobox', { name: 'Review 1 mode' })
    ).toHaveTextContent('Plan')
    expect(
      screen.getByRole('combobox', { name: 'Review 2 mode' })
    ).toHaveTextContent('Plan')

    await user.click(screen.getByRole('combobox', { name: 'Review 2 mode' }))
    await user.click(screen.getByRole('option', { name: 'Full access' }))

    expect(mutateMock).toHaveBeenCalledWith(
      expect.objectContaining({
        magic_code_review_configs: [
          expect.objectContaining({ fix_mode: 'plan' }),
          expect.objectContaining({ fix_mode: 'yolo' }),
        ],
      })
    )
  })

  it('applies the selected provider capability only to Claude review rows', async () => {
    preferencesMock = {
      ...defaultPreferences,
      custom_cli_profiles: [
        {
          name: 'Custom Provider',
          settings_json: '{}',
          supports_thinking: false,
        },
      ],
      magic_prompt_models: {
        ...defaultPreferences.magic_prompt_models,
        code_review_model: 'gpt-5.6-sol',
      },
      magic_code_review_configs: [
        {
          backend: 'codex',
          model: 'gpt-5.6-sol',
          reasoning_effort: 'low',
        },
        {
          backend: 'claude',
          model: 'opus',
          reasoning_effort: 'ultrathink',
        },
      ],
    }
    const user = userEvent.setup()
    render(<MagicPromptsPane />)

    await user.click(screen.getByRole('button', { name: 'Code Review' }))
    await user.click(screen.getByRole('combobox', { name: 'Provider' }))
    await user.click(screen.getByRole('option', { name: 'Custom Provider' }))

    expect(mutateMock).toHaveBeenCalledWith(
      expect.objectContaining({
        magic_code_review_configs: [
          expect.objectContaining({ reasoning_effort: 'low' }),
          expect.objectContaining({ reasoning_effort: 'high' }),
        ],
      })
    )
  })

  it('lays out each mobile review setting as one labeled full-width row', async () => {
    const user = userEvent.setup()
    render(<MagicPromptsPane />)

    await user.click(screen.getByRole('button', { name: 'Code Review' }))

    const review = screen.getByTestId('magic-code-review-config-0')
    expect(review).toHaveClass('flex-col')
    expect(within(review).getByText('Backend')).toBeInTheDocument()
    expect(within(review).getByText('Mode')).toBeInTheDocument()
    expect(within(review).getByText('Model')).toBeInTheDocument()
    expect(within(review).getByText('Reasoning')).toBeInTheDocument()
    expect(
      within(review).getByRole('combobox', { name: 'Review 1 backend' })
    ).toHaveClass('w-full')
    expect(
      within(review).getByRole('combobox', { name: 'Review 1 model' })
    ).toHaveClass('w-full')
    expect(
      within(review).getByRole('combobox', { name: 'Review 1 reasoning' })
    ).toHaveClass('w-full')
  })
})

describe('MagicPromptsPane in project mode', () => {
  it('writes a changed setting as a project override', async () => {
    const user = userEvent.setup()
    effectiveMagicMock = makeEffectiveMagic()
    render(<MagicPromptsPane projectId="proj-1" />)

    await user.click(screen.getByRole('combobox', { name: 'Default mode' }))
    await user.click(screen.getByRole('option', { name: 'Full access' }))

    await vi.waitFor(() =>
      expect(invokeForServerMock).toHaveBeenCalledWith(
        'local',
        'set_project_magic_value',
        {
          projectId: 'proj-1',
          group: 'modes',
          key: 'investigate_issue_mode',
          value: 'yolo',
        }
      )
    )
    expect(invokeForServerMock).toHaveBeenCalledTimes(1)
    expect(mutateMock).not.toHaveBeenCalled()
  })

  it('turns on the pull request step as a project override', async () => {
    const user = userEvent.setup()
    effectiveMagicMock = makeEffectiveMagic()
    render(<MagicPromptsPane projectId="proj-1" />)

    expect(
      screen.getByRole('switch', { name: /CodeRabbit review/ })
    ).toBeDisabled()
    await user.click(
      screen.getByRole('switch', { name: /Open a pull request/ })
    )

    await vi.waitFor(() =>
      expect(invokeForServerMock).toHaveBeenCalledWith(
        'local',
        'set_project_magic_value',
        {
          projectId: 'proj-1',
          group: 'options',
          key: 'investigate_issue_open_pr',
          value: 'on',
        }
      )
    )
    expect(invokeForServerMock).toHaveBeenCalledTimes(1)
  })

  it('removes a project override on reset', async () => {
    const user = userEvent.setup()
    effectiveMagicMock = makeEffectiveMagic({
      modes: { investigate_issue_mode: 'project' },
    })
    render(<MagicPromptsPane projectId="proj-1" />)

    await user.click(
      screen.getByRole('button', { name: 'Reset mode to inherited value' })
    )

    await vi.waitFor(() =>
      expect(invokeForServerMock).toHaveBeenCalledWith(
        'local',
        'set_project_magic_value',
        {
          projectId: 'proj-1',
          group: 'modes',
          key: 'investigate_issue_mode',
          value: null,
        }
      )
    )
  })

  it('marks prompt text that comes from jean.json', () => {
    effectiveMagicMock = makeEffectiveMagic({
      prompts: { investigate_issue: 'jean_json' },
    })
    render(<MagicPromptsPane projectId="proj-1" />)

    expect(screen.getByText('From jean.json')).toBeInTheDocument()
    expect(screen.queryByTestId('magic-prompts-bulk-controls')).toBeNull()
  })

  it('overrides the review runners with the inherited list', async () => {
    const user = userEvent.setup()
    effectiveMagicMock = makeEffectiveMagic()
    render(<MagicPromptsPane projectId="proj-1" />)

    await user.click(screen.getByRole('combobox', { name: 'Magic prompt' }))
    await user.click(screen.getByRole('option', { name: 'Code Review' }))
    expect(
      screen.getByRole('combobox', { name: 'Review 1 backend' })
    ).toBeDisabled()
    await user.click(
      screen.getByRole('switch', {
        name: 'Override reviewers for this project',
      })
    )

    await vi.waitFor(() =>
      expect(invokeForServerMock).toHaveBeenCalledWith(
        'local',
        'set_project_magic_review_configs',
        {
          projectId: 'proj-1',
          configs: [
            expect.objectContaining({
              backend: 'claude',
              model: expect.any(String),
            }),
          ],
        }
      )
    )
  })
})
