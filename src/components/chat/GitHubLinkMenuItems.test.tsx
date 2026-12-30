import { beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen, waitFor } from '@/test/test-utils'
import {
  ContextMenu,
  ContextMenuContent,
  ContextMenuTrigger,
} from '@/components/ui/context-menu'
import type * as ProjectsModule from '@/services/projects'
import type * as GitProviderModule from '@/services/git-provider'
import type * as PlatformModule from '@/lib/platform'
import { parseForgeItemUrl } from '@/lib/github-item-link'
import { GitHubLinkMenuItems } from './GitHubLinkMenuItems'

const mocks = vi.hoisted(() => ({
  providerInfo: { provider: 'gitlab', host: 'gitlab.com' },
  remotes: [{ name: 'origin', url: 'https://gitlab.com/group/sub/app.git' }],
  createWorktree: vi.fn(),
  fetchIssueContext: vi.fn(),
  fetchPullRequestContext: vi.fn(),
  investigateInNewSession: vi.fn(),
  openExternal: vi.fn(() => Promise.resolve()),
  toastLoading: vi.fn(() => 'toast-id'),
  toastSuccess: vi.fn(),
  toastError: vi.fn(),
  toastDismiss: vi.fn(),
}))

vi.mock('./context-mention-investigation', () => ({
  investigateInNewSession: mocks.investigateInNewSession,
}))

vi.mock('@/lib/platform', async importOriginal => ({
  ...(await importOriginal<typeof PlatformModule>()),
  openExternal: mocks.openExternal,
}))

vi.mock('@/lib/local-file', () => ({
  getCurrentWorktree: () => ({ id: 'wt-1', path: '/repo' }),
}))

vi.mock('@/services/projects', async importOriginal => {
  const original = await importOriginal<typeof ProjectsModule>()
  return {
    githubRepoFromUrl: original.githubRepoFromUrl,
    useWorktree: () => ({
      data: { id: 'wt-1', path: '/repo', project_id: 'proj-1' },
    }),
    useGitHubRemotes: () => ({ data: mocks.remotes }),
    useCreateWorktree: () => ({ mutateAsync: mocks.createWorktree }),
  }
})

vi.mock('@/services/git-provider', async importOriginal => ({
  ...(await importOriginal<typeof GitProviderModule>()),
  useProjectGitProvider: () => ({ data: mocks.providerInfo }),
}))

vi.mock('@/services/github', () => ({
  fetchIssueContext: mocks.fetchIssueContext,
  fetchPullRequestContext: mocks.fetchPullRequestContext,
}))

vi.mock('@/services/magic', () => ({
  useMagicPreferences: () => ({ data: null }),
}))

vi.mock('sonner', () => ({
  toast: {
    loading: mocks.toastLoading,
    success: mocks.toastSuccess,
    error: mocks.toastError,
    dismiss: mocks.toastDismiss,
  },
}))

function renderMenu(url: string) {
  const link = parseForgeItemUrl(url)
  if (!link) throw new Error(`not a forge link: ${url}`)
  render(
    <ContextMenu>
      <ContextMenuTrigger asChild>
        <button type="button">the link</button>
      </ContextMenuTrigger>
      <ContextMenuContent>
        <GitHubLinkMenuItems link={link} url={url} />
      </ContextMenuContent>
    </ContextMenu>
  )
  fireEvent.contextMenu(screen.getByText('the link'))
}

function expectNoItemActions() {
  expect(screen.getByRole('menuitem', { name: /open on web/i })).toBeVisible()
  expect(
    screen.queryByRole('menuitem', { name: /new worktree|new session/i })
  ).not.toBeInTheDocument()
}

