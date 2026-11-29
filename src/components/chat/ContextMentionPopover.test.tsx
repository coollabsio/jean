import { beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, fireEvent, render, screen, waitFor } from '@/test/test-utils'
import { render as renderWithoutProviders } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createRef } from 'react'
import {
  ContextMentionPopover,
  getInvestigateLabels,
  type ContextMentionPopoverHandle,
} from './ContextMentionPopover'
import type { ContextMentionItem } from './hooks/useContextMentionData'
import type { GitHubIssue } from '@/types/github'
import { toast } from 'sonner'
import type * as EnvironmentModule from '@/lib/environment'
import type * as ContextLinkUsageModule from '@/hooks/useContextLinkUsage'

const useContextMentionDataMock = vi.hoisted(() => vi.fn())
const platform = vi.hoisted(() => ({ native: false, mobile: false }))

vi.mock('@/lib/environment', async importOriginal => ({
  ...(await importOriginal<typeof EnvironmentModule>()),
  isNativeApp: () => platform.native,
}))

vi.mock('sonner', () => ({
  toast: { error: vi.fn(), info: vi.fn() },
}))

vi.mock('@/hooks/use-mobile', () => ({
  useIsMobile: () => platform.mobile,
}))

const items: [ContextMentionItem, ContextMentionItem] = [
  {
    id: 'issue:123',
    type: 'issue',
    label: '#123',
    title: 'Fix login bug',
  },
  {
    id: 'pr:45',
    type: 'pr',
    label: 'PR #45',
    title: 'Add context mentions',
  },
]

const linkUsage = vi.hoisted(() => ({
  getMatches: vi.fn((): unknown[] => []),
  open: vi.fn(),
}))

vi.mock('@/hooks/useContextLinkUsage', async importOriginal => ({
  ...(await importOriginal<typeof ContextLinkUsageModule>()),
  useContextLinkUsage: () => ({ getMatches: linkUsage.getMatches }),
  openContextLinkMatch: linkUsage.open,
}))

vi.mock('@/components/worktree/IssuePreviewModal', () => ({
  IssuePreviewModal: ({ type, number }: { type: string; number: number }) => (
    <div role="dialog">
      Preview {type} {number}
    </div>
  ),
}))

vi.mock('./hooks/useContextMentionData', () => ({
  useContextMentionData: (...args: unknown[]) => {
    const result = useContextMentionDataMock(...args)
    return { sections: result.groups, ...result }
  },
}))

