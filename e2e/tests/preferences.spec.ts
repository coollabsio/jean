import type { Locator, Page } from '@playwright/test'
import { test, expect } from '../fixtures/backend-mock'

test.describe('Preferences', () => {
  test.use({ responseOverrides: { get_package_scripts: [] } })
  const openDialog = async (mockPage: Page) => {
    await mockPage.keyboard.press('ControlOrMeta+,')
    const dialog = mockPage.getByRole('dialog', { name: 'Settings' })
    await expect(dialog).toBeVisible()
    return dialog
  }

  const getSidebarSearchInput = (dialog: Locator) =>
    dialog.locator('[data-slot=sidebar]').getByPlaceholder('Search settings...')

  test('settings shortcut opens the settings page', async ({ mockPage }) => {
    await openDialog(mockPage)
    await expect(
      mockPage.getByRole('heading', { name: 'Settings' })
    ).toBeVisible()
  })

  test('settings dialog shows navigation tabs', async ({ mockPage }) => {
    const dialog = await openDialog(mockPage)
    for (const name of ['General', 'Appearance', 'Keybindings']) {
      await expect(
        dialog.getByRole('button', { name, exact: true })
      ).toBeVisible()
    }
  })

  test('searching jumps to matching pane', async ({ mockPage }) => {
    const dialog = await openDialog(mockPage)
    const searchInput = getSidebarSearchInput(dialog)
    await searchInput.fill('keybindings')
    const result = dialog.getByRole('option', {
      name: 'Keybindings',
      exact: true,
    })
    await expect(result).toBeVisible()
    await result.click()
    await expect(dialog.getByText('Focus chat input')).toBeVisible()
    const keybindingsTab = dialog.getByRole('button', { name: 'Keybindings' })
    await expect(keybindingsTab).toHaveAttribute('data-active', 'true')
  })

  test('keyboard navigation selects search result', async ({ mockPage }) => {
    const dialog = await openDialog(mockPage)
    const searchInput = getSidebarSearchInput(dialog)
    await searchInput.fill('appearance')
    // Keys pressed before the results render go nowhere, so wait for the
    // first result to be selected, and check each move before Enter.
    const selected = dialog.locator('[role="option"][aria-selected="true"]')
    await expect(selected).toHaveText('Appearance')
    await searchInput.press('ArrowDown')
    await expect(selected).toHaveText('Theme')
    await searchInput.press('Enter')
    await expect(dialog.getByText('Color theme')).toBeVisible()
    const appearanceTab = dialog.getByRole('button', { name: 'Appearance' })
    await expect(appearanceTab).toHaveAttribute('data-active', 'true')
  })

  test('desktop header close button still closes while search results are open', async ({
    mockPage,
  }) => {
    await mockPage.setViewportSize({ width: 1280, height: 720 })
    const dialog = await openDialog(mockPage)
    const searchInput = getSidebarSearchInput(dialog)
    const desktopHeaderActions = dialog.locator('header')

    await searchInput.fill('provider')
    await expect(
      dialog.getByRole('option', { name: /Provider/i }).first()
    ).toBeVisible()

    await desktopHeaderActions.getByRole('button', { name: 'Close' }).click()

    await expect(dialog).toBeHidden()
  })
})
