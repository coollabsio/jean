import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'

const readSource = (path: string) =>
  readFileSync(`${process.cwd()}/${path}`, 'utf8')

const expectProjectActionOrder = (source: string, separator: string) => {
  const newWorktree = source.indexOf('New Worktree')
  const openBaseSession = source.indexOf('Open Base Session')
  const projectSettings = source.indexOf('Project Settings')
  const removeProject = source.indexOf('Remove Project')
  const firstSeparator = source.indexOf(separator)

  expect(newWorktree).toBeGreaterThanOrEqual(0)
  expect(openBaseSession).toBeGreaterThan(newWorktree)
  expect(projectSettings).toBeGreaterThan(openBaseSession)
  expect(projectSettings).toBeLessThan(firstSeparator)
  expect(removeProject).toBeGreaterThan(projectSettings)
}

describe('project action menus', () => {
  it('orders the canvas menu from creation actions to project management', () => {
    const source = readSource('src/components/dashboard/ProjectCanvasView.tsx')
    const menu = source.slice(
      source.indexOf('aria-label="Project actions"'),
      source.indexOf('aria-label="Sort worktrees"')
    )

    expectProjectActionOrder(menu, '<DropdownMenuSeparator />')
  })

  it('keeps the sidebar project menus in the same order', () => {
    expectProjectActionOrder(
      readSource('src/components/projects/ProjectMenuItems.tsx'),
      '<ui.Separator />'
    )
  })

  it('opens the base session instead of closing it', () => {
    for (const path of [
      'src/components/dashboard/ProjectCanvasView.tsx',
      'src/components/projects/useProjectMenuActions.ts',
    ]) {
      const source = readSource(path)
      expect(source).not.toContain('closeBaseSession.mutate')
      expect(source).toContain('createBaseSession.mutate')
    }
  })
})
