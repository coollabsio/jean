import { describe, expect, it, vi, beforeEach } from 'vitest'
import userEvent from '@testing-library/user-event'
import { Zap } from '@/components/icons/reicon'
import { createRef } from 'react'
import { act } from '@testing-library/react'
import { fireEvent, render, screen, waitFor, within } from '@/test/test-utils'
import {
  MobileSettingsMenu,
  type MobileSettingsMenuHandle,
} from './MobileSettingsMenu'
import * as platform from '@/lib/platform'
import { useTerminalStore } from '@/store/terminal-store'
import { useGitHubItemPanelStore } from '@/store/github-item-panel-store'
import type * as ProjectsService from '@/services/projects'
import type * as GitHubService from '@/services/github'

interface PortInfo {
  port: number
  label: string
  host?: string | null
}

const { usePortsMock, useWorktreeMock, preferenceState } = vi.hoisted(() => {
  const usePortsMock = vi.fn(() => ({ data: [] as PortInfo[] }))
  const useWorktreeMock = vi.fn(() => ({
    data: {
      id: 'worktree-1',
      path: '/repo/worktree',
      branch: 'feature',
      project_id: 'project-1',
      base_branch: 'main',
      serverId: undefined as string | undefined,
    } as {
      id: string
      path: string
      branch: string
      project_id: string
      base_branch: string
      serverId: string | undefined
      pr_number?: number
      pr_url?: string
    },
  }))
  const preferenceState = {
    host: null as string | null,
    seenServerId: undefined as string | undefined,
  }
  return { usePortsMock, useWorktreeMock, preferenceState }
})

vi.mock('@/services/projects', async importOriginal => {
  const actual = await importOriginal<typeof ProjectsService>()
  return {
    ...actual,
    useWorktree: useWorktreeMock as unknown as typeof actual.useWorktree,
    useProjects: () => ({
      data: [
        { id: 'project-1', path: '/repo', name: 'app', default_branch: 'main' },
      ],
    }),
    usePorts: usePortsMock as unknown as typeof actual.usePorts,
  }
})

vi.mock('@/services/preferences', () => ({
  usePreferences: (serverId?: string) => {
    preferenceState.seenServerId = serverId
    return {
      data: { browser_default_host: preferenceState.host },
      isFetched: true,
    }
  },
  usePatchPreferences: () => ({ mutate: vi.fn() }),
}))

vi.mock('@/services/github', async importOriginal => {
  const actual = await importOriginal<typeof GitHubService>()
  return {
    ...actual,
    useGitHubPRs: () => ({ data: [] }),
  }
})

beforeEach(() => {
  preferenceState.host = null
  preferenceState.seenServerId = undefined
  usePortsMock.mockReturnValue({ data: [] })
  useWorktreeMock.mockReturnValue({
    data: {
      id: 'worktree-1',
      path: '/repo/worktree',
      branch: 'feature',
      project_id: 'project-1',
      base_branch: 'main',
      serverId: undefined,
    },
  })
  useTerminalStore.setState({
    terminals: {},
    runningTerminals: new Set(),
    failedTerminals: new Set(),
  })
  Object.defineProperty(window, 'innerWidth', {
    configurable: true,
    writable: true,
    value: 1280,
  })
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
  vi.stubGlobal('requestAnimationFrame', (cb: FrameRequestCallback) => {
    cb(0)
    return 1
  })
  vi.stubGlobal('cancelAnimationFrame', vi.fn())
  // cmdk scrolls the highlighted model into view; jsdom has no layout.
  Element.prototype.scrollIntoView = vi.fn()
})

