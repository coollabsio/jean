/** @vitest-environment jsdom */
import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen } from '@testing-library/react'
import { MainWindowContent } from './MainWindowContent'
import { useChatStore } from '@/store/chat-store'
import { useProjectsStore } from '@/store/projects-store'
import { useUIStore } from '@/store/ui-store'

const mocks = vi.hoisted(() => ({ native: true, phone: false }))

vi.mock('@/lib/environment', async importOriginal => ({
  ...((await importOriginal()) as object),
  isNativeApp: () => mocks.native,
  isDesktopWindow: () => mocks.native && !mocks.phone,
}))
vi.mock('@/lib/server-connections', () => ({
  useServerConnectionSnapshots: () => new Map(),
  reconnectRemoteServer: vi.fn(),
}))
vi.mock('@/hooks/use-mobile', () => ({ useIsMobile: () => false }))
vi.mock('@/services/ui-state', () => ({
  useUIState: () => ({ isError: false }),
}))

vi.mock('@/services/projects', () => ({
  useProjects: () => ({
    data: [{ id: 'project-1', name: 'acme', path: '/code/acme' }],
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
vi.mock('@/components/chat/NewWorktreeDraftView', () => ({
  NewWorktreeDraftView: ({ sourceProjectId }: { sourceProjectId: string }) => (
    <div data-testid="draft-view">{sourceProjectId}</div>
  ),
}))

describe('MainWindowContent with a worktree draft', () => {
  beforeEach(() => {
    mocks.native = true
    mocks.phone = false
    useProjectsStore.setState({ selectedProjectId: 'project-1' })
    useChatStore.setState({
      activeWorktreeId: 'worktree-1',
      activeWorktreePath: '/code/acme-wt',
    })
    useUIStore.setState({ worktreeDraft: { projectId: 'project-1' } })
  })

  it('replaces the chat with the draft in the native app', async () => {
    render(<MainWindowContent />)
    expect((await screen.findByTestId('draft-view')).textContent).toBe(
      'project-1'
    )
    expect(screen.queryByTestId('chat-window')).toBeNull()
  })

  it('never shows the draft in web access', async () => {
    mocks.native = false
    render(<MainWindowContent />)
    expect(await screen.findByTestId('chat-window')).toBeTruthy()
    expect(screen.queryByTestId('draft-view')).toBeNull()
  })

  it('never shows the draft in the phone app', async () => {
    mocks.phone = true
    render(<MainWindowContent />)
    expect(await screen.findByTestId('chat-window')).toBeTruthy()
    expect(screen.queryByTestId('draft-view')).toBeNull()
  })

  it('shows the canvas again once the draft closes', async () => {
    useChatStore.setState({ activeWorktreeId: null, activeWorktreePath: null })
    useUIStore.getState().closeWorktreeDraft()
    render(<MainWindowContent />)
    expect(await screen.findByTestId('project-canvas')).toBeTruthy()
  })
})
