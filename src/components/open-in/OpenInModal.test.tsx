import { beforeEach, describe, expect, it, vi } from 'vitest'
import userEvent from '@testing-library/user-event'
import { render, screen } from '@/test/test-utils'
import { OpenInModal } from './OpenInModal'
import { useGitHubItemPanelStore } from '@/store/github-item-panel-store'

const localBackendState = vi.hoisted(() => ({ value: true }))
const nativeOpenAllowedState = vi.hoisted(() => ({ value: false }))
const remoteEditorLocallyState = vi.hoisted(() => ({ value: false }))

const mocks = vi.hoisted(() => ({
  setOpenInModalOpen: vi.fn(),
  openPreferencesPane: vi.fn(),
  openRemotePicker: vi.fn(),
  openExternal: vi.fn(),
  openRightPanelTab: vi.fn(),
}))

const openInState = vi.hoisted(() => ({
  ports: [] as { port: number; label: string; host?: string | null }[],
  serverId: undefined as string | undefined,
  browserHost: null as string | null,
  seenPreferenceServerId: undefined as string | undefined,
}))

interface UiStoreMock {
  openInModalOpen: boolean
  setOpenInModalOpen: typeof mocks.setOpenInModalOpen
  openPreferencesPane: typeof mocks.openPreferencesPane
  sessionChatModalWorktreeId: string | null
  openRemotePicker: typeof mocks.openRemotePicker
}

interface ProjectsStoreMock {
  selectedWorktreeId: string
  selectedProjectId: string
}

interface ChatStoreMock {
  activeWorktreeId: string | null
  activeSessionIds: Record<string, string>
}

vi.mock('@/store/ui-store', () => ({
  useUIStore: Object.assign(
    (selector?: (state: UiStoreMock) => unknown) => {
      const state = {
        openInModalOpen: true,
        setOpenInModalOpen: mocks.setOpenInModalOpen,
        openPreferencesPane: mocks.openPreferencesPane,
        sessionChatModalWorktreeId: null,
        openRemotePicker: mocks.openRemotePicker,
      }
      return selector ? selector(state) : state
    },
    { getState: () => ({ openRightPanelTab: mocks.openRightPanelTab }) }
  ),
}))

vi.mock('@/store/projects-store', () => ({
  useProjectsStore: (selector?: (state: ProjectsStoreMock) => unknown) => {
    const state = {
      selectedWorktreeId: 'wt-1',
      selectedProjectId: 'project-1',
    }
    return selector ? selector(state) : state
  },
}))

vi.mock('@/store/chat-store', () => ({
  useChatStore: Object.assign(
    (selector?: (state: ChatStoreMock) => unknown) => {
      const state = {
        activeWorktreeId: null,
        activeSessionIds: { 'wt-1': 'session-1' },
      }
      return selector ? selector(state) : state
    },
    {
      getState: () => ({
        getWorktreePath: () => '/repo/worktree',
      }),
    }
  ),
}))

vi.mock('@/services/preferences', () => ({
  usePreferences: (serverId?: string) => {
    openInState.seenPreferenceServerId = serverId
    return {
      data: {
        editor: 'zed',
        terminal: 'ghostty',
        browser_default_host: openInState.browserHost,
      },
    }
  },
}))

vi.mock('@/lib/environment', () => ({
  hasBackendTransport: () => localBackendState.value,
  isLocalBackend: () => localBackendState.value,
  isNativeApp: () => localBackendState.value || remoteEditorLocallyState.value,
  canOpenNativeApps: () =>
    localBackendState.value || nativeOpenAllowedState.value,
  canOpenInTerminal: () =>
    localBackendState.value ||
    nativeOpenAllowedState.value ||
    remoteEditorLocallyState.value,
  canOpenInFinder: () => localBackendState.value,
  canOpenRemoteEditorLocally: () => remoteEditorLocallyState.value,
  canOpenInEditor: () =>
    localBackendState.value ||
    nativeOpenAllowedState.value ||
    remoteEditorLocallyState.value,
  isNativeOpenAllowed: () => nativeOpenAllowedState.value,
}))

vi.mock('@/lib/platform', () => ({
  openExternal: mocks.openExternal,
  getModifierSymbol: () => '⌘',
  isMacOS: true,
  isWindows: false,
  isLinux: false,
  getServerPlatform: vi.fn(() => 'mac'),
  isServerWindows: vi.fn(() => false),
}))

