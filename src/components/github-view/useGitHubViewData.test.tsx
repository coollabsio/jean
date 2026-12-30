import type { ReactNode } from 'react'
import { renderHook, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { expect, it, vi } from 'vitest'
import { invoke } from '@/lib/transport'
import type { Project } from '@/types/projects'
import { useGitHubViewData } from './useGitHubViewData'

vi.mock('@/lib/transport', async importOriginal => ({
  ...(await importOriginal<object>()),
  invoke: vi.fn(),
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
  const client = new QueryClient()
  const { result } = renderHook(() => useGitHubViewData(params), {
    wrapper: ({ children }: { children: ReactNode }) => (
      <QueryClientProvider client={client}>{children}</QueryClientProvider>
    ),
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
