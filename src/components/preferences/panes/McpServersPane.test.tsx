import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { McpServersPane } from './McpServersPane'
import { invoke, invokeForOptionalServer } from '@/lib/transport'
import { toast } from 'sonner'

const mocks = vi.hoisted(() => ({
  jeanMcpEnabled: true,
  patchPreferencesMutate: vi.fn(),
  mcpServers: [] as {
    name: string
    backend: string
    config: Record<string, unknown>
    disabled: boolean
    scope?: string
  }[],
}))

vi.mock('@/lib/transport', () => ({
  invoke: vi.fn(),
  invokeForOptionalServer: vi.fn(),
  listen: vi.fn(async () => vi.fn()),
}))

vi.mock('@/lib/clipboard', () => ({
  copyToClipboard: vi.fn(),
}))

vi.mock('sonner', () => ({
  toast: {
    error: vi.fn(),
    success: vi.fn(),
    loading: vi.fn(),
  },
}))

vi.mock('@/services/preferences', () => ({
  usePreferences: () => ({
    data: {
      jean_mcp_enabled: mocks.jeanMcpEnabled,
      http_server_enabled: true,
      jean_mcp_max_depth: 3,
      jean_mcp_rate_limit_per_minute: 20,
      default_enabled_mcp_servers: [],
      known_mcp_servers: [],
    },
  }),
  usePatchPreferences: () => ({ mutate: mocks.patchPreferencesMutate }),
}))

vi.mock('@/hooks/useInstalledBackends', () => ({
  useInstalledBackends: () => ({
    installedBackends: ['codex', 'cursor'],
    isLoading: false,
  }),
}))

vi.mock('@/services/mcp', () => ({
  useAllBackendsMcpServers: () => ({
    data: mocks.mcpServers,
    isLoading: false,
  }),
  invalidateAllMcpServers: vi.fn(),
  getNewServersToAutoEnable: vi.fn(() => []),
  useAllBackendsMcpHealth: () => ({
    statuses: {},
    isFetching: false,
    refetchAll: vi.fn(),
  }),
  groupServersByBackend: vi.fn((servers: { backend: string }[]) => {
    const grouped: Record<string, { backend: string }[]> = {}
    for (const server of servers) (grouped[server.backend] ??= []).push(server)
    return grouped
  }),
  isAutoLoadedMcpBackend: vi.fn(() => false),
  mcpKey: vi.fn((backend: string, name: string) => `${backend}:${name}`),
  migrateLegacyMcpKeys: vi.fn((keys: string[]) => ({
    changed: false,
    migrated: keys,
  })),
}))

vi.mock('@/store/chat-store', () => ({
  useChatStore: vi.fn(selector => selector({ activeWorktreePath: null })),
}))

const snippet = {
  enabled: true,
  serverRunning: true,
  mode: 'prod',
  serverName: 'jean',
  url: null,
  token: null,
  claude: '{}',
  cursor: '{}',
  codexToml: '[mcp_servers.jean]',
  grokToml: '[mcp_servers.jean]',
  kimi: '{}',
  opencodeJson: '{}',
}

function renderPane() {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  return render(
    <QueryClientProvider client={queryClient}>
      <McpServersPane />
    </QueryClientProvider>
  )
}

