import { act, renderHook } from '@testing-library/react'
import { beforeEach, describe, expect, it } from 'vitest'
import { useGitHubItemPanelStore } from '@/store/github-item-panel-store'
import { useUIStore } from '@/store/ui-store'
import { useContextViewer } from './useContextViewer'

describe('useContextViewer', () => {
  beforeEach(() => {
    useGitHubItemPanelStore.setState({ items: {} })
  })

  function render() {
    return renderHook(() =>
      useContextViewer({
        activeSessionId: 'session-1',
        worktreeId: 'worktree-1',
        activeWorktreePath: '/repo/worktree',
        projectId: 'project-1',
      })
    ).result
  }

  it('opens an issue context in the right panel GitHub tab', () => {
    const result = render()

    act(() => {
      result.current.handleViewIssue({
        number: 42,
        title: 'Issue',
        commentCount: 0,
        repoOwner: 'owner',
        repoName: 'repo',
      })
    })

    expect(useGitHubItemPanelStore.getState().items['worktree-1']).toEqual({
      projectPath: '/repo/worktree',
      projectId: 'project-1',
      type: 'issue',
      number: 42,
      repo: 'owner/repo',
    })
    expect(useUIStore.getState().rightPanelTab).toBe('github')
    expect(result.current.viewingContext).toBeNull()
  })

  it('opens a PR context in the right panel GitHub tab', () => {
    const result = render()

    act(() => {
      result.current.handleViewPR({
        number: 77,
        title: 'PR',
        commentCount: 0,
        reviewCount: 0,
        repoOwner: 'owner',
        repoName: 'repo',
      })
    })

    expect(
      useGitHubItemPanelStore.getState().items['worktree-1']
    ).toMatchObject({ type: 'pr', number: 77, repo: 'owner/repo' })
  })
})
