import type { Page } from '@playwright/test'
import {
  test,
  expect,
  activateWorktree,
  newChatSession,
} from '../fixtures/backend-mock'

// The permissions menu is nested in the model picker popover. Closing the
// menu or picking a mode must keep the picker open.

async function openPermissionsMenu(page: Page) {
  await page.setViewportSize({ width: 1600, height: 1000 })
  await activateWorktree(page, 'fuzzy-tiger')
  await newChatSession(page)
  await modelPicker(page).click()
  const trigger = pickerPopover(page).getByRole('button', {
    name: /^Permissions/,
  })
  await trigger.click()
  await expect(fullAccessItem(page)).toBeVisible()
  return trigger
}

const modelPicker = (page: Page) =>
  page.getByRole('button', { name: 'Choose backend and model' })
const pickerPopover = (page: Page) =>
  page.getByRole('dialog').filter({ has: page.getByRole('listbox') })
const fullAccessItem = (page: Page) =>
  page.getByRole('menuitemradio', { name: /Full access/ })

test.describe('Model picker permissions menu', () => {
  test('clicking the trigger again closes only the permissions menu', async ({
    mockPage,
  }) => {
    const trigger = await openPermissionsMenu(mockPage)
    const box = (await trigger.boundingBox())!
    await mockPage.mouse.click(box.x + box.width / 2, box.y + box.height / 2)

    await expect(fullAccessItem(mockPage)).toHaveCount(0)
    await expect(pickerPopover(mockPage)).toBeVisible()
  })

  for (const [fx, fy] of [
    [0.02, 0.5],
    [0.5, 0.9],
    [0.98, 0.5],
  ] as const) {
    test(`clicking the selected row at ${fx},${fy} keeps the picker open`, async ({
      mockPage,
    }) => {
      await openPermissionsMenu(mockPage)
      const box = (await fullAccessItem(mockPage).boundingBox())!
      await mockPage.mouse.click(
        box.x + box.width * fx,
        box.y + box.height * fy
      )

      await expect(fullAccessItem(mockPage)).toHaveCount(0)
      await expect(pickerPopover(mockPage)).toBeVisible()
    })
  }

  test('picking another mode keeps the picker open', async ({ mockPage }) => {
    await openPermissionsMenu(mockPage)
    await mockPage.getByRole('menuitemradio', { name: /Supervised/ }).click()

    await expect(fullAccessItem(mockPage)).toHaveCount(0)
    await expect(
      pickerPopover(mockPage).getByRole('button', {
        name: 'Permissions: Supervised',
      })
    ).toBeVisible()
  })
})

test.describe('Model picker stays open after a change', () => {
  test('picking a model and an effort level keeps the picker open', async ({
    mockPage,
  }) => {
    await openPermissionsMenu(mockPage)
    await mockPage.keyboard.press('Escape')
    await expect(pickerPopover(mockPage)).toBeVisible()

    const unselected = pickerPopover(mockPage).getByRole('option').nth(1)
    const modelName = (await unselected.innerText()).split('\n')[0]!
    await unselected.click()
    await expect(pickerPopover(mockPage)).toBeVisible()
    await expect(modelPicker(mockPage)).toContainText(modelName)

    const effort = pickerPopover(mockPage).getByRole('radio').last()
    await effort.click()
    await expect(effort).toHaveAttribute('aria-checked', 'true')
    await expect(pickerPopover(mockPage)).toBeVisible()
  })
})
