import { fireEvent, screen, waitFor } from '@testing-library/react'
import { useQuery } from '@tanstack/react-query'
import { beforeEach, expect, it, vi } from 'vitest'
import { render } from '@/test/test-utils'
import { useProjectsStore } from '@/store/projects-store'
import { useUIStore } from '@/store/ui-store'
import type * as ProjectsService from '@/services/projects'
import type { Project } from '@/types/projects'
import { GitHubView } from './GitHubView'

/** Project records of the Jean servers, changed by the mocked command. */
const server = vi.hoisted(() => ({
  projects: [] as Project[],
  legacy: false,
}))
vi.mock('@/services/projects', async importOriginal => {
  const original = await importOriginal<typeof ProjectsService>()
  return {
    ...original,
    useProjects: () =>
      useQuery({
        queryKey: original.projectsQueryKeys.list(),
        queryFn: () => server.projects,
        initialData: server.projects,
      }),
  }
})
vi.mock('@/lib/transport', async importOriginal => ({
  ...(await importOriginal<object>()),
  invokeForServer: async (
    serverId: string,
    command: string,
    args?: { projectId: string; addedAt: number | null }
  ) => {
    if (command !== 'set_project_github_view' || !args) return {}
    if (server.legacy) throw new Error(`Unknown command: ${command}`)
    server.projects = server.projects.map(project =>
      (project.serverId ?? 'local') === serverId &&
      (project.resourceId ?? project.id) === args.projectId
        ? { ...project, github_view_added_at: args.addedAt ?? undefined }
        : project
    )
    return null
  },
}))
const remembered = vi.hoisted(() => ({ serverId: null as string | null }))
vi.mock('@/services/project-server-targets', async importOriginal => {
  const keys = new Map([
    ['web', 'github.com/acme/web'],
    ['dev:web', 'github.com/acme/web'],
  ])
  return {
    ...(await importOriginal<object>()),
    useProjectRepoKeys: () => keys,
    getRememberedServerForRepo: () => remembered.serverId,
  }
})
vi.mock('./InvestigateWithPicker', () => ({
  InvestigateWithPicker: () => null,
}))

beforeEach(() => {
  remembered.serverId = null
  server.legacy = false
  server.projects = [
    { id: 'api', name: 'api', path: '/api' },
    { id: 'web', name: 'web', path: '/web' },
    {
      id: 'dev:web',
      resourceId: 'web',
      name: 'web',
      path: '/web',
      serverId: 'dev',
      serverName: 'Dev server',
    },
  ] as Project[]
  useProjectsStore.setState({ githubViewProjectIds: [] })
  useUIStore.setState({ githubViewOpen: true })
})

/** IDs of the projects that the servers have in the view. */
const sharedIds = () =>
  server.projects
    .filter(project => project.github_view_added_at)
    .map(project => project.id)
const deviceIds = () => useProjectsStore.getState().githubViewProjectIds
const checkbox = (name: RegExp) => screen.getByRole('checkbox', { name })

it('keeps the projects menu open while the first and last project change', async () => {
  render(<GitHubView />)
  fireEvent.click(screen.getByRole('button', { name: 'Add projects' }))
  fireEvent.click(checkbox(/api/))
  await waitFor(() => expect(checkbox(/api/)).toBeChecked())
  expect(sharedIds()).toEqual(['api'])
  expect(screen.getByLabelText('Search projects')).toBeInTheDocument()

  fireEvent.click(checkbox(/api/))
  await waitFor(() => expect(checkbox(/api/)).not.toBeChecked())
  expect(sharedIds()).toEqual([])
  expect(screen.getByLabelText('Search projects')).toBeInTheDocument()
})

it('adds and removes a repository on all its servers', async () => {
  render(<GitHubView />)
  fireEvent.click(screen.getByRole('button', { name: 'Add projects' }))
  expect(screen.queryByText(/Dev server/)).not.toBeInTheDocument()

  fireEvent.click(checkbox(/web/))
  await waitFor(() => expect(sharedIds()).toEqual(['web', 'dev:web']))
  await waitFor(() => expect(checkbox(/web/)).toBeChecked())

  fireEvent.click(checkbox(/web/))
  await waitFor(() => expect(sharedIds()).toEqual([]))
  expect(deviceIds()).toEqual([])
})

it('shows a repository that another device added', () => {
  server.projects = server.projects.map(project =>
    project.id === 'dev:web' ? { ...project, github_view_added_at: 5 } : project
  )
  render(<GitHubView />)
  expect(screen.getAllByRole('region', { name: 'web' })).toHaveLength(1)
})

it('moves the old list of this device to the servers', async () => {
  useProjectsStore.setState({ githubViewProjectIds: ['web', 'api'] })
  render(<GitHubView />)
  await waitFor(() => expect(deviceIds()).toEqual([]))
  expect(sharedIds()).toEqual(['api', 'web', 'dev:web'])
})

it('keeps the list on this device when the servers are too old', async () => {
  server.legacy = true
  render(<GitHubView />)
  fireEvent.click(screen.getByRole('button', { name: 'Add projects' }))
  fireEvent.click(checkbox(/api/))
  await waitFor(() => expect(deviceIds()).toEqual(['api']))
  await waitFor(() => expect(checkbox(/api/)).toBeChecked())
})