describe('McpServersPane Jean MCP install', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mocks.jeanMcpEnabled = true
    mocks.mcpServers = []
    vi.mocked(invokeForOptionalServer).mockImplementation(
      (_serverId, command, args) => invoke(command, args)
    )
    vi.mocked(invoke).mockImplementation(async (command: string) => {
      if (command === 'get_jean_mcp_config_snippet') return snippet
      if (command === 'install_jean_mcp_config') {
        return [
          {
            backend: 'codex',
            status: 'installed',
            path: '/tmp/codex.toml',
            backupPath: null,
            serverName: 'jean',
            mode: 'prod',
            message: 'ok',
          },
          {
            backend: 'cursor',
            status: 'installed',
            path: '/tmp/mcp.json',
            backupPath: null,
            serverName: 'jean',
            mode: 'prod',
            message: 'ok',
          },
        ]
      }
      return null
    })
  })

  it('shows the CLIs where the current Jean MCP is already installed', async () => {
    mocks.mcpServers = [
      {
        name: 'jean',
        backend: 'codex',
        config: { env: { JEAN_MCP_MODE: 'prod' } },
        disabled: false,
      },
      {
        name: 'other-server',
        backend: 'cursor',
        config: {},
        disabled: false,
      },
    ]

    renderPane()

    expect(await screen.findByText('Active in Codex')).toBeInTheDocument()
    expect(screen.queryByText(/Active in Cursor/)).not.toBeInTheDocument()
  })

  it('shows successful install confirmation on the button instead of a toast', async () => {
    const user = userEvent.setup()
    renderPane()

    const button = await screen.findByRole('button', {
      name: /repair config/i,
    })
    await waitFor(() => expect(button).not.toBeDisabled())

    await user.click(button)

    const addedButton = await screen.findByRole('button', { name: /^added$/i })
    expect(addedButton).toBeInTheDocument()
    expect(addedButton).toBeDisabled()
    expect(toast.loading).not.toHaveBeenCalled()
    expect(toast.success).not.toHaveBeenCalled()
  })

  it('shows install failure on the button instead of a toast', async () => {
    const consoleErrorSpy = vi
      .spyOn(console, 'error')
      .mockImplementation(() => undefined)
    vi.mocked(invoke).mockImplementation(async (command: string) => {
      if (command === 'get_jean_mcp_config_snippet') return snippet
      if (command === 'install_jean_mcp_config') {
        throw new Error('disk full')
      }
      return null
    })

    const user = userEvent.setup()
    renderPane()

    const button = await screen.findByRole('button', {
      name: /repair config/i,
    })
    await waitFor(() => expect(button).not.toBeDisabled())

    await user.click(button)

    expect(
      await screen.findByRole('button', { name: /failed to add jean mcp/i })
    ).toBeInTheDocument()
    expect(toast.loading).not.toHaveBeenCalled()
    expect(toast.error).not.toHaveBeenCalled()
    consoleErrorSpy.mockRestore()
  })

  it('shows MCP servers as collapsed rows and expands details on click', async () => {
    const user = userEvent.setup()
    renderPane()

    expect(await screen.findByText(/required · automatic/i)).toBeVisible()
    expect(screen.getByRole('button', { name: /repair config/i })).toBeVisible()
    expect(screen.queryByLabelText('Max recursion depth')).toBeNull()

    const devinToggle = screen.getByRole('button', { name: /^devin/i })
    expect(devinToggle).toHaveAttribute('aria-expanded', 'false')
    expect(
      screen.queryByRole('textbox', { name: 'Devin MCP template' })
    ).toBeNull()

    await user.click(devinToggle)

    expect(devinToggle).toHaveAttribute('aria-expanded', 'true')
    expect(
      screen.getByRole('textbox', { name: 'Devin MCP template' })
    ).toBeVisible()
    expect(
      screen.queryByRole('textbox', { name: 'DeepWiki MCP template' })
    ).toBeNull()

    await user.click(screen.getByRole('button', { name: /^jean mcp/i }))
    expect(screen.getByLabelText('Max recursion depth')).toBeVisible()
  })

  it('lists default MCP servers before the recommended servers', async () => {
    renderPane()

    const defaults = await screen.findByRole('heading', {
      name: 'Default MCP Servers',
    })
    const recommended = screen.getByRole('heading', {
      name: 'Recommended MCP Servers',
    })
    expect(
      defaults.compareDocumentPosition(recommended) &
        Node.DOCUMENT_POSITION_FOLLOWING
    ).toBeTruthy()
  })

  it('shows Jean MCP as required without an off switch', async () => {
    mocks.jeanMcpEnabled = false
    renderPane()

    expect(await screen.findByText(/required · automatic/i)).toBeInTheDocument()
    expect(screen.queryAllByRole('switch')).toHaveLength(0)
    expect(mocks.patchPreferencesMutate).not.toHaveBeenCalledWith(
      expect.objectContaining({ jean_mcp_enabled: false })
    )
  })
})

describe('McpServersPane remove server', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    vi.mocked(invoke).mockResolvedValue(snippet)
    vi.mocked(invokeForOptionalServer).mockResolvedValue(
      '/home/me/.codex/config.toml'
    )
    mocks.mcpServers = [
      {
        name: 'orbit',
        backend: 'codex',
        config: {},
        disabled: false,
        scope: 'user',
      },
      {
        name: 'repo-tool',
        backend: 'codex',
        config: {},
        disabled: false,
        scope: 'project',
      },
      {
        name: 'jean',
        backend: 'codex',
        config: {},
        disabled: false,
        scope: 'user',
      },
    ]
  })

  it('offers removal only for user-scope servers and sends the backend and name', async () => {
    const user = userEvent.setup()
    renderPane()

    expect(screen.getByRole('button', { name: 'Remove orbit' })).toBeTruthy()
    expect(
      screen.queryByRole('button', { name: 'Remove repo-tool' })
    ).toBeNull()
    expect(screen.queryByRole('button', { name: 'Remove jean' })).toBeNull()

    await user.click(screen.getByRole('button', { name: 'Remove orbit' }))
    await user.click(screen.getByRole('button', { name: 'Remove' }))

    await waitFor(() =>
      expect(invokeForOptionalServer).toHaveBeenCalledWith(
        expect.anything(),
        'remove_mcp_server',
        { backend: 'codex', name: 'orbit' }
      )
    )
    await waitFor(() =>
      expect(toast.success).toHaveBeenCalledWith(
        'Removed orbit from /home/me/.codex/config.toml',
        expect.anything()
      )
    )
  })
})
