import { beforeEach, describe, expect, it } from 'vitest'
import { useGitHubItemPanelStore } from './github-item-panel-store'
import { useUIStore } from './ui-store'

const ref = (number: number) => ({
  projectPath: '/repo',
  projectId: 'project-1',
  type: 'issue' as const,
  number,
})

describe('useGitHubItemPanelStore', () => {
  beforeEach(() => {
    useGitHubItemPanelStore.setState({ items: {} })
    useUIStore.setState({
      fileBrowserVisible: false,
      rightPanelTab: 'files',
      rightPanelOpenTabs: ['files'],
    })
  })

  it('keeps one item per worktree and shows the GitHub tab', () => {
    const { openItem } = useGitHubItemPanelStore.getState()
    openItem('wt-1', ref(1))
    openItem('wt-2', ref(2))
    openItem('wt-1', ref(3))

    expect(useGitHubItemPanelStore.getState().items).toEqual({
      'wt-1': ref(3),
      'wt-2': ref(2),
    })
    const ui = useUIStore.getState()
    expect(ui.fileBrowserVisible).toBe(true)
    expect(ui.rightPanelTab).toBe('github')
    expect(ui.rightPanelOpenTabs).toEqual(['files', 'github'])
  })
})
