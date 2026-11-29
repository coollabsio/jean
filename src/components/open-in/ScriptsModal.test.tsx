import userEvent from '@testing-library/user-event'
import { act } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { render, screen } from '@/test/test-utils'
import { useTerminalStore } from '@/store/terminal-store'
import { useUIStore } from '@/store/ui-store'
import { ScriptsModal } from './ScriptsModal'

Element.prototype.scrollIntoView = vi.fn()

vi.mock('@/services/preferences', () => ({
  usePreferences: () => ({
    data: { favorite_package_scripts: ['project-1:test'] },
  }),
}))

vi.mock('@/services/projects', () => ({
  useWorktree: (id: string | null) => ({
    data: id ? { id, project_id: 'project-1', path: '/repo' } : undefined,
  }),
  useProjects: () => ({ data: [{ id: 'project-1' }] }),
  usePackageScripts: (path: string | null) => ({
    data: path
      ? [
          { name: 'dev', command: 'pnpm', args: ['run', 'dev'] },
          { name: 'test', command: 'pnpm', args: ['run', 'test'] },
        ]
      : [],
    isLoading: false,
  }),
}))

describe('ScriptsModal', () => {
  let addTerminal: ReturnType<typeof vi.spyOn>
  let setModalTerminalOpen: ReturnType<typeof vi.spyOn>

  beforeEach(() => {
    addTerminal = vi
      .spyOn(useTerminalStore.getState(), 'addTerminal')
      .mockReturnValue('term-1')
    setModalTerminalOpen = vi
      .spyOn(useTerminalStore.getState(), 'setModalTerminalOpen')
      .mockImplementation(() => undefined)
  })

  afterEach(() => {
    addTerminal.mockRestore()
    setModalTerminalOpen.mockRestore()
    useUIStore.getState().setScriptsModalWorktreeId(null)
  })

  it('runs a clicked script in the worktree terminal and closes', async () => {
    const user = userEvent.setup()
    render(<ScriptsModal />)
    act(() => useUIStore.getState().setScriptsModalWorktreeId('wt-1'))

    await user.click(await screen.findByRole('option', { name: /dev/ }))

    expect(addTerminal).toHaveBeenCalledWith('wt-1', 'pnpm', 'dev', {
      commandArgs: ['run', 'dev'],
    })
    expect(setModalTerminalOpen).toHaveBeenCalledWith('wt-1', true)
    expect(useUIStore.getState().scriptsModalWorktreeId).toBeNull()
  })

  it('lists favorites first so Enter runs the favorite', async () => {
    const user = userEvent.setup()
    render(<ScriptsModal />)
    act(() => useUIStore.getState().setScriptsModalWorktreeId('wt-1'))
    await screen.findByRole('option', { name: /dev/ })

    await user.keyboard('{Enter}')

    expect(addTerminal).toHaveBeenCalledWith('wt-1', 'pnpm', 'test', {
      commandArgs: ['run', 'test'],
    })
  })
})
