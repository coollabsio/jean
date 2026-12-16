/** @vitest-environment jsdom */
import { describe, it, expect, vi, beforeEach } from 'vitest'
import { act, render, screen } from '@testing-library/react'
import { MainWindowContent } from './MainWindowContent'
import { RECONNECTING_PILL_DELAY_MS } from './ReconnectingPill'
import { useChatStore } from '@/store/chat-store'
import { useProjectsStore } from '@/store/projects-store'
import type { ServerConnectionSnapshot } from '@/lib/server-connections'

const REMOTE_PROJECT_ID = 'dev:project-1'
const snapshots = new Map<string, ServerConnectionSnapshot>()

function setRemoteStatus(
  status: ServerConnectionSnapshot['status'],
  lastConnectedAt: number | null = 1,
  syncing = false
) {
  snapshots.set('dev', {
    serverId: 'dev',
    name: 'DEV Server',
    status,
    lastConnectedAt,
    syncing,
    error: null,
    appVersion: null,
    capabilities: {},
  })
}

vi.mock('@/lib/server-connections', () => ({
  useServerConnectionSnapshots: () => snapshots,
  reconnectRemoteServer: vi.fn(),
}))
const mobile = vi.hoisted(() => ({ value: false }))
vi.mock('@/hooks/use-mobile', () => ({ useIsMobile: () => mobile.value }))
vi.mock('@/services/ui-state', () => ({
  useUIState: () => ({ isError: false }),
}))

vi.mock('@/services/projects', () => ({
  useProjects: () => ({
    data: [
      {
        id: REMOTE_PROJECT_ID,
        name: 'coolify',
        path: '/srv/coolify',
        serverId: 'dev',
      },
    ],
  }),
}))
vi.mock('@/hooks/useInstalledBackends', () => ({
  useInstalledBackends: () => ({ installedBackends: [], isLoading: false }),
}))
vi.mock('@/components/chat/ChatWindow', () => ({
  ChatWindow: () => <div data-testid="chat-window">Chat</div>,
}))
vi.mock('@/components/dashboard/ProjectCanvasView', () => ({
  ProjectCanvasView: () => <div data-testid="project-canvas">Canvas</div>,
}))

describe('MainWindowContent with an unreachable server', () => {
  beforeEach(() => {
    snapshots.clear()
    mobile.value = false
    useProjectsStore.setState({ selectedProjectId: REMOTE_PROJECT_ID })
    useChatStore.setState({ activeWorktreeId: null, activeWorktreePath: null })
  })

  it('shows the project canvas when the server is online', async () => {
    setRemoteStatus('online')
    render(<MainWindowContent />)
    expect(await screen.findByTestId('project-canvas')).toBeTruthy()
  })

  it('hides the project canvas when the server goes offline', () => {
    setRemoteStatus('connecting')
    render(<MainWindowContent />)
    expect(screen.queryByTestId('project-canvas')).toBeNull()
    expect(screen.getByText('Reconnecting to DEV Server…')).toBeTruthy()
    expect(screen.getByRole('button', { name: 'Retry now' })).toBeTruthy()
  })

  it('hides the chat of a worktree on an offline server', () => {
    setRemoteStatus('auth-error')
    useChatStore.setState({
      activeWorktreeId: 'dev:worktree-1',
      activeWorktreePath: '/srv/coolify-wt',
    })
    render(<MainWindowContent />)
    expect(screen.queryByTestId('chat-window')).toBeNull()
    expect(screen.getByText('DEV Server is offline')).toBeTruthy()
  })

  it('shows a connecting state before the first connection', () => {
    setRemoteStatus('connecting', null)
    render(<MainWindowContent />)
    expect(screen.queryByTestId('project-canvas')).toBeNull()
    expect(screen.getByText('Connecting to DEV Server…')).toBeTruthy()
  })

  it('shows a syncing sign over the chat on a phone after a reconnect', async () => {
    vi.useFakeTimers()
    try {
      mobile.value = true
      setRemoteStatus('online', 1, true)
      useChatStore.setState({
        activeWorktreeId: 'dev:worktree-1',
        activeWorktreePath: '/srv/coolify-wt',
      })
      render(<MainWindowContent />)
      await act(async () => {
        vi.advanceTimersByTime(RECONNECTING_PILL_DELAY_MS)
      })
      expect(screen.getByText('Syncing with DEV Server…')).toBeTruthy()
    } finally {
      vi.useRealTimers()
    }
    expect(await screen.findByTestId('chat-window')).toBeTruthy()
  })

  it('keeps local chats visible', async () => {
    setRemoteStatus('connecting')
    useChatStore.setState({
      activeWorktreeId: 'local-worktree',
      activeWorktreePath: '/home/me/wt',
    })
    render(<MainWindowContent />)
    expect(await screen.findByTestId('chat-window')).toBeTruthy()
  })
})
