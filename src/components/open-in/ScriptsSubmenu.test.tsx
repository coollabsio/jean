import { beforeEach, describe, expect, it, vi } from 'vitest'
import userEvent from '@testing-library/user-event'
import { render, screen, within } from '@/test/test-utils'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { ScriptsSubmenu } from './ScriptsSubmenu'

const mocks = vi.hoisted(() => ({
  scripts: [
    { name: 'dev', command: 'pnpm', args: ['run', 'dev'] },
    { name: 'test:unit', command: 'pnpm', args: ['run', 'test:unit'] },
  ],
  favoritePackageScripts: ['other-project:lint', 'project-1:test:unit'],
  patchPreferences: vi.fn(),
}))

vi.mock('@/services/projects', () => ({
  usePackageScripts: () => ({ data: mocks.scripts }),
}))

vi.mock('@/services/preferences', () => ({
  usePreferences: () => ({
    data: {
      favorite_package_scripts: mocks.favoritePackageScripts,
    },
  }),
  usePatchPreferences: () => ({ mutate: mocks.patchPreferences }),
}))

function renderSubmenu(onRun = vi.fn()) {
  render(
    <DropdownMenu open modal={false}>
      <DropdownMenuTrigger>Menu</DropdownMenuTrigger>
      <DropdownMenuContent>
        <ScriptsSubmenu
          projectId="project-1"
          owner={{ worktreeId: 'worktree-1' }}
          worktreePath="/repo"
          onRun={onRun}
          open
        />
      </DropdownMenuContent>
    </DropdownMenu>
  )
  return onRun
}

describe('ScriptsSubmenu', () => {
  beforeEach(() => {
    mocks.scripts = [
      { name: 'dev', command: 'pnpm', args: ['run', 'dev'] },
      { name: 'test:unit', command: 'pnpm', args: ['run', 'test:unit'] },
    ]
    mocks.favoritePackageScripts = ['other-project:lint', 'project-1:test:unit']
    mocks.patchPreferences.mockReset()
  })

  it('lists package.json scripts and runs the selected script', async () => {
    const user = userEvent.setup({ pointerEventsCheck: 0 })
    const onRun = renderSubmenu()

    await user.click(await screen.findByRole('menuitem', { name: 'test:unit' }))

    expect(onRun).toHaveBeenCalledWith(mocks.scripts[1])
  })

  it('is hidden when package.json has no scripts', () => {
    mocks.scripts = []
    renderSubmenu()

    expect(screen.queryByText('Scripts')).toBeNull()
  })

  it('sorts favorites first and toggles a favorite without running it', async () => {
    const user = userEvent.setup({ pointerEventsCheck: 0 })
    const onRun = renderSubmenu()

    const submenu = (await screen.findAllByRole('menu')).at(-1) as HTMLElement
    const favoriteButtons = within(submenu).getAllByRole('button', {
      name: /favorite/i,
    })
    expect(
      favoriteButtons.map(button => button.getAttribute('aria-label'))
    ).toEqual(['Unfavorite test:unit', 'Favorite dev'])

    await user.click(
      within(submenu).getByRole('button', { name: 'Favorite dev' })
    )

    expect(mocks.patchPreferences).toHaveBeenCalledWith({
      favorite_package_scripts: [
        'other-project:lint',
        'project-1:test:unit',
        'project-1:dev',
      ],
    })
    expect(onRun).not.toHaveBeenCalled()
  })
})