const baseProps = {
  isDisabled: false,
  selectedBackend: 'claude' as const,
  selectedModel: 'claude-sonnet-4-6',
  selectedProvider: null,
  backendModelLabel: 'Claude · Sonnet',
  backendModelLabelText: 'Claude · Sonnet',
  hasMultipleBackendModelChoices: true,
  selectedEffortLevel: 'medium' as const,
  selectedThinkingLevel: 'think' as const,
  useAdaptiveThinking: false,
  isCodex: false,
  customCliProfiles: [],
  installedBackends: ['claude' as const],
  onModelChange: vi.fn(),
  onBackendModelChange: vi.fn(),
  onOpenBackendModelPicker: vi.fn(),
  handleProviderChange: vi.fn(),
  handleEffortLevelChange: vi.fn(),
  handleThinkingLevelChange: vi.fn(),
  executionMode: 'yolo' as const,
  onSetExecutionMode: vi.fn(),
  loadedIssueContexts: [],
  loadedPRContexts: [],
  loadedDiscussionContexts: [],
  loadedSecurityContexts: [],
  loadedAdvisoryContexts: [],
  loadedLinearContexts: [],
  loadedSentryContexts: [],
  attachedSavedContexts: [],
  handleViewIssue: vi.fn(),
  handleViewPR: vi.fn(),
  handleViewDiscussion: vi.fn(),
  handleViewSecurityAlert: vi.fn(),
  handleViewAdvisory: vi.fn(),
  handleViewLinear: vi.fn(),
  handleViewSentry: vi.fn(),
  handleViewSavedContext: vi.fn(),
  availableMcpServers: [],
  enabledMcpServers: [],
  activeMcpCount: 0,
  onToggleMcpServer: vi.fn(),
}

