import type { ReactNode } from 'react'
import { renderHook, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { expect, it, vi } from 'vitest'
import { invoke } from '@/lib/transport'
import type { Project } from '@/types/projects'
import type { GitHubViewTab } from './github-view-items'
import { useGitHubViewData } from './useGitHubViewData'

vi.mock('@/lib/transport', async importOriginal => ({
  ...(await importOriginal<object>()),
  invoke: vi.fn(),
  invokeForOptionalServer: (_: unknown, command: string) =>
    vi.mocked(invoke)(command, {}),
}))
vi.mock('@/services/chat', async importOriginal => ({
  ...(await importOriginal<object>()),
  useAllSessions: () => ({ data: undefined }),
}))
vi.mock('@/lib/environment', async importOriginal => ({
  ...(await importOriginal<object>()),
  hasBackend: () => true,
  hasBackendTransport: () => true,
}))

const wrapper = () => {
  const client = new QueryClient()
  return function Wrapper({ children }: { children: ReactNode }) {
    return <QueryClientProvider client={client}>{children}</QueryClientProvider>
  }
}

const copy = (id: string, extra: Partial<Project> = {}) =>
  ({ id, name: 'web', path: `/${id}`, ...extra }) as Project

it('finds worktrees of an item on the other online servers', async () => {
  const local = copy('web')
  const dev = copy('dev:web', { serverId: 'dev', serverName: 'Dev server' })
  const off = copy('off:web', { serverId: 'off', offline: true })
  vi.mocked(invoke).mockImplementation((async (
    command: string,
    args: { projectId?: string }
  ) => {
    if (command === 'list_github_issues')
      return {
        issues: [{ number: 7, title: 'Bug', state: 'OPEN', labels: [] }],
        totalCount: 1,
      }
    if (command === 'list_worktrees')
      return args.projectId === 'web'
        ? []
        : [{ id: 'dev:wt', name: 'issue-7', path: '/wt', issue_number: 7 }]
    if (command === 'list_github_discussions')
      return { discussions: [], hasNextPage: false }
    return command === 'get_context_link_usage' ? {} : []
  }) as never)

  const params = {
    enabled: true,
    projects: [local],
    repos: [{ primary: local, copies: [local, dev, off], repoKey: 'k' }],
    tab: 'issues' as const,
    query: '',
    includeClosed: false,
  }
  const { result } = renderHook(() => useGitHubViewData(params), {
    wrapper: wrapper(),
  })
  await waitFor(() =>
    expect(result.current.groups[0]?.entries[0]?.matches).toEqual([
      expect.objectContaining({
        worktreeId: 'dev:wt',
        projectId: 'dev:web',
        serverName: 'Dev server',
      }),
    ])
  )
  expect(invoke).not.toHaveBeenCalledWith('list_worktrees', {
    projectId: 'off:web',
  })
})

it('shows only what each project can list and loads a tracker on demand', async () => {
  // Both projects use the same Linear workspace.
  const linear = { linear_api_key: 'key' }
  const projects = [
    copy('web', linear),
    copy('app', linear),
    copy('forge'),
    copy('plain'),
  ]
  const calls = (command: string) =>
    vi
      .mocked(invoke)
      .mock.calls.filter(([name]) => name === command)
      .map(([, args]) => args?.projectId)
  vi.mocked(invoke).mockReset()
  vi.mocked(invoke).mockImplementation((async (
    command: string,
    args: { projectId?: string }
  ) => {
    switch (command) {
      case 'get_git_provider':
        return {
          provider:
            { app: 'gitlab', forge: 'gitea' }[args.projectId ?? ''] ?? 'github',
          host: 'host',
        }
      case 'check_gh_cli_installed':
      case 'check_glab_cli_installed':
        return { installed: true }
      case 'check_tea_cli_installed':
        return { installed: false }
      case 'list_github_issues':
        if (args.projectId === 'plain') throw new Error('no git remotes found')
        return { issues: [], totalCount: 0 }
      case 'list_github_discussions':
        return { discussions: [], hasNextPage: false }
      case 'list_linear_issues':
        return { issues: [{ id: 'l1', identifier: 'ENG-1', title: 'Bug' }] }
      case 'get_context_link_usage':
        return {}
      default:
        return []
    }
  }) as never)

  const params = {
    enabled: true,
    projects,
    repos: [],
    query: '',
    includeClosed: false,
  }
  const { result, rerender } = renderHook(
    ({ tab }: { tab: GitHubViewTab }) => useGitHubViewData({ ...params, tab }),
    { wrapper: wrapper(), initialProps: { tab: 'discussions' } }
  )
  await waitFor(() =>
    expect(result.current.counts).toMatchObject({ discussions: 0, security: 0 })
  )
  const shown = () => result.current.groups.map(group => group.project.id)
  expect(shown()).toEqual(['web', 'plain'])
  expect(result.current.tabs).toEqual([
    'issues',
    'prs',
    'discussions',
    'security',
    'linear',
  ])
  await waitFor(() =>
    expect(result.current.pullRequestProviders).toEqual([
      'github',
      'gitlab',
      'github',
    ])
  )
  expect(result.current.isRefreshing).toBe(false)
  expect(calls('list_github_discussions')).toEqual(['web', 'plain'])
  expect(calls('list_dependabot_alerts')).toEqual(['web', 'plain'])
  expect(calls('list_linear_issues')).toEqual([])
  expect(result.current.counts.linear).toBeUndefined()

  rerender({ tab: 'linear' })
  await waitFor(() => expect(result.current.counts.linear).toBe(1))
  expect(result.current.groups.map(group => group.entries.length)).toEqual([
    1, 1,
  ])

  // "plain" has no remote, and the CLI of "forge" is not installed.
  rerender({ tab: 'issues' })
  await waitFor(() => expect(shown()).toEqual(['web', 'app']), {
    timeout: 3000,
  })
})
