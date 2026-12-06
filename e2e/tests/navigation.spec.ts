import {
  test,
  expect,
  activateWorktree,
  openSidebar,
} from '../fixtures/backend-mock'

test.describe('Navigation', () => {
  test('sidebar shows project with worktrees', async ({ mockPage }) => {
    const projects = await openSidebar(mockPage)

    await expect(
      projects.getByRole('button', { name: 'Test Project', exact: true })
    ).toBeVisible()
    await expect(
      projects.getByText('fuzzy-tiger', { exact: true })
    ).toBeVisible()
    await expect(
      projects.getByText('calm-dolphin', { exact: true })
    ).toBeVisible()
  })

  test('click worktree opens its view', async ({ mockPage }) => {
    await activateWorktree(mockPage, 'fuzzy-tiger')

    await expect(
      mockPage.getByText('No sessions yet. Create one to start chatting.')
    ).toBeVisible()
    await expect(
      mockPage.getByRole('button', { name: 'New session' })
    ).toBeVisible()
  })
})
