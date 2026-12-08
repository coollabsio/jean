import { test, expect } from '../fixtures/backend-mock'

test.describe('App loads', () => {
  test('shows the active project', async ({ mockPage }) => {
    await expect(
      mockPage.getByRole('heading', { name: 'Test Project' })
    ).toBeVisible()
  })

  test('opens the project canvas with its worktrees', async ({ mockPage }) => {
    await expect(
      mockPage.getByRole('tablist', { name: 'Worktree filters' })
    ).toBeVisible()
    await expect(
      mockPage.getByRole('button', { name: 'Open fuzzy-tiger' })
    ).toBeVisible()
    await expect(
      mockPage.getByRole('button', { name: 'Open calm-dolphin' })
    ).toBeVisible()
  })
})
