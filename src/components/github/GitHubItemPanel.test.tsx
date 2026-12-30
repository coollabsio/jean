import { fireEvent, screen } from '@testing-library/react'
import { beforeEach, expect, it, vi } from 'vitest'
import { render } from '@/test/test-utils'
import { GitHubItemView } from './GitHubItemPanel'

const mocks = vi.hoisted(() => ({
  provider: 'gitlab' as 'github' | 'gitlab' | 'gitea',
  mutate: vi.fn(),
}))

const issueDetail = {
  number: 1,
  title: 'Bug',
  body: 'Description',
  state: 'OPEN',
  labels: [],
  createdAt: '2026-01-01T00:00:00Z',
  author: { login: 'alice' },
  url: 'https://forge.example/acme/app/issues/1',
  comments: [],
}

const prDetail = {
  number: 2,
  title: 'Fix',
  body: 'Description',
  state: 'OPEN',
  headRefName: 'fix',
  baseRefName: 'main',
  isDraft: false,
  createdAt: '2026-01-01T00:00:00Z',
  author: { login: 'alice' },
  url: 'https://forge.example/acme/app/pull/2',
  labels: [],
  comments: [],
  reviews: [],
}

vi.mock('@/services/git-provider', async importOriginal => ({
  ...(await importOriginal<object>()),
  useProjectGitProvider: () => ({
    data: { provider: mocks.provider, host: 'forge.example' },
  }),
}))

vi.mock('@/services/github', () => {
  const emptyQuery = {
    data: undefined,
    isLoading: false,
    isFetching: false,
    error: null,
    refetch: vi.fn(),
  }
  return {
    useAddGitHubComment: () => ({
      isPending: false,
      mutate: mocks.mutate,
    }),
    useGitHubIssue: () => ({
      ...emptyQuery,
      data: issueDetail,
    }),
    useGitHubPR: () => ({
      ...emptyQuery,
      data: prDetail,
    }),
    useDependabotAlert: () => emptyQuery,
    useRepositoryAdvisory: () => emptyQuery,
  }
})

beforeEach(() => {
  mocks.provider = 'gitlab'
  mocks.mutate.mockReset()
})

it.each(['github', 'gitlab', 'gitea'] as const)(
  'shows the comment form for %s issues and pull requests',
  provider => {
    mocks.provider = provider
    const { unmount } = render(
      <GitHubItemView
        projectPath="/repo"
        projectId="p1"
        type="issue"
        number={1}
      />
    )
    expect(screen.getByLabelText('Comment')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Comment' })).toBeInTheDocument()
    unmount()

    render(
      <GitHubItemView projectPath="/repo" projectId="p1" type="pr" number={2} />
    )
    expect(screen.getByLabelText('Comment')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Comment' })).toBeInTheDocument()
  }
)

it('submits a comment on a GitLab issue', () => {
  mocks.provider = 'gitlab'
  render(
    <GitHubItemView
      projectPath="/repo"
      projectId="p1"
      type="issue"
      number={1}
    />
  )
  fireEvent.change(screen.getByLabelText('Comment'), {
    target: { value: 'Looks good' },
  })
  fireEvent.click(screen.getByRole('button', { name: 'Comment' }))
  expect(mocks.mutate).toHaveBeenCalledWith(
    {
      projectPath: '/repo',
      projectId: 'p1',
      kind: 'issue',
      number: 1,
      body: 'Looks good',
      repo: undefined,
    },
    expect.any(Object)
  )
})
