import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { render, screen, waitFor, within } from '@/test/test-utils'
import type { Project, ProjectAutoFixSettings } from '@/types/projects'
import {
  AutoFixPane,
  buildAutoFixSettings,
  firstAvailableBackend,
  hasAutoFixSettingsChanges,
  normalizeAutoFixProvider,
  resolveAutoFixBackend,
} from './AutoFixPane'
import type { CliBackend } from '@/types/preferences'

const mutateMock = vi.fn()
let projectsMock: Project[] = []
let installedBackendsMock: CliBackend[] = ['claude', 'codex', 'cursor']
let gitProviderMock: 'github' | 'gitlab' | 'gitea' = 'github'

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

vi.stubGlobal('ResizeObserver', ResizeObserverMock)
Element.prototype.scrollIntoView = vi.fn()

vi.mock('@/services/projects', async () => {
  const actual = await vi.importActual('@/services/projects')
  return {
    ...actual,
    useProjects: () => ({ data: projectsMock }),
    useUpdateProjectSettings: () => ({ mutateAsync: mutateMock }),
  }
})

vi.mock('@/services/git-provider', async () => {
  const actual = await vi.importActual('@/services/git-provider')
  return {
    ...actual,
    useProjectGitProvider: () => ({
      data: {
        provider: gitProviderMock,
        host: gitProviderMock === 'github' ? 'github.com' : 'gitlab.com',
      },
    }),
  }
})

vi.mock('@/services/github', () => ({
  useGitHubLabels: () => ({
    data: [
      { name: 'bug', color: 'd73a4a' },
      { name: 'enhancement', color: 'a2eeef' },
      { name: 'blocked', color: 'd4c5f9' },
      { name: 'do not fix', color: '6b7280' },
      { name: 'wontfix', color: 'ffffff' },
    ],
    isLoading: false,
  }),
}))

const preferencesMock = {
  favorite_models: [] as string[],
  fast_mode_models: [] as string[],
  custom_cli_profiles: [] as {
    name: string
    settings_json: string
    supports_thinking?: boolean
  }[],
}

vi.mock('@/services/preferences', () => ({
  usePreferences: () => ({
    data: preferencesMock,
  }),
  usePatchPreferences: () => ({ mutate: vi.fn() }),
}))

vi.mock('@/hooks/useInstalledBackends', () => ({
  useInstalledBackends: () => ({
    // Subset of CLI backends — uninstalled ones must not appear in the picker
    installedBackends: installedBackendsMock,
    isLoading: false,
  }),
}))

vi.mock('@/services/opencode-cli', () => ({
  useAvailableOpencodeModels: () => ({ data: undefined }),
  useRefreshOpencodeModels: () => ({
    mutate: vi.fn(),
    isPending: false,
  }),
}))

vi.mock('@/services/cursor-cli', () => ({
  useAvailableCursorModels: () => ({ data: undefined }),
}))

vi.mock('@/services/pi-cli', () => ({
  useAvailablePiModels: () => ({ data: undefined }),
}))

vi.mock('@/services/commandcode-cli', () => ({
  useAvailableCommandCodeModels: () => ({ data: undefined }),
}))

vi.mock('@/services/grok-cli', () => ({
  useAvailableGrokModels: () => ({ data: undefined }),
}))

vi.mock('@/services/kimi-cli', () => ({
  useAvailableKimiModels: () => ({ data: undefined }),
}))

vi.mock('@/services/model-catalog', () => ({
  useModelCatalog: () => ({ data: undefined }),
  useRefreshModelCatalog: () => ({
    mutate: vi.fn(),
    isPending: false,
  }),
  getCatalogModelOptions: (_catalog: unknown, backend: string) => {
    if (backend === 'codex') {
      return [
        { value: 'gpt-5.4', label: 'GPT 5.4' },
        { value: 'gpt-5.5', label: 'GPT 5.5' },
      ]
    }
    if (backend === 'claude') {
      return [
        { value: 'claude-opus-4-8[1m]', label: 'Claude Opus 4.8 (1M)' },
        { value: 'haiku', label: 'Claude Haiku' },
      ]
    }
    return []
  },
  getCatalogModelFastInfo: () => ({
    supportsFast: false,
    fastModel: null,
    baseModel: null,
  }),
  getCatalogModelReasoning: () => undefined,
}))

