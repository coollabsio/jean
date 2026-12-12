import { act, renderHook, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { ReactNode } from 'react'
import { describe, expect, it, vi } from 'vitest'
import type { Project } from '@/types/projects'
import {
  saveProjectSnapshot,
  useMultiServerProjects,
} from './multi-server-projects'

const state = vi.hoisted(() => ({
  online: false,
  invoke: vi.fn(),
}))

vi.mock('@/lib/remote-connections', () => ({
  useRemoteConnections: () => [
    {
      id: 'r1',
      name: 'One',
      url: 'https://r1.test',
      token: 't',
      enabled: true,
    },
  ],
}))

vi.mock('@/lib/server-connections', () => ({
  invokeOnServer: state.invoke,
  showsServerData: () => state.online,
  useServerConnectionSnapshots: () =>
    new Map([['r1', { online: state.online }]]),
}))

const project = (id: string, name: string): Project => ({
  id,
  name,
  path: `/repos/${name}`,
  default_branch: 'main',
  added_at: 1,
  order: 0,
})

function wrapper({ children }: { children: ReactNode }) {
  return <QueryClientProvider client={client}>{children}</QueryClientProvider>
}
let client: QueryClient

describe('useMultiServerProjects', () => {
  it('shows saved projects at once and keeps them while a server connects', async () => {
    const items = new Map<string, string>()
    vi.mocked(localStorage.getItem).mockImplementation(
      key => items.get(key) ?? null
    )
    vi.mocked(localStorage.setItem).mockImplementation((key, value) =>
      items.set(key, value)
    )
    client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    saveProjectSnapshot(localStorage, 'r1', [project('p1', 'Cached')], 123)
    let answer: (projects: Project[]) => void = () => undefined
    state.invoke.mockImplementation(
      () => new Promise<Project[]>(resolve => (answer = resolve))
    )

    const { result, rerender } = renderHook(() => useMultiServerProjects(), {
      wrapper,
    })
    expect(result.current.data?.map(p => p.name)).toEqual(['Cached'])

    state.online = true
    rerender()
    await waitFor(() => expect(state.invoke).toHaveBeenCalled())
    // The request is still open: the list must not empty.
    expect(result.current.data?.map(p => p.name)).toEqual(['Cached'])

    await act(async () => answer([project('p1', 'Fresh')]))
    await waitFor(() =>
      expect(result.current.data?.map(p => p.name)).toEqual(['Fresh'])
    )
  })
})