describe('ContextMentionPopover', () => {
  beforeEach(() => {
    platform.native = false
    platform.mobile = false
    linkUsage.getMatches.mockReset().mockReturnValue([])
    linkUsage.open.mockReset()
    useContextMentionDataMock.mockImplementation(() => ({
      groups: [
        { id: 'issue', heading: 'GitHub Issues', items: [items[0]] },
        { id: 'pr', heading: 'GitHub Pull Requests', items: [items[1]] },
      ],
      isFetching: false,
    }))
  })

  beforeAll(() => {
    class ResizeObserverMock {
      observe = vi.fn()
      unobserve = vi.fn()
      disconnect = vi.fn()
    }

    vi.stubGlobal('ResizeObserver', ResizeObserverMock)
    Element.prototype.scrollIntoView = vi.fn()
  })

  it('renders grouped context mention results', () => {
    render(
      <ContextMentionPopover
        projectPath="/tmp/repo"
        projectId="project-1"
        open
        onOpenChange={vi.fn()}
        onSelectContext={vi.fn()}
        searchQuery="123"
        anchorPosition={{ top: 0, left: 0 }}
        containerWidth={480}
      />
    )

    expect(screen.getByText('GitHub Issues')).toBeInTheDocument()
    expect(screen.getByText('GitHub Pull Requests')).toBeInTheDocument()
    expect(screen.getByText('#123')).toBeInTheDocument()
    expect(screen.getByText('Fix login bug')).toBeInTheDocument()
    expect(screen.getByText('PR #45')).toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: 'Refresh context links' })
        .parentElement
    ).toContainElement(
      screen.getByRole('button', { name: 'Include closed/merged' })
    )
  })

  it('shows a tab with 0 for an empty section and keeps it selectable', () => {
    useContextMentionDataMock.mockImplementation(() => ({
      groups: [{ id: 'issue', heading: 'GitHub Issues', items: [items[0]] }],
      sections: [
        { id: 'issue', heading: 'GitHub Issues', items: [items[0]] },
        { id: 'pr', heading: 'GitHub Pull Requests', items: [] },
      ],
      isFetching: false,
      loadMoreDiscussions: vi.fn(),
    }))
    render(
      <ContextMentionPopover
        projectPath="/tmp/repo"
        projectId="project-1"
        open
        onOpenChange={vi.fn()}
        onSelectContext={vi.fn()}
        searchQuery=""
        anchorPosition={{ top: 0, left: 0 }}
        containerWidth={480}
      />
    )

    const prTab = screen.getByRole('tab', { name: /^PRs\s*0$/ })
    fireEvent.click(prTab)
    expect(prTab).toHaveAttribute('aria-selected', 'true')
    expect(screen.queryByText('Fix login bug')).not.toBeInTheDocument()
  })

  it('opens the issue preview without selecting or closing the list', () => {
    const onOpenChange = vi.fn()
    const onSelectContext = vi.fn()
    useContextMentionDataMock.mockImplementation(() => ({
      groups: [
        {
          id: 'issue',
          heading: 'GitHub Issues',
          items: [{ ...items[0], issue: { number: 123 } as GitHubIssue }],
        },
      ],
      isFetching: false,
    }))
    render(
      <ContextMentionPopover
        projectPath="/tmp/repo"
        projectId="project-1"
        open
        onOpenChange={onOpenChange}
        onSelectContext={onSelectContext}
        searchQuery=""
        anchorPosition={{ top: 0, left: 0 }}
      />
    )

    fireEvent.click(screen.getByRole('button', { name: 'Preview #123' }))

    expect(screen.getByText('Preview issue 123')).toBeInTheDocument()
    expect(onSelectContext).not.toHaveBeenCalled()
    expect(onOpenChange).not.toHaveBeenCalled()
  })

  it('opens the existing investigation instead of starting a new one', () => {
    const match = {
      worktreeId: 'wt-1',
      worktreeName: 'fix-login',
      worktreePath: '/tmp/wt-1',
      sessionId: 'session-2',
      sessionName: 'Investigate #123',
    }
    linkUsage.getMatches.mockReturnValue([match])
    const onSelectContext = vi.fn()
    useContextMentionDataMock.mockImplementation(() => ({
      groups: [
        {
          id: 'issue',
          heading: 'GitHub Issues',
          items: [{ ...items[0], issue: { number: 123 } as GitHubIssue }],
        },
      ],
      isFetching: false,
    }))
    render(
      <ContextMentionPopover
        projectPath="/tmp/repo"
        projectId="project-1"
        sessionId="session-1"
        open
        onOpenChange={vi.fn()}
        onSelectContext={onSelectContext}
        searchQuery=""
        anchorPosition={{ top: 0, left: 0 }}
      />
    )

    expect(screen.getByTestId('context-link-badge')).toHaveTextContent(
      'fix-login › Investigate #123'
    )
    fireEvent.click(
      screen.getByRole('button', {
        name: 'Open existing investigation of #123',
      })
    )

    expect(linkUsage.open).toHaveBeenCalledWith(match)
    expect(onSelectContext).not.toHaveBeenCalled()

    // Attaching context to the current session is still allowed
    fireEvent.click(screen.getByText('Fix login bug'))
    expect(onSelectContext).toHaveBeenCalledWith(
      expect.objectContaining({ id: 'issue:123' }),
      false
    )
  })

  it('searches from the menu without changing the chat query', () => {
    render(
      <ContextMentionPopover
        projectPath="/tmp/repo"
        projectId="project-1"
        open
        onOpenChange={vi.fn()}
        onSelectContext={vi.fn()}
        searchQuery="123"
        anchorPosition={{ top: 0, left: 0 }}
      />
    )

    const search = screen.getByRole('combobox', {
      name: 'Search issues and context links',
    })
    fireEvent.change(search, { target: { value: 'login failure details' } })

    expect(useContextMentionDataMock).toHaveBeenLastCalledWith(
      expect.objectContaining({ query: 'login failure details' })
    )
    fireEvent.change(search, { target: { value: '' } })
    expect(useContextMentionDataMock).toHaveBeenLastCalledWith(
      expect.objectContaining({ query: '123' })
    )
  })

  it('moves up to worse matches because the list renders bottom-up', () => {
    const onSelectContext = vi.fn()
    render(
      <ContextMentionPopover
        projectPath="/tmp/repo"
        projectId="project-1"
        open
        onOpenChange={vi.fn()}
        onSelectContext={onSelectContext}
        searchQuery=""
        anchorPosition={{ top: 0, left: 0 }}
      />
    )

    const search = screen.getByRole('combobox', {
      name: 'Search issues and context links',
    })
    fireEvent.keyDown(search, { key: 'ArrowUp' })
    fireEvent.keyDown(search, { key: 'Enter' })
    expect(onSelectContext).toHaveBeenLastCalledWith(items[1], false)

    fireEvent.keyDown(search, { key: 'ArrowDown' })
    fireEvent.keyDown(search, { key: 'Enter' })
    expect(onSelectContext).toHaveBeenLastCalledWith(items[0], false)
  })

  it('adds an item on row click and investigates from the action button', () => {
    const onSelectContext = vi.fn()
    render(
      <ContextMentionPopover
        projectPath="/tmp/repo"
        projectId="project-1"
        open
        onOpenChange={vi.fn()}
        onSelectContext={onSelectContext}
        searchQuery=""
        anchorPosition={{ top: 0, left: 0 }}
      />
    )

    fireEvent.click(screen.getByText('Fix login bug'))
    expect(onSelectContext).toHaveBeenCalledWith(items[0], false)

    fireEvent.click(
      screen.getByRole('button', {
        name: 'Add PR #45 and start investigating',
      })
    )
    expect(onSelectContext).toHaveBeenCalledWith(items[1], true)
  })

  it('investigates a PR row in a new worktree, not the current session', () => {
    const onSelectContext = vi.fn()
    const onInvestigateInNewSession = vi.fn()
    render(
      <ContextMentionPopover
        projectPath="/tmp/repo"
        projectId="project-1"
        open
        onOpenChange={vi.fn()}
        onSelectContext={onSelectContext}
        onInvestigateInNewSession={onInvestigateInNewSession}
        searchQuery=""
        anchorPosition={{ top: 0, left: 0 }}
      />
    )

    fireEvent.click(
      screen.getByRole('button', {
        name: 'Investigate PR #45 in a new worktree',
      })
    )
    expect(onInvestigateInNewSession).toHaveBeenCalledWith([items[1]], false)
    expect(onSelectContext).not.toHaveBeenCalled()
  })

  it('uses Shift+Enter to investigate the selected issue', () => {
    const onSelectContext = vi.fn()
    render(
      <ContextMentionPopover
        projectPath="/tmp/repo"
        projectId="project-1"
        open
        onOpenChange={vi.fn()}
        onSelectContext={onSelectContext}
        searchQuery=""
        anchorPosition={{ top: 0, left: 0 }}
      />
    )

    fireEvent.keyDown(screen.getByRole('combobox'), {
      key: 'Enter',
      shiftKey: true,
    })
    expect(onSelectContext).toHaveBeenCalledWith(items[0], true)
  })

  it('shows keyboard hints in tooltips on native desktop', async () => {
    platform.native = true
    render(
      <ContextMentionPopover
        projectPath="/tmp/repo"
        projectId="project-1"
        open
        onOpenChange={vi.fn()}
        onSelectContext={vi.fn()}
        searchQuery=""
        anchorPosition={{ top: 0, left: 0 }}
      />
    )

    expect(screen.queryByText('Shift+Enter')).not.toBeInTheDocument()
    fireEvent.focus(
      screen.getByRole('button', {
        name: `Add ${items[0].label} and start investigating`,
      })
    )
    expect(await screen.findByRole('tooltip')).toHaveTextContent('Shift+Enter')
  })

  it('hides keyboard hints on mobile and web access', () => {
    platform.native = true
    platform.mobile = true
    const props = {
      projectPath: '/tmp/repo',
      projectId: 'project-1',
      open: true,
      onOpenChange: vi.fn(),
      onSelectContext: vi.fn(),
      searchQuery: '',
      anchorPosition: { top: 0, left: 0 },
    }
    const { rerender } = render(<ContextMentionPopover {...props} />)
    expect(screen.queryByText('Shift+Enter')).not.toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: 'Refresh context links' })
    ).toBeInTheDocument()
    expect(
      screen.getByRole('button', {
        name: `Add ${items[0].label} and start investigating`,
      })
    ).not.toHaveTextContent('Investigate')
    expect(
      screen.queryByRole('button', { name: /to session context/ })
    ).not.toBeInTheDocument()

    platform.native = false
    platform.mobile = false
    rerender(<ContextMentionPopover {...props} />)
    expect(screen.queryByText('Shift+Enter')).not.toBeInTheDocument()
  })

  it('narrows to one tab, and a search switches back to all sections', () => {
    render(
      <ContextMentionPopover
        projectPath="/tmp/repo"
        projectId="project-1"
        open
        onOpenChange={vi.fn()}
        onSelectContext={vi.fn()}
        searchQuery=""
        anchorPosition={{ top: 0, left: 0 }}
      />
    )

    fireEvent.click(screen.getByRole('tab', { name: /Issues/ }))
    expect(screen.getByText('Fix login bug')).toBeInTheDocument()
    expect(screen.queryByText('Add context mentions')).not.toBeInTheDocument()

    fireEvent.change(screen.getByPlaceholderText('Search all sections...'), {
      target: { value: 'context' },
    })
    expect(screen.getByRole('tab', { name: /All/ })).toHaveAttribute(
      'aria-selected',
      'true'
    )
    expect(screen.getByText('Fix login bug')).toBeInTheDocument()
    expect(screen.getByText('Add context mentions')).toBeInTheDocument()
  })

  it('loads more discussions and asks for the next GitHub page', () => {
    const discussions = Array.from(
      { length: 10 },
      (_, index): ContextMentionItem => ({
        id: `discussion:${index + 1}`,
        type: 'discussion',
        label: `Discussion #${index + 1}`,
        title: `Discussion ${index + 1}`,
      })
    )
    const loadMoreDiscussions = vi.fn()
    useContextMentionDataMock.mockImplementation(
      ({ discussionLimit }: { discussionLimit: number }) => ({
        groups: [
          {
            id: 'discussion',
            heading: 'GitHub Discussions',
            items: discussions.slice(0, discussionLimit),
            hasMore: true,
          },
        ],
        isFetching: false,
        loadMoreDiscussions,
      })
    )

    render(
      <ContextMentionPopover
        projectPath="/tmp/repo"
        projectId="project-1"
        open
        onOpenChange={vi.fn()}
        onSelectContext={vi.fn()}
        searchQuery=""
        anchorPosition={{ top: 0, left: 0 }}
      />
    )

    expect(screen.queryByText('Discussion 9')).not.toBeInTheDocument()
    fireEvent.click(
      screen.getByRole('button', { name: 'Load more discussions' })
    )
    expect(screen.getByText('Discussion 9')).toBeInTheDocument()
    expect(loadMoreDiscussions).toHaveBeenCalledWith(16)
  })

  it('loads more issues and PRs independently, then resets for a new search', () => {
    const issues = Array.from(
      { length: 10 },
      (_, index): ContextMentionItem => ({
        ...items[0],
        type: 'issue',
        id: `issue:${index + 1}`,
        label: `#${index + 1}`,
        title: `Issue ${index + 1}`,
      })
    )
    const prs = Array.from(
      { length: 10 },
      (_, index): ContextMentionItem => ({
        ...items[1],
        type: 'pr',
        id: `pr:${index + 1}`,
        label: `PR #${index + 1}`,
        title: `Pull request ${index + 1}`,
      })
    )
    useContextMentionDataMock.mockImplementation(
      ({ issueLimit, prLimit }: { issueLimit: number; prLimit: number }) => ({
        groups: [
          {
            id: 'issue',
            heading: 'GitHub Issues',
            items: issues.slice(0, issueLimit),
            hasMore: issues.length > issueLimit,
          },
          {
            id: 'pr',
            heading: 'GitHub Pull Requests',
            items: prs.slice(0, prLimit),
            hasMore: prs.length > prLimit,
          },
        ],
        isFetching: false,
      })
    )

    const onSelectContext = vi.fn()
    render(
      <ContextMentionPopover
        projectPath="/tmp/repo"
        projectId="project-1"
        open
        onOpenChange={vi.fn()}
        onSelectContext={onSelectContext}
        searchQuery=""
        anchorPosition={{ top: 0, left: 0 }}
      />
    )

    expect(screen.queryByText('Issue 9')).not.toBeInTheDocument()
    expect(screen.queryByText('Pull request 9')).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Load more issues' }))
    expect(screen.getByText('Issue 9')).toBeInTheDocument()
    expect(screen.queryByText('Pull request 9')).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Load more issues' })
    ).toBeNull()

    const search = screen.getByRole('combobox')
    for (let index = 0; index < 8; index++) {
      fireEvent.keyDown(search, { key: 'ArrowUp' })
    }
    fireEvent.keyDown(search, { key: 'Enter' })
    expect(onSelectContext).toHaveBeenCalledWith(issues[8], false)

    fireEvent.click(
      screen.getByRole('button', { name: 'Load more pull requests' })
    )
    expect(screen.getByText('Pull request 9')).toBeInTheDocument()
    fireEvent.change(search, { target: { value: 'new search' } })
    expect(screen.queryByText('Issue 9')).not.toBeInTheDocument()
    expect(screen.queryByText('Pull request 9')).not.toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: 'Load more issues' })
    ).toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: 'Load more pull requests' })
    ).toBeInTheDocument()
  })

  it('keeps loaded issues after reopening until refresh', async () => {
    const issues = Array.from(
      { length: 10 },
      (_, index): ContextMentionItem => ({
        ...items[0],
        id: `issue:${index + 1}`,
        label: `#${index + 1}`,
        title: `Issue ${index + 1}`,
      })
    )
    useContextMentionDataMock.mockImplementation(
      ({ issueLimit }: { issueLimit: number }) => ({
        groups: [
          {
            id: 'issue',
            heading: 'GitHub Issues',
            items: issues.slice(0, issueLimit),
            hasMore: issues.length > issueLimit,
          },
        ],
        isFetching: false,
      })
    )
    const popover = (
      <ContextMentionPopover
        projectPath="/tmp/cached-repo"
        projectId="cached-project"
        open
        onOpenChange={vi.fn()}
        onSelectContext={vi.fn()}
        searchQuery=""
        anchorPosition={{ top: 0, left: 0 }}
      />
    )

    const first = render(popover)
    fireEvent.click(screen.getByRole('button', { name: 'Load more issues' }))
    expect(screen.getByText('Issue 9')).toBeInTheDocument()
    first.unmount()

    render(popover)
    expect(screen.getByText('Issue 9')).toBeInTheDocument()

    fireEvent.click(
      screen.getByRole('button', { name: 'Refresh context links' })
    )
    await waitFor(() =>
      expect(screen.queryByText('Issue 9')).not.toBeInTheDocument()
    )
  })

  it('investigates checked issues and PRs together, skipping investigated ones', () => {
    const investigated: ContextMentionItem = {
      id: 'issue:7',
      type: 'issue',
      label: '#7',
      title: 'Already investigated',
      issue: { number: 7 } as GitHubIssue,
    }
    useContextMentionDataMock.mockImplementation(() => ({
      groups: [
        {
          id: 'issue',
          heading: 'GitHub Issues',
          items: [items[0], investigated],
        },
        { id: 'pr', heading: 'GitHub Pull Requests', items: [items[1]] },
      ],
      isFetching: false,
    }))
    linkUsage.getMatches.mockImplementation((ref?: unknown) =>
      (ref as { id?: unknown } | undefined)?.id === 7 ? [{}] : []
    )
    const onInvestigateInNewSession = vi.fn()
    const onSelectContext = vi.fn()
    render(
      <ContextMentionPopover
        projectPath="/tmp/repo"
        projectId="project-1"
        open
        onOpenChange={vi.fn()}
        onSelectContext={onSelectContext}
        onInvestigateInNewSession={onInvestigateInNewSession}
        searchQuery=""
        anchorPosition={{ top: 0, left: 0 }}
      />
    )

    fireEvent.click(screen.getByRole('checkbox', { name: 'Select #123' }))
    fireEvent.click(screen.getByRole('checkbox', { name: 'Select #7' }))
    fireEvent.click(screen.getByRole('checkbox', { name: 'Select PR #45' }))
    expect(onSelectContext).not.toHaveBeenCalled()
    fireEvent.click(
      screen.getByRole('button', {
        name: 'Investigate in one session + 1 new worktree',
      })
    )

    expect(onInvestigateInNewSession).toHaveBeenCalledWith(
      [items[0], items[1]],
      false
    )

    fireEvent.click(
      screen.getByRole('button', {
        name: 'Investigate in separate sessions + 1 new worktree',
      })
    )
    expect(onInvestigateInNewSession).toHaveBeenLastCalledWith(
      [items[0], items[1]],
      true
    )
    expect(toast.info).toHaveBeenCalledWith(
      'Skipped 1 already investigated item'
    )
  })

  it('moves and checks items with arrows and Space outside text fields', () => {
    const onInvestigateInNewSession = vi.fn()
    const onSelectContext = vi.fn()
    render(
      <ContextMentionPopover
        projectPath="/tmp/repo"
        projectId="project-1"
        open
        onOpenChange={vi.fn()}
        onSelectContext={onSelectContext}
        onInvestigateInNewSession={onInvestigateInNewSession}
        searchQuery=""
        anchorPosition={{ top: 0, left: 0 }}
      />
    )

    const issueCheckbox = screen.getByRole('checkbox', { name: 'Select #123' })
    const prCheckbox = screen.getByRole('checkbox', { name: 'Select PR #45' })
    fireEvent.click(issueCheckbox)
    expect(issueCheckbox).toBeChecked()

    // Focus stays on the clicked checkbox; keys act on the highlighted row
    fireEvent.keyDown(issueCheckbox, { key: 'ArrowUp' })
    fireEvent.keyDown(issueCheckbox, { key: ' ' })
    expect(prCheckbox).toBeChecked()
    expect(issueCheckbox).toBeChecked()
    fireEvent.keyDown(issueCheckbox, { key: 'ArrowDown' })
    fireEvent.keyDown(issueCheckbox, { key: ' ' })
    expect(issueCheckbox).not.toBeChecked()

    // Space in the search field types; it does not toggle
    const search = screen.getByRole('combobox')
    fireEvent.keyDown(search, { key: ' ' })
    expect(issueCheckbox).not.toBeChecked()

    fireEvent.keyDown(issueCheckbox, { key: ' ' })
    fireEvent.keyDown(search, { key: 'Enter', ctrlKey: true })
    expect(onInvestigateInNewSession).toHaveBeenCalledWith(
      [items[1], items[0]],
      true
    )
    expect(onSelectContext).not.toHaveBeenCalled()
  })

  it('toggles the highlighted row with Shift+Space from text fields', () => {
    const handleRef = createRef<ContextMentionPopoverHandle>()
    render(
      <ContextMentionPopover
        projectPath="/tmp/repo"
        projectId="project-1"
        open
        onOpenChange={vi.fn()}
        onSelectContext={vi.fn()}
        onInvestigateInNewSession={vi.fn()}
        searchQuery=""
        anchorPosition={{ top: 0, left: 0 }}
        handleRef={handleRef}
      />
    )

    const issueCheckbox = screen.getByRole('checkbox', { name: 'Select #123' })
    const prCheckbox = screen.getByRole('checkbox', { name: 'Select PR #45' })

    // Chat textarea path: the parent calls the handle
    act(() => {
      expect(handleRef.current?.toggleCurrent()).toBe(true)
    })
    expect(issueCheckbox).toBeChecked()

    // Search field path: Shift+Space toggles, plain Space types
    const search = screen.getByRole('combobox')
    fireEvent.keyDown(search, { key: 'ArrowUp' })
    fireEvent.keyDown(search, { key: ' ' })
    expect(prCheckbox).not.toBeChecked()
    fireEvent.keyDown(search, { key: ' ', shiftKey: true })
    expect(prCheckbox).toBeChecked()
    fireEvent.keyDown(search, { key: ' ', shiftKey: true })
    expect(prCheckbox).not.toBeChecked()
  })

  it('investigates checked items in one session with Mod+Shift+Enter', () => {
    const onInvestigateInNewSession = vi.fn()
    render(
      <ContextMentionPopover
        projectPath="/tmp/repo"
        projectId="project-1"
        open
        onOpenChange={vi.fn()}
        onSelectContext={vi.fn()}
        onInvestigateInNewSession={onInvestigateInNewSession}
        searchQuery=""
        anchorPosition={{ top: 0, left: 0 }}
      />
    )

    const checkbox = screen.getByRole('checkbox', { name: 'Select #123' })
    fireEvent.click(checkbox)
    fireEvent.keyDown(checkbox, { key: 'Enter', metaKey: true, shiftKey: true })
    expect(onInvestigateInNewSession).toHaveBeenCalledWith([items[0]], false)
  })

  it('opens the existing session from its badge', () => {
    const match = {
      worktreeId: 'wt-1',
      worktreeName: 'main',
      worktreePath: '/tmp/repo',
      sessionId: 'session-2',
      sessionName: 'Investigate #123',
    }
    linkUsage.getMatches.mockReturnValue([match])
    useContextMentionDataMock.mockImplementation(() => ({
      groups: [
        {
          id: 'issue',
          heading: 'GitHub Issues',
          items: [{ ...items[0], issue: { number: 123 } as GitHubIssue }],
        },
      ],
      isFetching: false,
    }))
    const onOpenChange = vi.fn()
    render(
      <ContextMentionPopover
        projectPath="/tmp/repo"
        projectId="project-1"
        open
        onOpenChange={onOpenChange}
        onSelectContext={vi.fn()}
        searchQuery=""
        anchorPosition={{ top: 0, left: 0 }}
      />
    )

    fireEvent.click(screen.getByTestId('context-link-badge'))

    expect(linkUsage.open).toHaveBeenCalledWith(match)
    expect(onOpenChange).toHaveBeenCalledWith(false)
  })

  it('refreshes only context queries for the current project', async () => {
    const client = new QueryClient()
    const refreshedKeys = [
      ['github', 'issues', '/tmp/repo', 'open', 'project-1'],
      ['github', 'prs', '/tmp/repo', 'open', 'project-1'],
      ['github', 'issue-search', '/tmp/repo', 'login'],
      ['github', 'security-alerts', '/tmp/repo', 'open'],
      ['linear', 'issues', 'project-1'],
    ]
    const untouchedKeys = [
      ['github', 'issues', '/tmp/other', 'open', 'project-2'],
      ['github', 'labels', '/tmp/repo'],
      ['linear', 'issues', 'project-2'],
    ]
    for (const key of [...refreshedKeys, ...untouchedKeys]) {
      client.setQueryData(key, [])
    }

    renderWithoutProviders(
      <QueryClientProvider client={client}>
        <ContextMentionPopover
          projectPath="/tmp/repo"
          projectId="project-1"
          open
          onOpenChange={vi.fn()}
          onSelectContext={vi.fn()}
          searchQuery=""
          anchorPosition={{ top: 0, left: 0 }}
        />
      </QueryClientProvider>
    )

    fireEvent.click(
      screen.getByRole('button', { name: 'Refresh context links' })
    )
    await waitFor(() => {
      for (const key of refreshedKeys) {
        expect(client.getQueryState(key)?.isInvalidated).toBe(true)
      }
    })
    for (const key of untouchedKeys) {
      expect(client.getQueryState(key)?.isInvalidated).toBe(false)
    }
  })

  it('blocks a second refresh while the first refresh runs', async () => {
    const client = new QueryClient()
    const pending: (() => void)[] = []
    vi.spyOn(client, 'invalidateQueries').mockImplementation(
      () =>
        new Promise<void>(resolve => {
          pending.push(resolve)
        })
    )

    renderWithoutProviders(
      <QueryClientProvider client={client}>
        <ContextMentionPopover
          projectPath="/tmp/repo"
          projectId="project-1"
          open
          onOpenChange={vi.fn()}
          onSelectContext={vi.fn()}
          searchQuery=""
          anchorPosition={{ top: 0, left: 0 }}
        />
      </QueryClientProvider>
    )

    const refresh = screen.getByRole('button', {
      name: 'Refresh context links',
    })
    fireEvent.click(refresh)
    expect(refresh).toBeDisabled()
    await act(async () => pending.forEach(resolve => resolve()))
    expect(refresh).not.toBeDisabled()
  })

  it.each([
    {
      name: 'ignores a missing Linear API key',
      github: undefined,
      linear: new Error('No Linear API key configured. Add one in Settings'),
      toast: null,
    },
    {
      name: 'reports a GitHub failure',
      github: new Error('gh auth failed'),
      linear: new Error('No Linear API key configured. Add one in Settings'),
      toast: 'Failed to refresh context links: Error: gh auth failed',
    },
  ])('$name on refresh', async ({ github, linear, toast: expected }) => {
    const client = new QueryClient()
    vi.spyOn(client, 'invalidateQueries').mockImplementation(filters => {
      const predicate = (filters as { predicate: (q: unknown) => boolean })
        .predicate
      const matches = (queryKey: string[]) => predicate({ queryKey })
      const error =
        (matches(['github', 'issues', '/tmp/repo']) && github) ||
        (matches(['linear', 'issues', 'project-1']) && linear)
      return error ? Promise.reject(error) : Promise.resolve()
    })
    const toastError = vi.mocked(toast.error)
    toastError.mockClear()

    renderWithoutProviders(
      <QueryClientProvider client={client}>
        <ContextMentionPopover
          projectPath="/tmp/repo"
          projectId="project-1"
          open
          onOpenChange={vi.fn()}
          onSelectContext={vi.fn()}
          searchQuery=""
          anchorPosition={{ top: 0, left: 0 }}
        />
      </QueryClientProvider>
    )

    const refresh = screen.getByRole('button', {
      name: 'Refresh context links',
    })
    fireEvent.click(refresh)
    await waitFor(() => expect(refresh).not.toBeDisabled())
    if (expected) expect(toastError).toHaveBeenCalledWith(expected)
    else expect(toastError).not.toHaveBeenCalled()
  })
})

describe('getInvestigateLabels', () => {
  const [issueItem, prItem] = items
  it('offers only new worktrees when only PRs are checked', () => {
    expect(getInvestigateLabels([prItem, { ...prItem, id: 'pr:46' }])).toEqual({
      action: 'Investigate in 2 new worktrees',
    })
  })

  it('keeps the session labels when no PR is checked', () => {
    expect(
      getInvestigateLabels([issueItem, { ...issueItem, id: 'issue:124' }])
    ).toEqual({
      action: 'Investigate 2 in one session',
      separate: 'Investigate 2 in separate sessions',
    })
  })
})
