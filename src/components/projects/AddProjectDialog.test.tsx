import { beforeEach, describe, expect, it, vi } from 'vitest'
import userEvent from '@testing-library/user-event'
import { render, screen, waitFor, within } from '@/test/test-utils'
import type * as TransportModule from '@/lib/transport'
import { AddProjectDialog, extractRepoName } from './AddProjectDialog'
import { useProjectsStore } from '@/store/projects-store'
import { rememberProjectDestination } from '@/lib/project-destination'

const browseDirectoryMock = vi.fn()
const addMock = vi.fn()
const initMock = vi.fn()
const cloneMock = vi.fn()

vi.mock('@/lib/transport', async () => {
  const actual =
    await vi.importActual<typeof TransportModule>('@/lib/transport')
  return {
    ...actual,
    invokeForOptionalServer: (
      _serverId: string | undefined,
      cmd: string,
      args?: Record<string, unknown>
    ) => {
      if (cmd === 'browse_directory') return browseDirectoryMock(args)
      return actual.invoke(cmd, args)
    },
    invokeForServer: async (_serverId: string, cmd: string) =>
      cmd === 'check_git_identity'
        ? { name: 'Dev', email: 'dev@example.com' }
        : undefined,
  }
})

vi.mock('@/services/projects', () => ({
  useAddProject: () => ({ mutateAsync: addMock, isPending: false }),
  useInitProject: () => ({ mutateAsync: initMock, isPending: false }),
  useCloneProject: () => ({ mutateAsync: cloneMock, isPending: false }),
}))

function listing(path: string, names: string[]) {
  return {
    current_path: path,
    parent_path: path.slice(0, path.lastIndexOf('/')) || '/',
    entries: names.map(name => ({
      name,
      path: `${path}/${name}`,
      is_dir: true,
      is_git_repo: name.endsWith('-repo'),
      is_hidden: false,
    })),
  }
}

describe('AddProjectDialog', () => {
  const storage = new Map<string, string>()

  beforeEach(() => {
    vi.clearAllMocks()
    HTMLElement.prototype.hasPointerCapture = vi.fn(() => false)
    HTMLElement.prototype.setPointerCapture = vi.fn()
    HTMLElement.prototype.releasePointerCapture = vi.fn()
    HTMLElement.prototype.scrollIntoView = vi.fn()
    storage.clear()
    vi.mocked(localStorage.getItem).mockImplementation(
      key => storage.get(key) ?? null
    )
    vi.mocked(localStorage.setItem).mockImplementation((key, value) => {
      storage.set(key, value)
    })
    browseDirectoryMock.mockImplementation(
      async ({ path }: { path?: string }) =>
        path === '/home/me/api-repo'
          ? listing('/home/me/api-repo', ['src'])
          : listing(path ?? '/home/me', ['api-repo', 'notes', 'zeta'])
    )
    useProjectsStore.setState({
      addProjectDialogOpen: true,
      addProjectParentFolderId: null,
      selectedProjectId: null,
      gitInitModalOpen: false,
    })
  })

  it('adds the opened repository folder as a project', async () => {
    render(<AddProjectDialog />)

    await userEvent.click(
      await screen.findByRole('button', { name: /api-repo/ })
    )
    await screen.findByText('/home/me/api-repo', { selector: 'p' })
    await userEvent.click(screen.getByRole('button', { name: /add project/i }))

    expect(addMock).toHaveBeenCalledWith(
      expect.objectContaining({ path: '/home/me/api-repo' })
    )
    await waitFor(() =>
      expect(useProjectsStore.getState().addProjectDialogOpen).toBe(false)
    )
  })

  it('filters and sorts folders in the list', async () => {
    render(<AddProjectDialog />)

    await screen.findByRole('button', { name: /api-repo/ })
    await userEvent.type(screen.getByLabelText(/filter folders/i), 'ze')
    expect(
      within(screen.getByLabelText('Folders'))
        .getAllByRole('button')
        .map(item => item.textContent)
    ).toEqual(['zeta'])
  })

  it('opens the git init flow when the folder is not a repository', async () => {
    addMock.mockRejectedValueOnce(new Error('fatal: not a git repository'))
    render(<AddProjectDialog />)

    await screen.findByRole('button', { name: /notes/ })
    await userEvent.click(screen.getByRole('button', { name: /add project/i }))

    await waitFor(() =>
      expect(useProjectsStore.getState().gitInitModalPath).toBe('/home/me')
    )
  })

  it('initializes a new project in the opened folder', async () => {
    render(<AddProjectDialog />)

    await userEvent.click(screen.getByRole('tab', { name: /initialize/i }))
    const name = screen.getByLabelText(/folder name/i)
    await userEvent.clear(name)
    await userEvent.type(name, 'fresh')
    await screen.findByText('/home/me/fresh', { selector: 'p' })
    await userEvent.click(
      screen.getByRole('button', { name: /create project/i })
    )

    await waitFor(() =>
      expect(initMock).toHaveBeenCalledWith(
        expect.objectContaining({ path: '/home/me/fresh' })
      )
    )
  })

  it('clones into the saved location with the repository name in one step', async () => {
    rememberProjectDestination('local', '/home/me/old-project')
    render(<AddProjectDialog />)

    await userEvent.keyboard('c')
    expect(screen.getByRole('tab', { name: /clone/i })).toHaveAttribute(
      'aria-selected',
      'true'
    )
    await userEvent.type(
      screen.getByLabelText(/^repository$/i),
      'example/new-project.git'
    )
    expect(screen.getByLabelText(/folder name/i)).toHaveValue('new-project')
    await screen.findByText('/home/me/new-project', { selector: 'p' })
    await userEvent.click(screen.getByRole('button', { name: /^clone$/i }))

    expect(cloneMock).toHaveBeenCalledWith(
      expect.objectContaining({
        url: 'https://github.com/example/new-project.git',
        path: '/home/me/new-project',
      })
    )
    expect(browseDirectoryMock).toHaveBeenCalledWith({ path: '/home/me' })
  })

  it('offers GitHub, GitLab, and custom URL providers', async () => {
    render(<AddProjectDialog />)
    await userEvent.click(screen.getByRole('tab', { name: /clone/i }))

    const provider = screen.getByRole('combobox', { name: /git provider/i })
    expect(provider).toHaveTextContent('GitHub')
    await userEvent.click(provider)
    await userEvent.click(screen.getByRole('option', { name: 'Custom' }))
    expect(screen.getByLabelText(/repository url/i)).toHaveAttribute(
      'placeholder',
      'https://example.com/user/repo.git'
    )
  })
})

describe('extractRepoName', () => {
  it('reads the last path segment without .git', () => {
    expect(extractRepoName('https://github.com/a/b.git/')).toBe('b')
    expect(extractRepoName('a/b')).toBe('b')
  })
})
