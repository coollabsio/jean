import { beforeEach, describe, expect, it, vi } from 'vitest'
import userEvent from '@testing-library/user-event'
import { fireEvent, render, screen } from '@/test/test-utils'
import { ProjectsSidebar } from './ProjectsSidebar'
import {
  DEFAULT_RECENT_VIEW_OPTIONS,
  useProjectsStore,
} from '@/store/projects-store'
import { useUIStore } from '@/store/ui-store'
import type * as EnvironmentModule from '@/lib/environment'
import type * as MobileShellModule from '@/lib/mobile-shell'

const mocks = vi.hoisted(() => ({
  createFolder: vi.fn(),
  isMobile: false,
  hasLocalMachine: true,
}))

vi.mock('@/services/projects', () => ({
  useProjects: () => ({ data: [], isLoading: false, isError: false }),
  useCreateFolder: () => ({ mutate: mocks.createFolder, isPending: false }),
  useRemoveServerProject: () => ({ mutate: vi.fn() }),
  openServerProject: vi.fn(),
}))
vi.mock('@/hooks/useInstalledBackends', () => ({
  useInstalledBackends: () => ({ installedBackends: [] }),
}))
vi.mock('@/lib/mobile-shell', async importOriginal => ({
  ...(await importOriginal<typeof MobileShellModule>()),
  hasLocalMachine: () => mocks.hasLocalMachine,
}))
vi.mock('@/hooks/use-mobile', () => ({ useIsMobile: () => mocks.isMobile }))
vi.mock('@/components/layout/SidebarWidthContext', () => ({
  useSidebarWidth: () => 280,
}))
vi.mock('@/lib/server-connections', () => ({
  useServerConnectionSnapshots: () => new Map(),
}))
vi.mock('@/lib/environment', async importOriginal => ({
  ...(await importOriginal<typeof EnvironmentModule>()),
  isNativeApp: () => false,
}))
vi.mock('./ProjectTree', () => ({ ProjectTree: () => null }))
vi.mock('./RecentWorktreesList', () => ({
  RecentWorktreesList: ({ children }: { children?: React.ReactNode }) =>
    children,
}))

