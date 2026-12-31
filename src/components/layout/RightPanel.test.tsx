import { fireEvent, render, screen } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { TooltipProvider } from '@/components/ui/tooltip'
import { useUIStore } from '@/store/ui-store'
import { useProjectsStore } from '@/store/projects-store'
import type { GitHubItemRef } from '@/store/github-item-panel-store'
import { RightPanel } from './RightPanel'

const mocks = vi.hoisted(() => ({ attached: [] as unknown[] }))

vi.mock('@/components/chat/TerminalView', () => ({
  TerminalView: () => <div>terminal view</div>,
}))
vi.mock('@/components/browser/BrowserView', () => ({
  BrowserView: () => <div>browser view</div>,
}))
vi.mock('@/components/file-browser/FileBrowserSidebar', () => ({
  FileBrowserSidebar: () => <div>files view</div>,
}))
vi.mock('@/components/github/GitHubItemPanel', () => ({
  GitHubItemView: () => <div>github view</div>,
}))
vi.mock('@/components/github/use-attached-github-items', () => ({
  useAttachedGitHubItems: () => mocks.attached,
}))
vi.mock('@/services/projects', () => ({
  useProjects: () => ({ data: [] }),
  useWorktree: () => ({
    data: { id: 'wt-1', path: '/tmp/wt-1', project_id: 'p-1' },
  }),
}))
vi.mock('@/services/git-provider', () => ({
  providerLabels: () => ({ pullRequestShort: 'PR' }),
  useProjectGitProvider: () => ({ data: undefined }),
}))

const renderPanel = () =>
  render(
    <TooltipProvider>
      <RightPanel />
    </TooltipProvider>
  )

describe('RightPanel default tab', () => {
  beforeEach(() => {
    mocks.attached = []
    useProjectsStore.setState({ selectedWorktreeId: 'wt-1' })
    useUIStore.setState({
      fileBrowserVisible: true,
      rightPanelTab: 'github',
      rightPanelOpenTabs: ['github'],
      rightPanelOpenedOnTab: false,
    })
  })

  it('shows Files when nothing else is open, and closing it hides the panel', () => {
    renderPanel()
    expect(screen.getByText('files view')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'Close Files tab' }))
    expect(useUIStore.getState().fileBrowserVisible).toBe(false)
  })

  it('does not add Files when another tab is open', () => {
    useUIStore.setState({
      rightPanelTab: 'terminal',
      rightPanelOpenTabs: ['terminal'],
    })
    renderPanel()
    expect(screen.getByText('terminal view')).toBeInTheDocument()
    expect(screen.queryByTestId('right-panel-tab-files')).toBeNull()
  })

  it('shows the attached item instead of Files', () => {
    const issue: GitHubItemRef = {
      type: 'issue',
      number: 1,
      projectPath: '/tmp/p',
    } as GitHubItemRef
    mocks.attached = [issue]
    renderPanel()
    expect(screen.getByText('github view')).toBeInTheDocument()
    expect(screen.queryByTestId('right-panel-tab-files')).toBeNull()
  })
})