vi.mock('@/lib/transport', () => ({
  invoke: vi.fn(() => Promise.resolve([])),
}))

vi.mock('@/lib/notifications', () => ({
  notify: vi.fn(),
}))

vi.mock('@/services/projects', () => ({
  useWorktree: () => ({
    data: {
      id: 'wt-1',
      path: '/repo/worktree',
      project_id: 'project-1',
      branch: 'fix-advisory',
      pr_url: null,
      pr_number: null,
      serverId: openInState.serverId,
      security_alert_url: 'https://github.com/acme/app/security/dependabot/7',
      security_alert_number: 7,
      advisory_url:
        'https://github.com/acme/app/security/advisories/GHSA-892v-qq52-xprh',
      advisory_ghsa_id: 'GHSA-892v-qq52-xprh',
    },
  }),
  useProjects: () => ({
    data: [{ id: 'project-1', path: '/repo', name: 'app' }],
  }),
  useOpenWorktreeInFinder: () => ({ mutate: vi.fn() }),
  useOpenWorktreeInTerminal: () => ({ mutate: vi.fn() }),
  useOpenWorktreeInEditor: () => ({ mutate: vi.fn() }),
  useOpenProjectOnGitHub: () => ({ mutate: vi.fn() }),
  usePorts: () => ({ data: openInState.ports }),
}))

vi.mock('@/services/github', () => ({
  useLoadedIssueContexts: () => ({ data: [] }),
  useLoadedPRContexts: () => ({ data: [] }),
  useLoadedDiscussionContexts: vi.fn(
    (sessionId: string, worktreeId: string) => ({
      data:
        sessionId === 'session-1' && worktreeId === 'wt-1'
          ? [
              {
                number: 42,
                title: 'Loaded discussion',
                commentCount: 3,
                repoOwner: 'acme',
                repoName: 'app',
              },
            ]
          : [],
    })
  ),
  useLoadedSecurityContexts: vi.fn((sessionId: string, worktreeId: string) => ({
    data:
      sessionId === 'session-1' && worktreeId === 'wt-1'
        ? [
            {
              number: 9,
              packageName: 'lodash',
              summary: 'Prototype pollution',
              severity: 'high',
              repoOwner: 'acme',
              repoName: 'app',
            },
          ]
        : [],
  })),
  useLoadedAdvisoryContexts: vi.fn((sessionId: string, worktreeId: string) => ({
    data:
      sessionId === 'session-1' && worktreeId === 'wt-1'
        ? [
            {
              ghsaId: 'GHSA-loaded-1234-5678',
              summary: 'Loaded advisory',
              severity: 'critical',
              repoOwner: 'acme',
              repoName: 'app',
            },
          ]
        : [],
  })),
}))