describe('GitHubLinkMenuItems', () => {
  beforeEach(() => {
    mocks.providerInfo = { provider: 'gitlab', host: 'gitlab.com' }
    mocks.remotes = [
      { name: 'origin', url: 'https://gitlab.com/group/sub/app.git' },
    ]
    mocks.createWorktree.mockReset()
    mocks.createWorktree.mockResolvedValue({ id: 'new-wt' })
    mocks.fetchIssueContext.mockReset()
    mocks.fetchIssueContext.mockResolvedValue({ number: 7, title: 'Issue' })
    mocks.fetchPullRequestContext.mockReset()
    mocks.fetchPullRequestContext.mockResolvedValue({ number: 12, title: 'MR' })
    mocks.openExternal.mockClear()
    mocks.toastLoading.mockClear()
  })

  it('opens a GitLab merge request in a new worktree and uses MR wording', async () => {
    renderMenu(
      'https://gitlab.com/group/sub/app/-/merge_requests/12/files?x=1#note'
    )

    const item = await screen.findByRole('menuitem', {
      name: /open in new worktree/i,
    })
    expect(
      screen.getByRole('menuitem', { name: /investigate in new session/i })
    ).toBeVisible()
    fireEvent.click(item)

    await waitFor(() =>
      expect(mocks.createWorktree).toHaveBeenCalledWith({
        projectId: 'proj-1',
        prContext: { number: 12, title: 'MR' },
        background: false,
      })
    )
    expect(mocks.fetchPullRequestContext).toHaveBeenCalledWith(
      '/repo',
      'proj-1',
      { number: 12, repo: undefined }
    )
    expect(mocks.toastLoading).toHaveBeenCalledWith('Fetching MR #12…')
  })

  it('opens a Codeberg pull request on the origin repository', async () => {
    mocks.providerInfo = { provider: 'gitea', host: 'codeberg.org' }
    mocks.remotes = [
      { name: 'origin', url: 'https://codeberg.org/owner/app.git' },
    ]
    renderMenu('https://codeberg.org/owner/app/pulls/5')

    fireEvent.click(
      await screen.findByRole('menuitem', { name: /open in new worktree/i })
    )

    await waitFor(() =>
      expect(mocks.createWorktree).toHaveBeenCalledWith({
        projectId: 'proj-1',
        prContext: { number: 12, title: 'MR' },
        background: false,
      })
    )
    expect(mocks.fetchPullRequestContext).toHaveBeenCalledWith(
      '/repo',
      'proj-1',
      { number: 5, repo: undefined }
    )
    expect(mocks.toastLoading).toHaveBeenCalledWith('Fetching PR #5…')
  })

  it('hides item actions for a link to another repository', async () => {
    renderMenu('https://gitlab.com/group/sub/other/-/issues/7')

    await screen.findByRole('menuitem', { name: /open on web/i })
    expectNoItemActions()
  })

  it('hides item actions for a link to another host', async () => {
    renderMenu('https://gitlab.example.com/group/sub/app/-/issues/7')

    await screen.findByRole('menuitem', { name: /open on web/i })
    expectNoItemActions()
  })

  it('hides item actions for a GitLab link in a GitHub project', async () => {
    mocks.providerInfo = { provider: 'github', host: 'github.com' }
    mocks.remotes = [{ name: 'origin', url: 'https://github.com/acme/app.git' }]
    renderMenu('https://gitlab.com/acme/app/-/issues/7')

    await screen.findByRole('menuitem', { name: /open on web/i })
    expectNoItemActions()
  })

  it('hides item actions for a non-origin GitLab remote', async () => {
    mocks.remotes = [
      { name: 'origin', url: 'https://gitlab.com/group/sub/app.git' },
      { name: 'mirror', url: 'https://gitlab.com/group/sub/mirror.git' },
    ]
    renderMenu('https://gitlab.com/group/sub/mirror/-/issues/7')

    await screen.findByRole('menuitem', { name: /open on web/i })
    expectNoItemActions()
  })

  it('hides item actions for a GitLab link with the Gitea issues path', async () => {
    mocks.remotes = [
      { name: 'origin', url: 'https://gitlab.com/group/app.git' },
    ]
    renderMenu('https://gitlab.com/group/app/issues/7')

    await screen.findByRole('menuitem', { name: /open on web/i })
    expectNoItemActions()
  })
})