describe('MobileSettingsMenu', () => {
  it('badges the terminal menu item while a panel PTY is active', async () => {
    const user = userEvent.setup()
    const terminalId = useTerminalStore.getState().addTerminal('worktree-1')
    useTerminalStore.getState().setTerminalRunning(terminalId, true)

    render(<MobileSettingsMenu {...baseProps} worktreeId="worktree-1" />)

    await user.click(screen.getByRole('button', { name: /settings/i }))
    const terminalItem = screen
      .getByText('Terminal')
      .closest('[role="menuitem"]')
    expect(terminalItem).toHaveTextContent('Terminal active')
    expect(
      terminalItem?.querySelector('[data-testid="terminal-active-badge"]')
    ).not.toBeNull()
  })

  it('aligns the mobile Effort label with the other setting labels', async () => {
    const user = userEvent.setup()
    const originalInnerWidth = window.innerWidth
    Object.defineProperty(window, 'innerWidth', {
      configurable: true,
      value: 390,
    })

    try {
      render(<MobileSettingsMenu {...baseProps} useAdaptiveThinking />)

      await user.click(screen.getByRole('button', { name: /settings/i }))

      const effortItem = screen.getByText('Effort').closest('[role="menuitem"]')
      const effortIcon = effortItem?.querySelector('svg')
      expect(effortIcon).not.toHaveClass('mr-2')
    } finally {
      Object.defineProperty(window, 'innerWidth', {
        configurable: true,
        value: originalInnerWidth,
      })
    }
  })

  it('switches to plan mode from the mobile Mode row', async () => {
    const user = userEvent.setup()
    const onSetExecutionMode = vi.fn()
    const originalInnerWidth = window.innerWidth
    Object.defineProperty(window, 'innerWidth', {
      configurable: true,
      value: 390,
    })

    try {
      render(
        <MobileSettingsMenu
          {...baseProps}
          onSetExecutionMode={onSetExecutionMode}
        />
      )

      await user.click(screen.getByRole('button', { name: /settings/i }))
      const modeItem = screen.getByText('Mode').closest('[role="menuitem"]')
      expect(modeItem).toHaveTextContent('Full access')

      await user.click(modeItem as HTMLElement)
      await user.click(await screen.findByRole('button', { name: /^Plan/ }))
      expect(onSetExecutionMode).toHaveBeenCalledWith('plan')
      // The settings menu closes, so only one sheet is open at a time.
      expect(screen.queryByText('Mode')).not.toBeInTheDocument()
    } finally {
      Object.defineProperty(window, 'innerWidth', {
        configurable: true,
        value: originalInnerWidth,
      })
    }
  })

  it('hides model row chevron when there is only one backend/model choice', async () => {
    const user = userEvent.setup()

    render(
      <MobileSettingsMenu
        {...baseProps}
        hasMultipleBackendModelChoices={false}
      />
    )

    await user.click(screen.getByRole('button', { name: /settings/i }))

    const modelItem = screen.getByText('Model').closest('[role="menuitem"]')
    expect(modelItem?.querySelector('svg.lucide-chevron-right')).toBeNull()
  })

  it('shows MCP as a plain disabled row when no servers are configured', async () => {
    const user = userEvent.setup()

    render(<MobileSettingsMenu {...baseProps} availableMcpServers={[]} />)

    await user.click(screen.getByRole('button', { name: /settings/i }))

    const mcpItem = screen.getByText('MCP').closest('[role="menuitem"]')
    const mcpIcon = mcpItem?.querySelector('svg')
    expect(mcpItem).toHaveAttribute('aria-disabled', 'true')
    expect(mcpIcon).not.toHaveClass('mr-2')
    expect(mcpItem?.querySelector('svg.lucide-chevron-right')).toBeNull()
    expect(screen.getByText('None')).toBeInTheDocument()
  })

  it('opens mobile MCP servers in a screen-contained bottom sheet', async () => {
    const user = userEvent.setup()
    const onToggleMcpServer = vi.fn()
    const originalInnerWidth = window.innerWidth
    Object.defineProperty(window, 'innerWidth', {
      configurable: true,
      value: 390,
    })

    try {
      render(
        <MobileSettingsMenu
          {...baseProps}
          availableMcpServers={[
            {
              name: 'chrome_devtools',
              config: {},
              scope: 'user',
              disabled: false,
              backend: 'codex',
            },
            {
              name: 'jean',
              config: {},
              scope: 'project',
              disabled: false,
              backend: 'codex',
            },
          ]}
          onToggleMcpServer={onToggleMcpServer}
        />
      )

      await user.click(screen.getByRole('button', { name: /settings/i }))
      await user.click(screen.getByText('MCP'))

      const sheet = screen.getByRole('dialog', { name: 'Manage MCP servers' })
      expect(sheet).toHaveClass('max-h-[75svh]')
      await user.click(within(sheet).getByRole('button', { name: /jean/i }))
      expect(onToggleMcpServer).toHaveBeenCalledWith('codex:jean')
    } finally {
      Object.defineProperty(window, 'innerWidth', {
        configurable: true,
        value: originalInnerWidth,
      })
    }
  })

  it('opens the backend/model picker sheet from the gear menu on mobile', async () => {
    const user = userEvent.setup()
    const onOpenBackendModelPicker = vi.fn()
    const originalInnerWidth = window.innerWidth
    Object.defineProperty(window, 'innerWidth', {
      configurable: true,
      value: 390,
    })

    try {
      render(
        <MobileSettingsMenu
          {...baseProps}
          onOpenBackendModelPicker={onOpenBackendModelPicker}
        />
      )

      await user.click(screen.getByRole('button', { name: /settings/i }))

      expect(screen.getByText('Model')).toBeInTheDocument()
      expect(screen.getByText('MCP')).toBeInTheDocument()

      await user.click(screen.getByText('Model'))
      expect(onOpenBackendModelPicker).toHaveBeenCalledTimes(1)
    } finally {
      Object.defineProperty(window, 'innerWidth', {
        configurable: true,
        value: originalInnerWidth,
      })
    }
  })

  // Issue #989: on desktop no sheet renders, so the row must open a submenu.
  it('opens the backend/model picker as a submenu on desktop', async () => {
    const user = userEvent.setup()
    const onOpenBackendModelPicker = vi.fn()

    render(
      <MobileSettingsMenu
        {...baseProps}
        onOpenBackendModelPicker={onOpenBackendModelPicker}
      />
    )

    await user.click(screen.getByRole('button', { name: /settings/i }))
    // jsdom does not fire Radix hover-open; the trigger opens on click too.
    await user.click(screen.getByText('Model'))

    const search = await screen.findByPlaceholderText('Search Claude models...')
    await waitFor(() => expect(search).toHaveFocus())
    // Typing and arrow keys stay in the search box, not menu navigation.
    await user.keyboard('son{ArrowLeft}x')
    expect(search).toHaveValue('soxn')
    expect(search).toBeInTheDocument()
    expect(onOpenBackendModelPicker).not.toHaveBeenCalled()
  })

  it('shows and starts the jean.json run command from the settings menu', async () => {
    const user = userEvent.setup()
    const onRunCommand = vi.fn()

    render(
      <MobileSettingsMenu
        {...baseProps}
        worktreeId="worktree-1"
        runScripts={['bun run dev']}
        onRunCommand={onRunCommand}
      />
    )

    await user.click(screen.getByRole('button', { name: /settings/i }))
    await user.click(await screen.findByRole('menuitem', { name: /run/i }))

    expect(onRunCommand).toHaveBeenCalledWith('bun run dev')
  })

  it('opens package scripts in a bottom sheet after Run', async () => {
    const user = userEvent.setup()
    const onRunPackageScript = vi.fn()
    const onToggleFavoritePackageScript = vi.fn()
    const packageScript = {
      name: 'test:unit',
      command: 'bun',
      args: ['run', 'test:unit'],
    }
    const favoriteScript = {
      name: 'lint',
      command: 'bun',
      args: ['run', 'lint'],
    }

    render(
      <MobileSettingsMenu
        {...baseProps}
        worktreeId="worktree-1"
        runScripts={['bun run dev']}
        packageScripts={[packageScript, favoriteScript]}
        favoritePackageScripts={['lint']}
        onRunPackageScript={onRunPackageScript}
        onToggleFavoritePackageScript={onToggleFavoritePackageScript}
      />
    )

    await user.click(screen.getByRole('button', { name: /settings/i }))
    const runItem = screen.getByRole('menuitem', { name: 'Run' })
    const scriptsItem = screen.getByRole('menuitem', { name: 'Scripts' })
    expect(
      runItem.compareDocumentPosition(scriptsItem) &
        Node.DOCUMENT_POSITION_FOLLOWING
    ).toBeTruthy()

    await user.click(scriptsItem)
    const sheet = screen.getByRole('dialog', { name: 'Scripts' })
    expect(sheet).toHaveClass('max-h-[75svh]')
    const scriptButtons = within(sheet).getAllByRole('button', {
      name: /^(lint|test:unit)$/,
    })
    expect(scriptButtons.map(button => button.textContent)).toEqual([
      'lint',
      'test:unit',
    ])
    expect(
      within(sheet)
        .getByRole('button', { name: 'Unfavorite lint' })
        .querySelector('svg')
    ).toHaveClass('fill-warning', 'text-warning')
    await user.click(
      within(sheet).getByRole('button', { name: 'Favorite test:unit' })
    )
    expect(onToggleFavoritePackageScript).toHaveBeenCalledWith('test:unit')
    await user.click(within(sheet).getByRole('button', { name: 'test:unit' }))

    expect(onRunPackageScript).toHaveBeenCalledWith(packageScript)
  })

  it('lists loaded contexts in their own sheet behind one menu item', async () => {
    const user = userEvent.setup()
    const handleViewIssue = vi.fn()
    const openExternalSpy = vi
      .spyOn(platform, 'openExternal')
      .mockResolvedValue(undefined)
    const issue = {
      number: 12,
      title: 'Crash on start',
      commentCount: 0,
      repoOwner: 'acme',
      repoName: 'app',
    }

    render(
      <MobileSettingsMenu
        {...baseProps}
        worktreeId="worktree-1"
        loadedIssueContexts={[issue]}
        attachedSavedContexts={[
          { slug: 'notes', name: 'Notes', size: 1, createdAt: 0 },
        ]}
        handleViewIssue={handleViewIssue}
      />
    )

    await user.click(screen.getByRole('button', { name: /settings/i }))
    expect(
      screen.queryByRole('menuitem', { name: /#12 Crash on start/ })
    ).not.toBeInTheDocument()
    await user.click(screen.getByRole('menuitem', { name: 'Contexts (2)' }))

    const sheet = screen.getByRole('dialog', { name: 'Contexts' })
    expect(
      within(sheet)
        .getAllByRole('heading')
        .map(heading => heading.textContent)
    ).toEqual(['Contexts', 'Issues', 'Saved contexts'])
    await user.click(
      within(sheet).getByRole('button', {
        name: 'Open #12 Crash on start in browser',
      })
    )
    expect(openExternalSpy).toHaveBeenCalledWith(
      'https://github.com/acme/app/issues/12'
    )
    await user.click(
      within(sheet).getByRole('button', { name: '#12 Crash on start' })
    )
    expect(handleViewIssue).toHaveBeenCalledWith(issue)
    openExternalSpy.mockRestore()
  })

  it('keeps Claude provider switcher available after messages exist', async () => {
    const user = userEvent.setup()

    render(
      <MobileSettingsMenu
        {...baseProps}
        customCliProfiles={[{ name: 'OpenRouter', settings_json: '{}' }]}
        providerLocked
      />
    )

    await user.click(screen.getByRole('button', { name: /settings/i }))

    expect(screen.getByText('Provider')).toBeInTheDocument()
    expect(screen.getByText('Anthropic')).toBeInTheDocument()
  })

  it('keeps model settings usable while a session is running', async () => {
    const user = userEvent.setup()

    render(<MobileSettingsMenu {...baseProps} isDisabled={false} />)

    await user.click(screen.getByRole('button', { name: /settings/i }))
    await user.click(screen.getByText('Model'))

    expect(
      await screen.findByPlaceholderText('Search Claude models...')
    ).toBeInTheDocument()
  })

  it('shows fast mode icon in the model row label', async () => {
    const user = userEvent.setup()

    render(
      <MobileSettingsMenu
        {...baseProps}
        backendModelLabel={
          <>
            Codex · GPT 5.5
            <Zap aria-label="Fast mode" />
          </>
        }
        backendModelLabelText="Codex · GPT 5.5"
      />
    )

    await user.click(screen.getByRole('button', { name: /settings/i }))

    expect(screen.getByLabelText('Fast mode')).toBeInTheDocument()
  })

  it('renders worktree PR row when prUrl + prNumber set; click opens the side panel', async () => {
    const user = userEvent.setup()
    useWorktreeMock.mockReturnValue({
      data: {
        id: 'worktree-1',
        path: '/repo/worktree',
        branch: 'feature',
        project_id: 'project-1',
        base_branch: 'main',
        serverId: undefined,
        pr_number: 9999,
        pr_url: 'https://github.com/owner/repo/pull/9999',
      },
    })
    const openSpy = vi
      .spyOn(platform, 'openExternal')
      .mockImplementation(() => {
        return undefined as unknown as ReturnType<typeof platform.openExternal>
      })

    render(
      <MobileSettingsMenu
        {...baseProps}
        prUrl="https://github.com/owner/repo/pull/9999"
        prNumber={9999}
        prDisplayStatus="open"
      />
    )

    await user.click(screen.getByRole('button', { name: /settings/i }))

    expect(screen.getByText('Linked')).toBeInTheDocument()
    expect(screen.getByText('PR #9999')).toBeInTheDocument()
    const prRow = screen.getByText('PR #9999').closest('[role="menuitem"]')
    expect(prRow).not.toBeNull()
    expect(
      within(prRow as HTMLElement).queryByText('Open')
    ).not.toBeInTheDocument()
    expect(prRow?.querySelector('svg')).toBeInTheDocument()

    await user.click(screen.getByText('PR #9999'))
    expect(
      Object.values(useGitHubItemPanelStore.getState().items)
    ).toMatchObject([
      {
        projectPath: '/repo/worktree',
        projectId: 'project-1',
        type: 'pr',
        number: 9999,
        repo: 'owner/repo',
      },
    ])
    expect(openSpy).not.toHaveBeenCalled()

    openSpy.mockRestore()
  })

  it('hides Linked section when no PR data set', async () => {
    const user = userEvent.setup()

    render(<MobileSettingsMenu {...baseProps} />)

    await user.click(screen.getByRole('button', { name: /settings/i }))

    expect(screen.queryByText('Linked')).not.toBeInTheDocument()
  })

  it('shows Open section with GitHub and jean.json port URLs', async () => {
    const user = userEvent.setup()
    const openSpy = vi
      .spyOn(platform, 'openExternal')
      .mockImplementation(() => {
        return undefined as unknown as ReturnType<typeof platform.openExternal>
      })
    usePortsMock.mockReturnValue({
      data: [
        { port: 1420, label: 'App', host: 'localhost' },
        { port: 3000, label: 'API', host: null },
      ],
    })

    render(<MobileSettingsMenu {...baseProps} worktreeId="worktree-1" />)

    await user.click(screen.getByRole('button', { name: /settings/i }))

    expect(screen.getByText('Open')).toBeInTheDocument()
    expect(screen.getByText('GitHub')).toBeInTheDocument()
    expect(screen.getByText('App (localhost:1420)')).toBeInTheDocument()
    expect(screen.getByText('API (localhost:3000)')).toBeInTheDocument()

    // Open section sits after Run/Terminal actions and before Linked
    const githubItem = screen.getByText('GitHub').closest('[role="menuitem"]')
    const portItem = screen
      .getByText('App (localhost:1420)')
      .closest('[role="menuitem"]')
    expect(githubItem?.querySelector('svg')).toBeInTheDocument()
    expect(portItem?.querySelectorAll('svg').length).toBeGreaterThanOrEqual(2)

    await user.click(screen.getByText('App (localhost:1420)'))
    expect(openSpy).toHaveBeenCalledWith('http://localhost:1420')

    openSpy.mockRestore()
  })

  it('hides Open section when no worktree and no ports', async () => {
    const user = userEvent.setup()
    usePortsMock.mockReturnValue({ data: [] })
    useWorktreeMock.mockReturnValue({ data: null as never })

    render(<MobileSettingsMenu {...baseProps} />)

    await user.click(screen.getByRole('button', { name: /settings/i }))

    expect(screen.queryByText('Open')).not.toBeInTheDocument()
    expect(screen.queryByText('GitHub')).not.toBeInTheDocument()
  })

  it('opens a port on the remote server hostname when jean.json has no host', async () => {
    const user = userEvent.setup()
    const openSpy = vi
      .spyOn(platform, 'openExternal')
      .mockImplementation(() => {
        return undefined as unknown as ReturnType<typeof platform.openExternal>
      })
    preferenceState.host = 'dev.example.com'
    useWorktreeMock.mockReturnValue({
      data: {
        id: 'worktree-1',
        path: '/repo/worktree',
        branch: 'feature',
        project_id: 'project-1',
        base_branch: 'main',
        serverId: 'remote-1',
      },
    })
    usePortsMock.mockReturnValue({
      data: [
        { port: 3000, label: 'API', host: null },
        { port: 1420, label: 'App', host: '10.0.0.8' },
      ],
    })

    render(<MobileSettingsMenu {...baseProps} worktreeId="worktree-1" />)

    await user.click(screen.getByRole('button', { name: /settings/i }))

    expect(screen.getByText('API (dev.example.com:3000)')).toBeInTheDocument()
    expect(screen.getByText('App (10.0.0.8:1420)')).toBeInTheDocument()
    expect(preferenceState.seenServerId).toBe('remote-1')

    await user.click(screen.getByText('API (dev.example.com:3000)'))
    expect(openSpy).toHaveBeenCalledWith('http://dev.example.com:3000')

    openSpy.mockRestore()
  })

  it('hides reasoning control for Command Code in mobile settings', async () => {
    const user = userEvent.setup()

    render(
      <MobileSettingsMenu
        {...baseProps}
        selectedBackend="commandcode"
        backendModelLabel="Command Code · CLI default"
        backendModelLabelText="Command Code · CLI default"
        useAdaptiveThinking={false}
        isCodex={false}
        hideThinkingLevel={false}
      />
    )

    await user.click(screen.getByRole('button', { name: /settings/i }))

    expect(screen.getByText('Model')).toBeInTheDocument()
    expect(screen.queryByText('Thinking')).not.toBeInTheDocument()
    expect(screen.queryByText('Effort')).not.toBeInTheDocument()
  })

  it('hides Claude-only Max and Ultracode effort for Codex', async () => {
    const user = userEvent.setup()

    render(
      <MobileSettingsMenu
        {...baseProps}
        selectedBackend="codex"
        backendModelLabel="Codex · GPT 5.5"
        backendModelLabelText="Codex · GPT 5.5"
        selectedEffortLevel="max"
        useAdaptiveThinking={false}
        isCodex
      />
    )

    await user.click(screen.getByRole('button', { name: /settings/i }))
    await user.click(screen.getByText('Effort'))

    expect(screen.getByText('xHigh')).toBeInTheDocument()
    expect(screen.queryByText('Max')).not.toBeInTheDocument()
    expect(screen.queryByText('Ultracode')).not.toBeInTheDocument()
  })

  it('shows PI effort options instead of Claude thinking in mobile settings', async () => {
    const user = userEvent.setup()

    render(
      <MobileSettingsMenu
        {...baseProps}
        selectedBackend="pi"
        backendModelLabel="PI · GPT 5.5 (OpenAI Codex)"
        backendModelLabelText="PI · GPT 5.5 (OpenAI Codex)"
        selectedEffortLevel="xhigh"
        selectedThinkingLevel="megathink"
        useAdaptiveThinking={false}
        isCodex={false}
      />
    )

    await user.click(screen.getByRole('button', { name: /settings/i }))

    expect(screen.getByText('Effort')).toBeInTheDocument()
    expect(screen.getByText('xHigh')).toBeInTheDocument()
    expect(screen.queryByText('Thinking')).not.toBeInTheDocument()
    expect(screen.queryByText('Megathink')).not.toBeInTheDocument()

    await user.click(screen.getByText('Effort'))

    expect(
      screen.getByRole('menuitemradio', { name: /minimal/i })
    ).toBeInTheDocument()
    expect(screen.queryByText('Max')).not.toBeInTheDocument()
    expect(screen.queryByText('Ultracode')).not.toBeInTheDocument()
  })

  it('offers exactly the Muse efforts on mobile and shows High for Claude-only levels', async () => {
    const user = userEvent.setup()
    const handleEffortLevelChange = vi.fn()

    render(
      <MobileSettingsMenu
        {...baseProps}
        selectedBackend="muse"
        backendModelLabel="Muse · Default"
        backendModelLabelText="Muse · Default"
        selectedEffortLevel="ultracode"
        selectedThinkingLevel="megathink"
        isCodex={false}
        handleEffortLevelChange={handleEffortLevelChange}
      />
    )

    await user.click(screen.getByRole('button', { name: /settings/i }))
    expect(
      screen.getByText('Effort').closest('[role="menuitem"]')?.textContent
    ).toBe('EffortHigh')
    await user.click(screen.getByText('Effort'))

    const items = screen.getAllByRole('menuitemradio')
    expect(items.map(item => item.textContent)).toEqual([
      'NoneNo reasoning',
      'MinimalMinimal',
      'LowLow',
      'MediumModerate',
      'HighDeep',
      'xHighExtra high',
      'MaxMaximum',
      'UltraBeyond max',
    ])
    const ultraItem = items[7]
    if (!ultraItem) throw new Error('missing Ultra effort item')
    fireEvent.click(ultraItem)

    expect(handleEffortLevelChange).toHaveBeenCalledWith('ultra')
  })

  it('shows Muse MCP servers as loaded automatically in the mobile sheet', async () => {
    const user = userEvent.setup()
    const onToggleMcpServer = vi.fn()
    vi.stubGlobal('innerWidth', 390)

    render(
      <MobileSettingsMenu
        {...baseProps}
        selectedBackend="muse"
        availableMcpServers={[
          {
            name: 'docs',
            config: {},
            scope: 'user',
            disabled: false,
            backend: 'muse',
          },
        ]}
        onToggleMcpServer={onToggleMcpServer}
      />
    )

    await user.click(screen.getByRole('button', { name: /settings/i }))
    await user.click(screen.getByText('MCP'))

    const sheet = screen.getByRole('dialog', { name: 'Manage MCP servers' })
    const docsButton = within(sheet).getByRole('button', { name: /docs/i })
    expect(docsButton.textContent).toBe('docsLoaded automatically by Museuser')
    expect(docsButton).toBeDisabled()
  })

  it('calls effort change handler when selecting an effort on mobile', async () => {
    const user = userEvent.setup()
    const handleEffortLevelChange = vi.fn()

    render(
      <MobileSettingsMenu
        {...baseProps}
        useAdaptiveThinking
        handleEffortLevelChange={handleEffortLevelChange}
      />
    )

    await user.click(screen.getByRole('button', { name: /settings/i }))
    await user.click(screen.getByText('Effort'))
    const xHighItem = screen
      .getAllByRole('menuitemradio', { name: /xhigh/i })
      .find(item => item.textContent?.startsWith('xHigh'))
    expect(xHighItem).toBeDefined()
    if (!xHighItem) return
    fireEvent.click(xHighItem)

    expect(handleEffortLevelChange).toHaveBeenCalledWith('xhigh')
  })

  it('opens mobile effort options in a screen-contained bottom sheet', async () => {
    const user = userEvent.setup()
    vi.stubGlobal('innerWidth', 390)

    render(
      <MobileSettingsMenu
        {...baseProps}
        useAdaptiveThinking
        selectedEffortLevel="xhigh"
      />
    )

    await user.click(screen.getByRole('button', { name: /settings/i }))
    await user.click(screen.getByText('Effort'))

    const sheet = screen.getByRole('dialog', { name: 'Select effort' })
    expect(sheet).toHaveClass('max-h-[75svh]')
    expect(within(sheet).getByRole('button', { name: /Max/i })).toBeVisible()
    expect(
      within(sheet).getByRole('button', { name: /Ultracode/i })
    ).toBeVisible()
  })

  it('keeps Max effort available for Claude adaptive thinking', async () => {
    const user = userEvent.setup()

    render(
      <MobileSettingsMenu
        {...baseProps}
        selectedEffortLevel="max"
        useAdaptiveThinking
      />
    )

    await user.click(screen.getByRole('button', { name: /settings/i }))
    await user.click(screen.getByText('Effort'))

    expect(screen.getAllByText('Max').length).toBeGreaterThan(0)
  })

  it('keeps Ultracode effort available for Claude adaptive thinking', async () => {
    const user = userEvent.setup()

    render(
      <MobileSettingsMenu
        {...baseProps}
        selectedEffortLevel="ultracode"
        useAdaptiveThinking
      />
    )

    await user.click(screen.getByRole('button', { name: /settings/i }))
    await user.click(screen.getByText('Effort'))

    expect(screen.getAllByText('Ultracode').length).toBeGreaterThan(0)
  })

  it('keeps the gear menu open when selecting an effort from the submenu', async () => {
    const user = userEvent.setup()
    const handleEffortLevelChange = vi.fn()
    // Force non-mobile so Effort uses the submenu (not bottom sheet).
    Object.defineProperty(window, 'innerWidth', {
      configurable: true,
      value: 1280,
    })

    render(
      <MobileSettingsMenu
        {...baseProps}
        useAdaptiveThinking
        handleEffortLevelChange={handleEffortLevelChange}
      />
    )

    await user.click(screen.getByRole('button', { name: /settings/i }))
    await user.click(screen.getByText('Effort'))
    const highItem = screen
      .getAllByRole('menuitemradio', { name: /high/i })
      .find(item => item.textContent?.startsWith('High'))
    expect(highItem).toBeDefined()
    if (!highItem) return
    fireEvent.click(highItem)

    expect(handleEffortLevelChange).toHaveBeenCalledWith('high')
    // Menu should remain open so further settings can be changed without reopening.
    expect(screen.getByText('Model')).toBeInTheDocument()
    expect(screen.getByText('Effort')).toBeInTheDocument()
  })

  it('opens the effort sheet through the handle for effort models', async () => {
    vi.stubGlobal('innerWidth', 390)
    const ref = createRef<MobileSettingsMenuHandle>()

    render(<MobileSettingsMenu {...baseProps} ref={ref} useAdaptiveThinking />)

    expect(
      screen.queryByRole('dialog', { name: 'Select effort' })
    ).not.toBeInTheDocument()
    act(() => ref.current?.openReasoningSheet())

    expect(
      await screen.findByRole('dialog', { name: 'Select effort' })
    ).toBeInTheDocument()
  })

  it('opens the thinking sheet through the handle for thinking models', async () => {
    vi.stubGlobal('innerWidth', 390)
    const ref = createRef<MobileSettingsMenuHandle>()

    render(
      <MobileSettingsMenu
        {...baseProps}
        ref={ref}
        useAdaptiveThinking={false}
        isCodex={false}
        selectedBackend="claude"
      />
    )
    act(() => ref.current?.openReasoningSheet())

    expect(
      await screen.findByRole('dialog', { name: 'Select thinking' })
    ).toBeInTheDocument()
  })

  it('does not open a reasoning sheet through the handle for commandcode', async () => {
    vi.stubGlobal('innerWidth', 390)
    const ref = createRef<MobileSettingsMenuHandle>()

    const { rerender } = render(
      <MobileSettingsMenu
        {...baseProps}
        ref={ref}
        selectedBackend="commandcode"
        useAdaptiveThinking={false}
        isCodex={false}
      />
    )
    act(() => ref.current?.openReasoningSheet())
    await new Promise(resolve => requestAnimationFrame(resolve))

    // A later switch to a model with effort must not pop a stale sheet.
    rerender(
      <MobileSettingsMenu {...baseProps} ref={ref} useAdaptiveThinking />
    )

    expect(
      screen.queryByRole('dialog', { name: 'Select effort' })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('dialog', { name: 'Select thinking' })
    ).not.toBeInTheDocument()
  })
})