const baseAutoFixSettings: ProjectAutoFixSettings = {
  enabled: false,
  interval_minutes: 30,
  issue_limit: 2,
  max_parallel_worktrees: 3,
  planning_backend: 'claude',
  planning_model: 'haiku',
  planning_provider: null,
  auto_yolo_enabled: false,
  yolo_backend: 'claude',
  yolo_model: null,
  yolo_provider: null,
  active_hours_enabled: false,
  active_hours_start: 20,
  active_hours_end: 8,
  included_labels: [],
  excluded_labels: [],
}

function project(
  autoFixSettings: Partial<ProjectAutoFixSettings> = {}
): Project {
  return {
    id: 'project-id',
    name: 'Project',
    path: '/tmp/project',
    default_branch: 'main',
    added_at: 1,
    order: 1,
    auto_fix_settings: {
      ...baseAutoFixSettings,
      ...autoFixSettings,
    },
  }
}

function renderPane() {
  return render(<AutoFixPane projectId="project-id" />)
}

describe('auto-fix backend defaults', () => {
  it('picks the first installed backend as the default', () => {
    expect(firstAvailableBackend(['codex', 'cursor'])).toBe('codex')
    expect(firstAvailableBackend([])).toBe('claude')
  })

  it('keeps an installed backend and remaps uninstalled ones', () => {
    expect(resolveAutoFixBackend('cursor', ['codex', 'cursor'])).toBe('cursor')
    expect(resolveAutoFixBackend('claude', ['codex', 'cursor'])).toBe('codex')
    expect(resolveAutoFixBackend(null, ['pi'])).toBe('pi')
  })

  it('defaults planning and yolo to the first available backend', () => {
    const settings = buildAutoFixSettings(null, ['codex', 'opencode'])
    expect(settings.planning_backend).toBe('codex')
    expect(settings.yolo_backend).toBe('codex')
  })
})

