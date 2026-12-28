import {
  test,
  expect,
  activateWorktree,
  waitForAppReady,
} from '../fixtures/backend-mock'

test.describe('@model mentions', () => {
  for (const { layout, width } of [
    { layout: 'desktop', width: 1400 },
    { layout: 'mobile', width: 390 },
  ]) {
    test(`typing a model name offers it as a delegate (${layout})`, async ({
      mockPage,
    }) => {
      await mockPage.setViewportSize({ width: 1400, height: 900 })
      await mockPage.goto('/?fixture=delegation')
      await waitForAppReady(mockPage)
      await activateWorktree(mockPage, 'fuzzy-tiger')
      await mockPage.setViewportSize({ width, height: 900 })

      if (layout === 'mobile') {
        await mockPage
          .getByTestId('mobile-left-sidebar')
          .getByText('Plan the release')
          .click()
      }

      const input = mockPage.locator('textarea:visible').first()
      await input.click()
      await input.pressSequentially('Ask @opus')
      const option = mockPage.getByRole('option', { name: /Opus 5\.6/ })
      await expect(option).toBeVisible()
      await option.click()

      await expect(input).toHaveValue('Ask @claude-opus-5-6 ')
      await expect(option).toBeHidden()
      await input.pressSequentially('to review this')
      await expect(input).toHaveValue('Ask @claude-opus-5-6 to review this')
    })
  }
})