describe('ProjectsSidebar header, footer and folder creation', () => {
  beforeEach(() => {
    mocks.createFolder.mockReset()
    mocks.isMobile = false
    mocks.hasLocalMachine = true
    useProjectsStore.setState({
      addProjectDialogOpen: false,
      selectedProjectId: null,
      sidebarDensity: 'compact',
      recentViewOptions: DEFAULT_RECENT_VIEW_OPTIONS,
    })
    useUIStore.setState({
      commandPaletteOpen: false,
      leftSidebarVisible: true,
      newWorktreeModalOpen: false,
      preferencesOpen: false,
    })
  })

  it('offers the create actions in the New menu', async () => {
    const user = userEvent.setup()
    render(<ProjectsSidebar />)

    await user.click(screen.getByRole('button', { name: 'New' }))
    expect(
      screen.getAllByRole('menuitem').map(item => item.textContent?.trim())
    ).toEqual(['New session', 'New worktree', 'Add project', 'Add SSH machine'])
    // No selected project and no installed backend yet
    for (const name of ['New session', 'New worktree', 'Add project']) {
      expect(screen.getByRole('menuitem', { name })).toHaveAttribute(
        'data-disabled'
      )
    }
  })

  it('enables Add project in the phone app, which has no local CLIs', async () => {
    const user = userEvent.setup()
    mocks.hasLocalMachine = false
    render(<ProjectsSidebar />)

    await user.click(screen.getByRole('button', { name: 'New' }))
    await user.click(screen.getByRole('menuitem', { name: 'Add project' }))

    expect(useProjectsStore.getState().addProjectDialogOpen).toBe(true)
  })

  it('opens the server dialog from the New menu', async () => {
    const user = userEvent.setup()
    useProjectsStore.setState({ serverDialog: null })
    render(<ProjectsSidebar />)

    await user.click(screen.getByRole('button', { name: 'New' }))
    await user.click(screen.getByRole('menuitem', { name: 'Add SSH machine' }))

    expect(useProjectsStore.getState().serverDialog).toEqual({})
  })

  it('creates a folder and switches density from the options menu', async () => {
    const user = userEvent.setup()
    render(<ProjectsSidebar />)

    await user.click(screen.getByRole('button', { name: 'Sidebar options' }))
    await user.click(screen.getByRole('menuitemradio', { name: 'Detailed' }))
    expect(useProjectsStore.getState().sidebarDensity).toBe('detailed')

    await user.click(screen.getByRole('button', { name: 'Sidebar options' }))
    await user.click(screen.getByRole('menuitem', { name: 'New folder' }))
    expect(mocks.createFolder).toHaveBeenCalledWith({ name: 'New Folder' })
  })

  it('hides the Projects section from the options menu', async () => {
    const user = userEvent.setup()
    render(<ProjectsSidebar />)
    expect(screen.getByText('No projects found')).toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: 'Sidebar options' }))
    const option = screen.getByRole('menuitemcheckbox', { name: 'Projects' })
    await user.click(option)
    expect(screen.queryByText('No projects found')).not.toBeInTheDocument()

    await user.click(option)
    expect(screen.getByText('No projects found')).toBeInTheDocument()
  })

  it('opens the command palette from Search', async () => {
    const user = userEvent.setup()
    render(<ProjectsSidebar />)

    await user.click(screen.getByRole('button', { name: 'Search' }))

    expect(useUIStore.getState().commandPaletteOpen).toBe(true)
    expect(useUIStore.getState().leftSidebarVisible).toBe(true)
  })

  it('closes the mobile drawer when Search opens the command palette', async () => {
    const user = userEvent.setup()
    const width = window.innerWidth
    window.innerWidth = 400
    try {
      render(<ProjectsSidebar />)
      await user.click(screen.getByRole('button', { name: 'Search' }))
    } finally {
      window.innerWidth = width
    }

    expect(useUIStore.getState().commandPaletteOpen).toBe(true)
    expect(useUIStore.getState().leftSidebarVisible).toBe(false)
  })

  it('opens the New Worktree modal on the PR tab once a project is selected', async () => {
    const user = userEvent.setup()
    render(<ProjectsSidebar />)
    expect(screen.getByRole('button', { name: 'Pull requests' })).toBeDisabled()

    useProjectsStore.setState({ selectedProjectId: 'project-1' })
    await user.click(
      await screen.findByRole('button', { name: 'Pull requests' })
    )

    expect(useUIStore.getState().newWorktreeModalOpen).toBe(true)
    expect(useUIStore.getState().newWorktreeModalDefaultTab).toBe('prs')
  })

  it('closes the mobile drawer from the header only on mobile', async () => {
    const user = userEvent.setup()
    const { unmount } = render(<ProjectsSidebar />)
    expect(screen.queryByRole('button', { name: 'Close sidebar' })).toBeNull()
    unmount()

    mocks.isMobile = true
    render(<ProjectsSidebar />)
    await user.click(screen.getByRole('button', { name: 'Close sidebar' }))

    expect(useUIStore.getState().leftSidebarVisible).toBe(false)
  })

  it('suppresses the webview menu on sidebar chrome', () => {
    render(<ProjectsSidebar />)

    const chrome = screen.getByRole('button', { name: 'Sidebar options' })
    expect(
      fireEvent.contextMenu(chrome, { bubbles: true, cancelable: true })
    ).toBe(false)
    expect(screen.queryByRole('menuitem')).not.toBeInTheDocument()
  })

  it('offers New project in the empty project list', async () => {
    const user = userEvent.setup()
    render(<ProjectsSidebar />)

    fireEvent.contextMenu(screen.getByText('No projects found'))
    expect(
      screen.queryByRole('menuitem', { name: 'New folder' })
    ).not.toBeInTheDocument()
    await user.click(screen.getByRole('menuitem', { name: 'New project' }))

    expect(useProjectsStore.getState().addProjectDialogOpen).toBe(true)
  })
})
