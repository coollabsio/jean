import type { Locator, Page } from '@playwright/test'
import {
  test,
  expect,
  installBackendMock,
  waitForAppReady,
} from '../fixtures/backend-mock'
import { defaultResponses, worktree1 } from '../fixtures/invoke-handlers'

// "Adaptive/Default" is the longest reasoning label, and one unbreakable word
// in WebKit.
async function openSettings(page: Page, sidebarVisible: boolean) {
  await installBackendMock(page, {
    check_antigravity_cli_installed: { installed: true, version: '1.5.0' },
    check_antigravity_cli_auth: { authenticated: true },
    // Desktop shows the Settings menu only when the composer is narrow.
    load_ui_state: {
      ...(defaultResponses.load_ui_state as object),
      left_sidebar_visible: sidebarVisible,
      left_sidebar_size: 320,
    },
    list_worktrees: [
      {
        ...worktree1,
        sessions: [
          {
            id: 'session-antigravity',
            name: 'Session 1',
            order: 0,
            created_at: 0,
            updated_at: 0,
            messages: [],
            backend: 'antigravity',
            selected_model: 'antigravity/auto',
            selected_effort_level: 'adaptive',
          },
        ],
      },
    ],
  })
  await page.goto('/')
  await waitForAppReady(page)
  await page.getByRole('button', { name: 'Open fuzzy-tiger' }).click()
  await page
    .getByTestId('session-chat-modal-swipe')
    .getByRole('button', { name: 'Settings', exact: true })
    .click()
}

/** Pixels between the end of the painted value text and the chevron. */
const gapToChevron = (row: Locator, value: string) =>
  row.evaluate((element, text) => {
    const label = [...element.querySelectorAll('span')].find(
      span => span.textContent === text
    )
    const chevron = element.querySelector(':scope > svg:last-child')
    if (!label || !chevron) throw new Error('value or chevron not found')
    const range = document.createRange()
    range.selectNodeContents(label)
    return (
      chevron.getBoundingClientRect().left - range.getBoundingClientRect().right
    )
  }, value)

/** Pixels between the row's name and the box of its value. */
const gapAfterName = (row: Locator, name: string) =>
  row.evaluate((element, text) => {
    const label = [...element.querySelectorAll(':scope > span')].find(
      span => span.textContent === text
    )
    const value = label?.nextElementSibling
    if (!label || !value) throw new Error('name or value not found')
    const padding = parseFloat(getComputedStyle(value).paddingLeft)
    return (
      value.getBoundingClientRect().left +
      padding -
      label.getBoundingClientRect().right
    )
  }, name)

/** Height without the scale of the menu's open animation. */
const layoutHeight = (row: Locator) =>
  row.evaluate(element => (element as HTMLElement).offsetHeight)

for (const [name, viewport, sidebarVisible] of [
  ['mobile sheet', { width: 390, height: 844 }, false],
  ['desktop menu', { width: 800, height: 844 }, true],
] as const) {
  test.describe(name, () => {
    test.use({ viewport })

    test('keeps the Effort value left of the chevron', async ({ page }) => {
      await openSettings(page, sidebarVisible)
      const row = page.getByRole('menuitem', { name: /^Effort/ })
      await expect(row).toContainText('Adaptive/Default')
      expect(await gapToChevron(row, 'Adaptive/Default')).toBeGreaterThan(0)
      // One line, as the other rows.
      const model = page.getByRole('menuitem', { name: /^Model/ })
      expect(await layoutHeight(row)).toBe(await layoutHeight(model))
    })

    test('keeps a long Model value apart from the row name', async ({
      page,
    }) => {
      await openSettings(page, sidebarVisible)
      const row = page.getByRole('menuitem', { name: /^Model/ })
      await expect(row).toContainText('Antigravity CLI')
      expect(await gapAfterName(row, 'Model')).toBeGreaterThan(4)
    })
  })
}
