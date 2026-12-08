import type { Page } from '@playwright/test'
import { test, expect } from '../fixtures/backend-mock'

const htmlClass = (page: Page) =>
  page.evaluate(() => document.documentElement.className)

async function chooseTheme(page: Page, theme: 'Light' | 'Dark') {
  const dialog = page.getByRole('dialog', { name: 'Settings' })
  if (!(await dialog.isVisible())) {
    await page.keyboard.press('ControlOrMeta+,')
    await dialog.getByRole('button', { name: 'Appearance' }).click()
  }
  // The innermost block that holds the label and a combobox is the field.
  const field = dialog
    .locator('div')
    .filter({ has: page.getByText('Color theme', { exact: true }) })
    .filter({ has: page.getByRole('combobox') })
    .last()
  await field.getByRole('combobox').click()
  await page.getByRole('option', { name: theme, exact: true }).click()
  await expect(field.getByRole('combobox')).toHaveText(theme)
}

test.describe('Theme Switching', () => {
  test('default theme applies dark or light class to html element', async ({
    mockPage,
  }) => {
    await expect.poll(() => htmlClass(mockPage)).toMatch(/\b(dark|light)\b/)
  })

  test('switching theme to light updates html class', async ({ mockPage }) => {
    await chooseTheme(mockPage, 'Light')

    await expect.poll(() => htmlClass(mockPage)).toMatch(/\blight\b/)
    await expect.poll(() => htmlClass(mockPage)).not.toMatch(/\bdark\b/)
  })

  test('switching theme to dark updates html class', async ({ mockPage }) => {
    // Dark is the default, so leave it first.
    await chooseTheme(mockPage, 'Light')
    await expect.poll(() => htmlClass(mockPage)).toMatch(/\blight\b/)

    await chooseTheme(mockPage, 'Dark')

    await expect.poll(() => htmlClass(mockPage)).toMatch(/\bdark\b/)
    await expect.poll(() => htmlClass(mockPage)).not.toMatch(/\blight\b/)
  })
})
