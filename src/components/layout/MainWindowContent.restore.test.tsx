/** @vitest-environment jsdom */
import { describe, it, expect, vi, beforeEach } from 'vitest'
import { act, render, screen } from '@testing-library/react'
import { MainWindowContent } from './MainWindowContent'
import { useUIStore } from '@/store/ui-store'
import { useChatStore } from '@/store/chat-store'
import { useProjectsStore } from '@/store/projects-store'

const uiStateQuery = { isError: false }

vi.mock('@/hooks/use-mobile', () => ({ useIsMobile: () => true }))
vi.mock('@/services/ui-state', () => ({ useUIState: () => uiStateQuery }))
vi.mock('@/services/projects', () => ({
  useProjects: () => ({
    data: [{ id: 'project-1', name: 'coolify', path: '/srv/coolify' }],
  }),
}))
vi.mock('@/hooks/useInstalledBackends', () => ({
  useInstalledBackends: () => ({ installedBackends: [], isLoading: false }),
}))
vi.mock('./WelcomeProjectGrid', () => ({
  WelcomeProjectGrid: () => <div data-testid="project-grid" />,
}))

describe('MainWindowContent during the startup restore', () => {
  beforeEach(() => {
    uiStateQuery.isError = false
    useUIStore.setState({ uiStateInitialized: false, worktreeDraft: null })
    useChatStore.setState({ activeWorktreePath: null, activeWorktreeId: null })
    useProjectsStore.setState({ selectedProjectId: null })
  })

  it('shows a loading screen, not the project grid, until the restore ends', () => {
    render(<MainWindowContent />)

    expect(screen.getByRole('status')).toHaveTextContent('Loading Jean...')
    expect(screen.queryByTestId('project-grid')).toBeNull()

    act(() => useUIStore.getState().setUIStateInitialized(true))

    expect(screen.getByTestId('project-grid')).toBeInTheDocument()
  })

  it('shows the project grid when the UI state cannot load', () => {
    uiStateQuery.isError = true
    render(<MainWindowContent />)

    expect(screen.getByTestId('project-grid')).toBeInTheDocument()
  })
})