describe('AutoFixPane', () => {
  beforeEach(() => {
    mutateMock.mockReset()
    mutateMock.mockResolvedValue(undefined)
    projectsMock = [project()]
    installedBackendsMock = ['claude', 'codex', 'cursor']
    gitProviderMock = 'github'
    preferencesMock.favorite_models = []
    preferencesMock.fast_mode_models = []
    preferencesMock.custom_cli_profiles = []
    HTMLElement.prototype.hasPointerCapture = vi.fn()
    HTMLElement.prototype.releasePointerCapture = vi.fn()
    HTMLElement.prototype.scrollIntoView = vi.fn()
    vi.stubGlobal('requestAnimationFrame', (cb: FrameRequestCallback) => {
      cb(0)
      return 1
    })
    vi.stubGlobal('cancelAnimationFrame', vi.fn())
    vi.stubGlobal(
      'matchMedia',
      vi.fn().mockImplementation(() => ({
        matches: false,
        media: '',
        onchange: null,
        addEventListener: vi.fn(),
        removeEventListener: vi.fn(),
        addListener: vi.fn(),
        removeListener: vi.fn(),
        dispatchEvent: vi.fn(),
      }))
    )
  })

  it('shows the Auto-Fix settings for a GitHub project', () => {
    gitProviderMock = 'github'
    renderPane()

    expect(screen.getByLabelText('Enable Mr. Robot')).toBeInTheDocument()
    expect(screen.getByLabelText('Scan interval')).toBeInTheDocument()
    expect(
      screen.queryByText('Auto-Fix is available only for GitHub projects.')
    ).not.toBeInTheDocument()
  })

  it('shows only a notice for a GitLab project that has Auto-Fix off', () => {
    gitProviderMock = 'gitlab'
    renderPane()

    expect(
      screen.getByText('Auto-Fix is available only for GitHub projects.')
    ).toBeInTheDocument()
    expect(screen.queryByLabelText('Enable Mr. Robot')).not.toBeInTheDocument()
    expect(screen.queryByLabelText('Scan interval')).not.toBeInTheDocument()
  })

  it('lets a GitLab project turn an enabled Auto-Fix off', async () => {
    gitProviderMock = 'gitlab'
    projectsMock = [project({ enabled: true })]
    const user = userEvent.setup()
    renderPane()

    expect(
      screen.getByText('Auto-Fix is available only for GitHub projects.')
    ).toBeInTheDocument()
    expect(screen.queryByLabelText('Scan interval')).not.toBeInTheDocument()
    const toggle = screen.getByLabelText('Enable Mr. Robot')
    expect(toggle).toBeChecked()

    await user.click(toggle)

    expect(mutateMock).toHaveBeenLastCalledWith({
      projectId: 'project-id',
      autoFixSettings: expect.objectContaining({ enabled: false }),
    })
  })

  it('detects deep settings changes', () => {
    expect(
      hasAutoFixSettingsChanges(baseAutoFixSettings, baseAutoFixSettings)
    ).toBe(false)
    expect(
      hasAutoFixSettingsChanges(baseAutoFixSettings, {
        ...baseAutoFixSettings,
        interval_minutes: 45,
      })
    ).toBe(true)
  })

  it('keeps the first change when a second one comes during the save', async () => {
    const user = userEvent.setup()
    let finishFirst: () => void = () => undefined
    mutateMock.mockImplementationOnce(
      () => new Promise<void>(resolve => (finishFirst = resolve))
    )
    renderPane()

    await user.click(screen.getByLabelText('Enable Mr. Robot'))
    await user.click(screen.getByLabelText('Active hours'))
    expect(mutateMock).toHaveBeenCalledTimes(1)
    finishFirst()

    await waitFor(() => expect(mutateMock).toHaveBeenCalledTimes(2))
    expect(mutateMock).toHaveBeenLastCalledWith({
      projectId: 'project-id',
      autoFixSettings: expect.objectContaining({
        enabled: true,
        active_hours_enabled: true,
      }),
    })
  })

  it('shows the saved value again when a save fails', async () => {
    const user = userEvent.setup()
    mutateMock.mockRejectedValueOnce(new Error('offline'))
    renderPane()

    const enabled = screen.getByLabelText('Enable Mr. Robot')
    await user.click(enabled)

    await waitFor(() => expect(enabled).not.toBeChecked())
  })

  it('saves a number on blur, not on each key, and at least one', async () => {
    const user = userEvent.setup()
    renderPane()

    const interval = screen.getByLabelText('Scan interval')
    await user.clear(interval)
    await user.type(interval, '45')
    expect(mutateMock).not.toHaveBeenCalled()
    await user.tab()
    expect(mutateMock).toHaveBeenLastCalledWith({
      projectId: 'project-id',
      autoFixSettings: expect.objectContaining({ interval_minutes: 45 }),
    })

    await user.clear(interval)
    await user.type(interval, '0{Enter}')
    await waitFor(() =>
      expect(mutateMock).toHaveBeenLastCalledWith({
        projectId: 'project-id',
        autoFixSettings: expect.objectContaining({ interval_minutes: 1 }),
      })
    )
  })

  it('does not save an unchanged number', async () => {
    const user = userEvent.setup()
    renderPane()

    const interval = screen.getByLabelText('Scan interval')
    await user.clear(interval)
    await user.type(interval, '30{Enter}')

    expect(mutateMock).not.toHaveBeenCalled()
  })

  it('saves selected excluded GitHub labels', async () => {
    const user = userEvent.setup()
    renderPane()

    await user.click(screen.getByRole('button', { name: 'Excluded labels' }))
    await user.click(await screen.findByText('wontfix'))
    await user.click(await screen.findByText('blocked'))
    await user.click(await screen.findByText('do not fix'))
    expect(mutateMock).not.toHaveBeenCalled()
    await user.keyboard('{Escape}')
    expect(mutateMock).toHaveBeenCalledTimes(1)

    expect(mutateMock).toHaveBeenLastCalledWith({
      projectId: 'project-id',
      autoFixSettings: expect.objectContaining({
        excluded_labels: ['wontfix', 'blocked', 'do not fix'],
      }),
    })
  })

  it('saves selected included GitHub labels', async () => {
    const user = userEvent.setup()
    renderPane()

    await user.click(screen.getByRole('button', { name: 'Included labels' }))
    await user.click(await screen.findByText('bug'))
    await user.click(await screen.findByText('enhancement'))
    expect(mutateMock).not.toHaveBeenCalled()
    await user.keyboard('{Escape}')
    expect(mutateMock).toHaveBeenCalledTimes(1)

    expect(mutateMock).toHaveBeenLastCalledWith({
      projectId: 'project-id',
      autoFixSettings: expect.objectContaining({
        included_labels: ['bug', 'enhancement'],
      }),
    })
  })

  it('clears the planning model when the planning backend changes', async () => {
    const user = userEvent.setup()
    renderPane()

    expect(
      screen.getByRole('button', { name: 'Choose planning backend and model' })
    ).toHaveTextContent('Claude')
    expect(
      screen.getByRole('button', { name: 'Choose planning backend and model' })
    ).toHaveTextContent('Haiku')

    await user.click(
      screen.getByRole('button', { name: 'Choose planning backend and model' })
    )
    await user.click(await screen.findByRole('tab', { name: 'Codex' }))
    await user.click(await screen.findByText('Backend default'))

    expect(
      screen.getByRole('button', { name: 'Choose planning backend and model' })
    ).toHaveTextContent('Codex')
    expect(
      screen.getByRole('button', { name: 'Choose planning backend and model' })
    ).toHaveTextContent('Default')
  })

  it('selects a planning backend and model from the combined picker', async () => {
    const user = userEvent.setup()
    renderPane()

    await user.click(
      screen.getByRole('button', { name: 'Choose planning backend and model' })
    )
    await user.click(await screen.findByRole('tab', { name: 'Codex' }))
    await user.click(await screen.findByText('GPT 5.5'))

    expect(
      screen.getByRole('button', { name: 'Choose planning backend and model' })
    ).toHaveTextContent('Codex')
    expect(
      screen.getByRole('button', { name: 'Choose planning backend and model' })
    ).toHaveTextContent('GPT 5.5')
  })

  it('selects a yolo backend and model from the combined picker', async () => {
    const user = userEvent.setup()
    projectsMock = [project({ auto_yolo_enabled: true })]
    renderPane()

    await user.click(
      screen.getByRole('button', {
        name: 'Choose Full access backend and model',
      })
    )
    await user.click(await screen.findByRole('tab', { name: 'Cursor' }))
    await user.click(await screen.findByText('Auto'))

    expect(
      screen.getByRole('button', {
        name: 'Choose Full access backend and model',
      })
    ).toHaveTextContent('Cursor')
    expect(
      screen.getByRole('button', {
        name: 'Choose Full access backend and model',
      })
    ).toHaveTextContent('Auto')
  })

  it('shows the build settings only with automatic approval', async () => {
    const user = userEvent.setup()
    renderPane()

    const picker = { name: 'Choose Full access backend and model' }
    expect(screen.queryByRole('button', picker)).not.toBeInTheDocument()
    expect(screen.queryByLabelText('Open draft PRs')).not.toBeInTheDocument()

    await user.click(screen.getByLabelText('Approve plans automatically'))

    expect(screen.getByRole('button', picker)).toBeInTheDocument()
    expect(screen.getByLabelText('Open draft PRs')).toBeInTheDocument()
  })

  it('shows backend default when an auto-fix model is null', () => {
    projectsMock = [
      project({
        planning_model: null,
        yolo_model: null,
        auto_yolo_enabled: true,
      }),
    ]
    renderPane()

    expect(
      screen.getByRole('button', { name: 'Choose planning backend and model' })
    ).toHaveTextContent('Default')
    expect(
      screen.getByRole('button', {
        name: 'Choose Full access backend and model',
      })
    ).toHaveTextContent('Default')
  })

  it('defaults to the first installed backend when Claude is not available', () => {
    installedBackendsMock = ['codex', 'cursor']
    projectsMock = [
      {
        id: 'project-id',
        name: 'Project',
        path: '/tmp/project',
        default_branch: 'main',
        added_at: 1,
        order: 1,
        auto_fix_settings: null,
      },
    ]
    renderPane()

    expect(
      screen.getByRole('button', { name: 'Choose planning backend and model' })
    ).toHaveTextContent('Codex')
  })

  it('saves the efforts and the daily limit, and shows a blank for no limit', async () => {
    const user = userEvent.setup()
    projectsMock = [project({ auto_yolo_enabled: true })]
    renderPane()

    const daily = screen.getByLabelText('Issues per day')
    expect(daily).toHaveValue(null)
    await user.type(daily, '4')
    await user.click(
      screen.getByRole('combobox', { name: 'Choose Full access effort' })
    )
    await user.click(await screen.findByRole('option', { name: 'High' }))

    expect(mutateMock).toHaveBeenLastCalledWith({
      projectId: 'project-id',
      autoFixSettings: expect.objectContaining({
        max_issues_per_day: 4,
        yolo_effort: 'high',
        planning_effort: null,
      }),
    })
  })

  it('remaps a saved Claude backend when Claude is not installed', () => {
    installedBackendsMock = ['codex', 'cursor']
    projectsMock = [
      project({
        planning_backend: 'claude',
        yolo_backend: 'claude',
        auto_yolo_enabled: true,
      }),
    ]
    renderPane()

    expect(
      screen.getByRole('button', { name: 'Choose planning backend and model' })
    ).toHaveTextContent('Codex')
    expect(
      screen.getByRole('button', {
        name: 'Choose Full access backend and model',
      })
    ).toHaveTextContent('Codex')
  })

  it('only offers installed backends for planning and yolo execution', async () => {
    const user = userEvent.setup()
    projectsMock = [project({ auto_yolo_enabled: true })]
    renderPane()

    const expectedBackends = ['Claude', 'Codex', 'Cursor']
    const hiddenBackends = [
      'OpenCode',
      'PI',
      'Command Code',
      'Grok',
      'Kimi Code',
    ]

    await user.click(
      screen.getByRole('button', { name: 'Choose planning backend and model' })
    )
    const planningTabs = screen.getByRole('tablist')
    for (const backend of expectedBackends) {
      expect(
        within(planningTabs).getByRole('tab', { name: backend })
      ).toBeInTheDocument()
    }
    for (const backend of hiddenBackends) {
      expect(
        within(planningTabs).queryByRole('tab', { name: backend })
      ).not.toBeInTheDocument()
    }
    await user.keyboard('{Escape}')

    await user.click(
      screen.getByRole('button', {
        name: 'Choose Full access backend and model',
      })
    )
    const yoloTabs = screen.getByRole('tablist')
    for (const backend of expectedBackends) {
      expect(
        within(yoloTabs).getByRole('tab', { name: backend })
      ).toBeInTheDocument()
    }
    for (const backend of hiddenBackends) {
      expect(
        within(yoloTabs).queryByRole('tab', { name: backend })
      ).not.toBeInTheDocument()
    }
  })

  it('keeps saving null model settings from backend default selections', async () => {
    const user = userEvent.setup()
    projectsMock = [
      project({
        planning_model: null,
        yolo_model: null,
        auto_yolo_enabled: true,
      }),
    ]
    renderPane()

    await user.click(
      screen.getByRole('button', { name: 'Choose planning backend and model' })
    )
    await user.click(await screen.findByRole('tab', { name: 'Codex' }))
    await user.click(await screen.findByText('Backend default'))

    await user.click(
      screen.getByRole('button', {
        name: 'Choose Full access backend and model',
      })
    )
    await user.click(await screen.findByRole('tab', { name: 'Cursor' }))
    await user.click(await screen.findByText('Backend default'))

    expect(mutateMock).toHaveBeenLastCalledWith({
      projectId: 'project-id',
      autoFixSettings: expect.objectContaining({
        planning_backend: 'codex',
        planning_model: null,
        yolo_backend: 'cursor',
        yolo_model: null,
      }),
    })
  })

  it('trims model strings and saves blank models as null', async () => {
    const user = userEvent.setup()
    projectsMock = [
      project({
        planning_model: '  haiku  ',
        yolo_model: '   ',
      }),
    ]
    renderPane()

    const interval = screen.getByLabelText('Scan interval')
    await user.clear(interval)
    await user.type(interval, '31{Enter}')

    expect(mutateMock).toHaveBeenLastCalledWith({
      projectId: 'project-id',
      autoFixSettings: expect.objectContaining({
        interval_minutes: 31,
        planning_model: 'haiku',
        yolo_model: null,
      }),
    })
  })

  it('shows custom Claude providers for planning and Full access', async () => {
    const user = userEvent.setup()
    preferencesMock.custom_cli_profiles = [
      {
        name: 'MiniMax',
        settings_json: JSON.stringify({
          env: {
            ANTHROPIC_MODEL: 'MiniMax-M2.5',
            ANTHROPIC_DEFAULT_OPUS_MODEL: 'MiniMax-M2.5',
            ANTHROPIC_DEFAULT_SONNET_MODEL: 'MiniMax-M2.5',
            ANTHROPIC_DEFAULT_HAIKU_MODEL: 'MiniMax-M2.5',
          },
        }),
      },
    ]
    projectsMock = [
      project({
        auto_yolo_enabled: true,
        planning_provider: null,
        yolo_provider: null,
      }),
    ]
    renderPane()

    expect(
      screen.getByRole('combobox', { name: 'Choose planning provider' })
    ).toBeInTheDocument()
    expect(
      screen.getByRole('combobox', { name: 'Choose Full access provider' })
    ).toBeInTheDocument()

    await user.click(
      screen.getByRole('combobox', { name: 'Choose planning provider' })
    )
    await user.click(await screen.findByRole('option', { name: 'MiniMax' }))

    const interval = screen.getByLabelText('Scan interval')
    await user.clear(interval)
    await user.type(interval, '32{Enter}')

    expect(mutateMock).toHaveBeenLastCalledWith({
      projectId: 'project-id',
      autoFixSettings: expect.objectContaining({
        planning_provider: 'MiniMax',
        planning_backend: 'claude',
      }),
    })
  })

  it('clears providers when switching away from Claude', async () => {
    const user = userEvent.setup()
    preferencesMock.custom_cli_profiles = [
      {
        name: 'OpenRouter',
        settings_json: '{}',
      },
    ]
    projectsMock = [
      project({
        planning_provider: 'OpenRouter',
        planning_model: 'opus',
        auto_yolo_enabled: true,
      }),
    ]
    renderPane()

    expect(
      screen.getByRole('button', { name: 'Choose planning backend and model' })
    ).toHaveTextContent('OpenRouter')

    await user.click(
      screen.getByRole('button', { name: 'Choose planning backend and model' })
    )
    await user.click(await screen.findByRole('tab', { name: 'Codex' }))
    await user.click(await screen.findByText('Backend default'))

    expect(mutateMock).toHaveBeenLastCalledWith({
      projectId: 'project-id',
      autoFixSettings: expect.objectContaining({
        planning_backend: 'codex',
        planning_provider: null,
        planning_model: null,
      }),
    })
  })
})

describe('normalizeAutoFixProvider', () => {
  it('keeps named Claude profiles and drops sentinels/non-Claude', () => {
    expect(normalizeAutoFixProvider('claude', 'MiniMax')).toBe('MiniMax')
    expect(normalizeAutoFixProvider('claude', '__anthropic__')).toBeNull()
    expect(normalizeAutoFixProvider('claude', 'anthropic')).toBeNull()
    expect(normalizeAutoFixProvider('claude', '  ')).toBeNull()
    expect(normalizeAutoFixProvider('codex', 'MiniMax')).toBeNull()
  })
})
