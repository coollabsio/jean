import { describe, it, expect, vi, beforeEach } from 'vitest'
import {
  act,
  render,
  renderHook,
  screen,
  waitFor,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createElement } from 'react'
import {
  usePreferences,
  usePatchPreferences,
  useSavePreferences,
  preferencesQueryKeys,
  applyOneShotKeybindingMigrations,
  loadPreferencesForServer,
} from './preferences'
import { AppearancePane } from '@/components/preferences/panes/AppearancePane'
import type { AppPreferences } from '@/types/preferences'
import {
  FONT_SIZE_DEFAULT,
  ZOOM_LEVEL_DEFAULT,
  codexDefaultModelOptions,
  CODEX_DEFAULT_MAGIC_PROMPT_MODELS,
  CODEX_FAST_DEFAULT_MAGIC_PROMPT_MODELS,
  CODEX_56_LUNA_DEFAULT_MAGIC_PROMPT_MODELS,
  CODEX_56_LUNA_FAST_DEFAULT_MAGIC_PROMPT_MODELS,
  CODEX_56_SOL_DEFAULT_MAGIC_PROMPT_MODELS,
  CODEX_56_SOL_FAST_DEFAULT_MAGIC_PROMPT_MODELS,
  CODEX_56_TERRA_DEFAULT_MAGIC_PROMPT_MODELS,
  CODEX_56_TERRA_FAST_DEFAULT_MAGIC_PROMPT_MODELS,
  DEFAULT_GLOBAL_SYSTEM_PROMPT,
  DEFAULT_MAGIC_PROMPTS,
  DEFAULT_MAGIC_PROMPT_MODELS,
  DEFAULT_MAGIC_PROMPT_PROVIDERS,
  DEFAULT_MAGIC_PROMPT_BACKENDS,
  DEFAULT_MAGIC_PROMPT_EFFORTS,
  DEFAULT_MAGIC_PROMPT_MODES,
  modelOptions,
  normalizeClaudeModel,
  normalizeCodexModel,
  defaultPreferences,
} from '@/types/preferences'
import { DEFAULT_KEYBINDINGS } from '@/types/keybindings'
import {
  clearClientPreferencesForTests,
  updateClientPreferences,
} from '@/lib/client-preferences'
import { LOCAL_SERVER_ID } from '@/types/server-resource'
import { SettingsTargetProvider } from '@/lib/settings-target'
import { installNativeBridge } from '@/test/native-bridge'

vi.mock('@/lib/transport', () => ({
  invoke: vi.fn(),
  invokeForServer: vi.fn(),
}))

vi.mock('@/lib/platform', () => ({
  isClientMacOS: true,
  isMacOS: true,
  isWindows: false,
  isLinux: false,
  getServerPlatform: vi.fn(() => 'mac'),
  isServerWindows: vi.fn(() => false),
  getModifierSymbol: vi.fn(() => '⌘'),
  getFileManagerName: vi.fn(() => 'Finder'),
  openExternal: vi.fn(),
  preOpenWindow: vi.fn(() => null),
}))

vi.mock('@/hooks/use-theme', () => ({
  useTheme: () => ({
    theme: 'system',
    setTheme: vi.fn(),
  }),
}))

vi.mock('sonner', () => ({
  toast: {
    success: vi.fn(),
    error: vi.fn(),
  },
}))

vi.mock('@/lib/logger', () => ({
  logger: {
    debug: vi.fn(),
    info: vi.fn(),
    warn: vi.fn(),
    error: vi.fn(),
  },
}))

const createTestQueryClient = () =>
  new QueryClient({
    defaultOptions: {
      queries: {
        retry: false,
      },
    },
  })

const createWrapper = (queryClient: QueryClient) => {
  const Wrapper = ({ children }: { children: React.ReactNode }) =>
    createElement(QueryClientProvider, { client: queryClient }, children)
  Wrapper.displayName = 'TestQueryClientWrapper'
  return Wrapper
}

const createServerWrapper = (queryClient: QueryClient, serverId: string) => {
  const Wrapper = ({ children }: { children: React.ReactNode }) =>
    createElement(
      QueryClientProvider,
      { client: queryClient },
      createElement(SettingsTargetProvider, { serverId }, children)
    )
  Wrapper.displayName = 'TestServerQueryClientWrapper'
  return Wrapper
}

