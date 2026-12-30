import { fireEvent, screen } from '@testing-library/react'
import { beforeEach, expect, it, vi } from 'vitest'
import { render } from '@/test/test-utils'
import { useProjectsStore } from '@/store/projects-store'
import { useUIStore } from '@/store/ui-store'
import { GitHubView } from './GitHubView'

vi.mock('@/services/projects', async importOriginal => ({
  ...(await importOriginal<object>()),
  useProjects: () => ({
    data: ['api', 'web'].map(name => ({ id: name, name, path: `/${name}` })),
  }),
}))
vi.mock('./InvestigateWithPicker', () => ({
  InvestigateWithPicker: () => null,
}))

beforeEach(() => {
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
