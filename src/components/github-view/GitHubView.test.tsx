import { fireEvent, screen } from '@testing-library/react'
import { beforeEach, expect, it, vi } from 'vitest'
import { render } from '@/test/test-utils'
import { useProjectsStore } from '@/store/projects-store'
import { useUIStore } from '@/store/ui-store'
import { GitHubView } from './GitHubView'

vi.mock('@/services/projects', async importOriginal => ({
  ...(await importOriginal<object>()),
  useProjects: () => ({
    data: [
      { id: 'api', name: 'api', path: '/api' },
      { id: 'web', name: 'web', path: '/web' },
      {
        id: 'dev:web',
        name: 'web',
        path: '/web',
        serverId: 'dev',
        serverName: 'Dev server',
      },
    ],
  }),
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
  useProjectsStore.setState({ githubViewProjectIds: [] })
  useUIStore.setState({ githubViewOpen: true })
})

it('keeps the projects menu open while the first and last project change', () => {
  render(<GitHubView />)
  fireEvent.click(screen.getByRole('button', { name: 'Add projects' }))
  fireEvent.click(screen.getByRole('checkbox', { name: /api/ }))
  fireEvent.click(screen.getByRole('checkbox', { name: /web/ }))
  expect(useProjectsStore.getState().githubViewProjectIds).toEqual([
    'api',
    'web',
  ])

  fireEvent.keyDown(screen.getByLabelText('Search projects'), { key: 'Escape' })
  fireEvent.click(screen.getByRole('button', { name: /^Projects/ }))
  fireEvent.click(screen.getByRole('checkbox', { name: /api/ }))
  fireEvent.click(screen.getByRole('checkbox', { name: /web/ }))
  expect(useProjectsStore.getState().githubViewProjectIds).toEqual([])
  expect(screen.getByLabelText('Search projects')).toBeInTheDocument()
})

const addedIds = () => useProjectsStore.getState().githubViewProjectIds

it('lists a repository on several servers once, without a server name', () => {
  remembered.serverId = 'dev'
  render(<GitHubView />)
  fireEvent.click(screen.getByRole('button', { name: 'Add projects' }))
  const web = screen.getByRole('checkbox', { name: /web/ })
  expect(screen.queryByText(/Dev server/)).not.toBeInTheDocument()

  fireEvent.click(web)
  expect(addedIds()).toEqual(['dev:web'])
  expect(web).toBeChecked()
})

it('shows a repository once and removes every copy when both were added', () => {
  useProjectsStore.setState({ githubViewProjectIds: ['web', 'dev:web'] })
  render(<GitHubView />)
  expect(screen.getAllByRole('region', { name: 'web' })).toHaveLength(1)

  fireEvent.click(screen.getByRole('button', { name: /^Projects\s*1/ }))
  fireEvent.click(screen.getByRole('checkbox', { name: /web/ }))
  expect(addedIds()).toEqual([])
})