describe('model option helpers', () => {
  it('syncs desktop and mobile zoom by default', () => {
    expect(defaultPreferences.zoom_level).toBe(ZOOM_LEVEL_DEFAULT)
    expect(defaultPreferences.mobile_zoom_level).toBe(ZOOM_LEVEL_DEFAULT)
    expect(defaultPreferences.sync_zoom_levels).toBe(true)
  })

  it('offers Claude 1M variants alongside standard context models', () => {
    expect(modelOptions.map(option => option.value)).toEqual([
      'claude-opus-5-6',
      'claude-sonnet-5-6',
      'claude-opus-5-5',
      'claude-sonnet-5-5',
      'claude-haiku-5-5',
      'claude-fable-5-2',
      'claude-fable-5-1',
      'claude-fable-5',
      'claude-opus-5',
      'claude-sonnet-5',
      'claude-opus-4-8[1m]',
      'claude-opus-4-8',
      'claude-opus-4-7[1m]',
      'claude-opus-4-7',
      'claude-opus-4-6[1m]',
      'claude-sonnet-4-6[1m]',
      'claude-opus-4-6',
      'claude-sonnet-4-6',
      'claude-opus-4-5-20251101',
      'claude-haiku-4-5',
      'haiku',
    ])
    expect(normalizeClaudeModel('claude-fable-5-1')).toBe('claude-fable-5-1')
    expect(normalizeClaudeModel('sonnet')).toBe('claude-sonnet-5')
    expect(normalizeClaudeModel('claude-fable-5')).toBe('claude-fable-5')
    expect(normalizeClaudeModel('claude-opus-5-5')).toBe('claude-opus-5-5')
    expect(normalizeClaudeModel('claude-opus-5')).toBe('claude-opus-5')
    expect(normalizeClaudeModel('claude-sonnet-5-5')).toBe('claude-sonnet-5-5')
    expect(normalizeClaudeModel('claude-sonnet-5')).toBe('claude-sonnet-5')
    expect(normalizeClaudeModel('claude-haiku-5-5')).toBe('claude-haiku-5-5')
    expect(normalizeClaudeModel('claude-opus-4-8')).toBe('claude-opus-4-8')
    expect(normalizeClaudeModel('claude-opus-4-7')).toBe('claude-opus-4-7')
    expect(normalizeClaudeModel('claude-opus-4-6')).toBe('claude-opus-4-6')
    expect(normalizeClaudeModel('claude-sonnet-4-6')).toBe('claude-sonnet-4-6')
    expect(normalizeClaudeModel('claude-haiku-4-5')).toBe('claude-haiku-4-5')
    // Unknown-but-plausible Claude ids pass through (no silent upgrade)
    expect(normalizeClaudeModel('claude-haiku-9-9')).toBe('claude-haiku-9-9')
    expect(normalizeClaudeModel('claude-opus-6[1m]')).toBe('claude-opus-6[1m]')
    // Only empty/invalid values fall back to the default
    expect(normalizeClaudeModel('')).toBe('claude-opus-5-5')
    expect(normalizeClaudeModel('gpt-5.5')).toBe('claude-opus-5-5')
    expect(normalizeClaudeModel('claude-')).toBe('claude-opus-5-5')
    expect(normalizeClaudeModel('toString')).toBe('claude-opus-5-5')
    // Custom CLI providers keep Claude Code aliases for ANTHROPIC_DEFAULT_* routing
    expect(
      normalizeClaudeModel('sonnet', { preserveProviderAliases: true })
    ).toBe('sonnet')
    expect(
      normalizeClaudeModel('opus', { preserveProviderAliases: true })
    ).toBe('opus')
    expect(
      normalizeClaudeModel('haiku', { preserveProviderAliases: true })
    ).toBe('haiku')
  })

  it('offers GPT 6 and GPT 5.6 variants in Codex selectors', () => {
    const values = codexDefaultModelOptions.map(option => option.value)
    expect(values.slice(0, 19)).toEqual([
      'gpt-6.3-astra',
      'gpt-6.3-astra-fast',
      'gpt-6.2-sol',
      'gpt-6.2-sol-fast',
      'gpt-6.2-astra',
      'gpt-6.2-astra-fast',
      'gpt-6.1-sol',
      'gpt-6.1-sol-fast',
      'gpt-6.1-terra',
      'gpt-6.1-terra-fast',
      'gpt-6-astra',
      'gpt-6-sol',
      'gpt-6-luna',
      'gpt-6-astra-fast',
      'gpt-6-sol-fast',
      'gpt-6-luna-fast',
      'gpt-5.6-sol',
      'gpt-5.6-terra',
      'gpt-5.6-luna',
    ])
    expect(values).not.toContain('gpt-5.6')
    expect(normalizeCodexModel('')).toBe('gpt-6.3-astra')
    expect(normalizeCodexModel('not-a-model')).toBe('gpt-6.3-astra')
    expect(normalizeCodexModel('gpt-6.1-sol')).toBe('gpt-6.1-sol')
    expect(normalizeCodexModel('gpt-6.1-sol-fast')).toBe('gpt-6.1-sol-fast')
    expect(normalizeCodexModel('gpt-6.1-terra')).toBe('gpt-6.1-terra')
    expect(normalizeCodexModel('gpt-6.2-sol')).toBe('gpt-6.2-sol')
    expect(normalizeCodexModel('gpt-6.2-astra-fast')).toBe('gpt-6.2-astra-fast')
    expect(normalizeCodexModel('gpt-6.3-astra-fast')).toBe('gpt-6.3-astra-fast')
    expect(normalizeCodexModel('gpt-6.1-terra-fast')).toBe('gpt-6.1-terra-fast')
    expect(normalizeCodexModel('gpt-6-astra')).toBe('gpt-6-astra')
    expect(normalizeCodexModel('gpt-6-sol')).toBe('gpt-6-sol')
    expect(normalizeCodexModel('gpt-6-luna')).toBe('gpt-6-luna')
    expect(normalizeCodexModel('gpt-5.6-sol')).toBe('gpt-5.6-sol')
    expect(normalizeCodexModel('gpt-5.6-terra')).toBe('gpt-5.6-terra')
    expect(normalizeCodexModel('gpt-5.6-luna')).toBe('gpt-5.6-luna')
    expect(normalizeCodexModel('gpt-5.6')).toBe('gpt-5.6-sol')
    expect(normalizeCodexModel('gpt-5-6-sol')).toBe('gpt-5.6-sol')
  })

  it('offers Codex fast modes for default selectors', () => {
    const values = codexDefaultModelOptions.map(option => option.value)
    expect(values).toContain('gpt-6-astra-fast')
    expect(values).toContain('gpt-6-sol-fast')
    expect(values).toContain('gpt-6-luna-fast')
    expect(values).toContain('gpt-5.6-sol-fast')
    expect(values).toContain('gpt-5.6-terra-fast')
    expect(values).toContain('gpt-5.6-luna-fast')
    expect(values).toContain('gpt-5.5-fast')
    expect(values).toContain('gpt-5.4-fast')
    expect(values).toContain('gpt-5.4-mini-fast')
    expect(normalizeCodexModel('gpt-5.6-sol-fast')).toBe('gpt-5.6-sol-fast')
    expect(normalizeCodexModel('gpt-6-sol-fast')).toBe('gpt-6-sol-fast')
    expect(normalizeCodexModel('gpt-5.6-fast')).toBe('gpt-5.6-sol-fast')
    expect(normalizeCodexModel('gpt-5-6-sol-fast')).toBe('gpt-5.6-sol-fast')
    expect(normalizeCodexModel('gpt-5.5-fast')).toBe('gpt-5.5-fast')
  })

  it('uses GPT 6.3 Astra for Codex magic presets', () => {
    expect(new Set(Object.values(CODEX_DEFAULT_MAGIC_PROMPT_MODELS))).toEqual(
      new Set(['gpt-6.3-astra'])
    )
    expect(
      new Set(Object.values(CODEX_FAST_DEFAULT_MAGIC_PROMPT_MODELS))
    ).toEqual(new Set(['gpt-6.3-astra-fast']))
  })

  it('provides standard and fast GPT 5.6 magic presets for every variant', () => {
    expect(
      new Set(Object.values(CODEX_56_SOL_DEFAULT_MAGIC_PROMPT_MODELS))
    ).toEqual(new Set(['gpt-5.6-sol']))
    expect(
      new Set(Object.values(CODEX_56_SOL_FAST_DEFAULT_MAGIC_PROMPT_MODELS))
    ).toEqual(new Set(['gpt-5.6-sol-fast']))
    expect(
      new Set(Object.values(CODEX_56_LUNA_DEFAULT_MAGIC_PROMPT_MODELS))
    ).toEqual(new Set(['gpt-5.6-luna']))
    expect(
      new Set(Object.values(CODEX_56_LUNA_FAST_DEFAULT_MAGIC_PROMPT_MODELS))
    ).toEqual(new Set(['gpt-5.6-luna-fast']))
    expect(
      new Set(Object.values(CODEX_56_TERRA_DEFAULT_MAGIC_PROMPT_MODELS))
    ).toEqual(new Set(['gpt-5.6-terra']))
    expect(
      new Set(Object.values(CODEX_56_TERRA_FAST_DEFAULT_MAGIC_PROMPT_MODELS))
    ).toEqual(new Set(['gpt-5.6-terra-fast']))
  })

  it('documents Codex plan mode uses proposed_plan and no file writes', () => {
    expect(DEFAULT_GLOBAL_SYSTEM_PROMPT).toContain(
      'backend-native interactive question UI'
    )
    expect(DEFAULT_GLOBAL_SYSTEM_PROMPT).toContain('Codex request_user_input')
    expect(DEFAULT_GLOBAL_SYSTEM_PROMPT).toContain(
      'when the current execution mode is plan: do not write plan files or code'
    )
    expect(DEFAULT_GLOBAL_SYSTEM_PROMPT).toContain('<proposed_plan>')
    expect(DEFAULT_GLOBAL_SYSTEM_PROMPT).toContain(
      'Every Codex response that contains or revises a plan while the current execution mode is plan'
    )
    expect(DEFAULT_GLOBAL_SYSTEM_PROMPT).toContain('Jean Worktree Policy')
    expect(DEFAULT_GLOBAL_SYSTEM_PROMPT).toContain(
      'Do NOT create git worktrees manually'
    )
    expect(DEFAULT_GLOBAL_SYSTEM_PROMPT).toContain('Jean MCP/tools')
    expect(DEFAULT_GLOBAL_SYSTEM_PROMPT).toContain('Jean Run Environment')
    expect(DEFAULT_GLOBAL_SYSTEM_PROMPT).toContain('get_run_environments')
    expect(DEFAULT_GLOBAL_SYSTEM_PROMPT).toContain(
      'test against its `url`, port, and startup command'
    )
    expect(DEFAULT_GLOBAL_SYSTEM_PROMPT).toContain('start_run_environment')
    expect(DEFAULT_GLOBAL_SYSTEM_PROMPT).toContain(
      'no other browser tool is available, use the Agent Browser'
    )
    expect(DEFAULT_GLOBAL_SYSTEM_PROMPT).toContain(
      'VERY IMPORTANT: Keep Code Simple'
    )
    expect(DEFAULT_GLOBAL_SYSTEM_PROMPT).toContain(
      'Always implement the simplest maintainable solution'
    )
    expect(DEFAULT_GLOBAL_SYSTEM_PROMPT).not.toContain('Clickable References')
    expect(DEFAULT_GLOBAL_SYSTEM_PROMPT).toContain(
      "At the start of a new task, replace '.ai/todo.md' instead of appending to it"
    )
    expect(DEFAULT_GLOBAL_SYSTEM_PROMPT).toContain(
      "Only update '.ai/lessons.md' for general, project-wide learning"
    )
    expect(DEFAULT_GLOBAL_SYSTEM_PROMPT).toContain(
      'Do not add feature-specific, bug-fix-specific, or small/local lessons'
    )
    expect(DEFAULT_GLOBAL_SYSTEM_PROMPT).toContain(
      'Remove narrow or specific entries when you detect them'
    )
    expect(DEFAULT_GLOBAL_SYSTEM_PROMPT).not.toContain(
      'After ANY correction from the user'
    )
    expect(DEFAULT_GLOBAL_SYSTEM_PROMPT).not.toContain('Subagent Strategy')
    expect(DEFAULT_GLOBAL_SYSTEM_PROMPT).toContain(
      '### 3. Self-Improvement Loop'
    )
  })

  it('does not require GitHub discovery in every chat', () => {
    expect(DEFAULT_GLOBAL_SYSTEM_PROMPT).not.toContain(
      'GitHub Issue and Discussion Discovery'
    )
  })
})

describe('applyOneShotKeybindingMigrations', () => {
  it('rewrites only the old Full access default', () => {
    const result = applyOneShotKeybindingMigrations(
      {
        ...DEFAULT_KEYBINDINGS,
        approve_plan_yolo: 'mod+y',
        toggle_zen_mode: 'mod+alt+z',
      },
      []
    )

    expect(result.keybindings.approve_plan_yolo).toBe('mod+shift+alt+y')
    expect(result.keybindings.toggle_zen_mode).toBe('mod+alt+z')
    expect(result.persist).toBe(true)
  })

  it('keeps mod+y after the migration id is recorded', () => {
    const result = applyOneShotKeybindingMigrations(
      {
        ...DEFAULT_KEYBINDINGS,
        approve_plan_yolo: 'mod+y',
      },
      ['approve_plan_yolo_mod_y']
    )

    expect(result.keybindings.approve_plan_yolo).toBe('mod+y')
    expect(result.persist).toBe(false)
  })
})

