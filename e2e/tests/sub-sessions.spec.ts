import {
  test,
  expect,
  activateWorktree,
  sessionTabs as tabNames,
  waitForAppReady,
} from '../fixtures/backend-mock'
import type { Page } from '@playwright/test'

async function openFixture(page: Page, fixture: string) {
  await page.goto(`/?fixture=${fixture}`)
  await waitForAppReady(page)
  await activateWorktree(page, 'fuzzy-tiger')
}

test.describe('Sub-sessions', () => {
  for (const width of [1700, 390]) {
    test(`tabs leave out sub-sessions at ${width}px`, async ({ mockPage }) => {
      await openFixture(mockPage, 'delegation')
      await mockPage.setViewportSize({ width, height: 900 })
      if (width === 390) {
        await mockPage
          .getByTestId('mobile-left-sidebar')
          .getByText('Plan the release')
          .click()
        await expect(mockPage.getByTestId('sub-session-strip')).toBeVisible()
      }
      await expect(tabNames(mockPage)).toHaveText([
        'Plan the release',
        'Fix flaky test',
      ])
      if (width === 390) {
        // The mobile session switcher leaves them out too.
        await mockPage.getByText('1/2', { exact: true }).click()
        await expect(
          mockPage.getByTestId('mobile-session-switcher-row')
        ).toHaveCount(2)
      }
    })
  }

  test('the lead lists its sub-sessions above the composer, unfolded on desktop', async ({
    mockPage,
  }) => {
    await mockPage.setViewportSize({ width: 1700, height: 900 })
    await openFixture(mockPage, 'delegation')
    await tabNames(mockPage).filter({ hasText: 'Plan the release' }).click()

    const strip = mockPage.getByTestId('sub-session-strip')
    await expect(strip).toBeVisible()
    await strip.getByRole('button', { name: 'Finished (1)' }).click()
    await expect(strip.getByTestId('linked-session-card')).toHaveText([
      /Write changelog/,
      /Check CI/,
    ])
    await expect(strip).not.toContainText('CI is green on main.')
    await expect(strip).not.toContainText('Fix flaky test')

    await mockPage.setViewportSize({ width: 900, height: 700 })
    await expect(strip.getByTestId('linked-session-card')).toHaveText([
      /Write changelog/,
      /Check CI/,
    ])
  })

  for (const width of [1700, 390]) {
    test(`Close finished removes only finished sub-sessions at ${width}px`, async ({
      mockPage,
    }) => {
      await openFixture(mockPage, 'delegation')
      await mockPage.setViewportSize({ width, height: 900 })
      if (width === 390) {
        await mockPage
          .getByTestId('mobile-left-sidebar')
          .getByText('Plan the release')
          .click()
        await mockPage
          .getByTestId('sub-session-strip')
          .getByRole('button', { name: /Sub-sessions/ })
          .click()
      } else {
        await tabNames(mockPage).filter({ hasText: 'Plan the release' }).click()
      }
      const finished = mockPage
        .getByRole('button', { name: 'Finished (1)' })
        .filter({ visible: true })
      await expect(finished).toBeVisible()
      await mockPage
        .getByRole('button', { name: 'Close finished sub-sessions' })
        .filter({ visible: true })
        .click()
      await expect(finished).toHaveCount(0)
      await expect(
        mockPage
          .getByTestId('linked-session-card')
          .filter({ hasText: 'Write changelog', visible: true })
      ).toBeVisible()
    })
  }

  for (const width of [1700, 390]) {
    test(`failed and cancelled sub-sessions close one by one at ${width}px`, async ({
      mockPage,
    }) => {
      await openFixture(mockPage, 'delegation-stopped')
      await mockPage.setViewportSize({ width, height: 900 })
      const strip = mockPage
        .getByTestId('sub-session-strip')
        .filter({ visible: true })
      if (width === 390) {
        await mockPage
          .getByTestId('mobile-left-sidebar')
          .getByText('Plan the release')
          .click()
        await strip.getByRole('button', { name: /Sub-sessions/ }).click()
      } else {
        await tabNames(mockPage).filter({ hasText: 'Plan the release' }).click()
      }
      const cards = strip.getByTestId('linked-session-card')
      await expect(cards).toHaveText([
        /Write changelog/,
        /Fix build/,
        /Update docs/,
      ])
      await strip.getByRole('button', { name: 'Close Fix build' }).click()
      await expect(cards).toHaveText([/Write changelog/, /Update docs/])
      await strip.getByRole('button', { name: 'Close Update docs' }).click()
      await expect(cards).toHaveText([/Write changelog/])
    })
  }

  test('an open sub-session keeps its lead tab active, and closing it returns to the lead', async ({
    mockPage,
  }) => {
    await mockPage.setViewportSize({ width: 1700, height: 900 })
    await openFixture(mockPage, 'delegation-finished')
    const leadTab = tabNames(mockPage).filter({ hasText: 'Plan the release' })
    const startedBy = mockPage.getByRole('button', {
      name: 'Started by Plan the release',
    })
    const openSubSession = () =>
      mockPage
        .getByTestId('linked-session-card')
        .filter({ hasText: 'Check CI', visible: true })
        .click()

    await leadTab.click()
    await mockPage
      .getByRole('button', { name: 'Finished (1)' })
      .filter({ visible: true })
      .click()
    await openSubSession()
    await expect(startedBy).toBeVisible()
    await expect(leadTab).toHaveAttribute('aria-selected', 'true')
    await expect(tabNames(mockPage)).toHaveCount(2)

    // The lead's tab leads back to the lead.
    await leadTab.click()
    await expect(startedBy).toBeHidden()

    // Keyboard switching counts from the lead's tab.
    await openSubSession()
    await expect(startedBy).toBeVisible()
    await mockPage.evaluate(() =>
      window.dispatchEvent(
        new CustomEvent('switch-session', { detail: { direction: 'next' } })
      )
    )
    await expect(
      tabNames(mockPage).filter({ hasText: 'Fix flaky test' })
    ).toHaveAttribute('aria-selected', 'true')

    await leadTab.click()
    await openSubSession()
    await expect(startedBy).toBeVisible()
    await mockPage.evaluate(() =>
      window.dispatchEvent(new Event('close-session-or-worktree'))
    )
    const confirm = mockPage.getByRole('alertdialog')
    if (await confirm.isVisible())
      await confirm.getByRole('button').last().click()
    await expect(startedBy).toBeHidden()
    await expect(leadTab).toHaveAttribute('aria-selected', 'true')
  })

  for (const { layout, width } of [
    { layout: 'desktop', width: 1700 },
    { layout: 'mobile', width: 390 },
  ]) {
    test(`a sub-session in another worktree opens from the lead (${layout})`, async ({
      mockPage,
    }) => {
      await mockPage.setViewportSize({ width: 1700, height: 900 })
      await openFixture(mockPage, 'delegation-worktree')
      await tabNames(mockPage).filter({ hasText: 'Plan the release' }).click()
      await mockPage.setViewportSize({ width, height: 900 })
      if (layout === 'mobile') {
        await mockPage
          .getByTestId('mobile-left-sidebar')
          .getByText('Plan the release')
          .click()
        await mockPage
          .getByTestId('sub-session-strip')
          .getByRole('button', { name: /Sub-sessions/ })
          .click()
      }

      const card = mockPage
        .getByTestId('linked-session-card')
        .filter({ hasText: 'Fix the login bug', visible: true })
      await expect(card).toContainText('calm-dolphin')
      await card.click()

      await expect(
        mockPage.getByRole('button', { name: 'Started by Plan the release' })
      ).toBeVisible()

      // The sub-session links back to its parent in the same place.
      await mockPage
        .getByTestId('sub-session-strip')
        .getByRole('button', { name: /Parent session/ })
        .click()
      await expect(card).toBeVisible()
      await expect(
        mockPage.getByRole('button', { name: 'Started by Plan the release' })
      ).toBeHidden()
    })
  }
})
