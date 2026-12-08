import { test, expect } from '../fixtures/backend-mock'

test.describe('Keyboard shortcuts', () => {
  test.beforeEach(async ({ mockPage }) => {
    await expect(
      mockPage.getByRole('heading', { name: 'Test Project' })
    ).toBeVisible()
  })

  test('Cmd+K opens command palette', async ({ mockPage }) => {
    await mockPage.keyboard.press('ControlOrMeta+k')

    await expect(mockPage.locator('[cmdk-input]')).toBeVisible()
  })

  test('Cmd+B toggles sidebar panel', async ({ mockPage }) => {
    const projects = mockPage.getByRole('region', { name: 'Projects' })
    // The sidebar starts hidden.
    await expect(projects).toBeHidden()

    await mockPage.keyboard.press('ControlOrMeta+b')
    await expect(projects).toBeVisible()

    await mockPage.keyboard.press('ControlOrMeta+b')
    await expect(projects).toBeHidden()
  })

  test('Escape closes command palette', async ({ mockPage }) => {
    await mockPage.keyboard.press('ControlOrMeta+k')
    const input = mockPage.locator('[cmdk-input]')
    await expect(input).toBeVisible()

    await mockPage.keyboard.press('Escape')
    await expect(input).toBeHidden()
  })
})