describe('preferences service', () => {
  let queryClient: QueryClient

  beforeEach(() => {
    clearClientPreferencesForTests()
    queryClient = createTestQueryClient()
    vi.clearAllMocks()
    installNativeBridge()
    Object.defineProperty(globalThis, 'ResizeObserver', {
      value: class ResizeObserver {
        observe = vi.fn()
        unobserve = vi.fn()
        disconnect = vi.fn()
      },
      configurable: true,
    })
  })

  describe('usePatchPreferences', () => {
    it('updates cached client preferences before startup effects can reopen UI', () => {
      queryClient.setQueryData(preferencesQueryKeys.preferences(), {
        ...defaultPreferences,
        has_seen_feature_tour: false,
      })
      const { result } = renderHook(() => usePatchPreferences(), {
        wrapper: createWrapper(queryClient),
      })

      act(() => {
        result.current.mutate({ has_seen_feature_tour: true })
      })

      expect(
        queryClient.getQueryData<AppPreferences>(
          preferencesQueryKeys.preferences()
        )?.has_seen_feature_tour
      ).toBe(true)
    })

    it('patches server-owned settings on the selected remote server', async () => {
      const { invokeForServer } = await import('@/lib/transport')
      vi.mocked(invokeForServer)
        .mockResolvedValueOnce({
          schemaVersion: 1,
          revision: 'revision-1',
          preferences: {},
        })
        .mockResolvedValueOnce({
          schemaVersion: 1,
          revision: 'revision-2',
          preferences: { default_backend: 'codex' },
        })
      const { result } = renderHook(() => usePatchPreferences(), {
        wrapper: createServerWrapper(queryClient, 'dev-server'),
      })

      act(() => result.current.mutate({ default_backend: 'codex' }))

      await waitFor(() => expect(result.current.isSuccess).toBe(true))
      expect(invokeForServer).toHaveBeenNthCalledWith(
        1,
        'dev-server',
        'get_server_preferences'
      )
      expect(invokeForServer).toHaveBeenNthCalledWith(
        2,
        'dev-server',
        'update_server_preferences',
        {
          patch: { default_backend: 'codex' },
          expectedRevision: 'revision-1',
        }
      )
    })

    it('updates cached server defaults before the remote save completes', () => {
      const remoteKey = preferencesQueryKeys.preferences('dev-server')
      queryClient.setQueryData(remoteKey, {
        ...defaultPreferences,
        default_backend: 'claude',
        default_execution_mode: 'plan',
      })
      const { result } = renderHook(() => usePatchPreferences(), {
        wrapper: createServerWrapper(queryClient, 'dev-server'),
      })

      act(() => {
        result.current.mutate({
          default_backend: 'codex',
          default_execution_mode: 'yolo',
          build_backend: 'opencode',
          yolo_backend: 'cursor',
        })
      })

      expect(queryClient.getQueryData<AppPreferences>(remoteKey)).toMatchObject(
        {
          default_backend: 'codex',
          default_execution_mode: 'yolo',
          build_backend: 'opencode',
          yolo_backend: 'cursor',
        }
      )
    })
  })

  describe('preferencesQueryKeys', () => {
    it('returns correct all key', () => {
      expect(preferencesQueryKeys.all).toEqual(['preferences'])
    })

    it('returns correct preferences key', () => {
      expect(preferencesQueryKeys.preferences()).toEqual(['preferences'])
    })
  })

  describe('usePreferences', () => {
    it('loads settings from the selected remote server', async () => {
      const { invokeForServer } = await import('@/lib/transport')
      vi.mocked(invokeForServer).mockResolvedValueOnce({
        schemaVersion: 1,
        revision: 'revision-1',
        preferences: { selected_model: 'haiku' },
      })

      const { result } = renderHook(() => usePreferences(), {
        wrapper: createServerWrapper(queryClient, 'dev-server'),
      })

      await waitFor(() => expect(result.current.isSuccess).toBe(true))
      expect(result.current.data?.selected_model).toBe('haiku')
      expect(invokeForServer).toHaveBeenCalledWith(
        'dev-server',
        'get_server_preferences'
      )
    })

    it('defaults the Gitea CLI source to Jean-managed when a server omits it', async () => {
      const { invokeForServer } = await import('@/lib/transport')
      vi.mocked(invokeForServer).mockResolvedValueOnce({
        schemaVersion: 1,
        revision: 'revision-1',
        preferences: { glab_cli_source: 'path' },
      })

      const { result } = renderHook(() => usePreferences(), {
        wrapper: createServerWrapper(queryClient, 'dev-server'),
      })

      await waitFor(() => expect(result.current.isSuccess).toBe(true))
      expect(result.current.data?.tea_cli_source).toBe('jean')
      expect(result.current.data?.glab_cli_source).toBe('path')
    })

    it('uses the attached server browser hostname', async () => {
      const { invokeForServer } = await import('@/lib/transport')
      vi.mocked(invokeForServer).mockResolvedValueOnce({
        schemaVersion: 1,
        revision: 'revision-1',
        preferences: { browser_default_host: 'dev.example.com' },
      })

      const { result } = renderHook(() => usePreferences(), {
        wrapper: createServerWrapper(queryClient, 'dev-server'),
      })

      await waitFor(() => expect(result.current.isSuccess).toBe(true))
      expect(result.current.data?.browser_default_host).toBe('dev.example.com')
      expect(result.current.data?.jean_mcp_enabled).toBe(true)
    })

    it('loads preferences from backend', async () => {
      const { invoke } = await import('@/lib/transport')
      const mockPreferences: AppPreferences = {
        theme: 'dark',
        selected_model: 'opus',
        thinking_level: 'off',
        terminal: 'terminal',
        editor: 'vscode',
        open_in: 'editor',
        auto_branch_naming: true,
        branch_naming_model: 'haiku',
        auto_session_naming: true,
        session_naming_model: 'haiku',
        ui_font_size: FONT_SIZE_DEFAULT,
        chat_font_size: FONT_SIZE_DEFAULT,
        ui_font: 'geist',
        chat_font: 'geist',
        keybindings: DEFAULT_KEYBINDINGS,
        syntax_theme_dark: 'vitesse-black',
        syntax_theme_light: 'github-light',
        magic_prompts: DEFAULT_MAGIC_PROMPTS,
        magic_prompt_models: DEFAULT_MAGIC_PROMPT_MODELS,
        magic_prompt_providers: DEFAULT_MAGIC_PROMPT_PROVIDERS,
        magic_prompt_backends: DEFAULT_MAGIC_PROMPT_BACKENDS,
        magic_prompt_efforts: DEFAULT_MAGIC_PROMPT_EFFORTS,
        magic_prompt_modes: DEFAULT_MAGIC_PROMPT_MODES,
        file_edit_mode: 'external',
        ai_language: '',
        waiting_sound: 'none',
        review_sound: 'none',
        web_access_sounds_enabled: true,
        desktop_notifications_enabled: true,
        push_hide_session_names: false,
        push_muted_kinds: [],
        push_away_minutes: 1,
        http_server_enabled: false,
        http_server_port: 3456,
        http_server_token: null,
        http_server_bind_host: null,
        http_server_auto_start: false,
        http_server_localhost_only: true,
        http_server_token_exposure_checked: false,
        http_server_token_exposed: false,
        http_server_token_required: true,
        debug_mode_enabled: false,

        default_effort_level: 'high',
        default_enabled_mcp_servers: [],
        known_mcp_servers: [],
        has_seen_feature_tour: false,
        has_seen_jean_config_wizard: false,
        has_seen_jean_mcp_intro: false,
        show_full_file_path: false,
        spellcheck_enabled: true,
        chrome_enabled: true,
        zoom_level: 100,
        custom_cli_profiles: [],
        default_provider: null,
        custom_codex_providers: [],
        default_codex_provider: null,
        custom_pi_providers: [],
        favorite_models: [],
        fast_mode_models: [],

        auto_pull_base_branch: true,
        default_execution_mode: 'plan',
        default_backend: 'claude',
        disabled_backends: [],
        default_new_session_kind: 'chat',
        selected_codex_model: 'gpt-5.5',
        selected_opencode_model: 'opencode/gpt-5.5',
        selected_cursor_model: 'cursor/auto',
        selected_pi_model: 'pi/sonnet',
        selected_grok_model: 'grok/grok-4.5',
        default_codex_reasoning_effort: 'high',
        default_codex_model_verbosity: 'medium',
        default_grok_reasoning_effort: 'high',
        codex_goal_execution_mode: 'build',
        codex_auto_steer_enabled: true,
        opencode_auto_steer_enabled: true,
        pi_auto_steer_enabled: true,
        pi_agent_owns_policy: false,
        claude_auto_steer_enabled: true,
        cli_extra_args: {},
        claude_auto_compact_window: null,
        codex_auto_compact_token_limit: null,
        codex_max_agent_threads: 3,
        claude_max_concurrent_subagents: null,
        copilot_max_concurrent_subagents: null,
        opencode_auto_compact: null,
        pi_auto_compact: null,
        grok_auto_steer_enabled: true,
        build_model: null,
        yolo_model: null,
        build_backend: null,
        yolo_backend: null,
        build_thinking_level: null,
        yolo_thinking_level: null,
        build_effort_level: null,
        yolo_effort_level: null,
        linear_api_key: null,
        magic_models_auto_initialized: false,
        claude_cli_source: 'jean',
        codex_cli_source: 'jean',
        opencode_cli_source: 'jean',
        grok_cli_source: 'jean',
        gh_cli_source: 'jean',
        glab_cli_source: 'jean',
        tea_cli_source: 'jean',
        wsl_mode_chosen: false,
        wsl_enabled: false,
        wsl_distro: '',
        pi_cli_source: 'jean',
        coderabbit_cli_source: 'jean',
        window_vibrancy: false,
        terminal_background: 'auto',
        terminal_background_custom: null,
        custom_themes: [],
        custom_theme: null,
        auto_update_ai_backends: true,
        jean_mcp_enabled: false,
        jean_mcp_max_depth: 3,
        jean_mcp_rate_limit_per_minute: 20,
        commandcode_max_turns: 30,
        agent_browser_enabled: false,
      }
      vi.mocked(invoke).mockResolvedValueOnce(mockPreferences)

      const { result } = renderHook(() => usePreferences(), {
        wrapper: createWrapper(queryClient),
      })

      await waitFor(() => expect(result.current.isSuccess).toBe(true))

      expect(invoke).toHaveBeenCalledWith('load_preferences')
      expect(result.current.data?.theme).toBe('dark')
      expect(result.current.data?.jean_mcp_enabled).toBe(false)
    })

    it('returns defaults outside the native app', async () => {
      const { invoke } = await import('@/lib/transport')
      delete (globalThis as { mygo?: unknown }).mygo

      const { result } = renderHook(() => usePreferences(), {
        wrapper: createWrapper(queryClient),
      })

      await waitFor(() => expect(result.current.isSuccess).toBe(true))

      expect(result.current.data?.theme).toBe('dark')
      expect(result.current.data?.selected_model).toBe('claude-opus-5-5')
      expect(result.current.data?.jean_mcp_enabled).toBe(true)
      expect(result.current.data?.browser_default_host).toBeNull()
      expect(invoke).not.toHaveBeenCalled()
    })

    it('reports backend errors instead of overwriting cached preferences', async () => {
      const { invoke } = await import('@/lib/transport')
      vi.mocked(invoke).mockRejectedValueOnce(new Error('File not found'))

      const { result } = renderHook(() => usePreferences(), {
        wrapper: createWrapper(queryClient),
      })

      await waitFor(() => expect(result.current.isError).toBe(true))

      expect(result.current.data).toBeUndefined()
    })

    it('migrates old keybindings to new defaults', async () => {
      const { invoke } = await import('@/lib/transport')
      const prefsWithOldBinding: AppPreferences = {
        theme: 'dark',
        selected_model: 'opus',
        thinking_level: 'off',
        terminal: 'terminal',
        editor: 'vscode',
        open_in: 'editor',
        auto_branch_naming: true,
        branch_naming_model: 'haiku',
        auto_session_naming: true,
        session_naming_model: 'haiku',
        ui_font_size: FONT_SIZE_DEFAULT,
        chat_font_size: FONT_SIZE_DEFAULT,
        ui_font: 'geist',
        chat_font: 'geist',
        keybindings: {
          toggle_left_sidebar: 'mod+1', // Old default
          clear_session_context: 'mod+shift+k', // Old default, now unbound
          toggle_zen_mode: 'mod+alt+z', // Custom binding
        },
        syntax_theme_dark: 'vitesse-black',
        syntax_theme_light: 'github-light',
        magic_prompts: DEFAULT_MAGIC_PROMPTS,
        magic_prompt_models: DEFAULT_MAGIC_PROMPT_MODELS,
        magic_prompt_providers: DEFAULT_MAGIC_PROMPT_PROVIDERS,
        magic_prompt_backends: DEFAULT_MAGIC_PROMPT_BACKENDS,
        magic_prompt_efforts: DEFAULT_MAGIC_PROMPT_EFFORTS,
        magic_prompt_modes: DEFAULT_MAGIC_PROMPT_MODES,
        file_edit_mode: 'external',
        ai_language: '',
        waiting_sound: 'none',
        review_sound: 'none',
        web_access_sounds_enabled: true,
        desktop_notifications_enabled: true,
        push_hide_session_names: false,
        push_muted_kinds: [],
        push_away_minutes: 1,
        http_server_enabled: false,
        http_server_port: 3456,
        http_server_token: null,
        http_server_bind_host: null,
        http_server_auto_start: false,
        http_server_localhost_only: true,
        http_server_token_exposure_checked: false,
        http_server_token_exposed: false,
        http_server_token_required: true,
        debug_mode_enabled: false,

        default_effort_level: 'high',
        default_enabled_mcp_servers: [],
        known_mcp_servers: [],
        has_seen_feature_tour: false,
        has_seen_jean_config_wizard: false,
        has_seen_jean_mcp_intro: false,
        show_full_file_path: false,
        spellcheck_enabled: true,
        chrome_enabled: true,
        zoom_level: 100,
        custom_cli_profiles: [],
        default_provider: null,
        custom_codex_providers: [],
        default_codex_provider: null,
        custom_pi_providers: [],
        favorite_models: [],
        fast_mode_models: [],

        auto_pull_base_branch: true,
        default_execution_mode: 'plan',
        default_backend: 'claude',
        disabled_backends: [],
        default_new_session_kind: 'chat',
        selected_codex_model: 'gpt-5.5',
        selected_opencode_model: 'opencode/gpt-5.5',
        selected_cursor_model: 'cursor/auto',
        selected_pi_model: 'pi/sonnet',
        selected_grok_model: 'grok/grok-4.5',
        default_codex_reasoning_effort: 'high',
        default_codex_model_verbosity: 'medium',
        default_grok_reasoning_effort: 'high',
        codex_goal_execution_mode: 'build',
        codex_auto_steer_enabled: true,
        opencode_auto_steer_enabled: true,
        pi_auto_steer_enabled: true,
        pi_agent_owns_policy: false,
        claude_auto_steer_enabled: true,
        cli_extra_args: {},
        claude_auto_compact_window: null,
        codex_auto_compact_token_limit: null,
        codex_max_agent_threads: 3,
        claude_max_concurrent_subagents: null,
        copilot_max_concurrent_subagents: null,
        opencode_auto_compact: null,
        pi_auto_compact: null,
        grok_auto_steer_enabled: true,
        build_model: null,
        yolo_model: null,
        build_backend: null,
        yolo_backend: null,
        build_thinking_level: null,
        yolo_thinking_level: null,
        build_effort_level: null,
        yolo_effort_level: null,
        linear_api_key: null,
        magic_models_auto_initialized: false,
        claude_cli_source: 'jean',
        codex_cli_source: 'jean',
        opencode_cli_source: 'jean',
        grok_cli_source: 'jean',
        gh_cli_source: 'jean',
        glab_cli_source: 'jean',
        tea_cli_source: 'jean',
        wsl_mode_chosen: false,
        wsl_enabled: false,
        wsl_distro: '',
        pi_cli_source: 'jean',
        coderabbit_cli_source: 'jean',
        window_vibrancy: false,
        terminal_background: 'auto',
        terminal_background_custom: null,
        custom_themes: [],
        custom_theme: null,
        auto_update_ai_backends: true,
        jean_mcp_enabled: false,
        jean_mcp_max_depth: 3,
        jean_mcp_rate_limit_per_minute: 20,
        commandcode_max_turns: 30,
        agent_browser_enabled: false,
      }
      vi.mocked(invoke).mockResolvedValueOnce(prefsWithOldBinding)

      const { result } = renderHook(() => usePreferences(), {
        wrapper: createWrapper(queryClient),
      })

      await waitFor(() => expect(result.current.isSuccess).toBe(true))

      // Should migrate to new default
      expect(result.current.data?.keybindings?.toggle_left_sidebar).toBe(
        'mod+b'
      )
      expect(result.current.data?.keybindings?.clear_session_context).toBe('')
      expect(result.current.data?.keybindings?.toggle_zen_mode).toBe(
        'mod+alt+z'
      )
      expect(result.current.data?.keybindings?.open_quick_menu).toBe(
        DEFAULT_KEYBINDINGS.open_quick_menu
      )
      expect(Object.keys(result.current.data?.keybindings ?? {})).toHaveLength(
        Object.keys(DEFAULT_KEYBINDINGS).length
      )
    })

    it('migrates a stored Full access mod+y once and then keeps an explicit mod+y', async () => {
      const { invoke } = await import('@/lib/transport')
      vi.mocked(invoke).mockResolvedValue({
        keybindings: {
          approve_plan_yolo: 'mod+y',
          toggle_zen_mode: 'mod+alt+z',
        },
      })

      const first = await loadPreferencesForServer(LOCAL_SERVER_ID)
      expect(first.keybindings.approve_plan_yolo).toBe('mod+shift+alt+y')
      expect(first.keybindings.toggle_zen_mode).toBe('mod+alt+z')
      expect(first.applied_keybinding_migrations).toContain(
        'approve_plan_yolo_mod_y'
      )

      updateClientPreferences({
        keybindings: {
          ...first.keybindings,
          approve_plan_yolo: 'mod+y',
        },
      })

      const second = await loadPreferencesForServer(LOCAL_SERVER_ID)
      expect(second.keybindings.approve_plan_yolo).toBe('mod+y')
      expect(second.keybindings.toggle_zen_mode).toBe('mod+alt+z')
    })

    it('leaves a custom Full access chord in place while recording the migration', async () => {
      const { invoke } = await import('@/lib/transport')
      vi.mocked(invoke).mockResolvedValue({
        keybindings: {
          approve_plan_yolo: 'mod+shift+l',
        },
      })

      const loaded = await loadPreferencesForServer(LOCAL_SERVER_ID)
      expect(loaded.keybindings.approve_plan_yolo).toBe('mod+shift+l')
      expect(loaded.applied_keybinding_migrations).toContain(
        'approve_plan_yolo_mod_y'
      )
    })

    it('migrates deprecated Codex fast models to their standard variants', async () => {
      const { invoke } = await import('@/lib/transport')
      const prefsWithDeprecatedFastModel: AppPreferences = {
        theme: 'dark',
        selected_model: 'opus',
        thinking_level: 'off',
        terminal: 'terminal',
        editor: 'vscode',
        open_in: 'editor',
        auto_branch_naming: true,
        branch_naming_model: 'haiku',
        auto_session_naming: true,
        session_naming_model: 'haiku',
        ui_font_size: FONT_SIZE_DEFAULT,
        chat_font_size: FONT_SIZE_DEFAULT,
        ui_font: 'geist',
        chat_font: 'geist',
        keybindings: DEFAULT_KEYBINDINGS,
        syntax_theme_dark: 'vitesse-black',
        syntax_theme_light: 'github-light',
        magic_prompts: DEFAULT_MAGIC_PROMPTS,
        magic_prompt_models: DEFAULT_MAGIC_PROMPT_MODELS,
        magic_prompt_providers: DEFAULT_MAGIC_PROMPT_PROVIDERS,
        magic_prompt_backends: DEFAULT_MAGIC_PROMPT_BACKENDS,
        magic_prompt_efforts: DEFAULT_MAGIC_PROMPT_EFFORTS,
        magic_prompt_modes: DEFAULT_MAGIC_PROMPT_MODES,
        file_edit_mode: 'external',
        ai_language: '',
        waiting_sound: 'none',
        review_sound: 'none',
        web_access_sounds_enabled: true,
        desktop_notifications_enabled: true,
        push_hide_session_names: false,
        push_muted_kinds: [],
        push_away_minutes: 1,
        http_server_enabled: false,
        http_server_port: 3456,
        http_server_token: null,
        http_server_bind_host: null,
        http_server_auto_start: false,
        http_server_localhost_only: true,
        http_server_token_exposure_checked: false,
        http_server_token_exposed: false,
        http_server_token_required: true,
        debug_mode_enabled: false,

        default_effort_level: 'high',
        default_enabled_mcp_servers: [],
        known_mcp_servers: [],
        has_seen_feature_tour: false,
        has_seen_jean_config_wizard: false,
        has_seen_jean_mcp_intro: false,
        show_full_file_path: false,
        spellcheck_enabled: true,
        chrome_enabled: true,
        zoom_level: 100,
        custom_cli_profiles: [],
        default_provider: null,
        custom_codex_providers: [],
        default_codex_provider: null,
        custom_pi_providers: [],
        favorite_models: [],
        fast_mode_models: [],

        auto_pull_base_branch: true,
        default_execution_mode: 'plan',
        default_backend: 'claude',
        disabled_backends: [],
        default_new_session_kind: 'chat',
        selected_codex_model:
          'gpt-5.3-fast' as AppPreferences['selected_codex_model'],
        selected_opencode_model: 'opencode/gpt-5.5',
        selected_cursor_model: 'cursor/auto',
        selected_pi_model: 'pi/sonnet',
        selected_grok_model: 'grok/grok-4.5',
        default_codex_reasoning_effort: 'high',
        default_codex_model_verbosity: 'medium',
        default_grok_reasoning_effort: 'high',
        codex_goal_execution_mode: 'build',
        codex_auto_steer_enabled: true,
        opencode_auto_steer_enabled: true,
        pi_auto_steer_enabled: true,
        pi_agent_owns_policy: false,
        claude_auto_steer_enabled: true,
        cli_extra_args: {},
        claude_auto_compact_window: null,
        codex_auto_compact_token_limit: null,
        codex_max_agent_threads: 3,
        claude_max_concurrent_subagents: null,
        copilot_max_concurrent_subagents: null,
        opencode_auto_compact: null,
        pi_auto_compact: null,
        grok_auto_steer_enabled: true,
        build_model: null,
        yolo_model: null,
        build_backend: null,
        yolo_backend: null,
        build_thinking_level: null,
        yolo_thinking_level: null,
        build_effort_level: null,
        yolo_effort_level: null,
        linear_api_key: null,
        magic_models_auto_initialized: false,
        claude_cli_source: 'jean',
        codex_cli_source: 'jean',
        opencode_cli_source: 'jean',
        grok_cli_source: 'jean',
        gh_cli_source: 'jean',
        glab_cli_source: 'jean',
        tea_cli_source: 'jean',
        wsl_mode_chosen: false,
        wsl_enabled: false,
        wsl_distro: '',
        pi_cli_source: 'jean',
        coderabbit_cli_source: 'jean',
        window_vibrancy: false,
        terminal_background: 'auto',
        terminal_background_custom: null,
        custom_themes: [],
        custom_theme: null,
        auto_update_ai_backends: true,
        jean_mcp_enabled: false,
        jean_mcp_max_depth: 3,
        jean_mcp_rate_limit_per_minute: 20,
        commandcode_max_turns: 30,
        agent_browser_enabled: false,
      }
      vi.mocked(invoke).mockResolvedValueOnce(prefsWithDeprecatedFastModel)

      const { result } = renderHook(() => usePreferences(), {
        wrapper: createWrapper(queryClient),
      })

      await waitFor(() => expect(result.current.isSuccess).toBe(true))

      expect(result.current.data?.selected_codex_model).toBe('gpt-5.3')
    })
  })

  describe('useSavePreferences', () => {
    it('saves preferences to backend', async () => {
      const { invoke } = await import('@/lib/transport')
      vi.mocked(invoke).mockResolvedValueOnce(undefined)

      const newPrefs: AppPreferences = {
        theme: 'light',
        selected_model: 'sonnet',
        thinking_level: 'think',
        terminal: 'warp',
        editor: 'cursor',
        open_in: 'editor',
        auto_branch_naming: false,
        branch_naming_model: 'haiku',
        auto_session_naming: true,
        session_naming_model: 'haiku',
        ui_font_size: 14,
        chat_font_size: 14,
        ui_font: 'geist',
        chat_font: 'geist',
        keybindings: DEFAULT_KEYBINDINGS,
        syntax_theme_dark: 'vitesse-black',
        syntax_theme_light: 'github-light',
        magic_prompts: DEFAULT_MAGIC_PROMPTS,
        magic_prompt_models: DEFAULT_MAGIC_PROMPT_MODELS,
        magic_prompt_providers: DEFAULT_MAGIC_PROMPT_PROVIDERS,
        magic_prompt_backends: DEFAULT_MAGIC_PROMPT_BACKENDS,
        magic_prompt_efforts: DEFAULT_MAGIC_PROMPT_EFFORTS,
        magic_prompt_modes: DEFAULT_MAGIC_PROMPT_MODES,
        file_edit_mode: 'external',
        ai_language: '',
        waiting_sound: 'none',
        review_sound: 'none',
        web_access_sounds_enabled: true,
        desktop_notifications_enabled: true,
        push_hide_session_names: false,
        push_muted_kinds: [],
        push_away_minutes: 1,
        http_server_enabled: false,
        http_server_port: 3456,
        http_server_token: null,
        http_server_bind_host: null,
        http_server_auto_start: false,
        http_server_localhost_only: true,
        http_server_token_exposure_checked: false,
        http_server_token_exposed: false,
        http_server_token_required: true,
        debug_mode_enabled: false,

        default_effort_level: 'high',
        default_enabled_mcp_servers: [],
        known_mcp_servers: [],
        has_seen_feature_tour: false,
        has_seen_jean_config_wizard: false,
        has_seen_jean_mcp_intro: false,
        show_full_file_path: false,
        spellcheck_enabled: true,
        chrome_enabled: true,
        zoom_level: 100,
        custom_cli_profiles: [],
        default_provider: null,
        custom_codex_providers: [],
        default_codex_provider: null,
        custom_pi_providers: [],
        favorite_models: [],
        fast_mode_models: [],

        auto_pull_base_branch: true,
        default_execution_mode: 'plan',
        default_backend: 'claude',
        disabled_backends: [],
        default_new_session_kind: 'chat',
        selected_codex_model: 'gpt-5.5',
        selected_opencode_model: 'opencode/gpt-5.5',
        selected_cursor_model: 'cursor/auto',
        selected_pi_model: 'pi/sonnet',
        selected_grok_model: 'grok/grok-4.5',
        default_codex_reasoning_effort: 'high',
        default_codex_model_verbosity: 'medium',
        default_grok_reasoning_effort: 'high',
        codex_goal_execution_mode: 'build',
        codex_auto_steer_enabled: true,
        opencode_auto_steer_enabled: true,
        pi_auto_steer_enabled: true,
        pi_agent_owns_policy: false,
        claude_auto_steer_enabled: true,
        cli_extra_args: {},
        claude_auto_compact_window: null,
        codex_auto_compact_token_limit: null,
        codex_max_agent_threads: 3,
        claude_max_concurrent_subagents: null,
        copilot_max_concurrent_subagents: null,
        opencode_auto_compact: null,
        pi_auto_compact: null,
        grok_auto_steer_enabled: true,
        build_model: null,
        yolo_model: null,
        build_backend: null,
        yolo_backend: null,
        build_thinking_level: null,
        yolo_thinking_level: null,
        build_effort_level: null,
        yolo_effort_level: null,
        linear_api_key: null,
        magic_models_auto_initialized: false,
        claude_cli_source: 'jean',
        codex_cli_source: 'jean',
        opencode_cli_source: 'jean',
        grok_cli_source: 'jean',
        gh_cli_source: 'jean',
        glab_cli_source: 'jean',
        tea_cli_source: 'jean',
        wsl_mode_chosen: false,
        wsl_enabled: false,
        wsl_distro: '',
        pi_cli_source: 'jean',
        coderabbit_cli_source: 'jean',
        window_vibrancy: false,
        terminal_background: 'auto',
        terminal_background_custom: null,
        custom_themes: [],
        custom_theme: null,
        auto_update_ai_backends: true,
        jean_mcp_enabled: false,
        jean_mcp_max_depth: 3,
        jean_mcp_rate_limit_per_minute: 20,
        commandcode_max_turns: 30,
        agent_browser_enabled: false,
      }

      const { result } = renderHook(() => useSavePreferences(), {
        wrapper: createWrapper(queryClient),
      })

      result.current.mutate(newPrefs)

      await waitFor(() => expect(result.current.isSuccess).toBe(true))

      expect(invoke).toHaveBeenCalledWith('save_preferences', {
        preferences: newPrefs,
      })
      // Toast was removed — preferences save silently logs instead
    })

    it('updates cache on success', async () => {
      const { invoke } = await import('@/lib/transport')
      vi.mocked(invoke).mockResolvedValueOnce(undefined)

      const newPrefs: AppPreferences = {
        theme: 'light',
        selected_model: 'sonnet',
        thinking_level: 'off',
        terminal: 'terminal',
        editor: 'vscode',
        open_in: 'editor',
        auto_branch_naming: true,
        branch_naming_model: 'haiku',
        auto_session_naming: true,
        session_naming_model: 'haiku',
        ui_font_size: FONT_SIZE_DEFAULT,
        chat_font_size: FONT_SIZE_DEFAULT,
        ui_font: 'geist',
        chat_font: 'geist',
        keybindings: DEFAULT_KEYBINDINGS,
        syntax_theme_dark: 'vitesse-black',
        syntax_theme_light: 'github-light',
        magic_prompts: DEFAULT_MAGIC_PROMPTS,
        magic_prompt_models: DEFAULT_MAGIC_PROMPT_MODELS,
        magic_prompt_providers: DEFAULT_MAGIC_PROMPT_PROVIDERS,
        magic_prompt_backends: DEFAULT_MAGIC_PROMPT_BACKENDS,
        magic_prompt_efforts: DEFAULT_MAGIC_PROMPT_EFFORTS,
        magic_prompt_modes: DEFAULT_MAGIC_PROMPT_MODES,
        file_edit_mode: 'external',
        ai_language: '',
        waiting_sound: 'none',
        review_sound: 'none',
        web_access_sounds_enabled: true,
        desktop_notifications_enabled: true,
        push_hide_session_names: false,
        push_muted_kinds: [],
        push_away_minutes: 1,
        http_server_enabled: false,
        http_server_port: 3456,
        http_server_token: null,
        http_server_bind_host: null,
        http_server_auto_start: false,
        http_server_localhost_only: true,
        http_server_token_exposure_checked: false,
        http_server_token_exposed: false,
        http_server_token_required: true,
        debug_mode_enabled: false,

        default_effort_level: 'high',
        default_enabled_mcp_servers: [],
        known_mcp_servers: [],
        has_seen_feature_tour: false,
        has_seen_jean_config_wizard: false,
        has_seen_jean_mcp_intro: false,
        show_full_file_path: false,
        spellcheck_enabled: true,
        chrome_enabled: true,
        zoom_level: 100,
        custom_cli_profiles: [],
        default_provider: null,
        custom_codex_providers: [],
        default_codex_provider: null,
        custom_pi_providers: [],
        favorite_models: [],
        fast_mode_models: [],

        auto_pull_base_branch: true,
        default_execution_mode: 'plan',
        default_backend: 'claude',
        disabled_backends: [],
        default_new_session_kind: 'chat',
        selected_codex_model: 'gpt-5.5',
        selected_opencode_model: 'opencode/gpt-5.5',
        selected_cursor_model: 'cursor/auto',
        selected_pi_model: 'pi/sonnet',
        selected_grok_model: 'grok/grok-4.5',
        default_codex_reasoning_effort: 'high',
        default_codex_model_verbosity: 'medium',
        default_grok_reasoning_effort: 'high',
        codex_goal_execution_mode: 'build',
        codex_auto_steer_enabled: true,
        opencode_auto_steer_enabled: true,
        pi_auto_steer_enabled: true,
        pi_agent_owns_policy: false,
        claude_auto_steer_enabled: true,
        cli_extra_args: {},
        claude_auto_compact_window: null,
        codex_auto_compact_token_limit: null,
        codex_max_agent_threads: 3,
        claude_max_concurrent_subagents: null,
        copilot_max_concurrent_subagents: null,
        opencode_auto_compact: null,
        pi_auto_compact: null,
        grok_auto_steer_enabled: true,
        build_model: null,
        yolo_model: null,
        build_backend: null,
        yolo_backend: null,
        build_thinking_level: null,
        yolo_thinking_level: null,
        build_effort_level: null,
        yolo_effort_level: null,
        linear_api_key: null,
        magic_models_auto_initialized: false,
        claude_cli_source: 'jean',
        codex_cli_source: 'jean',
        opencode_cli_source: 'jean',
        grok_cli_source: 'jean',
        gh_cli_source: 'jean',
        glab_cli_source: 'jean',
        tea_cli_source: 'jean',
        wsl_mode_chosen: false,
        wsl_enabled: false,
        wsl_distro: '',
        pi_cli_source: 'jean',
        coderabbit_cli_source: 'jean',
        window_vibrancy: false,
        terminal_background: 'auto',
        terminal_background_custom: null,
        custom_themes: [],
        custom_theme: null,
        auto_update_ai_backends: true,
        jean_mcp_enabled: false,
        jean_mcp_max_depth: 3,
        jean_mcp_rate_limit_per_minute: 20,
        commandcode_max_turns: 30,
        agent_browser_enabled: false,
      }

      const { result } = renderHook(() => useSavePreferences(), {
        wrapper: createWrapper(queryClient),
      })

      result.current.mutate(newPrefs)

      await waitFor(() => expect(result.current.isSuccess).toBe(true))

      const cached = queryClient.getQueryData(
        preferencesQueryKeys.preferences()
      )
      expect(cached).toEqual(newPrefs)
    })

    it('persists window vibrancy and returns it on subsequent loads', async () => {
      const { invoke } = await import('@/lib/transport')
      let persistedPreferences: AppPreferences = {
        ...defaultPreferences,
        window_vibrancy: false,
      }
      vi.mocked(invoke).mockImplementation(async (command, args) => {
        if (command === 'save_preferences') {
          persistedPreferences = (args as { preferences: AppPreferences })
            .preferences
          return undefined
        }
        if (command === 'load_preferences') return persistedPreferences
        throw new Error(`Unexpected command ${command}`)
      })

      const prefsWithVibrancy: AppPreferences = {
        ...persistedPreferences,
        window_vibrancy: true,
      }
      const { result: saveResult } = renderHook(() => useSavePreferences(), {
        wrapper: createWrapper(queryClient),
      })

      await act(async () => {
        await saveResult.current.mutateAsync(prefsWithVibrancy)
      })

      expect(persistedPreferences.window_vibrancy).toBe(true)
      expect(invoke).toHaveBeenCalledWith('save_preferences', {
        preferences: prefsWithVibrancy,
      })

      const reloadQueryClient = createTestQueryClient()
      const { result: loadResult } = renderHook(() => usePreferences(), {
        wrapper: createWrapper(reloadQueryClient),
      })

      await waitFor(() => expect(loadResult.current.isSuccess).toBe(true))
      expect(loadResult.current.data?.window_vibrancy).toBe(true)
    })

    it('skips persistence outside the native app', async () => {
      const { invoke } = await import('@/lib/transport')
      delete (globalThis as { mygo?: unknown }).mygo

      const newPrefs: AppPreferences = {
        theme: 'dark',
        selected_model: 'opus',
        thinking_level: 'off',
        terminal: 'terminal',
        editor: 'vscode',
        open_in: 'editor',
        auto_branch_naming: true,
        branch_naming_model: 'haiku',
        auto_session_naming: true,
        session_naming_model: 'haiku',
        ui_font_size: FONT_SIZE_DEFAULT,
        chat_font_size: FONT_SIZE_DEFAULT,
        ui_font: 'geist',
        chat_font: 'geist',
        keybindings: DEFAULT_KEYBINDINGS,
        syntax_theme_dark: 'vitesse-black',
        syntax_theme_light: 'github-light',
        magic_prompts: DEFAULT_MAGIC_PROMPTS,
        magic_prompt_models: DEFAULT_MAGIC_PROMPT_MODELS,
        magic_prompt_providers: DEFAULT_MAGIC_PROMPT_PROVIDERS,
        magic_prompt_backends: DEFAULT_MAGIC_PROMPT_BACKENDS,
        magic_prompt_efforts: DEFAULT_MAGIC_PROMPT_EFFORTS,
        magic_prompt_modes: DEFAULT_MAGIC_PROMPT_MODES,
        file_edit_mode: 'external',
        ai_language: '',
        waiting_sound: 'none',
        review_sound: 'none',
        web_access_sounds_enabled: true,
        desktop_notifications_enabled: true,
        push_hide_session_names: false,
        push_muted_kinds: [],
        push_away_minutes: 1,
        http_server_enabled: false,
        http_server_port: 3456,
        http_server_token: null,
        http_server_bind_host: null,
        http_server_auto_start: false,
        http_server_localhost_only: true,
        http_server_token_exposure_checked: false,
        http_server_token_exposed: false,
        http_server_token_required: true,
        debug_mode_enabled: false,

        default_effort_level: 'high',
        default_enabled_mcp_servers: [],
        known_mcp_servers: [],
        has_seen_feature_tour: false,
        has_seen_jean_config_wizard: false,
        has_seen_jean_mcp_intro: false,
        show_full_file_path: false,
        spellcheck_enabled: true,
        chrome_enabled: true,
        zoom_level: 100,
        custom_cli_profiles: [],
        default_provider: null,
        custom_codex_providers: [],
        default_codex_provider: null,
        custom_pi_providers: [],
        favorite_models: [],
        fast_mode_models: [],

        auto_pull_base_branch: true,
        default_execution_mode: 'plan',
        default_backend: 'claude',
        disabled_backends: [],
        default_new_session_kind: 'chat',
        selected_codex_model: 'gpt-5.5',
        selected_opencode_model: 'opencode/gpt-5.5',
        selected_cursor_model: 'cursor/auto',
        selected_pi_model: 'pi/sonnet',
        selected_grok_model: 'grok/grok-4.5',
        default_codex_reasoning_effort: 'high',
        default_codex_model_verbosity: 'medium',
        default_grok_reasoning_effort: 'high',
        codex_goal_execution_mode: 'build',
        codex_auto_steer_enabled: true,
        opencode_auto_steer_enabled: true,
        pi_auto_steer_enabled: true,
        pi_agent_owns_policy: false,
        claude_auto_steer_enabled: true,
        cli_extra_args: {},
        claude_auto_compact_window: null,
        codex_auto_compact_token_limit: null,
        codex_max_agent_threads: 3,
        claude_max_concurrent_subagents: null,
        copilot_max_concurrent_subagents: null,
        opencode_auto_compact: null,
        pi_auto_compact: null,
        grok_auto_steer_enabled: true,
        build_model: null,
        yolo_model: null,
        build_backend: null,
        yolo_backend: null,
        build_thinking_level: null,
        yolo_thinking_level: null,
        build_effort_level: null,
        yolo_effort_level: null,
        linear_api_key: null,
        magic_models_auto_initialized: false,
        claude_cli_source: 'jean',
        codex_cli_source: 'jean',
        opencode_cli_source: 'jean',
        grok_cli_source: 'jean',
        gh_cli_source: 'jean',
        glab_cli_source: 'jean',
        tea_cli_source: 'jean',
        wsl_mode_chosen: false,
        wsl_enabled: false,
        wsl_distro: '',
        pi_cli_source: 'jean',
        coderabbit_cli_source: 'jean',
        window_vibrancy: false,
        terminal_background: 'auto',
        terminal_background_custom: null,
        custom_themes: [],
        custom_theme: null,
        auto_update_ai_backends: true,
        jean_mcp_enabled: false,
        jean_mcp_max_depth: 3,
        jean_mcp_rate_limit_per_minute: 20,
        commandcode_max_turns: 30,
        agent_browser_enabled: false,
      }

      const { result } = renderHook(() => useSavePreferences(), {
        wrapper: createWrapper(queryClient),
      })

      result.current.mutate(newPrefs)

      await waitFor(() => expect(result.current.isSuccess).toBe(true))

      expect(invoke).not.toHaveBeenCalled()
    })

    it('shows error toast on failure', async () => {
      const { invoke } = await import('@/lib/transport')
      const { toast } = await import('sonner')
      vi.mocked(invoke).mockRejectedValueOnce(new Error('Save failed'))

      const newPrefs: AppPreferences = {
        theme: 'dark',
        selected_model: 'opus',
        thinking_level: 'off',
        terminal: 'terminal',
        editor: 'vscode',
        open_in: 'editor',
        auto_branch_naming: true,
        branch_naming_model: 'haiku',
        auto_session_naming: true,
        session_naming_model: 'haiku',
        ui_font_size: FONT_SIZE_DEFAULT,
        chat_font_size: FONT_SIZE_DEFAULT,
        ui_font: 'geist',
        chat_font: 'geist',
        keybindings: DEFAULT_KEYBINDINGS,
        syntax_theme_dark: 'vitesse-black',
        syntax_theme_light: 'github-light',
        magic_prompts: DEFAULT_MAGIC_PROMPTS,
        magic_prompt_models: DEFAULT_MAGIC_PROMPT_MODELS,
        magic_prompt_providers: DEFAULT_MAGIC_PROMPT_PROVIDERS,
        magic_prompt_backends: DEFAULT_MAGIC_PROMPT_BACKENDS,
        magic_prompt_efforts: DEFAULT_MAGIC_PROMPT_EFFORTS,
        magic_prompt_modes: DEFAULT_MAGIC_PROMPT_MODES,
        file_edit_mode: 'external',
        ai_language: '',
        waiting_sound: 'none',
        review_sound: 'none',
        web_access_sounds_enabled: true,
        desktop_notifications_enabled: true,
        push_hide_session_names: false,
        push_muted_kinds: [],
        push_away_minutes: 1,
        http_server_enabled: false,
        http_server_port: 3456,
        http_server_token: null,
        http_server_bind_host: null,
        http_server_auto_start: false,
        http_server_localhost_only: true,
        http_server_token_exposure_checked: false,
        http_server_token_exposed: false,
        http_server_token_required: true,
        debug_mode_enabled: false,

        default_effort_level: 'high',
        default_enabled_mcp_servers: [],
        known_mcp_servers: [],
        has_seen_feature_tour: false,
        has_seen_jean_config_wizard: false,
        has_seen_jean_mcp_intro: false,
        show_full_file_path: false,
        spellcheck_enabled: true,
        chrome_enabled: true,
        zoom_level: 100,
        custom_cli_profiles: [],
        default_provider: null,
        custom_codex_providers: [],
        default_codex_provider: null,
        custom_pi_providers: [],
        favorite_models: [],
        fast_mode_models: [],

        auto_pull_base_branch: true,
        default_execution_mode: 'plan',
        default_backend: 'claude',
        disabled_backends: [],
        default_new_session_kind: 'chat',
        selected_codex_model: 'gpt-5.5',
        selected_opencode_model: 'opencode/gpt-5.5',
        selected_cursor_model: 'cursor/auto',
        selected_pi_model: 'pi/sonnet',
        selected_grok_model: 'grok/grok-4.5',
        default_codex_reasoning_effort: 'high',
        default_codex_model_verbosity: 'medium',
        default_grok_reasoning_effort: 'high',
        codex_goal_execution_mode: 'build',
        codex_auto_steer_enabled: true,
        opencode_auto_steer_enabled: true,
        pi_auto_steer_enabled: true,
        pi_agent_owns_policy: false,
        claude_auto_steer_enabled: true,
        cli_extra_args: {},
        claude_auto_compact_window: null,
        codex_auto_compact_token_limit: null,
        codex_max_agent_threads: 3,
        claude_max_concurrent_subagents: null,
        copilot_max_concurrent_subagents: null,
        opencode_auto_compact: null,
        pi_auto_compact: null,
        grok_auto_steer_enabled: true,
        build_model: null,
        yolo_model: null,
        build_backend: null,
        yolo_backend: null,
        build_thinking_level: null,
        yolo_thinking_level: null,
        build_effort_level: null,
        yolo_effort_level: null,
        linear_api_key: null,
        magic_models_auto_initialized: false,
        claude_cli_source: 'jean',
        codex_cli_source: 'jean',
        opencode_cli_source: 'jean',
        grok_cli_source: 'jean',
        gh_cli_source: 'jean',
        glab_cli_source: 'jean',
        tea_cli_source: 'jean',
        wsl_mode_chosen: false,
        wsl_enabled: false,
        wsl_distro: '',
        pi_cli_source: 'jean',
        coderabbit_cli_source: 'jean',
        window_vibrancy: false,
        terminal_background: 'auto',
        terminal_background_custom: null,
        custom_themes: [],
        custom_theme: null,
        auto_update_ai_backends: true,
        jean_mcp_enabled: false,
        jean_mcp_max_depth: 3,
        jean_mcp_rate_limit_per_minute: 20,
        commandcode_max_turns: 30,
        agent_browser_enabled: false,
      }

      const { result } = renderHook(() => useSavePreferences(), {
        wrapper: createWrapper(queryClient),
      })

      result.current.mutate(newPrefs)

      await waitFor(() => expect(result.current.isError).toBe(true))

      expect(toast.error).toHaveBeenCalledWith('Failed to save preferences', {
        description: 'Save failed',
      })
    })
  })

  describe('AppearancePane scaling', () => {
    it('stores desktop/mobile zoom on this client only (not shared prefs)', async () => {
      const { invoke } = await import('@/lib/transport')
      const { clearClientZoomForTests, readClientZoom, writeClientZoom } =
        await import('@/lib/client-zoom')
      clearClientZoomForTests()
      // Seed client zoom so the pane does not depend on async prefs hydrate.
      writeClientZoom({
        zoom_level: ZOOM_LEVEL_DEFAULT,
        mobile_zoom_level: ZOOM_LEVEL_DEFAULT,
        sync_zoom_levels: true,
      })

      let storedPreferences = { ...defaultPreferences }
      vi.mocked(invoke).mockImplementation(async (command, args) => {
        if (command === 'load_preferences') return storedPreferences
        if (command === 'patch_preferences') {
          storedPreferences = {
            ...storedPreferences,
            ...(args as { patch: Partial<AppPreferences> }).patch,
          }
          return undefined
        }
        throw new Error(`Unexpected command ${command}`)
      })

      const user = userEvent.setup()
      render(
        createElement(
          QueryClientProvider,
          { client: queryClient },
          createElement(AppearancePane)
        )
      )

      const syncCheckbox = await screen.findByRole('checkbox', {
        name: 'Sync desktop and mobile scaling',
      })
      expect(syncCheckbox).toBeChecked()
      expect(screen.getAllByRole('slider').at(-1)).toHaveAttribute(
        'data-disabled'
      )

      const patchCallsBefore = vi
        .mocked(invoke)
        .mock.calls.filter(
          ([command]) => command === 'patch_preferences'
        ).length

      await user.click(syncCheckbox)

      await waitFor(() => {
        expect(syncCheckbox).not.toBeChecked()
        expect(readClientZoom()?.sync_zoom_levels).toBe(false)
      })
      expect(screen.getAllByRole('slider').at(-1)).not.toHaveAttribute(
        'data-disabled'
      )

      // Zoom must not be written to shared server preferences (issue #622).
      const patchCallsAfterSync = vi
        .mocked(invoke)
        .mock.calls.filter(([command]) => command === 'patch_preferences')
      expect(patchCallsAfterSync).toHaveLength(patchCallsBefore)

      const mobileSlider = screen.getAllByRole('slider').at(-1)
      expect(mobileSlider).toBeTruthy()
      if (!mobileSlider) throw new Error('expected mobile zoom slider')
      mobileSlider.focus()
      await user.keyboard('{ArrowRight}')

      await waitFor(() => {
        expect(readClientZoom()?.mobile_zoom_level).toBe(110)
      })
      expect(
        vi
          .mocked(invoke)
          .mock.calls.filter(([command]) => command === 'patch_preferences')
      ).toHaveLength(patchCallsBefore)

      clearClientZoomForTests()
    }, 15_000)
  })

  describe('AppearancePane finished session animation', () => {
    it('toggles the finished session animation preference', async () => {
      const { invoke } = await import('@/lib/transport')
      let storedPreferences = {
        ...defaultPreferences,
        finished_session_animation_enabled: true,
      }
      vi.mocked(invoke).mockImplementation(async (command, args) => {
        if (command === 'load_preferences') return storedPreferences
        if (command === 'patch_preferences') {
          storedPreferences = {
            ...storedPreferences,
            ...(args as { patch: Partial<AppPreferences> }).patch,
          }
          return undefined
        }
        throw new Error(`Unexpected command ${command}`)
      })

      const user = userEvent.setup()
      render(
        createElement(
          QueryClientProvider,
          { client: queryClient },
          createElement(AppearancePane)
        )
      )

      const switchEl = await screen.findByRole('switch', {
        name: 'Finished session animation',
      })
      expect(switchEl).toHaveAttribute('aria-checked', 'true')

      await user.click(switchEl)

      await waitFor(() =>
        expect(switchEl).toHaveAttribute('aria-checked', 'false')
      )
      expect(invoke).not.toHaveBeenCalledWith(
        'patch_preferences',
        expect.anything()
      )
      expect(switchEl).toHaveAttribute('aria-checked', 'false')
    })
  })

  describe('AppearancePane window vibrancy', () => {
    it('stores window vibrancy locally and applies it to the native window', async () => {
      const { invoke } = await import('@/lib/transport')
      const { toast } = await import('sonner')
      vi.mocked(invoke).mockImplementation(async command => {
        if (command === 'load_preferences') {
          return { ...defaultPreferences, window_vibrancy: false }
        }
        if (command === 'set_window_vibrancy') return undefined
        throw new Error(`Unexpected command ${command}`)
      })

      const user = userEvent.setup()
      render(
        createElement(
          QueryClientProvider,
          { client: queryClient },
          createElement(AppearancePane)
        )
      )

      const switchEl = await screen.findByRole('switch', {
        name: 'Window transparency',
      })
      expect(switchEl).toHaveAttribute('aria-checked', 'false')

      await user.click(switchEl)

      await waitFor(() =>
        expect(invoke).toHaveBeenCalledWith('set_window_vibrancy', {
          enabled: true,
        })
      )
      expect(invoke).not.toHaveBeenCalledWith(
        'patch_preferences',
        expect.anything()
      )
      expect(
        queryClient.getQueryData<AppPreferences>(
          preferencesQueryKeys.preferences()
        )?.window_vibrancy
      ).toBe(true)
      expect(switchEl).toHaveAttribute('aria-checked', 'true')
      expect(toast.error).not.toHaveBeenCalled()
    })
  })
})