describe('OpenInModal', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    useGitHubItemPanelStore.setState({ items: {} })
    localBackendState.value = true
    nativeOpenAllowedState.value = false
    remoteEditorLocallyState.value = false
    openInState.ports = []
    openInState.serverId = undefined
    openInState.browserHost = null
    openInState.seenPreferenceServerId = undefined
  })

  it('hides Finder/editor/terminal in browser/headless mode without native open', async () => {
    localBackendState.value = false
    nativeOpenAllowedState.value = false
    remoteEditorLocallyState.value = false

    render(<OpenInModal />)

    expect(await screen.findByText('GitHub')).toBeInTheDocument()
    expect(screen.queryByText('Finder')).not.toBeInTheDocument()
    expect(screen.queryByText('Zed')).not.toBeInTheDocument()
    expect(screen.queryByText('Ghostty')).not.toBeInTheDocument()
  })

  it('hides Finder but shows editor and terminal when a remote backend allows native open', async () => {
    // Browser or remote client against a WSL/--allow-native-open headless server.
    localBackendState.value = false
    nativeOpenAllowedState.value = true
    remoteEditorLocallyState.value = false

    render(<OpenInModal />)

    expect(await screen.findByText('Zed')).toBeInTheDocument()
    expect(screen.queryByText('Finder')).not.toBeInTheDocument()
    expect(screen.getByText('Ghostty')).toBeInTheDocument()
  })

  it('shows Zed and Terminal on remote native connections with SSH', async () => {
    // Native shell + remote Jean: editor and terminal use the local SSH endpoint.
    localBackendState.value = false
    nativeOpenAllowedState.value = false
    remoteEditorLocallyState.value = true

    render(<OpenInModal />)

    expect(await screen.findByText('Zed')).toBeInTheDocument()
    expect(screen.getByText('E')).toBeInTheDocument()
    expect(screen.getByText('GitHub')).toBeInTheDocument()
    expect(screen.queryByText('Finder')).not.toBeInTheDocument()
    expect(screen.getByText('Ghostty')).toBeInTheDocument()
  })

  it('hides Finder/terminal on remote connections without native open or local editor', async () => {
    // Pure browser/web remote without --allow-native-open.
    localBackendState.value = false
    nativeOpenAllowedState.value = false
    remoteEditorLocallyState.value = false

    render(<OpenInModal />)

    expect(await screen.findByText('GitHub')).toBeInTheDocument()
    expect(screen.queryByText('Finder')).not.toBeInTheDocument()
    expect(screen.queryByText(/zed|editor/i)).not.toBeInTheDocument()
    expect(screen.queryByText(/ghostty|terminal/i)).not.toBeInTheDocument()
  })

  it('shows local open targets when connected to the local backend', async () => {
    render(<OpenInModal />)

    expect(await screen.findByText('Zed')).toBeInTheDocument()
    expect(screen.getByText('Ghostty')).toBeInTheDocument()
    expect(screen.getByText('Finder')).toBeInTheDocument()
    expect(screen.getByText('GitHub')).toBeInTheDocument()
  })

  it('opens a port with the remote server hostname when jean.json has no host', async () => {
    openInState.serverId = 'remote-1'
    openInState.browserHost = 'dev.example.com'
    openInState.ports = [
      { port: 3000, label: 'API' },
      { port: 1420, label: 'App', host: '10.0.0.8' },
    ]

    render(<OpenInModal />)

    expect(
      await screen.findByText('API (dev.example.com:3000)')
    ).toBeInTheDocument()
    expect(screen.getByText('App (10.0.0.8:1420)')).toBeInTheDocument()
    expect(openInState.seenPreferenceServerId).toBe('remote-1')

    await userEvent.click(screen.getByText('API (dev.example.com:3000)'))
    expect(mocks.openExternal).toHaveBeenCalledWith(
      'http://dev.example.com:3000'
    )
  })

  it('opens a port with Cmd/Ctrl + its number key', async () => {
    openInState.ports = [
      { port: 3000, label: 'API' },
      { port: 1420, label: 'App' },
    ]

    render(<OpenInModal />)

    await screen.findByText('App (localhost:1420)')
    await userEvent.keyboard('{Meta>}2{/Meta}')
    expect(mocks.openExternal).toHaveBeenCalledWith('http://localhost:1420')
  })

  it('opens the context, not the port, with a plain number key', async () => {
    openInState.ports = [{ port: 3000, label: 'API' }]

    render(<OpenInModal />)

    await screen.findByText('API (localhost:3000)')
    await userEvent.keyboard('1')
    expect(mocks.openRightPanelTab).toHaveBeenCalledWith('github')
    expect(
      Object.values(useGitHubItemPanelStore.getState().items)
    ).toMatchObject([
      {
        projectPath: '/repo/worktree',
        projectId: 'project-1',
        type: 'security',
        number: 7,
      },
    ])
    expect(mocks.openExternal).not.toHaveBeenCalled()
  })

  it('shows worktree and loaded security/advisory context URLs', async () => {
    render(<OpenInModal />)

    expect(
      await screen.findByText('Advisory GHSA-892v-qq52-xprh')
    ).toBeInTheDocument()
    expect(screen.getByText('Security #7')).toBeInTheDocument()
    expect(screen.getByText('Security #9')).toBeInTheDocument()
    expect(
      screen.getByText('Advisory GHSA-loaded-1234-5678')
    ).toBeInTheDocument()
  })

  it('opens a loaded discussion context on its web URL', async () => {
    render(<OpenInModal />)

    await userEvent.click(await screen.findByText('Discussion #42'))
    expect(mocks.openExternal).toHaveBeenCalledWith(
      'https://github.com/acme/app/discussions/42'
    )
  })
})
